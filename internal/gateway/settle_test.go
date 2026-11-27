package gateway_test

import (
	"sync"
	"testing"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
)

// refusals are two ways the last reading of a retry refuses an approved
// answer that another retry already checked: the clock at the expiry, and an
// answer rewritten to name another action. start starts the refused retry
// under req-late and returns what lets it finish with its answer.
var refusals = []struct {
	name  string
	code  string
	start func(t *testing.T, r *lapseRig, hook *answersHook) (late func() gateway.Disposition)
}{
	{"the expiry", codeApprovalExpired, func(t *testing.T, r *lapseRig, hook *answersHook) func() gateway.Disposition {
		release := parkLate(t, r, hook)
		r.clock.set(base().Add(lapseTTL))
		return release
	}},
	{"another action digest", codeApprovalDigestMismatch, func(t *testing.T, r *lapseRig, _ *answersHook) func() gateway.Disposition {
		rewriteDigest(r, true)
		late := make(chan gateway.Disposition, 1)
		go func() { late <- r.admit(retry(t, "req-late"), refundArgs()) }()
		return func() gateway.Disposition { return <-late }
	}},
}

// rewriteDigest has the store hand every answer back naming another action
// digest, or stops it.
func rewriteDigest(r *lapseRig, on bool) {
	r.store.mu.Lock()
	defer r.store.mu.Unlock()
	r.store.answer = nil
	if on {
		r.store.answer = func(a *controlv1.Approval) { a.ActionDigest = "sha256:" + digits }
	}
}

// parkSpender starts a retry under req-spender that passes its checks and
// waits at the ledger's spend; release lets it spend, once however often it
// is called, and returns its answer.
func parkSpender(t *testing.T, r *lapseRig) (release func() gateway.Disposition) {
	t.Helper()
	atSpend, goSpend := make(chan struct{}), make(chan struct{})
	r.ledger.mu.Lock()
	r.ledger.beforeSpend = func() {
		close(atSpend)
		<-goSpend
	}
	r.ledger.mu.Unlock()
	spender := make(chan gateway.Disposition, 1)
	go func() { spender <- r.admit(retry(t, "req-spender"), refundArgs()) }()
	<-atSpend
	r.ledger.mu.Lock()
	r.ledger.beforeSpend = nil
	r.ledger.mu.Unlock()
	var once sync.Once
	var d gateway.Disposition
	return func() gateway.Disposition {
		once.Do(func() {
			close(goSpend)
			d = <-spender
		})
		return d
	}
}

// TestARefusedRetryGivesTheApprovalUpBeforeAWaitingSpend: a retry passed its
// checks and waits at the ledger's spend while another retry's last reading
// refuses the answer and closes the held trail. The refused retry gives the
// approval up in the ledger before it closes anything, so the waiting spend,
// landing after that close or between the give-up and the take, finds it
// given up: nothing is spent or run, the waiting retry is held anew under an
// approval of its own, and the next identical call is told to wait for that
// one, not that the approval was used. At the expiry a hold anew between the
// give-up and the take sweeps the held request first, which the lost-take
// test covers, so that interleaving is taken before the expiry only.
func TestARefusedRetryGivesTheApprovalUpBeforeAWaitingSpend(t *testing.T) {
	for _, tc := range []struct {
		refusal int
		between bool
	}{{0, false}, {1, false}, {1, true}} {
		refusal := refusals[tc.refusal]
		name := refusal.name + ", the spend after the close"
		if tc.between {
			name = refusal.name + ", the spend between the give-up and the take"
		}
		t.Run(name, func(t *testing.T) {
			var hook *answersHook
			r := lapsingUnder(t, snapshot(t, approveRefunds), withAnswersHook(&hook))
			hook.keep = r.harness.store
			spend := parkSpender(t, r)
			if tc.between {
				r.ledger.mu.Lock()
				r.ledger.afterSettle = func() { spend() }
				r.ledger.mu.Unlock()
			}
			d := refusal.start(t, r, hook)()
			a := spend()
			rewriteDigest(r, false)

			expectBlock(t, d, verdictDeny, refusal.code, gateway.PDPType)
			expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested, kindApprovalExpired, kindBlocked})
			expectHeldAnew(t, r, a)
			expectGivenUp(t, r)
			if s := r.p.Stats(); s.Executed != 0 || s.Blocks[refusal.code] != 1 || len(s.Blocks) != 1 {
				t.Errorf("Stats = %+v; want nothing run and the refused retry's close the one block", s)
			}
			expectToldToWait(t, r.admit(retry(t, "req-next"), refundArgs()), a)
		})
	}
}

// expectToldToWait asserts next is told to wait for the hold anew a.
func expectToldToWait(t *testing.T, next, a gateway.Disposition) {
	t.Helper()
	if next.Action != core.AwaitApproval || next.Pending == nil || a.Pending == nil || next.Pending.ApprovalID != a.Pending.ApprovalID {
		t.Errorf("the next identical call: Action = %d, codes %v, pending %+v; want it told to wait for the new hold",
			next.Action, next.Decision.GetReasonCodes(), next.Pending)
	}
}

// expectHeldAnew asserts a holds the retry under req-spender anew, under an
// approval other than the one the plane gave up, on a trail of its own.
func expectHeldAnew(t *testing.T, r *lapseRig, a gateway.Disposition) {
	t.Helper()
	if a.Action != core.AwaitApproval || a.Pending == nil || a.Pending.ApprovalID == r.first.Pending.ApprovalID {
		t.Errorf("the retry that waited at the spend: Action = %d, codes %v, pending %+v; want it held anew",
			a.Action, a.Decision.GetReasonCodes(), a.Pending)
	}
	if got := a.Decision.GetRequestId(); got != "req-spender" {
		t.Errorf("the retry that waited at the spend is answered under request %q, want req-spender", got)
	}
	expectKinds(t, kindsOf(r.trailOf("req-spender")), []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested})
}

// expectGivenUp asserts the ledger marks req-1's approval given up and that
// the plane offered it to a spend once.
func expectGivenUp(t *testing.T, r *lapseRig) {
	t.Helper()
	marks, err := r.ledger.MemoryLedger.Lookup(ctx(), r.ledger.spentUnder(), base())
	if err != nil || marks["req-1"] != gateway.ResolutionNotResumed {
		t.Errorf("the ledger marks %v, %v; want req-1 given up", marks, err)
	}
	if got := r.spent(); got != 1 {
		t.Errorf("Spend was called %d time(s); want once, by the retry that waited", got)
	}
}

// TestARetryThatLosesTheHoldAfterItsSettleAnswersOnItsOwnTrail: a retry
// refused at its last reading gives the approval up, and the hold is taken
// before its own take: by the sweep of an unrelated call, or by another
// refused retry. No spend can land after the give-up, so the retry is blocked
// on a trail of its own as EVIDENCE_UNAVAILABLE, and the taker closes the
// held trail once.
func TestARetryThatLosesTheHoldAfterItsSettleAnswersOnItsOwnTrail(t *testing.T) {
	for _, tc := range []struct {
		name    string
		sweep   bool
		taker   string
		settles int
		blocks  int
	}{
		// The unrelated call is a read no rule allows, a block of its own.
		{"to the sweep of an unrelated call", true, codeApprovalExpired, 1, 3},
		{"to another refused retry", false, codeApprovalDigestMismatch, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var hook *answersHook
			r := lapsingUnder(t, snapshot(t, approveRefunds), withAnswersHook(&hook))
			hook.keep = r.harness.store
			taker := func() {
				other := r.admit(retry(t, "req-other"), refundArgs())
				expectBlock(t, other, verdictDeny, codeApprovalDigestMismatch, gateway.PDPType)
			}
			var late func() gateway.Disposition
			if tc.sweep {
				late = parkLate(t, r, hook)
				r.clock.set(base().Add(lapseTTL))
				taker = func() {
					read := readEnvelope()
					read.RequestId = "req-read"
					r.admit(read, []byte(`{}`))
				}
			} else {
				rewriteDigest(r, true)
			}
			r.ledger.mu.Lock()
			r.ledger.afterSettle = taker
			r.ledger.mu.Unlock()
			var d gateway.Disposition
			if late != nil {
				d = late()
			} else {
				d = r.admit(retry(t, "req-late"), refundArgs())
			}

			expectLateBlock(t, r, d, verdictIndeterminate, codeEvidenceUnavailable)
			expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested, kindApprovalExpired, kindBlocked})
			if s := r.p.Stats(); s.Executed != 0 || s.Blocks[tc.taker] != 1 || s.Blocks[codeEvidenceUnavailable] != 1 || len(s.Blocks) != tc.blocks {
				t.Errorf("Stats = %+v; want nothing run, the taker's close and the late retry's block counted once each", s)
			}
			if spends, settles := r.ledger.asked(); spends != 0 || settles != tc.settles {
				t.Errorf("the plane asked the ledger for %d spend(s) and %d give-up(s); want none and %d", spends, settles, tc.settles)
			}
		})
	}
}

// TestARefusedSpendTheLedgerCannotSettleClosesNothing: an approved answer the
// field checks refuse is closed only once the ledger has given the approval
// up. A ledger that answers an error, or neither an error nor a give-up,
// blocks the retry on its own trail, spends nothing and leaves the hold
// standing. A ledger that gives it up closes the held trail on the refusal
// even while its lookup fails, as one holding a mark of another request that
// will not decode does.
func TestARefusedSpendTheLedgerCannotSettleClosesNothing(t *testing.T) {
	for _, tc := range []struct {
		name string
		cut  func(l *fakeLedger)
	}{
		{"an error", func(l *fakeLedger) { l.settleErr = errLedger }},
		{"no resolution", func(l *fakeLedger) { l.blankSettle = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := lapsing(t)
			rewriteDigest(r, true)
			r.ledger.mu.Lock()
			tc.cut(r.ledger)
			r.ledger.mu.Unlock()

			d := r.admit(retry(t, "req-2"), refundArgs())
			expectBlock(t, d, verdictIndeterminate, codeEvidenceUnavailable, gateway.PDPType)
			expectKinds(t, kindsOf(r.trailOf("req-2")), []controlv1.EventKind{kindProposed, kindDecided, kindBlocked})
			expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested})
			if s := r.p.Stats(); s.Executed != 0 || s.Held != 1 || s.Blocks[codeApprovalDigestMismatch] != 0 {
				t.Errorf("Stats = %+v; want nothing run or closed and the hold standing", s)
			}

			r.ledger.mu.Lock()
			r.ledger.settleErr, r.ledger.blankSettle, r.ledger.lookupErr = nil, false, errLedger
			r.ledger.mu.Unlock()
			d = r.admit(retry(t, "req-3"), refundArgs())
			expectBlock(t, d, verdictDeny, codeApprovalDigestMismatch, gateway.PDPType)
			expectOneChain(t, r.harness, []controlv1.EventKind{kindProposed, kindDecided, kindApprovalRequested, kindApprovalExpired, kindBlocked})
			if got := r.spent(); got != 0 {
				t.Errorf("Spend was called %d time(s); want never", got)
			}
		})
	}
}
