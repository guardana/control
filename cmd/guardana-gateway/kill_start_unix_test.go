//go:build unix

package main

import (
	"bytes"
	"context"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/gateway"
)

const (
	leftRequest  = "req-left-1"
	leftApproval = "apr-left-1"
	leftTTL      = 15 * time.Minute
)

// leaveHeld leaves in p's directories what a plane killed inside a resume of
// admitTransfer's call does: its record, minted at requested, and its journal
// entry, held still. It returns the binding of that call.
func leaveHeld(t *testing.T, p *plane, requested time.Time) approval.Binding {
	t.Helper()
	envelope := transferEnvelope(t, leftRequest)
	bundle := approval.BundleDigest(p.holder.Current().Ref().GetDigest())
	digest, binding, err := approval.Bind(envelope, transferArgs, bundle)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	expires := requested.Add(leftTTL)
	minted := &controlv1.Approval{
		SchemaVersion: "1.0", ApprovalId: leftApproval, RequestId: leftRequest,
		ActionDigest: string(digest), PolicyBundleDigest: string(bundle),
		State:       controlv1.ApprovalState_APPROVAL_STATE_PENDING,
		RequestedAt: timestamppb.New(requested), ExpiresAt: timestamppb.New(expires),
	}
	if err := p.store.Hold(context.Background(), gateway.Held{
		Approval: minted, Binding: binding, Envelope: envelope, Decision: &controlv1.Decision{RequestId: leftRequest},
	}, requested); err != nil {
		t.Fatalf("holding the record: %v", err)
	}
	if err := p.holds.Record(context.Background(), gateway.HoldEntry{
		SchemaVersion: "1.0", State: gateway.HoldHeld,
		IDs:         evidence.IDs{RequestID: leftRequest, ProjectID: envelope.GetProjectId(), TenantID: envelope.GetTenantId()},
		LastEventID: "evt-left-1", Binding: binding, Approval: minted, Expires: expires,
	}); err != nil {
		t.Fatalf("recording the entry: %v", err)
	}
	return binding
}

// spendAt marks approval appr of req spent at a time of the case's choosing.
func spendAt(t *testing.T, p *plane, binding approval.Binding, req, appr string, at time.Time) {
	t.Helper()
	if _, err := planeLedger(p.holds).Spend(context.Background(), binding, req, appr, "approver-1", at); err != nil {
		t.Fatalf("spending %s: %v", appr, err)
	}
}

// spentMarks counts the spent marks in the ledger beside tr's journal.
func spentMarks(t *testing.T, tr tree) int {
	t.Helper()
	marks, err := filepath.Glob(filepath.Join(tr.dir, holdsDir, "ledger", "*.consumed"))
	if err != nil {
		t.Fatal(err)
	}
	return len(marks)
}

// startOver stops first and settles a plane that comes back over its
// directories, whose start closes the one hold left with code alone and runs
// nothing. unsettle, when there is one, runs between the build and the settle.
func startOver(t *testing.T, tr tree, first *plane, code string, unsettle func()) *plane {
	t.Helper()
	if err := first.close(); err != nil {
		t.Fatalf("stopping the first plane: %v", err)
	}
	again := tr.plane(t)
	if unsettle != nil {
		unsettle()
	}
	var said bytes.Buffer
	again.settle(context.Background(), &said)
	if line, _, _ := strings.Cut(said.String(), "\n"); line != lostHeld {
		t.Errorf("the start says %q, want %q", line, lostHeld)
	}
	if s := again.pipeline.Stats(); s.Executed != 0 || !maps.Equal(s.Blocks, map[string]uint64{code: 1}) {
		t.Errorf("the start ran %d call(s) and closed with %v, want none and %s once", s.Executed, s.Blocks, code)
	}
	return again
}

// TestAStartReadsTheSpentLedgerBeforeItForgets: an approval was spent and its
// plane killed with the entry held still. The start says the call was approved
// and not resumed whether it comes inside the approval's lifetime or after it,
// since it forgets old marks only once the hold is closed. Inside the lifetime
// the identical call is told the approval was used; after it, record and mark
// are both forgotten and the call is held under an approval of its own.
func TestAStartReadsTheSpentLedgerBeforeItForgets(t *testing.T) {
	for _, c := range []struct {
		name  string
		ago   time.Duration
		marks int
		next  core.EnforcementAction
		code  string
	}{
		{"inside the lifetime", 5 * time.Minute, 1, core.Block, "APPROVAL_ALREADY_USED"},
		{"after the lifetime", 20 * time.Minute, 0, core.AwaitApproval, "APPROVAL_REQUIRED"},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
			requested := time.Now().Add(-c.ago)
			binding := leaveHeld(t, first, requested)
			answerFromAt(t, filepath.Join(tr.dir, recordsDir), leftApproval, true, requested.Add(time.Second))
			spendAt(t, first, binding, leftRequest, leftApproval, requested.Add(2*time.Second))

			again := startOver(t, tr, first, "APPROVAL_NOT_RESUMED", nil)
			if got := spentMarks(t, tr); got != c.marks {
				t.Errorf("after the start the ledger holds %d spent mark(s), want %d", got, c.marks)
			}
			next := admitTransfer(t, again, "req-next-1")
			if codes := next.Decision.GetReasonCodes(); next.Action != c.next || !slices.Equal(codes, []string{c.code}) {
				t.Errorf("the identical call is %v with %v, want %v with %s", next.Action, codes, c.next, c.code)
			}
			if next.Pending != nil && next.Pending.ApprovalID == leftApproval {
				t.Error("the identical call is held under the approval that was spent")
			}
		})
	}
}

// TestAStartThatCannotForgetRecordsKeepsTheMarks: the records directory cannot
// be read after the hold is closed, so a record may still stand that only its
// mark refuses. The mark stays, however old, and nothing runs.
func TestAStartThatCannotForgetRecordsKeepsTheMarks(t *testing.T) {
	tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
	requested := time.Now().Add(-20 * time.Minute)
	spendAt(t, first, leaveHeld(t, first, requested), leftRequest, leftApproval, requested.Add(time.Second))

	records := filepath.Join(tr.dir, recordsDir)
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	startOver(t, tr, first, "APPROVAL_NOT_RESUMED", func() { move(records, records+".moved") })
	move(records+".moved", records)
	if got := spentMarks(t, tr); got != 1 {
		t.Errorf("after a start that could not read the records the ledger holds %d spent mark(s), want the one", got)
	}
}

// TestAStartOverALedgerFullOfOldMarks: the marks a start forgets last leave no
// room for the give-up mark of the hold it closes, so that mark is missing and
// counted. The hold is closed all the same, its expired record forgotten, and
// the next identical call held anew in the room the start then made.
func TestAStartOverALedgerFullOfOldMarks(t *testing.T) {
	tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
	requested := time.Now().Add(-20 * time.Minute)
	leaveHeld(t, first, requested)
	spendAt(t, first, approval.Binding("sha256:another-call"), "req-old", "apr-old", requested)
	setEnv(t, "approvals.max_records", "1")
	setEnv(t, "approvals.max_held", "1")

	again := startOver(t, tr, first, "APPROVAL_EXPIRED", nil)
	if s := again.pipeline.Stats(); s.UnheldRecords != 1 {
		t.Errorf("%d record(s) counted without their mark, want the one the full ledger refused", s.UnheldRecords)
	}
	if got := spentMarks(t, tr); got != 0 {
		t.Errorf("after the start the ledger holds %d spent mark(s), want the old one forgotten", got)
	}
	next := admitTransfer(t, again, "req-next-1")
	if next.Action != core.AwaitApproval || next.Pending == nil || next.Pending.ApprovalID == leftApproval {
		t.Errorf("the identical call is %v pending %+v, want a hold of its own", next.Action, next.Pending)
	}
}

// TestAPlaneDoesNotStartOverMarksWithNoLedgerMarker: ledger.meta is gone and a
// spent mark stands beside its place. No plane is built over it, so nothing is
// decided by a ledger that may have lost more than its marker.
func TestAPlaneDoesNotStartOverMarksWithNoLedgerMarker(t *testing.T) {
	tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
	spendAt(t, first, approval.Binding("sha256:another-call"), "req-old", "apr-old", time.Now())
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tr.dir, holdsDir, "ledger", "ledger.meta")); err != nil {
		t.Fatal(err)
	}
	p, err := build(tr.load(t), slog.New(slog.DiscardHandler), time.Now(), roleServe, "")
	if err == nil {
		_ = p.close()
	}
	if err == nil || !strings.Contains(err.Error(), "the ledger holds no ledger.meta") {
		t.Errorf("a plane over a ledger with no marker: %v, want a refusal naming ledger.meta", err)
	}
}
