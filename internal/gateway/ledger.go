package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/guardana/control/internal/core/approval"
)

// Resolution is what became of a held request's approval, as far as the
// plane's own ledger can prove it.
//
// The zero value is the ledger saying it cannot tell, which is why this is not
// a bool: a bool's zero value reads as "not consumed", so a ledger that cannot
// answer would be indistinguishable from one answering that nothing used the
// approval, and the unsafe side would be reached by default rather than on
// purpose (ADR-0016).
type Resolution int

const (
	// ResolutionUnspecified is a ledger that cannot say what became of the
	// approval. It proves nothing, so the plane holds the call anew.
	ResolutionUnspecified Resolution = iota
	// ResolutionConsumed is an approval a plane spent on an execution of the
	// request it was held for. It is the only answer APPROVAL_ALREADY_USED
	// may rest on, and only Spend sets it.
	ResolutionConsumed
	// ResolutionNotResumed is an approval a plane gave up on, closing its
	// hold on an expiry, on a refused answer, or after a restart lost it.
	// Nothing spent it and nothing will; it says nothing of what an approver
	// answered.
	ResolutionNotResumed
)

// Ledger is the plane's own record of which approvals it spent and which it
// gave up on. It is the only place a spent mark lives: the approval store
// holds what the plane held and what approvers answered, and nothing an
// approver can write makes the plane read an approval as spent or given up.
//
// Every method refuses a zero now with ErrZeroTime, and an empty binding,
// request id or approval id, or a zero expiry, with ErrLedgerEntry: nothing is
// ever read as "any approval will do". expires is the approval's own expiry,
// which is how long its mark has to be kept, so no ledger assumes a lifetime
// for an approval another plane minted. A ledger that cannot be read or written
// answers an error of its own, which the plane meets with INDETERMINATE and
// nothing spent.
type Ledger interface {
	// Spend is the compare-and-swap of invariant 6: it marks approval appr of
	// request req under b consumed at now, recording proof, the approver the
	// plane judged the answer to come from. It answers (ResolutionConsumed,
	// nil) when this call spent it, (ResolutionConsumed, ErrApprovalConsumed)
	// when an earlier call did, and (ResolutionNotResumed, ErrNoApproval) when
	// the plane had given it up through Settle. An empty proof, and a spend at
	// or past expires, are refused with ErrLedgerEntry.
	Spend(ctx context.Context, b approval.Binding, req, appr, proof string, expires, now time.Time) (Resolution, error)
	// Settle marks approval appr of request req under b not resumed at now,
	// which may be past expires. It answers (ResolutionNotResumed, nil) when
	// that was done now or before, and (ResolutionConsumed,
	// ErrApprovalConsumed) when the approval was spent, since a spent mark is
	// proof of an execution and nothing writes over it.
	Settle(ctx context.Context, b approval.Binding, req, appr string, expires, now time.Time) (Resolution, error)
	// Lookup answers every resolution the ledger holds under b at now, keyed
	// by request id, and an empty map when there is none. Where one request
	// has marks under two approval ids, ResolutionConsumed wins.
	Lookup(ctx context.Context, b approval.Binding, now time.Time) (map[string]Resolution, error)
}

// MemoryLedger is a Ledger in process memory. The zero value is ready to use
// and holds nothing. What it holds is lost with the process, so a plane that
// restarts holds anew what it would otherwise have answered with
// APPROVAL_ALREADY_USED; it never runs a call twice, because a hold does not
// survive the restart either.
type MemoryLedger struct {
	mu      sync.Mutex
	entries map[ledgerKey]ledgerMark
}

var _ Ledger = (*MemoryLedger)(nil)

type ledgerKey struct {
	binding  approval.Binding
	request  string
	approval string
}

type ledgerMark struct {
	resolution Resolution
	proof      string
	// forgetAfter is the last moment the mark is kept for: the approval's
	// expiry, or when it was given up if that came later.
	forgetAfter time.Time
}

// Spend marks the approval consumed unless a mark is there already.
func (m *MemoryLedger) Spend(ctx context.Context, b approval.Binding, req, appr, proof string, expires, now time.Time) (Resolution, error) {
	if err := checkLedgerCall(ctx, b, req, appr, expires, now); err != nil {
		return ResolutionUnspecified, err
	}
	if proof == "" {
		return ResolutionUnspecified, ErrLedgerEntry
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := ledgerKey{binding: b, request: req, approval: appr}
	switch m.entries[key].resolution {
	case ResolutionConsumed:
		return ResolutionConsumed, ErrApprovalConsumed
	case ResolutionNotResumed:
		return ResolutionNotResumed, ErrNoApproval
	}
	if !now.Before(expires) {
		return ResolutionUnspecified, ErrLedgerEntry
	}
	if m.entries == nil {
		m.entries = make(map[ledgerKey]ledgerMark)
	}
	m.entries[key] = ledgerMark{resolution: ResolutionConsumed, proof: proof, forgetAfter: expires}
	return ResolutionConsumed, nil
}

// Settle marks the approval not resumed unless it was spent.
func (m *MemoryLedger) Settle(ctx context.Context, b approval.Binding, req, appr string, expires, now time.Time) (Resolution, error) {
	if err := checkLedgerCall(ctx, b, req, appr, expires, now); err != nil {
		return ResolutionUnspecified, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	key := ledgerKey{binding: b, request: req, approval: appr}
	switch m.entries[key].resolution {
	case ResolutionConsumed:
		return ResolutionConsumed, ErrApprovalConsumed
	case ResolutionNotResumed:
		return ResolutionNotResumed, nil
	}
	if m.entries == nil {
		m.entries = make(map[ledgerKey]ledgerMark)
	}
	kept := expires
	if kept.Before(now) {
		kept = now
	}
	m.entries[key] = ledgerMark{resolution: ResolutionNotResumed, forgetAfter: kept}
	return ResolutionNotResumed, nil
}

// Lookup answers the marks under b.
func (m *MemoryLedger) Lookup(ctx context.Context, b approval.Binding, now time.Time) (map[string]Resolution, error) {
	switch {
	case now.IsZero():
		return nil, ErrZeroTime
	case b == "":
		return nil, ErrLedgerEntry
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]Resolution)
	for key, mark := range m.entries {
		if key.binding != b || out[key.request] == ResolutionConsumed {
			continue
		}
		out[key.request] = mark.resolution
	}
	return out, nil
}

// Prune forgets every mark whose approval's life is over at now and reports
// how many, so no record a mark speaks for can still be live once the mark is
// gone. Every mark here says how long it is kept, so lifetime dates none; one
// of zero or less is refused as every pruner refuses it.
func (m *MemoryLedger) Prune(ctx context.Context, now time.Time, lifetime time.Duration) (int, error) {
	switch {
	case now.IsZero():
		return 0, ErrZeroTime
	case lifetime <= 0:
		return 0, ErrPruneLifetime
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	pruned := 0
	for key, mark := range m.entries {
		if now.After(mark.forgetAfter) {
			delete(m.entries, key)
			pruned++
		}
	}
	return pruned, nil
}

// LedgerPruner is a Ledger that forgets the marks of approvals whose life is
// over at now and says how many. Both ledgers a plane builds are one. lifetime
// judges only a mark that does not say how long it is kept, from when it was
// written; one of zero or less is refused with ErrPruneLifetime. A ledger that
// outlives the process beside a hold journal keeps the mark of every approval
// an entry of that journal names, however old: a reconciliation closes by it.
type LedgerPruner interface {
	Prune(ctx context.Context, now time.Time, lifetime time.Duration) (int, error)
}

// ErrLedgerUnprunable is a sweep of a ledger that cannot forget a mark. It
// is an error and never zero marks forgotten: such a ledger grows to its
// bound and then refuses every spend.
const ErrLedgerUnprunable Error = "gateway: the ledger cannot forget a mark"

// ErrPruneLifetime is a prune given no lifetime for the marks that name none:
// zero or less would forget each of them at once.
const ErrPruneLifetime Error = "gateway: a prune needs an approval lifetime above zero"

// PruneLedger forgets the ledger marks whose approvals have expired before
// now, less those the ledger keeps for an entry of the hold journal beside it.
// So a mark this forgets speaks for a record already expired at now: no live
// record and a missing mark can turn a spent approval into a new hold. A mark
// an earlier release left does not name its approval's expiry and is kept for
// one lifetime of this plane after it was written, which is short of that
// expiry where the plane that wrote it had a longer one.
func (p *Pipeline) PruneLedger(ctx context.Context, now time.Time) (int, error) {
	if now.IsZero() {
		return 0, ErrZeroTime
	}
	pruner, ok := p.cfg.Ledger.(LedgerPruner)
	if !ok {
		return 0, ErrLedgerUnprunable
	}
	return pruner.Prune(ctx, now, p.cfg.ApprovalTTL)
}

// checkLedgerCall makes the refusals every ledger call shares.
func checkLedgerCall(ctx context.Context, b approval.Binding, req, appr string, expires, now time.Time) error {
	switch {
	case now.IsZero():
		return ErrZeroTime
	case b == "" || req == "" || appr == "" || expires.IsZero():
		return ErrLedgerEntry
	}
	return ctx.Err()
}
