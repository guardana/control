package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reviewlog/review"
	"github.com/guardana/control/internal/trust"
)

// sign is r's log line: under a claim when the flags name an author, and
// otherwise with the operator key's signature over r's statement under the
// review act, once the roster authenticated the signature and permitted the
// act over r's tenant and project. A refusal or an unavailable answer writes
// nothing.
func (a findingsReviewArgs) sign(ctx context.Context, r review.Review, stderr io.Writer) ([]byte, error) {
	if a.key == "" {
		body, err := r.Body()
		if err != nil {
			return nil, errors.New("refused: the review is not one the format carries")
		}
		return review.MarshalLine(body, review.Authority{Kind: review.AuthorityClaim})
	}
	key, err := policykey.ReadPrivate(a.key)
	if err != nil {
		return nil, fmt.Errorf("--key: %w", err)
	}
	defer clear(key)
	pub := publicHalf(key)
	doc, err := readRosterAt(a.roster, a.rootKey, &rosterNote{w: stderr, command: findingsReviewName}, time.Now())
	if err != nil {
		return nil, err
	}
	r.Alg, r.KeyID = "ed25519", policykey.KeyID(pub)
	if r.Author = operatorOf(doc, r.KeyID); r.Author == "" {
		return nil, fmt.Errorf("refused: --key %s is no operator's key in roster %s", r.KeyID, oneLine(doc.ID()))
	}
	body, statement, err := signedForms(r)
	if err != nil {
		return nil, err
	}
	sig, err := bundle.SignBytesAs(operators.ReviewPayloadType, statement, key)
	if err != nil {
		return nil, fmt.Errorf("--key: %w", err)
	}
	env := trust.Envelope{PayloadType: operators.ReviewPayloadType, Payload: statement,
		Signatures: []policy.StatementSignature{{KeyID: r.KeyID, Signature: sig}}}
	perm, err := a.permit(ctx, doc.ID(), env, r)
	if err != nil {
		return nil, err
	}
	return review.MarshalLine(body, review.Authority{Kind: review.AuthorityRoster, Issuer: perm.Issuer(), Subject: perm.Subject(),
		KeyID: perm.KeyID(), RosterSerial: perm.RosterSerial(), RosterDigest: perm.RosterDigest(), Signature: sig})
}

// operatorOf is the operator doc names for the key keyID, and empty when it
// names that key for no operator.
func operatorOf(doc trust.Document, keyID string) string {
	for _, k := range doc.Keys() {
		if k.ID() == keyID && k.Role() == trust.RoleOperator {
			return k.Subject()
		}
	}
	return ""
}

// signedForms is r's body, which the log holds, and its statement, which its
// operator signs.
func signedForms(r review.Review) ([]byte, []byte, error) {
	body, err := r.Body()
	if err != nil {
		return nil, nil, errors.New("refused: the review is not one the format carries")
	}
	statement, err := r.Statement()
	if err != nil {
		return nil, nil, errors.New("refused: the review is not one the format carries")
	}
	return body, statement, nil
}

// permit asks the roster port, over the roster the flags name, who signed
// env under the review act and whether that operator may review r's tenant
// and project, and refuses unless the answer is a permission for r's author.
func (a findingsReviewArgs) permit(ctx context.Context, rosterID string, env trust.Envelope, r review.Review) (operators.Permission, error) {
	root, err := readPublicKey("--root-key", a.rootKey)
	if err != nil {
		return operators.Permission{}, err
	}
	roster, err := openRoster(ctx, trust.Config{Kind: trust.KindFile, Root: root, RosterID: rosterID, Path: a.roster,
		FloorDir: a.flr, Clock: time.Now})
	if err != nil {
		return operators.Permission{}, fmt.Errorf("--roster %s: %w", a.roster, err)
	}
	authn, err := operators.NewAuthenticator("", roster, operators.Bounds{})
	if err != nil {
		return operators.Permission{}, err
	}
	authz, err := operators.NewAuthorizer("", roster, operators.Bounds{})
	if err != nil {
		return operators.Permission{}, err
	}
	who := authn.Authenticate(ctx, operators.ActReview, env)
	if who.State() != operators.AuthAuthenticated {
		return operators.Permission{}, fmt.Errorf("refused, nothing written: the review's signature was not authenticated: %s", causeText(who.Cause()))
	}
	perm := authz.Authorize(ctx, who, operators.Request{Act: operators.ActReview, Tenant: r.Tenant, Project: r.Project})
	switch {
	case perm.State() != operators.PermPermitted:
		return operators.Permission{}, fmt.Errorf("refused, nothing written: %s may not review tenant %s project %s: %s",
			oneLine(who.Subject()), r.Tenant, r.Project, causeText(perm.Cause()))
	case perm.Subject() != r.Author || perm.KeyID() != r.KeyID:
		return operators.Permission{}, errors.New("refused, nothing written: the permission is of another operator than the review names")
	}
	return perm, nil
}

// causeText names a cause, and says so when there is none to name.
func causeText(c operators.Cause) string {
	if c == operators.CauseNone {
		return "no cause given"
	}
	return string(c)
}

// signatureCheck is what a read judges a review's stored signature against:
// the roster the flags name, verified under the root key, or none.
type signatureCheck struct {
	roster *trust.Document
}

// verdict says who vouched for l's author and whether that holds now, and
// false for a signature the roster given did not verify: one under another
// roster, of a key it does not name as that operator's, or that does not
// verify over the review's statement under the review act. A claim is
// labelled unauthenticated, and a signature with no roster given is shown
// signed and not verified; neither is shown authenticated.
func (c signatureCheck) verdict(l review.Line) (string, bool) {
	a := l.Authority
	if a.Kind != review.AuthorityRoster {
		return authorText(l), true
	}
	written := " (written under serial " + strconv.FormatInt(a.RosterSerial, 10) + ")"
	if c.roster == nil {
		return oneLine(a.Subject) + ", signed, not verified now: key " + a.KeyID + " under " + oneLine(a.Issuer) + written +
			"; give --roster and --root-key to verify it", true
	}
	if why := c.refusal(l); why != "" {
		return oneLine(a.Subject) + ", not authenticated: " + why, false
	}
	return oneLine(a.Subject) + ", authenticated now: the signature verifies under " + oneLine(a.Issuer) + " serial " +
		strconv.FormatInt(c.roster.Serial(), 10) + written + ", key " + a.KeyID + "; the grant was judged when it was written", true
}

// refusal is why the roster given does not verify l's signature, and empty
// when it does.
func (c signatureCheck) refusal(l review.Line) string {
	a, doc := l.Authority, c.roster
	issuer := operatorsIssuer(doc.ID())
	if a.Issuer != issuer {
		return "signed under " + oneLine(a.Issuer) + ", and the roster given is " + oneLine(issuer)
	}
	if a.RosterSerial == doc.Serial() && a.RosterDigest != doc.Digest() {
		return "the line names serial " + strconv.FormatInt(a.RosterSerial, 10) + " of digest " + a.RosterDigest +
			", and the roster given of that serial is " + doc.Digest()
	}
	i := slices.IndexFunc(doc.Keys(), func(k trust.Key) bool { return k.ID() == a.KeyID })
	if i < 0 {
		return "roster " + oneLine(doc.ID()) + " names no key " + a.KeyID
	}
	key := doc.Keys()[i]
	if key.Role() != trust.RoleOperator || key.Subject() != a.Subject {
		return "roster " + oneLine(doc.ID()) + " names key " + a.KeyID + " for another than operator " + oneLine(a.Subject)
	}
	statement, err := l.Review.Statement()
	if err == nil {
		err = key.Verify(operators.ReviewPayloadType, statement, a.Signature)
	}
	if err != nil {
		return "the signature does not verify under key " + a.KeyID
	}
	return ""
}

// operatorsIssuer is a roster's id as an operator's authentication names its
// issuer.
func operatorsIssuer(rosterID string) string { return "roster/" + rosterID }
