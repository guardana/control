//go:build unix

package reviewlog_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/reviewlog"
	"github.com/guardana/control/internal/reviewlog/review"
	"github.com/guardana/control/internal/segmentlog"
)

var at = time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC)

// line is the claim's line of revision rev of a review of the finding id in
// acme/orders, or in project when given.
func line(t *testing.T, id string, rev int64, project ...string) []byte {
	t.Helper()
	r := review.Review{Tenant: "acme", Project: "orders", Author: "alice", Revision: rev, ReviewedAt: at, State: review.StateInReview,
		Target: review.Target{FindingID: id, Verdict: "FINDING_VERDICT_SUSPECTED"}}
	if len(project) > 0 {
		r.Project = project[0]
	}
	body, err := r.Body()
	if err != nil {
		t.Fatal(err)
	}
	l, err := review.MarshalLine(body, review.Authority{Kind: review.AuthorityClaim})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func open(t *testing.T, dir string) *reviewlog.Log {
	t.Helper()
	l, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "acme", Project: "orders", SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

func appendWants(t *testing.T, l *reviewlog.Log, raw []byte, want error) {
	t.Helper()
	_, err := l.Append(context.Background(), raw)
	if want == nil && err != nil || want != nil && !errors.Is(err, want) {
		t.Fatalf("append: %v, want %v", err, want)
	}
}

func newDir(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "reviews")
}

// TestARevisionIsTakenOnlyOverItsBase: revision n is written over n-1 alone;
// one already taken is a conflict and one over a revision never written an
// unknown base, before and after the log is opened again.
func TestARevisionIsTakenOnlyOverItsBase(t *testing.T) {
	dir := newDir(t)
	l := open(t, dir)
	appendWants(t, l, line(t, "fnd-a", 1), nil)
	appendWants(t, l, line(t, "fnd-a", 1), reviewlog.ErrConflict)
	appendWants(t, l, line(t, "fnd-a", 3), reviewlog.ErrUnknownBase)
	appendWants(t, l, line(t, "fnd-b", 2), reviewlog.ErrUnknownBase)
	appendWants(t, l, line(t, "fnd-a", 2), nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	l = open(t, dir)
	if rev, ok := l.Head("fnd-a"); !ok || rev != 2 {
		t.Fatalf("the reopened log's head of fnd-a = %d, %t; want 2", rev, ok)
	}
	appendWants(t, l, line(t, "fnd-a", 2), reviewlog.ErrConflict)
	appendWants(t, l, line(t, "fnd-a", 3), nil)
	appendWants(t, l, line(t, "fnd-b", 1), nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	wantRevisions(t, dir, 1, 2, 3, 1)
}

// wantRevisions reads the log in dir, of acme/orders with no segment
// pruned, and requires its reviews to make the revisions want, in order.
func wantRevisions(t *testing.T, dir string, want ...int64) {
	t.Helper()
	c, err := reviewlog.Read(dir)
	if err != nil || c.Pruned != 0 || c.Tenant != "acme" || c.Project != "orders" {
		t.Fatalf("read %d pruned, %s/%s, %v; want acme/orders with none pruned", c.Pruned, c.Tenant, c.Project, err)
	}
	var revs []int64
	for _, x := range c.Lines {
		revs = append(revs, x.Review.Revision)
	}
	if !slices.Equal(revs, want) {
		t.Errorf("revisions read %v, want %v", revs, want)
	}
}

// TestAPrunedLogRefusesAFirstReviewItCannotJudge: once a segment is pruned,
// revision 1 of a target the segments left hold no review of is an unknown
// base, whether the target's reviews were pruned or there were none, and a
// revision over one a prune removed is too; a revision over one the segments
// left hold is taken.
func TestAPrunedLogRefusesAFirstReviewItCannotJudge(t *testing.T) {
	dir := newDir(t)
	l := open(t, dir)
	appendWants(t, l, line(t, "fnd-gone", 1), nil)
	appendWants(t, l, line(t, "fnd-a", 1), nil)
	appendWants(t, l, line(t, "fnd-a", 2), nil)
	appendWants(t, l, line(t, "fnd-a", 3), nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := segmentlog.Prune(dir, 2, review.MaxLineBytes, time.Now); err != nil {
		t.Fatal(err)
	}
	l = open(t, dir)
	if !l.Pruned() {
		t.Fatal("the log does not say a segment was pruned")
	}
	appendWants(t, l, line(t, "fnd-gone", 1), reviewlog.ErrUnknownBase)
	appendWants(t, l, line(t, "fnd-new", 1), reviewlog.ErrUnknownBase)
	appendWants(t, l, line(t, "fnd-a", 2), reviewlog.ErrConflict)
	appendWants(t, l, line(t, "fnd-a", 4), nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	c, err := reviewlog.Read(dir)
	if err != nil || c.Pruned != 2 || len(c.Lines) != 3 || c.Lines[0].Review.Revision != 2 {
		t.Fatalf("read %d lines from revision %v, %d pruned, %v; want 3 from revision 2 and 2 pruned", len(c.Lines), c.Lines, c.Pruned, err)
	}
}

func TestAFirstReviewIsTakenOnALogNeverPruned(t *testing.T) {
	l := open(t, newDir(t))
	if l.Pruned() {
		t.Fatal("a new log says a segment was pruned")
	}
	appendWants(t, l, line(t, "fnd-new", 1), nil)
}

func TestAReviewOfAnotherProjectIsRefused(t *testing.T) {
	dir := newDir(t)
	l := open(t, dir)
	appendWants(t, l, line(t, "fnd-a", 1, "billing"), reviewlog.ErrBinding)
	appendWants(t, l, line(t, "fnd-a", 1), nil)
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "acme", Project: "billing"}); !errors.Is(err, recordlog.ErrBinding) {
		t.Errorf("the log opened for another project: %v, want recordlog.ErrBinding", err)
	}
}

func TestAMalformedLineIsRefusedUnwritten(t *testing.T) {
	l := open(t, newDir(t))
	raw := line(t, "fnd-a", 1)
	appendWants(t, l, raw[:len(raw)-1], review.ErrMalformed)
	appendWants(t, l, append([]byte(`{"x":1}`), '\n'), review.ErrMalformed)
	if m := l.Manifest(); m.Live.Lines != 0 || len(m.Segments) != 0 {
		t.Errorf("refused appends left %d lines and %d segments", m.Live.Lines, len(m.Segments))
	}
}

// TestALogWhoseRevisionsDoNotFollowIsDamaged: a line that skips a revision,
// or a first review past revision 1 in a log never pruned, written past the
// writer, refuses both the writer's open and a read.
func TestALogWhoseRevisionsDoNotFollowIsDamaged(t *testing.T) {
	for name, second := range map[string][]byte{"a skipped revision": line(t, "fnd-a", 3), "a first review at 2": line(t, "fnd-b", 2)} {
		t.Run(name, func(t *testing.T) {
			dir := newDir(t)
			l := open(t, dir)
			appendWants(t, l, line(t, "fnd-a", 1), nil)
			if err := l.Close(); err != nil {
				t.Fatal(err)
			}
			live := filepath.Join(dir, segmentlog.LiveName)
			f, err := os.OpenFile(live, os.O_APPEND|os.O_WRONLY, 0) //nolint:gosec // G304: the test's own log
			if err != nil {
				t.Fatal(err)
			}
			if _, err := f.Write(second); err != nil {
				t.Fatal(err)
			}
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			if _, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "acme", Project: "orders"}); !errors.Is(err, reviewlog.ErrDamaged) {
				t.Errorf("open: %v, want ErrDamaged", err)
			}
			if _, err := reviewlog.Read(dir); !errors.Is(err, reviewlog.ErrDamaged) {
				t.Errorf("read: %v, want ErrDamaged", err)
			}
		})
	}
}
