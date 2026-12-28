package holdjournal_test

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/holdjournal"
)

// spendOf spends the approval heldEntry gives requestID, under its binding.
func spendOf(t *testing.T, l *holdjournal.Ledger, requestID string) {
	t.Helper()
	entry := heldEntry(requestID)
	if err := l.Spend(context.Background(), entry.Binding, requestID, entry.Approval.GetApprovalId(), "duty-officer", expiry(), base()); err != nil {
		t.Fatalf("spending the approval of %q: %v", requestID, err)
	}
}

// expectSpent holds l to marking each of requests spent as want says.
func expectSpent(t *testing.T, l *holdjournal.Ledger, when string, want map[string]bool) {
	t.Helper()
	got := map[string]bool{}
	for req := range want {
		marks, err := l.Lookup(context.Background(), heldEntry(req).Binding, base())
		if err != nil {
			t.Fatalf("%s: looking up %q: %v", when, req, err)
		}
		got[req] = marks[req] == holdjournal.MarkConsumed
	}
	if !maps.Equal(got, want) {
		t.Errorf("%s the ledger marks spent %v, want %v", when, got, want)
	}
}

// removeAll removes from dir every name one of patterns matches.
func removeAll(t *testing.T, dir string, patterns ...string) {
	t.Helper()
	for _, pattern := range patterns {
		paths, err := filepath.Glob(filepath.Join(dir, pattern))
		if err != nil {
			t.Fatal(err)
		}
		for _, path := range paths {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestPruneKeepsTheMarkOfEveryApprovalAnEntryNames: five marks of one age, one
// of an approval no entry names. Only that one goes while the entries stand:
// held, resuming, closing, or of another project than the journal is read for.
// Each other mark goes once its entry does.
func TestPruneKeepsTheMarkOfEveryApprovalAnEntryNames(t *testing.T) {
	ctx := context.Background()
	j, l := openLedger(t, newDir(t), holdjournal.WithOwner("tenant-3", "proj-2"))
	record(t, j, "req-held")
	record(t, j, "req-resuming")
	mark(t, j, "req-resuming", holdjournal.StateResuming)
	record(t, j, "req-closing")
	mark(t, j, "req-closing", holdjournal.StateClosing)
	foreign := heldEntry("req-foreign")
	foreign.IDs.ProjectID = "proj-9"
	if err := j.Record(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	named := []string{"req-held", "req-resuming", "req-closing", "req-foreign"}
	for _, req := range append(named, "req-gone") {
		spendOf(t, l, req)
	}
	after := base().Add(time.Hour)
	if n, err := l.Prune(ctx, after, time.Hour); n != 1 || err != nil {
		t.Errorf("a prune beside four entries = %d, %v; want 1, nil", n, err)
	}
	expectSpent(t, l, "beside the entries", map[string]bool{
		"req-held": true, "req-resuming": true, "req-closing": true, "req-foreign": true, "req-gone": false,
	})
	for _, req := range named {
		if err := j.Forget(ctx, req); err != nil {
			t.Fatal(err)
		}
		if n, err := l.Prune(ctx, after, time.Hour); n != 1 || err != nil {
			t.Errorf("a prune once the entry of %q is forgotten = %d, %v; want 1, nil", req, n, err)
		}
		expectSpent(t, l, "once its entry is forgotten", map[string]bool{req: false})
	}
}

// TestPruneForgetsNothingWhileAnEntryCannotBeRead: a torn entry may name any
// approval, so a prune beside it removes no mark and answers the refusal, and
// so does one beside a name the journal did not write. The control is the same
// prune with the file gone.
func TestPruneForgetsNothingWhileAnEntryCannotBeRead(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(t *testing.T, dir string)
		want  error
	}{
		{"a torn entry", func(t *testing.T, dir string) {
			path := entryFileOf(t, dir, "req-torn")
			raw := readFile(t, path)
			writeFile(t, path, raw[:len(raw)-1])
		}, holdjournal.ErrTruncated},
		{"a foreign name", func(t *testing.T, dir string) {
			writeFile(t, filepath.Join(dir, "stray.json"), []byte("{}"))
		}, holdjournal.ErrForeignFile},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			dir := newDir(t)
			j, l := openLedger(t, dir)
			record(t, j, "req-torn")
			spendOf(t, l, "req-torn")
			spendOf(t, l, "req-gone")
			c.spoil(t, dir)
			after := base().Add(time.Hour)
			if n, err := l.Prune(ctx, after, time.Hour); n != 0 || !errors.Is(err, c.want) {
				t.Errorf("Prune = %d, %v; want 0 and %v", n, err, c.want)
			}
			expectSpent(t, l, "after that prune", map[string]bool{"req-torn": true, "req-gone": true})
			removeAll(t, dir, "*.hold", "stray.json")
			if n, err := l.Prune(ctx, after, time.Hour); n != 2 || err != nil {
				t.Errorf("Prune with nothing unread = %d, %v; want 2, nil", n, err)
			}
		})
	}
}

// spendAgain is what a second spend of req-1's approval answers at now.
func spendAgain(l *holdjournal.Ledger, expires, now time.Time) error {
	return l.Spend(context.Background(), ledgerBinding, "req-1", "appr-1", "duty-officer", expires, now)
}

// TestAMarkIsKeptForTheLifeOfItsOwnApproval: an approval of one hour is spent
// at base, and a plane whose own lifetime is fifteen minutes sweeps the ledger,
// as one that shares the journal does. The mark refuses a second run for as
// long as the approval could be used, a clock set back included, and goes a
// nanosecond past the expiry.
func TestAMarkIsKeptForTheLifeOfItsOwnApproval(t *testing.T) {
	ctx := context.Background()
	dir := newDir(t)
	j, l := openLedger(t, dir)
	expires := base().Add(time.Hour)
	if err := spendAgain(l, expires, base()); err != nil {
		t.Fatal(err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	_, l = openLedger(t, dir)
	for when, now := range map[string]time.Time{
		"past the sweeping plane's lifetime": base().Add(30 * time.Minute),
		"a second before the expiry":         base().Add(59*time.Minute + 59*time.Second),
		"at the expiry":                      base().Add(time.Hour),
		"with the clock set back":            base().Add(-24 * time.Hour),
	} {
		if n, err := l.Prune(ctx, now, 15*time.Minute); n != 0 || err != nil {
			t.Errorf("a prune %s = %d, %v; want 0, nil", when, n, err)
		}
		if err := spendAgain(l, expires, base().Add(30*time.Minute)); !errors.Is(err, holdjournal.ErrSpent) {
			t.Fatalf("a second spend after a prune %s: %v, want ErrSpent", when, err)
		}
	}
	past := expires.Add(time.Nanosecond)
	if n, err := l.Prune(ctx, past, 15*time.Minute); n != 1 || err != nil {
		t.Errorf("a prune past the expiry = %d, %v; want 1, nil", n, err)
	}
	if err := spendAgain(l, expires, past); !errors.Is(err, holdjournal.ErrLedgerEntry) {
		t.Errorf("a spend of the expired approval, its mark forgotten: %v, want ErrLedgerEntry", err)
	}
}

// TestAShortApprovalsMarkGoesBeforeALongLifetime: a mark is not kept for the
// sweeping plane's lifetime where its approval had a shorter one, and the room
// it took is given back.
func TestAShortApprovalsMarkGoesBeforeALongLifetime(t *testing.T) {
	ctx := context.Background()
	_, l := openLedger(t, newDir(t), holdjournal.WithMaxEntries(1))
	expires := base().Add(time.Minute)
	if err := spendAgain(l, expires, base()); err != nil {
		t.Fatal(err)
	}
	other := func() error { return l.Settle(ctx, ledgerBinding, "req-2", "appr-2", expiry(), base()) }
	if err := other(); !errors.Is(err, holdjournal.ErrTooManyEntries) {
		t.Fatalf("a second mark under a bound of one: %v, want ErrTooManyEntries", err)
	}
	if n, err := l.Prune(ctx, expires.Add(time.Nanosecond), time.Hour); n != 1 || err != nil {
		t.Errorf("Prune = %d, %v; want 1, nil", n, err)
	}
	if err := other(); err != nil {
		t.Errorf("a mark in the room the prune gave back: %v", err)
	}
}

// TestAnApprovalGivenUpLateIsKeptUntilItWas: an approval given up a minute past
// its expiry keeps its mark through that minute, so a clock set back into the
// approval's life still finds it given up.
func TestAnApprovalGivenUpLateIsKeptUntilItWas(t *testing.T) {
	ctx := context.Background()
	_, l := openLedger(t, newDir(t))
	late := expiry().Add(time.Minute)
	if err := l.Settle(ctx, ledgerBinding, "req-1", "appr-1", expiry(), late); err != nil {
		t.Fatal(err)
	}
	if n, err := l.Prune(ctx, late, time.Nanosecond); n != 0 || err != nil {
		t.Errorf("a prune when it was given up = %d, %v; want 0, nil", n, err)
	}
	if err := spendAgain(l, expiry(), base()); !errors.Is(err, holdjournal.ErrSettled) {
		t.Errorf("a spend with the clock set back: %v, want ErrSettled", err)
	}
	if n, err := l.Prune(ctx, late.Add(time.Nanosecond), time.Hour); n != 1 || err != nil {
		t.Errorf("a prune past that = %d, %v; want 1, nil", n, err)
	}
}

// TestAMarkWithoutTheMemberIsJudgedByTheCallersLifetime: a 1.0 mark written at
// base stays for one lifetime of the plane that sweeps, and goes a nanosecond
// past it, however long the approval it speaks for lives.
func TestAMarkWithoutTheMemberIsJudgedByTheCallersLifetime(t *testing.T) {
	for _, lifetime := range []time.Duration{15 * time.Minute, time.Hour} {
		ctx := context.Background()
		dir := newDir(t)
		_, l := openLedger(t, dir)
		if err := spendAgain(l, base().Add(45*time.Minute), base()); err != nil {
			t.Fatal(err)
		}
		writeFile(t, spentMark(t, dir), framedMark(spentV10))
		if n, err := l.Prune(ctx, base().Add(lifetime), lifetime); n != 0 || err != nil {
			t.Errorf("a prune one lifetime of %s on = %d, %v; want 0, nil", lifetime, n, err)
		}
		if n, err := l.Prune(ctx, base().Add(lifetime+time.Nanosecond), lifetime); n != 1 || err != nil {
			t.Errorf("a prune past a lifetime of %s = %d, %v; want 1, nil", lifetime, n, err)
		}
	}
}
