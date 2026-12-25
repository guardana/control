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
	if err := l.Spend(context.Background(), entry.Binding, requestID, entry.Approval.GetApprovalId(), "duty-officer", base()); err != nil {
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
	if n, err := l.Prune(ctx, after); n != 1 || err != nil {
		t.Errorf("a prune beside four entries = %d, %v; want 1, nil", n, err)
	}
	expectSpent(t, l, "beside the entries", map[string]bool{
		"req-held": true, "req-resuming": true, "req-closing": true, "req-foreign": true, "req-gone": false,
	})
	for _, req := range named {
		if err := j.Forget(ctx, req); err != nil {
			t.Fatal(err)
		}
		if n, err := l.Prune(ctx, after); n != 1 || err != nil {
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
			if n, err := l.Prune(ctx, after); n != 0 || !errors.Is(err, c.want) {
				t.Errorf("Prune = %d, %v; want 0 and %v", n, err, c.want)
			}
			expectSpent(t, l, "after that prune", map[string]bool{"req-torn": true, "req-gone": true})
			removeAll(t, dir, "*.hold", "stray.json")
			if n, err := l.Prune(ctx, after); n != 2 || err != nil {
				t.Errorf("Prune with nothing unread = %d, %v; want 2, nil", n, err)
			}
		})
	}
}
