//go:build unix

package notify

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/segmentlog"
)

const idD = "fnd-33333333333333333333333333333333"

func (r rig) prune(t *testing.T, through int) {
	t.Helper()
	if _, err := segmentlog.Prune(r.findings, through, findinglog.MaxLineBytes, time.Now); err != nil {
		t.Fatal(err)
	}
}

// wantPruned fails unless s counts pruned segments, unread of them past the
// state's mark.
func wantPruned(t *testing.T, what string, s Summary, pruned, unread int) {
	t.Helper()
	if s.Pruned != pruned || s.PrunedUnread != unread {
		t.Errorf("%s: %s; want %d pruned, %d of them unread", what, describe(s), pruned, unread)
	}
}

// markOf is the state's mark, "" when it has none.
func (r rig) markOf(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.state, throughName))
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	mustDo(t, err)
	return string(b)
}

// TestAPruneIsUnreadOnlyPastTheMark: a new state counts every pruned segment
// unread; a run marks the last sealed segment it read through, so a prune of
// segments up to it is not unread, and a prune of a segment read only while
// it was live is.
func TestAPruneIsUnreadOnlyPastTheMark(t *testing.T) {
	r := newRig(t)
	r.writeSealed(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert), finding(idC, confirmed, alert))
	r.prune(t, 1)
	s := r.run(t, r.options(true))
	wantSummary(t, s, 2, 0, 0, 0)
	wantPruned(t, "a new state over a pruned log", s, 1, 1)
	if got := r.markOf(t); got != "2\n" {
		t.Errorf("the mark after segments 1 and 2 = %q, want 2", got)
	}
	wantPruned(t, "the next run", r.run(t, r.options(false)), 1, 0)
	r.prune(t, 2)
	wantPruned(t, "a prune of a segment read sealed", r.run(t, r.options(false)), 2, 0)
	r.writeSealed(t, finding(idD, confirmed, alert))
	r.prune(t, 3)
	s = r.run(t, r.options(false))
	wantSummary(t, s, 1, 0, 0, 0)
	wantPruned(t, "a prune of a segment read while live", s, 3, 1)
	wantPruned(t, "the run after it", r.run(t, r.options(false)), 3, 0)
}

// TestARunWithAFailedDeliveryLeavesTheMark: a run in which a delivery failed
// marks nothing, so a prune of what it read counts unread to the next run.
func TestARunWithAFailedDeliveryLeavesTheMark(t *testing.T) {
	r := newRig(t)
	r.writeSealed(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert), finding(idC, confirmed, alert))
	wantSummary(t, r.run(t, r.options(true, "fail="+idB)), 2, 0, 1, 0)
	if got := r.markOf(t); got != "" {
		t.Errorf("a run with a failed delivery marked %q", got)
	}
	r.prune(t, 1)
	wantPruned(t, "the run after a failed one", r.run(t, r.options(false)), 1, 1)
}

// TestAMarkThisPackageDoesNotWriteIsRefused: a mark that is not a segment
// number above zero, spelt one way and ended by a newline, is damage; a
// state with no mark has read through nothing.
func TestAMarkThisPackageDoesNotWriteIsRefused(t *testing.T) {
	r := newRig(t)
	r.writeSealed(t, finding(idA, confirmed, alert), finding(idB, confirmed, alert))
	r.run(t, r.options(true))
	r.prune(t, 1)
	mark := filepath.Join(r.state, throughName)
	for _, body := range []string{"0\n", "01\n", "1", "x\n", "-1\n", "+1\n", strings.Repeat("9", 20) + "\n"} {
		mustDo(t, os.WriteFile(mark, []byte(body), 0o600))
		_, err := Run(t.Context(), r.options(false))
		wantIs(t, "a mark "+strconv.Quote(body), err, ErrState)
	}
	mustDo(t, os.WriteFile(mark, []byte("1\n"), 0o600))
	wantPruned(t, "a mark of 1", r.run(t, r.options(false)), 1, 0)
	mustDo(t, os.Remove(mark))
	wantPruned(t, "a state with no mark", r.run(t, r.options(false)), 1, 1)
}

// TestAnEmptyLogOfSegmentsIsHeldToTheStatesLog: a log of segments with no
// record is still another log to a state bound to one, so its counts never
// reach that state's mark.
func TestAnEmptyLogOfSegmentsIsHeldToTheStatesLog(t *testing.T) {
	r := newRig(t)
	r.write(t, finding(idA, confirmed, alert))
	r.run(t, r.options(true))
	o := r.options(false)
	o.FindingsDir = newRig(t).findings
	_, err := Run(t.Context(), o)
	wantIs(t, "an empty log of segments to a state of another", err, ErrOtherLog)
}
