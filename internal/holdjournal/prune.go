package holdjournal

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"
)

// ErrPruneLifetime is a prune given no lifetime for the marks that name none:
// zero or less would forget each of them at once.
const ErrPruneLifetime Error = "holdjournal: a prune needs an approval lifetime above zero"

// Prune removes every mark whose approval's life is over at now and whose
// approval no entry of the journal names, and reports how many: the close of a
// hold is decided by its mark, however long the hold stood. A mark carries the
// time it is kept until; one of LedgerSchemaVersionNoForget does not, and is
// kept for lifetime after it was written, whatever lifetime its writer had. An
// entry that cannot be read may name any approval, so one refuses the pass
// before a mark is removed. A mark that will not decode cannot be dated and
// stays; the pass goes on and the refusal is returned beside the count. A
// removal a power loss undoes brings back a mark that only refuses.
func (l *Ledger) Prune(ctx context.Context, now time.Time, lifetime time.Duration) (int, error) {
	if lifetime <= 0 {
		return 0, fmt.Errorf("%w: %s", ErrPruneLifetime, lifetime)
	}
	if err := l.begin(ctx, now); err != nil {
		return 0, err
	}
	defer l.j.mu.Unlock()
	standing, err := l.j.approvalsNamed()
	if err != nil {
		return 0, fmt.Errorf("no mark is forgotten while an entry cannot be read: %w", err)
	}
	names, _, err := l.list()
	if err != nil {
		return 0, err
	}
	pruned := 0
	var errs []error
	for _, name := range names {
		e, err := l.readMark(name)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !e.outlived(now, lifetime) || standing[e.ApprovalID] {
			continue
		}
		if err := l.unlink(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
			continue
		}
		pruned++
		l.entries = max(l.entries-1, 0)
		delete(l.loose, name)
	}
	if pruned > 0 {
		errs = append(errs, l.syncDir())
	}
	return pruned, errors.Join(errs...)
}

// outlived reports whether the mark speaks for an approval no longer alive at
// now. The time a mark is kept until is still inside its life.
func (e LedgerEntry) outlived(now time.Time, lifetime time.Duration) bool {
	if e.SchemaVersion == LedgerSchemaVersionNoForget {
		return e.Written.Before(now.Add(-lifetime))
	}
	return now.After(e.ForgetAfter)
}

// approvalsNamed is the approval id of every entry the journal holds, of any
// owner and in any state. The caller holds mu.
func (j *Journal) approvalsNamed() (map[string]bool, error) {
	names, err := j.entryNames()
	if err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(names))
	for _, name := range names {
		e, err := j.readNamed(name)
		if err != nil {
			return nil, err
		}
		out[e.Approval.GetApprovalId()] = true
	}
	return out, nil
}
