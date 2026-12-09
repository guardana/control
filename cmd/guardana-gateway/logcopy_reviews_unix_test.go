//go:build unix

package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/reviewlog"
	"github.com/guardana/control/internal/reviewlog/review"
)

func reviewLine(t *testing.T, id string, rev int64) []byte {
	t.Helper()
	r := review.Review{Tenant: "tenant-a", Project: "project-a", Author: "alice", Revision: rev, State: review.StateInReview,
		ReviewedAt: time.Unix(1_800_000_000, 0).UTC(), Target: review.Target{FindingID: id, Verdict: "FINDING_VERDICT_SUSPECTED"}}
	body, err := r.Body()
	if err != nil {
		t.Fatal(err)
	}
	line, err := review.MarshalLine(body, review.Authority{Kind: review.AuthorityClaim})
	if err != nil {
		t.Fatal(err)
	}
	return line
}

func openReviews(t *testing.T, dir string) *reviewlog.Log {
	t.Helper()
	l, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "tenant-a", Project: "project-a", SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func appendReview(t *testing.T, l *reviewlog.Log, id string, rev int64, want error) {
	t.Helper()
	if _, err := l.Append(context.Background(), reviewLine(t, id, rev)); want == nil && err != nil || want != nil && !errors.Is(err, want) {
		t.Fatalf("revision %d of %s: %v, want %v", rev, id, err, want)
	}
}

// TestARestoredReviewsLogKeepsItsRevisions: a reviews log of three
// revisions, its first segment pruned, is backed up, then takes a fourth.
// Restored into a new directory, it holds revisions 2 and 3 and names the
// pruned segment; the fourth, which the restore lost, is taken again over
// revision 3, one over the lost revision is refused, and a first review of a
// new target is refused, as a pruned segment may have held one.
func TestARestoredReviewsLogKeepsItsRevisions(t *testing.T) {
	if review.MaxLineBytes > namedLineBound {
		t.Fatalf("a review's line bound %d is past the bound %d the gateway prunes and copies under", review.MaxLineBytes, namedLineBound)
	}
	base := t.TempDir()
	dir, backup, restored := filepath.Join(base, "log"), filepath.Join(base, "backup"), filepath.Join(base, "restored")
	l := openReviews(t, dir)
	for rev := int64(1); rev <= 3; rev++ {
		appendReview(t, l, "fnd-a", rev, nil)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "prune", "--through", "1", dir)
	mustRun(t, "log", "backup", dir, backup)
	l = openReviews(t, dir)
	appendReview(t, l, "fnd-a", 4, nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	mustRun(t, "log", "restore", backup, restored)
	c, err := reviewlog.Read(restored)
	if err != nil || c.Pruned != 1 || len(c.Lines) != 2 || c.Lines[0].Review.Revision != 2 || c.Lines[1].Review.Revision != 3 {
		t.Fatalf("the restored log: %d pruned, %d lines, %v; want revisions 2 and 3 after one pruned segment", c.Pruned, len(c.Lines), err)
	}
	l = openReviews(t, restored)
	defer func() { _ = l.Close() }()
	appendReview(t, l, "fnd-a", 5, reviewlog.ErrUnknownBase)
	appendReview(t, l, "fnd-a", 4, nil)
	appendReview(t, l, "fnd-a", 4, reviewlog.ErrConflict)
	appendReview(t, l, "fnd-new", 1, reviewlog.ErrUnknownBase)
}
