package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reviewlog/review"
	"github.com/guardana/control/internal/trust"
)

// sign is r's log line: under a claim when the flags name an author, and
// otherwise signed with the operator key under the review act, once the
// roster authenticated the signature and permitted the act over r's tenant
// and project. A refusal or an unavailable answer writes nothing.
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
	r.Author, r.Alg, r.KeyID = "", "ed25519", policykey.KeyID(pub)
	for _, k := range doc.Keys() {
		if k.ID() == r.KeyID && k.Role() == trust.RoleOperator {
			r.Author = k.Subject()
		}
	}
	if r.Author == "" {
		return nil, fmt.Errorf("refused: --key %s is no operator's key in roster %s", r.KeyID, oneLine(doc.ID()))
	}
	body, err := r.Body()
	if err != nil {
		return nil, errors.New("refused: the review is not one the format carries")
	}
	sig, err := bundle.SignBytesAs(operators.ReviewPayloadType, body, key)
	if err != nil {
		return nil, fmt.Errorf("--key: %w", err)
	}
	env := trust.Envelope{PayloadType: operators.ReviewPayloadType, Payload: body, Signatures: []policy.StatementSignature{{KeyID: r.KeyID, Signature: sig}}}
	perm, err := a.permit(ctx, doc.ID(), env, r)
	if err != nil {
		return nil, err
	}
	return review.MarshalLine(body, review.Authority{Kind: review.AuthorityRoster, Issuer: perm.Issuer(), Subject: perm.Subject(),
		KeyID: perm.KeyID(), RosterSerial: perm.RosterSerial(), RosterDigest: perm.RosterDigest(), Signature: sig})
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
