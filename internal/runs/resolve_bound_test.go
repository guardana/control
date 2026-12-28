//go:build unix

package runs_test

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/runs"
)

// TestTheBoundCountsRecordsUnderJudgement: with 63 closes held and state/
// still read-only, one closed record under judgement counts against the bound,
// since it may be one more to hold. Another closed record is refused
// meanwhile, and an open run, which adds none, resolves. Once the first is
// held too, its two callers told of the failed write, 64 are, and the open run
// is refused.
func TestTheBoundCountsRecordsUnderJudgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		_, openToken := openSignedRoot(t, a, "alice")
		_, tokens := openClosed(t, a, maxCounted+1)
		j := holdBack(alicesJudge)
		defer j.open()
		held := true
		p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
			if held {
				return alicesJudge.Judge(ctx, r)
			}
			return j.Judge(ctx, r)
		}))
		requireOpen(t, "the open run's call, which starts its state", p, openToken)
		refuseWrites(t, dir)
		resolveClosed(t, p, tokens[:maxCounted-1], presentedAt)
		held = false
		under := present(p, tokens[maxCounted-1], tokens[maxCounted-1])
		synctest.Wait()
		requireCounted(t, "with one record under judgement", p, maxCounted-1, 0, 1)
		requireOpen(t, "an open run with 63 closes held and one record under judgement", p, openToken)
		more := requireAnswered(t, "another closed record", present(p, tokens[maxCounted])[0])
		requireTold(t, "another closed record", more, runs.CauseUnreadable, runs.ErrUncarried)
		j.open()
		for _, got := range under {
			requireTold(t, "a caller of the record under judgement", <-got, runs.CauseClosed, fs.ErrPermission)
		}
		requireCounted(t, "once it is held", p, maxCounted, 0, 0)
		_, err := p.Resolve(t.Context(), openToken, alice, presentedAt)
		requireTold(t, "the open run with 64 closes held", err, runs.CauseUnreadable, runs.ErrUncarried)
	})
}

// TestARetryThatFailsIsCounted: every write of a held close state/ refuses,
// the survey's and Close's included, counts as carry_failed.
func TestARetryThatFailsIsCounted(t *testing.T) {
	dir, p, _, _, _, _ := heldClose(t)
	if err := os.Chmod(filepath.Join(dir, "state"), 0o500); err != nil { //nolint:gosec // G302: read and search only, so no close can be carried
		t.Fatal(err)
	}
	if _, err := p.CarryCloses(t.Context(), 100, opened.Add(3*time.Minute)); err == nil {
		t.Fatal("CarryCloses with a held close state/ refuses: err = nil")
	}
	if got := p.SignedCounts()["carry_failed"]; got != 2 {
		t.Fatalf("carry_failed after the survey's retry = %d, want 2", got)
	}
}
