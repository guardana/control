package main

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/holdjournal"
)

// TestAnOlderJournalAndLedgerPutBackRunNothingAgain: over the file provider
// an approved hold runs once. The hold journal, its ledger inside it, is then
// put back as a copy taken earlier: with the entry held, before the answer
// and the spend; mid-resume, the spend marked and the action started; and
// mid-close, a plane closing the held trail, as the sweep does, before the
// answer. A plane that comes back over each and is sent the identical call
// within the approval's lifetime runs nothing, so the action ran once in all:
// mid-resume the ledger kept the spend and the call is refused as already
// used; otherwise the call is held anew under an approval of its own.
func TestAnOlderJournalAndLedgerPutBackRunNothingAgain(t *testing.T) {
	for _, at := range []string{"held", "mid-resume", "mid-close"} {
		t.Run(at, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), 15*time.Minute)
			holds, older := filepath.Join(tr.dir, holdsDir), filepath.Join(t.TempDir(), "holds")
			heldApproval := runOnceCopyingTheJournal(t, tr, first, older, at)
			if err := os.RemoveAll(holds); err != nil {
				t.Fatal(err)
			}
			copyTree(t, older, holds)
			again := tr.plane(t)
			replay := admitTransfer(t, again, "req-hold-3")
			expectNothingRunAgain(t, at, replay, heldApproval)
			if s := again.pipeline.Stats(); s.Executed != 0 {
				t.Errorf("the plane over the older journal executed %d time(s), want none", s.Executed)
			}
		})
	}
}

// runOnceCopyingTheJournal holds a call on first, answers it and runs the
// approved retry, copying the hold journal into older at the point at names,
// then stops first. It returns the approval the call was held under.
func runOnceCopyingTheJournal(t *testing.T, tr tree, first *plane, older, at string) string {
	t.Helper()
	records, holds := filepath.Join(tr.dir, recordsDir), filepath.Join(tr.dir, holdsDir)
	held := admitTransfer(t, first, "req-hold-1")
	if held.Action != core.AwaitApproval {
		t.Fatalf("the first call is %v, want a hold: %v", held.Action, held.Decision.GetReasonCodes())
	}
	if at != "mid-resume" {
		copyTree(t, holds, older)
	}
	if at == "mid-close" {
		markClosing(t, older, "req-hold-1")
	}
	answerFrom(t, records, held.Pending.ApprovalID, true)
	resumed := admitTransfer(t, first, "req-hold-2")
	if resumed.Action != core.Execute {
		t.Fatalf("the approved retry is %v, want an execution: %v", resumed.Action, resumed.Decision.GetReasonCodes())
	}
	if at == "mid-resume" {
		copyTree(t, holds, older)
	}
	closeExecution(t, first, resumed)
	if err := first.close(); err != nil {
		t.Fatalf("stopping the first plane: %v", err)
	}
	return held.Pending.ApprovalID
}

// expectNothingRunAgain fails the test unless the identical call replayed
// over a journal copied at at runs nothing: mid-resume it is refused as an
// approval already used, otherwise held anew under an approval other than
// heldApproval.
func expectNothingRunAgain(t *testing.T, at string, replay gateway.Disposition, heldApproval string) {
	t.Helper()
	if replay.Action == core.Execute || replay.Action == core.ExecuteWithObligations {
		t.Errorf("the identical call over the older journal is %v: the action ran twice", replay.Action)
	}
	switch {
	case at == "mid-resume":
		if replay.Action != core.Block || !slices.Equal(replay.Decision.GetReasonCodes(), []string{"APPROVAL_ALREADY_USED"}) {
			t.Errorf("the identical call over a journal mid-resume is %v, %v; want APPROVAL_ALREADY_USED from the spend the ledger kept",
				replay.Action, replay.Decision.GetReasonCodes())
		}
	case replay.Action != core.AwaitApproval || replay.Pending == nil || replay.Pending.ApprovalID == heldApproval:
		t.Errorf("the identical call over the older journal is %v pending %+v, %v; want it held anew under an approval of its own",
			replay.Action, replay.Pending, replay.Decision.GetReasonCodes())
	}
}

// markClosing moves the held entry of requestID in the journal in dir to
// closing, as a plane does before it writes a held trail's closing records.
func markClosing(t *testing.T, dir, requestID string) {
	t.Helper()
	j, err := holdjournal.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	err = j.Mark(context.Background(), requestID, holdjournal.StateClosing)
	if closeErr := j.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("marking %s closing: %v", requestID, err)
	}
}

// copyTree copies the directory from to the new directory to, every
// directory and file with its permission bits.
func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		target := filepath.Join(to, rel)
		if d.IsDir() {
			if err := os.Mkdir(target, info.Mode().Perm()); err != nil {
				return err
			}
			return os.Chmod(target, info.Mode().Perm())
		}
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's temp dir
		if err != nil {
			return err
		}
		if err := os.WriteFile(target, raw, info.Mode().Perm()); err != nil {
			return err
		}
		return os.Chmod(target, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("copying %s: %v", from, err)
	}
}
