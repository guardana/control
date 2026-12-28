package gateway_test

import (
	"errors"
	"maps"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/gateway"
)

const ledgerBinding = approval.Binding("sha256:ledger")

// TestMemoryLedgerSpendsOnce: many concurrent spends of one approval, and
// exactly one makes the mark.
func TestMemoryLedgerSpendsOnce(t *testing.T) {
	var l gateway.MemoryLedger
	var wg sync.WaitGroup
	results := make([]error, 32)
	resolutions := make([]gateway.Resolution, 32)
	for i := range results {
		wg.Go(func() {
			resolutions[i], results[i] = l.Spend(ctx(), ledgerBinding, "req-1", "a-1", "alice", base().Add(10*time.Minute), base())
		})
	}
	wg.Wait()
	won, lost := 0, 0
	for i, err := range results {
		switch {
		case err == nil && resolutions[i] == gateway.ResolutionConsumed:
			won++
		case errors.Is(err, gateway.ErrApprovalConsumed) && resolutions[i] == gateway.ResolutionConsumed:
			lost++
		default:
			t.Errorf("Spend = %v, %v", resolutions[i], err)
		}
	}
	if won != 1 || lost != 31 {
		t.Errorf("%d spends won and %d lost; want 1 and 31", won, lost)
	}
}

// TestMemoryLedgerSpendAndSettleRefuseEachOther: a settled approval is never
// spent, a spent one is never settled, and each mark repeated is what it was.
func TestMemoryLedgerSpendAndSettleRefuseEachOther(t *testing.T) {
	var l gateway.MemoryLedger
	expect := func(what string, res gateway.Resolution, err error, wantRes gateway.Resolution, want error) {
		t.Helper()
		if res != wantRes || !errors.Is(err, want) || (want == nil) != (err == nil) {
			t.Errorf("%s = %v, %v; want %v, %v", what, res, err, wantRes, want)
		}
	}
	res, err := l.Settle(ctx(), ledgerBinding, "req-1", "a-1", base().Add(10*time.Minute), base())
	expect("Settle", res, err, gateway.ResolutionNotResumed, nil)
	res, err = l.Settle(ctx(), ledgerBinding, "req-1", "a-1", base().Add(10*time.Minute), base())
	expect("a second Settle", res, err, gateway.ResolutionNotResumed, nil)
	res, err = l.Spend(ctx(), ledgerBinding, "req-1", "a-1", "alice", base().Add(10*time.Minute), base())
	expect("Spend after Settle", res, err, gateway.ResolutionNotResumed, gateway.ErrNoApproval)
	res, err = l.Spend(ctx(), ledgerBinding, "req-2", "a-2", "alice", base().Add(10*time.Minute), base())
	expect("Spend", res, err, gateway.ResolutionConsumed, nil)
	res, err = l.Settle(ctx(), ledgerBinding, "req-2", "a-2", base().Add(10*time.Minute), base())
	expect("Settle after Spend", res, err, gateway.ResolutionConsumed, gateway.ErrApprovalConsumed)
	// Another binding, request or approval is another mark.
	res, err = l.Spend(ctx(), "sha256:other", "req-1", "a-1", "alice", base().Add(10*time.Minute), base())
	expect("Spend under another binding", res, err, gateway.ResolutionConsumed, nil)
	res, err = l.Spend(ctx(), ledgerBinding, "req-1", "a-3", "alice", base().Add(10*time.Minute), base())
	expect("Spend of another approval of a settled request", res, err, gateway.ResolutionConsumed, nil)

	want := map[string]gateway.Resolution{"req-1": gateway.ResolutionConsumed, "req-2": gateway.ResolutionConsumed}
	settleThenSpend(t, &l, want)
	marks, err := l.Lookup(ctx(), ledgerBinding, base())
	if err != nil || !maps.Equal(marks, want) {
		t.Errorf("Lookup = %v, %v; want %v, a spend winning over a settle of the same request", marks, err, want)
	}
	if _, err := l.Settle(ctx(), ledgerBinding, "req-3", "a-4", base().Add(10*time.Minute), base()); err != nil {
		t.Fatal(err)
	}
	if marks, _ := l.Lookup(ctx(), ledgerBinding, base()); marks["req-3"] != gateway.ResolutionNotResumed {
		t.Errorf("Lookup of a settled request = %v, want not resumed", marks["req-3"])
	}
	if none, err := l.Lookup(ctx(), "sha256:nobody", base()); err != nil || none == nil || len(none) != 0 {
		t.Errorf("Lookup of a binding with no marks = %v, %v; want an empty map", none, err)
	}
}

// TestMemoryLedgerRefusesWhatNamesNoApproval: nothing is read as "any
// approval will do", and a zero clock dates nothing.
func TestMemoryLedgerRefusesWhatNamesNoApproval(t *testing.T) {
	var l gateway.MemoryLedger
	cases := map[string]struct {
		call func() error
		want error
	}{
		"a spend at zero": {func() error {
			_, err := l.Spend(ctx(), ledgerBinding, "r", "a", "p", base().Add(10*time.Minute), time.Time{})
			return err
		}, gateway.ErrZeroTime},
		"a settle at zero": {func() error {
			_, err := l.Settle(ctx(), ledgerBinding, "r", "a", base().Add(10*time.Minute), time.Time{})
			return err
		}, gateway.ErrZeroTime},
		"a lookup at zero":       {func() error { _, err := l.Lookup(ctx(), ledgerBinding, time.Time{}); return err }, gateway.ErrZeroTime},
		"a prune at zero":        {func() error { _, err := l.Prune(ctx(), time.Time{}, time.Hour); return err }, gateway.ErrZeroTime},
		"a prune of no lifetime": {func() error { _, err := l.Prune(ctx(), base(), 0); return err }, gateway.ErrPruneLifetime},
		"a prune of less":        {func() error { _, err := l.Prune(ctx(), base(), -time.Nanosecond); return err }, gateway.ErrPruneLifetime},
		"a spend of no expiry":   {func() error { _, err := l.Spend(ctx(), ledgerBinding, "r", "a", "p", time.Time{}, base()); return err }, gateway.ErrLedgerEntry},
		"a settle of no expiry":  {func() error { _, err := l.Settle(ctx(), ledgerBinding, "r", "a", time.Time{}, base()); return err }, gateway.ErrLedgerEntry},
		"a spend at the expiry":  {func() error { _, err := l.Spend(ctx(), ledgerBinding, "r", "a", "p", base(), base()); return err }, gateway.ErrLedgerEntry},
		"no binding": {func() error {
			_, err := l.Spend(ctx(), "", "r", "a", "p", base().Add(10*time.Minute), base())
			return err
		}, gateway.ErrLedgerEntry},
		"no request": {func() error {
			_, err := l.Spend(ctx(), ledgerBinding, "", "a", "p", base().Add(10*time.Minute), base())
			return err
		}, gateway.ErrLedgerEntry},
		"no approval": {func() error {
			_, err := l.Settle(ctx(), ledgerBinding, "r", "", base().Add(10*time.Minute), base())
			return err
		}, gateway.ErrLedgerEntry},
		"no proof": {func() error {
			_, err := l.Spend(ctx(), ledgerBinding, "r", "a", "", base().Add(10*time.Minute), base())
			return err
		}, gateway.ErrLedgerEntry},
		"a lookup of no binding": {func() error { _, err := l.Lookup(ctx(), "", base()); return err }, gateway.ErrLedgerEntry},
	}
	for name, c := range cases {
		if err := c.call(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if marks, err := l.Lookup(ctx(), ledgerBinding, base()); err != nil || len(marks) != 0 {
		t.Errorf("after the refusals the ledger holds %v, %v; want nothing", marks, err)
	}
}

// TestMemoryLedgerKeepsAMarkForItsApprovalsLife: a mark stays through its
// approval's expiry and goes a nanosecond past it, whatever lifetime the prune
// names, and one of an approval given up after its expiry goes past the time it
// was given up.
func TestMemoryLedgerKeepsAMarkForItsApprovalsLife(t *testing.T) {
	var l gateway.MemoryLedger
	expires, late := base().Add(time.Hour), base().Add(2*time.Hour)
	if _, err := l.Spend(ctx(), ledgerBinding, "spent", "a-spent", "alice", expires, base()); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Settle(ctx(), ledgerBinding, "late", "a-late", expires, late); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at     time.Time
		pruned int
		left   map[string]gateway.Resolution
	}{
		{expires, 0, map[string]gateway.Resolution{"spent": gateway.ResolutionConsumed, "late": gateway.ResolutionNotResumed}},
		{expires.Add(time.Nanosecond), 1, map[string]gateway.Resolution{"late": gateway.ResolutionNotResumed}},
		{late, 0, map[string]gateway.Resolution{"late": gateway.ResolutionNotResumed}},
		{late.Add(time.Nanosecond), 1, map[string]gateway.Resolution{}},
	} {
		if n, err := l.Prune(ctx(), c.at, time.Minute); n != c.pruned || err != nil {
			t.Errorf("a prune at %s = %d, %v; want %d, nil", c.at, n, err, c.pruned)
		}
		if marks, err := l.Lookup(ctx(), ledgerBinding, c.at); err != nil || !maps.Equal(marks, c.left) {
			t.Errorf("after a prune at %s the ledger marks %v, %v; want %v", c.at, marks, err, c.left)
		}
	}
}

// settleThenSpend settles eight requests under one approval each and spends
// them under another, adding each to want as spent: map order is random, so
// eight give a settle many chances to come last.
func settleThenSpend(t *testing.T, l *gateway.MemoryLedger, want map[string]gateway.Resolution) {
	t.Helper()
	for _, req := range []string{"r0", "r1", "r2", "r3", "r4", "r5", "r6", "r7"} {
		if _, err := l.Settle(ctx(), ledgerBinding, req, "settled-"+req, base().Add(10*time.Minute), base()); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Spend(ctx(), ledgerBinding, req, "spent-"+req, "alice", base().Add(10*time.Minute), base()); err != nil {
			t.Fatal(err)
		}
		want[req] = gateway.ResolutionConsumed
	}
}
