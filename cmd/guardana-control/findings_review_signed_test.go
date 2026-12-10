package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reviewlog"
	"github.com/guardana/control/internal/reviewlog/review"
)

// signedReviewTree is a review tree beside a signed layout: the roster of
// newSignedImport, in which dave administers acme/orders, alice operates
// there and mallory is no operator, and an authority floor of its own.
type signedReviewTree struct {
	reviewTree
	trust signedImport
}

func newSignedReviewTree(t *testing.T) signedReviewTree {
	t.Helper()
	return signedReviewTree{reviewTree: newReviewTree(t), trust: newSignedImport(t)}
}

func (tr signedReviewTree) signedReview(t *testing.T, who, base string, extra ...string) (int, string, string) {
	t.Helper()
	return tr.review(t, base, "in_review", append([]string{"--key", tr.trust.keys[who], "--roster", tr.trust.roster,
		"--root-key", tr.trust.rootKey, "--roster-floor", tr.trust.floor}, extra...)...)
}

// TestASignedReviewNamesTheOperatorTheRosterVouchedFor: alice, who operates
// acme/orders, signs a review under the review act; it names her as its
// author, authenticated when written, and carries the signature.
func TestASignedReviewNamesTheOperatorTheRosterVouchedFor(t *testing.T) {
	tr := newSignedReviewTree(t)
	code, out, errOut := tr.signedReview(t, "alice", "0")
	wantStatus(t, "alice's review", code, exitOK, out, errOut, "alice, authenticated when written by roster/roster-a serial 1 under the review act")
	c, err := reviewlog.Read(tr.reviews)
	if err != nil || len(c.Lines) != 1 {
		t.Fatalf("read %d reviews, %v", len(c.Lines), err)
	}
	l := c.Lines[0]
	if l.Authority.Kind != review.AuthorityRoster || l.Review.Author != "alice" || l.Review.KeyID == "" || len(l.Authority.Signature) != 64 {
		t.Errorf("the line = %+v, want alice's, signed, vouched for by the roster", l)
	}
	code, out, errOut = tr.history(t)
	wantStatus(t, "findings history", code, exitOK, out, errOut, "alice, signed, not verified now")
	if strings.Contains(out, "authenticated") {
		t.Errorf("history with no roster shows a signature nothing verified as authenticated: %q", out)
	}
	code, out, errOut = tr.history(t, "--roster", tr.trust.roster, "--root-key", tr.trust.rootKey)
	wantStatus(t, "findings history against the roster", code, exitOK, out, errOut, "alice, authenticated now: the signature verifies under roster/roster-a")
}

// TestASignedReviewIsRefusedWithoutTheReviewAct: mallory is no operator of
// the roster, and alice operates no other project, so neither review is
// written; a claim beside a key is a usage error.
func TestASignedReviewIsRefusedWithoutTheReviewAct(t *testing.T) {
	tr := newSignedReviewTree(t)
	code, out, errOut := tr.signedReview(t, "mallory", "0")
	wantStatus(t, "mallory's review", code, exitFail, out, errOut, "is no operator's key in roster roster-a")
	other := filepath.Join(tr.dir, "billing")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	billing := finding(7, reviewRun, denial, suspectedVerdict)
	billing.ProjectId = "billing"
	appendLog(t, other, billing)
	code, out, errOut = invoke(t, "findings", "review", "--reviews", filepath.Join(tr.dir, "billing-reviews"), "--findings", other,
		"--finding", fid(7), "--state", "open", "--base", "0", "--key", tr.trust.keys["alice"], "--roster", tr.trust.roster,
		"--root-key", tr.trust.rootKey, "--roster-floor", tr.trust.floor)
	wantStatus(t, "alice's review of billing", code, exitFail, out, errOut, "alice may not review tenant acme project billing: no_grant")
	code, out, errOut = tr.signedReview(t, "alice", "0", "--author", "dave")
	wantStatus(t, "a claim beside a key", code, exitUsage, out, errOut)
	if c, err := reviewlog.Read(tr.reviews); err == nil {
		t.Errorf("a refused review left %d reviews", len(c.Lines))
	}
}

// TestALogOfOneAuthorityRefusesTheOther: over alice's signed revision 1, a
// claim is refused and writes nothing; over a claimed revision 1, alice's
// signed review is refused, so no operator signs over a claim.
func TestALogOfOneAuthorityRefusesTheOther(t *testing.T) {
	tr := newSignedReviewTree(t)
	code, out, errOut := tr.signedReview(t, "alice", "0")
	wantStatus(t, "alice's review", code, exitOK, out, errOut)
	code, out, errOut = invoke(t, "findings", "review", "--reviews", tr.reviews, "--findings", tr.findings, "--finding", fid(1),
		"--state", "closed", "--disposition", "false_positive", "--base", "1", "--author", "dave")
	wantStatus(t, "a claim over alice's review", code, exitFail, out, errOut, "refused, nothing written", "signed under a roster")
	wantReviews(t, tr.reviews, 1)

	claims := newSignedReviewTree(t)
	code, out, errOut = claims.review(t, "0", "open")
	wantStatus(t, "a claimed review", code, exitOK, out, errOut)
	code, out, errOut = claims.signedReview(t, "alice", "1")
	wantStatus(t, "alice's review over a claim", code, exitFail, out, errOut, "refused, nothing written", "holds claimed reviews")
	wantReviews(t, claims.reviews, 1)
}

func wantReviews(t *testing.T, dir string, n int) {
	t.Helper()
	if c, err := reviewlog.Read(dir); err != nil || len(c.Lines) != n {
		t.Errorf("the reviews log holds %d reviews, %v; want %d", len(c.Lines), err, n)
	}
}

// writeForged appends to a new reviews log in dir a review of fid(1) whose
// line names subject, keyID, issuer and serial of a roster of zero digest as
// its authority, with a signature of zeros no key made.
func writeForged(t *testing.T, dir, subject, keyID, issuer string, serial int64) {
	t.Helper()
	r := review.Review{Tenant: "acme", Project: "orders", Author: subject, Revision: 1, State: review.StateClosed,
		Disposition: review.DispositionAcceptedRisk, ReviewedAt: time.Unix(1_800_000_000, 0).UTC(), Alg: "ed25519", KeyID: keyID,
		Target: review.Target{FindingID: fid(1), Verdict: "FINDING_VERDICT_SUSPECTED"}}
	body, err := r.Body()
	if err != nil {
		t.Fatal(err)
	}
	line, err := review.MarshalLine(body, review.Authority{Kind: review.AuthorityRoster, Issuer: issuer, Subject: subject, KeyID: keyID,
		RosterSerial: serial, RosterDigest: "sha256:" + strings.Repeat("0", 64), Signature: make([]byte, 64)})
	if err != nil {
		t.Fatal(err)
	}
	l, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "acme", Project: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := l.Append(context.Background(), line); err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestHistoryShowsAsAuthenticatedOnlyASignatureItVerified: a line naming
// alice's key with a signature no key made, a key the roster does not name,
// another roster, and the roster's own serial with another digest are each
// not authenticated against the roster, at serial 1, which exits 1; without
// the roster each is shown signed and not verified.
func TestHistoryShowsAsAuthenticatedOnlyASignatureItVerified(t *testing.T) {
	tr := newSignedReviewTree(t)
	alice := policykey.KeyID(publicHalf(signedKey("alice")))
	for name, c := range map[string]struct {
		subject, keyID, issuer string
		serial                 int64
		says                   string
	}{
		"a signature no key made": {"alice", alice, "roster/roster-a", 2, "the signature does not verify under key " + alice},
		"a key the roster does not name": {"dave", "ed25519:" + strings.Repeat("ab", 32), "roster/roster-a", 2,
			"roster roster-a names no key ed25519:" + strings.Repeat("ab", 32)},
		"another roster": {"alice", alice, "roster/roster-b", 2, "signed under roster/roster-b, and the roster given is roster/roster-a"},
		"another digest of the roster's serial": {"alice", alice, "roster/roster-a", 1,
			"the line names serial 1 of digest sha256:" + strings.Repeat("0", 64) + ", and the roster given of that serial is sha256:"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(tr.dir, strings.ReplaceAll(name, " ", "-"))
			writeForged(t, dir, c.subject, c.keyID, c.issuer, c.serial)
			args := []string{"findings", "history", "--reviews", dir, "--findings", tr.findings}
			code, out, errOut := invoke(t, append(args, "--roster", tr.trust.roster, "--root-key", tr.trust.rootKey)...)
			wantStatus(t, "history against the roster", code, exitFail, out, errOut, c.subject+", not authenticated: "+c.says,
				"1 review(s) whose signature was not verified")
			if strings.Contains(out, "authenticated now") {
				t.Errorf("history shows a forged line as authenticated: %q", out)
			}
			code, out, errOut = invoke(t, args...)
			wantStatus(t, "history with no roster", code, exitOK, out, errOut, c.subject+", signed, not verified now")
			if strings.Contains(out, ", authenticated") {
				t.Errorf("history with no roster shows a forged line as authenticated: %q", out)
			}
		})
	}
	code, out, errOut := invoke(t, "findings", "history", "--reviews", tr.reviews, "--findings", tr.findings, "--roster", tr.trust.roster)
	wantStatus(t, "--roster without --root-key", code, exitUsage, out, errOut)
}

// TestASignedGroupReviewOfTheBoundIsWritten: alice signs a review of a
// group of MaxGroupMembers findings, which the format and the flags allow;
// one member more is refused before anything is signed.
func TestASignedGroupReviewOfTheBoundIsWritten(t *testing.T) {
	tr := newSignedReviewTree(t)
	var fs []*findingv1alpha1.FindingRecord
	for n := 10; n < 10+review.MaxGroupMembers-3; n++ {
		fs = append(fs, finding(n, reviewRun, denial, suspectedVerdict))
	}
	appendLog(t, tr.findings, fs...)
	code, out, errOut := tr.signedReview(t, "alice", "0", "--group-by", "run")
	wantStatus(t, "a signed review of a group at the bound", code, exitOK, out, errOut, fmt.Sprintf("members  %d, bound by", review.MaxGroupMembers))
	code, out, errOut = tr.history(t, "--roster", tr.trust.roster, "--root-key", tr.trust.rootKey)
	wantStatus(t, "history of the group review", code, exitOK, out, errOut, "alice, authenticated now")
	appendLog(t, tr.findings, finding(9999, reviewRun, denial, suspectedVerdict))
	code, out, errOut = tr.signedReview(t, "alice", "1", "--group-by", "run")
	wantStatus(t, "a group past the bound", code, exitFail, out, errOut, fmt.Sprintf("has %d members, and a review binds at most %d", review.MaxGroupMembers+1, review.MaxGroupMembers))
	if strings.Contains(errOut, "too_large") {
		t.Errorf("the group past the bound reached the authenticator: %q", errOut)
	}
}
