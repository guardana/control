package gateway_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
)

// giveUp marks a's approval not resumed in ledger, the mark a live refused
// retry writes before it closes the held trail.
func giveUp(t *testing.T, ledger *fakeLedger, a *controlv1.Approval) {
	t.Helper()
	if _, err := ledger.MemoryLedger.Settle(ctx(), bindingOfHeld(t, a), a.GetRequestId(), a.GetApprovalId(), base()); err != nil {
		t.Fatal(err)
	}
}

// TestAGiveUpMarkUnderAHeldEntryLeavesTheCloseToTheAnswer: a live retry gave
// the approval up, and the plane stopped before the held trail was closed, so
// the entry reads held beside a not-resumed mark. That mark says only that
// nothing ran and nothing will: the close names what the authority answered,
// as for a hold with no mark. A spent mark, and a ledger that cannot be read,
// still decide the close whatever was answered.
func TestAGiveUpMarkUnderAHeldEntryLeavesTheCloseToTheAnswer(t *testing.T) {
	answer := func(state controlv1.ApprovalState, approver string) func(*testing.T, *fakeStore, *fakeLedger, gateway.Disposition, *controlv1.Approval) {
		return func(t *testing.T, store *fakeStore, ledger *fakeLedger, pending gateway.Disposition, a *controlv1.Approval) {
			if err := store.Answer(pending.Pending.ApprovalID, state, approver, "", base()); err != nil {
				t.Fatalf("Answer: %v", err)
			}
			giveUp(t, ledger, a)
		}
	}
	for _, tc := range []struct {
		name    string
		setUp   func(*testing.T, *fakeStore, *fakeLedger, gateway.Disposition, *controlv1.Approval)
		outcome controlv1.EventKind
		state   controlv1.ApprovalState
		verdict controlv1.Verdict
		code    string
	}{
		{"nobody answered", func(t *testing.T, _ *fakeStore, ledger *fakeLedger, _ gateway.Disposition, a *controlv1.Approval) {
			giveUp(t, ledger, a)
		}, kindApprovalExpired, 0, verdictDeny, codeApprovalExpired},
		{"a rejection", answer(rejected, ""), kindApprovalDecided, rejected, verdictDeny, codeApprovalRejected},
		{"an approval", answer(approved, "alice"), kindApprovalDecided, approved, verdictDeny, codeApprovalNotResumed},
		{"an authority that cannot be read", func(t *testing.T, store *fakeStore, ledger *fakeLedger, _ gateway.Disposition, a *controlv1.Approval) {
			giveUp(t, ledger, a)
			store.findErr = errStore
		}, kindApprovalExpired, 0, verdictIndeterminate, codeApprovalStateUnknown},
		{"a rejection beside a spent mark", func(t *testing.T, store *fakeStore, ledger *fakeLedger, pending gateway.Disposition, a *controlv1.Approval) {
			if err := store.Answer(pending.Pending.ApprovalID, rejected, "", "", base()); err != nil {
				t.Fatalf("Answer: %v", err)
			}
			if _, err := ledger.MemoryLedger.Spend(ctx(), bindingOfHeld(t, a), a.GetRequestId(), a.GetApprovalId(), "alice", base()); err != nil {
				t.Fatal(err)
			}
		}, kindApprovalExpired, 0, verdictDeny, codeApprovalNotResumed},
		{"a rejection beside a ledger that cannot be read", func(t *testing.T, store *fakeStore, ledger *fakeLedger, pending gateway.Disposition, a *controlv1.Approval) {
			answer(rejected, "")(t, store, ledger, pending, a)
			ledger.lookupErr = errLedger
		}, kindApprovalExpired, 0, verdictIndeterminate, codeApprovalStateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := newFakeStore()
			ledger := &fakeLedger{}
			first, pending, next := lostOver(t, store, ledger, base().Add(time.Minute), func(pending gateway.Disposition) {
				tc.setUp(t, store, ledger, pending, approvalOfHold(t, store.MemoryApprovals, pending))
			})
			trail := expectClosedLostHold(t, first, tc.outcome, tc.verdict, tc.code)
			if tc.outcome == kindApprovalDecided {
				if a := trail[3].GetApproval(); a.GetState() != tc.state || a.GetApprovalId() != pending.Pending.ApprovalID {
					t.Errorf("APPROVAL_DECIDED carries %+v; want the minted approval as answered", a)
				}
			} else {
				expectOwnApprovalExpired(t, trail, pending)
			}
			if s := next.p.Stats(); s.Executed != 0 || s.Blocks[tc.code] != 1 || len(s.Blocks) != 1 {
				t.Errorf("Stats = %+v; want nothing run and the close counted once as %s", s, tc.code)
			}
			if spends, _ := ledger.asked(); spends != 0 {
				t.Errorf("the reconciliation spent %d approval(s); want none", spends)
			}
		})
	}
}

// TestALiveRejectionWhoseCloseTheJournalRefusedIsReconciledAsRejected: a
// retry reads a rejection and gives the approval up, and the journal refuses
// to move the entry out of held, so the trail stays open beside the mark. The
// plane that comes back closes it as the rejection it is, not as an expiry.
func TestALiveRejectionWhoseCloseTheJournalRefusedIsReconciledAsRejected(t *testing.T) {
	snap := snapshot(t, approveRefunds)
	j := &journalDouble{}
	first, pending, next := holdLost(t, snap, j)
	if err := first.store.Answer(pending.Pending.ApprovalID, rejected, "", "no", base()); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	j.mu.Lock()
	j.refuseMark = true
	j.mu.Unlock()
	expectBlock(t, first.admit(retry(t, "req-2"), refundArgs()), verdictIndeterminate, codeEvidenceUnavailable, gateway.PDPType)
	expectKinds(t, kindsOf(first.trailOf("req-1")), []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested})
	a := approvalOfHold(t, first.store, pending)
	if marks, err := first.ledger.MemoryLedger.Lookup(ctx(), bindingOfHeld(t, a), base()); err != nil || marks["req-1"] != gateway.ResolutionNotResumed {
		t.Fatalf("the ledger marks %v, %v; want req-1 given up by the live retry", marks, err)
	}
	j.mu.Lock()
	j.refuseMark = false
	j.mu.Unlock()

	if r := next.p.Reconcile(context.Background()); (r != gateway.Reconciliation{Closed: 1, Complete: true}) {
		t.Errorf("Reconcile = %+v; want the one trail closed", r)
	}
	trail := expectClosedLostHold(t, first, kindApprovalDecided, verdictDeny, codeApprovalRejected)
	if got := trail[3].GetApproval().GetState(); got != rejected {
		t.Errorf("APPROVAL_DECIDED carries state %s, want REJECTED", got)
	}
}

// sweepBy admits a read no rule allows under requestID: an unrelated call
// whose only part in a test is the sweep it runs at the clock's reading.
func sweepBy(h *harness, requestID string) {
	read := readEnvelope()
	read.RequestId = requestID
	h.admit(read, []byte(`{}`))
}

// TestTheSweepGivesAnExpiredHoldUpBeforeItTakesIt: a retry passed its checks
// before the expiry and waits at the ledger's spend while an unrelated call
// sweeps the hold at the expiry. The sweep gives the approval up before it
// closes the trail as expired, so the waiting spend finds it given up: nothing
// is spent or run, the waiting retry is held anew under an approval of its
// own, and the ledger and the trail agree.
func TestTheSweepGivesAnExpiredHoldUpBeforeItTakesIt(t *testing.T) {
	r := lapsing(t)
	spend := parkSpender(t, r)
	r.clock.set(base().Add(lapseTTL))
	sweepBy(r.harness, "req-read")
	a := spend()

	expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested, kindApprovalExpired, kindBlocked})
	expectHeldAnew(t, r, a)
	expectGivenUp(t, r)
	if s := r.p.Stats(); s.Executed != 0 || s.Blocks[codeApprovalExpired] != 1 || s.Blocks[codeEvidenceUnavailable] != 0 {
		t.Errorf("Stats = %+v; want nothing run and the sweep's close the one APPROVAL_EXPIRED", s)
	}
	expectToldToWait(t, r.admit(retry(t, "req-next"), refundArgs()), a)
}

// TestTheSweepLeavesASpentHoldToItsSpender: the sweep reaches an expired hold
// whose approval a retry has spent and not yet taken. The ledger answers the
// give-up spent, so the sweep leaves the hold: the spender takes it, records
// the approval and is blocked by the expiry before anything is handed out,
// and the next identical call is told the approval was used, which the trail
// now says too.
func TestTheSweepLeavesASpentHoldToItsSpender(t *testing.T) {
	r := lapsing(t)
	var once sync.Once
	r.ledger.mu.Lock()
	r.ledger.afterSpend = func() {
		once.Do(func() {
			r.clock.set(base().Add(lapseTTL))
			sweepBy(r.harness, "req-read")
		})
	}
	r.ledger.mu.Unlock()
	expectLapsed(t, r, r.admit(retry(t, "req-2"), refundArgs()))
	if _, settles := r.ledger.asked(); settles != 1 {
		t.Errorf("the ledger was asked for %d give-up(s); want the sweep's one", settles)
	}
}

// TestTwoSweepsOfOneHoldCloseItOnce: a second call sweeps while the first
// sweep waits on the give-up of the same expired hold. Both give it up, one
// takes it, and the trail is closed once.
func TestTwoSweepsOfOneHoldCloseItOnce(t *testing.T) {
	r := lapsing(t)
	r.clock.set(base().Add(lapseTTL))
	r.ledger.mu.Lock()
	r.ledger.afterSettle = func() { sweepBy(r.harness, "req-read-2") }
	r.ledger.mu.Unlock()
	sweepBy(r.harness, "req-read-1")

	expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested, kindApprovalExpired, kindBlocked})
	if s := r.p.Stats(); s.Blocks[codeApprovalExpired] != 1 || s.Held != 0 || s.HeldTrailsLeftOpen != 0 || s.Executed != 0 {
		t.Errorf("Stats = %+v; want the hold closed once and nothing left open", s)
	}
	if spends, settles := r.ledger.asked(); spends != 0 || settles != 2 {
		t.Errorf("the plane asked the ledger for %d spend(s) and %d give-up(s); want none and one per sweep", spends, settles)
	}
}

// TestASpentHoldNoSpenderTakesIsAskedAboutOnce: the ledger marks an expired
// hold's approval spent and no call takes the hold. The sweep asks the ledger
// once and leaves it; later sweeps, a retry's among them, neither ask again
// nor close it, and nothing is spent or run.
func TestASpentHoldNoSpenderTakesIsAskedAboutOnce(t *testing.T) {
	r := lapsing(t)
	a := approvalOfHold(t, r.harness.store, r.first)
	if _, err := r.ledger.MemoryLedger.Spend(ctx(), bindingOfHeld(t, a), a.GetRequestId(), a.GetApprovalId(), "alice", base()); err != nil {
		t.Fatal(err)
	}
	r.clock.set(base().Add(lapseTTL))
	sweepBy(r.harness, "req-read-1")
	sweepBy(r.harness, "req-read-2")
	if d := r.admit(retry(t, "req-2"), refundArgs()); d.Action == core.Execute || d.Action == core.ExecuteWithObligations {
		t.Fatalf("a retry after the expiry ran: codes %v", d.Decision.GetReasonCodes())
	}

	expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested})
	if spends, settles := r.ledger.asked(); spends != 0 || settles != 1 {
		t.Errorf("the plane asked the ledger for %d spend(s) and %d give-up(s); want none and one for the hold", spends, settles)
	}
	if s := r.p.Stats(); s.Executed != 0 || s.Blocks[codeApprovalExpired] != 0 {
		t.Errorf("Stats = %+v; want nothing run and the spent hold not closed as expired", s)
	}
}

// errLedgerFull is a ledger at its bound that refuses a new mark.
var errLedgerFull = errors.New("ledger: at its bound")

// TestARejectionTheLedgerCannotMarkWaitsForTheSweep: a ledger at its bound
// refuses the give-up a rejection needs before its close, so the retry is
// INDETERMINATE on its own trail, nothing runs and the hold stands. At the
// expiry the sweep, refused the same way, closes the trail as expired: the
// rejection never reaches the trail.
func TestARejectionTheLedgerCannotMarkWaitsForTheSweep(t *testing.T) {
	h := build(t, modeEnforce, snapshot(t, approveRefunds))
	pending := hold(t, h)
	if err := h.store.Answer(pending.Pending.ApprovalID, rejected, "", "no", base()); err != nil {
		t.Fatalf("Answer: %v", err)
	}
	h.ledger.mu.Lock()
	h.ledger.settleErr = errLedgerFull
	h.ledger.mu.Unlock()

	d := h.admit(retry(t, "req-2"), refundArgs())
	expectBlock(t, d, verdictIndeterminate, codeEvidenceUnavailable, gateway.PDPType)
	expectKinds(t, kindsOf(h.trailOf("req-2")), []controlv1.EventKind{kindProposed, kindDecided, kindBlocked})
	expectOneChain(t, h, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested})
	if s := h.p.Stats(); s.Executed != 0 || s.Held != 1 || s.Blocks[codeApprovalRejected] != 0 {
		t.Errorf("Stats = %+v; want nothing run or closed and the hold standing", s)
	}

	h.clock.set(pending.Pending.ExpiresAt)
	sweepBy(h, "req-read")
	expectClosedLostHold(t, h, kindApprovalExpired, verdictDeny, codeApprovalExpired)
	if s := h.p.Stats(); s.Executed != 0 || s.Held != 0 || s.Blocks[codeApprovalExpired] != 1 || s.Blocks[codeApprovalRejected] != 0 || h.spent() != 0 {
		t.Errorf("Stats = %+v; want nothing spent or run and the hold closed as expired", s)
	}
}
