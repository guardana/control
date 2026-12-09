package main

import (
	"os"
	"path/filepath"
	"testing"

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
	wantStatus(t, "findings history", code, exitOK, out, errOut, "alice, authenticated when written by roster/roster-a")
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
