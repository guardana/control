package holdjournal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/guardana/control/internal/core/approval"
)

const (
	// ledgerDir is the ledger's directory inside the journal's.
	ledgerDir = "ledger"
	// ledgerMarkerFile says the ledger directory is a ledger.
	ledgerMarkerFile = "ledger.meta"
	ledgerMarkerKind = "spent_ledger"
	// ledgerMarkerSchemaVersion is the ledger directory's layout, which no
	// version of a mark changes.
	ledgerMarkerSchemaVersion = "1.0"
)

// Ledger is the plane's mark that it spent an approval or gave it up, kept in
// the ledger directory inside the journal's. It is reached only through a
// journal opened for writing, so it is written under that journal's exclusive
// lock and its mutex, and held to the journal's rules: owned by this account,
// writable by nobody else, no name this package did not write. A mark is made
// by a create that never replaces a name, so a spend is one compare-and-swap.
//
// A ledger closes with its journal.
type Ledger struct {
	j *Journal
	dirFiles
	// opened is what the ledger directory was at open, which the journal's
	// directory has to hold under ledgerDir still.
	opened fs.FileInfo
	// entries is how many marks the directory holds; only this process
	// writes them, under the lock.
	entries int
	// loose is why each mark that stands, by name, may not be on disk. A file
	// system may report a failed sync once and answer the next with success,
	// so none made here afterwards clears one: only opening the ledger again.
	loose map[string]error
}

// Ledger opens the ledger directory of j, making it and its marker where the
// journal holds none, sweeps the writes a crash left unfinished, and forces
// every mark it finds to disk before one is answered from. It is the same
// handle on every call. A journal opened read-only has no ledger.
func (j *Journal) Ledger() (*Ledger, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.mayWrite(); err != nil {
		return nil, err
	}
	if j.ledger != nil {
		return j.ledger, nil
	}
	if err := j.root.Mkdir(ledgerDir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return nil, fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	// A directory found here may be one a killed start made and never synced,
	// and every mark in it is lost with its name, so it is synced as a new one.
	if err := j.syncDir(); err != nil {
		return nil, fmt.Errorf("the ledger: %w", err)
	}
	info, err := j.root.Lstat(ledgerDir)
	if err != nil {
		return nil, fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	if err := checkDir(info); err != nil {
		return nil, fmt.Errorf("the ledger: %w", err)
	}
	root, err := j.root.OpenRoot(ledgerDir)
	if err != nil {
		return nil, fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	l := &Ledger{j: j, dirFiles: dirFiles{root: root}, opened: info, loose: map[string]error{}}
	if err := l.init(); err != nil {
		return nil, errors.Join(err, root.Close())
	}
	j.ledger = l
	return l, nil
}

// init judges the directory as opened, then reads or writes its marker,
// refuses a foreign name, sweeps the temporary files, forces what it read to
// disk and counts the marks.
func (l *Ledger) init() error {
	if err := l.judge(); err != nil {
		return err
	}
	names, temps, unmarked, err := l.read()
	if err != nil {
		return err
	}
	if unmarked {
		if err := l.writeMarker(); err != nil {
			return err
		}
	}
	if err := l.sweep(temps); err != nil {
		return fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	// A mark found here may be one a killed process linked and never synced,
	// and a call that finds a mark answers from it as durable.
	if err := l.syncDir(); err != nil {
		return fmt.Errorf("the ledger: %w", err)
	}
	l.entries = len(names)
	return nil
}

// read lists the directory and reads its marker, writing nothing. A ledger
// with no marker is one only while it holds no mark, and unmarked says init
// still has to write one.
func (l *Ledger) read() (names, temps []string, unmarked bool, err error) {
	names, temps, err = l.list()
	if err != nil {
		return nil, nil, false, err
	}
	marker, err := l.root.Lstat(ledgerMarkerFile)
	switch {
	case err == nil && marker.Mode().IsRegular():
		if err := l.readMarker(); err != nil {
			return nil, nil, false, err
		}
		return names, temps, false, nil
	case errors.Is(err, fs.ErrNotExist) && len(names) == 0:
		return names, temps, true, nil
	}
	return nil, nil, false, fmt.Errorf("%w: the ledger holds no %s", ErrNotAJournal, ledgerMarkerFile)
}

// InspectLedger judges the ledger as opening it for writing would, and reads
// every mark as a sweep does, writing nothing: it refuses where that open or a
// sweep would refuse, and reports how many marks the ledger holds. A journal
// with no ledger directory yet holds none, since that open makes one.
func (j *Journal) InspectLedger() (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if err := j.usable(); err != nil {
		return 0, err
	}
	info, err := j.root.Lstat(ledgerDir)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	if err := checkDir(info); err != nil {
		return 0, fmt.Errorf("the ledger: %w", err)
	}
	root, err := j.root.OpenRoot(ledgerDir)
	if err != nil {
		return 0, fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	l := &Ledger{j: j, dirFiles: dirFiles{root: root}, opened: info}
	n, err := l.inspect()
	return n, errors.Join(err, root.Close())
}

// inspect is InspectLedger past the open: the directory held to what was
// opened, its listing and marker, and every mark read. It holds no lock, so a
// mark a running plane's sweep removed after the listing is passed as gone.
func (l *Ledger) inspect() (int, error) {
	now, err := l.root.Stat(".")
	if err != nil || !os.SameFile(l.opened, now) {
		return 0, fmt.Errorf("%w: another directory stands at the ledger's name", ErrDirectoryChanged)
	}
	names, _, _, err := l.read()
	if err != nil {
		return 0, err
	}
	read := 0
	for _, name := range names {
		_, err := inspectMark(l, name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return 0, err
		default:
			read++
		}
	}
	return read, nil
}

// inspectMark is how inspect reads one mark.
var inspectMark = (*Ledger).readMark

// list reads the directory: the marks, sorted, and the temporary files. A
// name this package did not write, or anything that is not a regular file,
// refuses the whole pass.
func (l *Ledger) list() (marks, temps []string, err error) {
	d, err := l.root.Open(".")
	if err != nil {
		return nil, nil, err
	}
	entries, err := d.ReadDir(-1)
	if err = errors.Join(err, d.Close()); err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		name := e.Name()
		isMark := isMarkName(name)
		switch {
		case !e.Type().IsRegular():
			return nil, nil, fmt.Errorf("%w: the ledger's %q is not a regular file", ErrForeignFile, cause(name))
		case isMark:
			marks = append(marks, name)
		case name == ledgerMarkerFile:
		case strings.HasPrefix(name, tmpPrefix) && strings.HasSuffix(name, tmpSuffix):
			temps = append(temps, name)
		default:
			return nil, nil, fmt.Errorf("%w: the ledger's %q", ErrForeignFile, cause(name))
		}
	}
	slices.Sort(marks)
	return marks, temps, nil
}

// judge holds the journal and the ledger directory to what they were at open.
func (l *Ledger) judge() error {
	if err := l.j.mayWrite(); err != nil {
		return err
	}
	now, err := l.root.Stat(".")
	if err != nil {
		return fmt.Errorf("%w: the ledger: %w", ErrDirectoryChanged, err)
	}
	if err := checkDir(now); err != nil {
		return fmt.Errorf("the ledger: %w", err)
	}
	named, err := l.j.root.Lstat(ledgerDir)
	if err != nil || !os.SameFile(l.opened, named) || !os.SameFile(now, named) {
		return fmt.Errorf("%w: another directory stands at the ledger's name", ErrDirectoryChanged)
	}
	return nil
}

func (l *Ledger) readMarker() error {
	raw, err := l.readBounded(ledgerMarkerFile, 4<<10)
	if err != nil {
		return fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	if err := checkMembers(raw, markerKeys...); err != nil {
		return fmt.Errorf("%w: the ledger's marker: %w", ErrNotAJournal, err)
	}
	var m journalMarker
	if err := json.Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("%w: %s", ErrNotAJournal, cause(err.Error()))
	}
	if m.Kind != ledgerMarkerKind {
		return fmt.Errorf("%w: the ledger's marker names kind %q", ErrNotAJournal, cause(m.Kind))
	}
	if err := checkSchemaVersion(m.SchemaVersion); err != nil {
		return fmt.Errorf("%w: the ledger's marker: %w", ErrNotAJournal, err)
	}
	return nil
}

func (l *Ledger) writeMarker() error {
	raw, err := json.Marshal(journalMarker{SchemaVersion: ledgerMarkerSchemaVersion, Kind: ledgerMarkerKind})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrNotAJournal, err)
	}
	if err := l.create(ledgerMarkerFile, append(raw, '\n')); err != nil {
		return fmt.Errorf("%w: the ledger: %w", ErrNotAJournal, err)
	}
	return nil
}

// begin holds the journal's mutex for one ledger call and judges both
// directories; the caller unlocks. It refuses the call where a mark whose name
// begins with one of prefixes may stand, before any name is read: a name that
// is absent, or that cannot be looked at, says nothing of what a power loss
// leaves.
func (l *Ledger) begin(ctx context.Context, now time.Time, prefixes ...string) error {
	if l == nil || l.j == nil {
		return ErrClosed
	}
	if now.IsZero() {
		return ErrZeroTime
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	l.j.mu.Lock()
	if err := errors.Join(l.refuseLoose(prefixes), l.judge()); err != nil {
		l.j.mu.Unlock()
		return err
	}
	return nil
}

// Spend marks approval appr of request req under b consumed at now, with
// proof. expires is that approval's own expiry, which the mark is kept until,
// whoever minted it: a spend at or past it is refused. It answers nil when this
// call made the mark, ErrSpent when the mark was there already, ErrSettled when
// the approval is marked not resumed, and ErrTooManyEntries at the bound. An
// error wrapping ErrMaybeRecorded is a mark that may stand: the caller runs
// nothing on it, and until the ledger is opened again, or a prune finds the mark
// and forgets it, a call for that approval and any lookup of its binding are
// refused the same way, whether or not the mark's name can be read.
func (l *Ledger) Spend(ctx context.Context, b approval.Binding, req, appr, proof string, expires, now time.Time) error {
	if err := checkMarked(b, req, appr, expires); err != nil {
		return err
	}
	if err := l.begin(ctx, now, markStem(b, req, appr)); err != nil {
		return err
	}
	defer l.j.mu.Unlock()
	switch m, err := l.markOf(b, req, appr); {
	case err != nil:
		return err
	case m == MarkConsumed:
		return ErrSpent
	case m == MarkNotResumed:
		return ErrSettled
	}
	return l.mark(LedgerEntry{
		Mark: MarkConsumed, Binding: b, RequestID: req, ApprovalID: appr, Proof: proof, Written: now, ForgetAfter: expires,
	})
}

// Settle marks approval appr of request req under b not resumed at now. The
// mark is kept until expires, that approval's own expiry, or until now where
// the approval is given up after it. It answers nil when the mark is made now
// or was made before, and ErrSpent when the approval is marked consumed: that
// mark is proof of an execution and nothing writes over it.
func (l *Ledger) Settle(ctx context.Context, b approval.Binding, req, appr string, expires, now time.Time) error {
	if err := checkMarked(b, req, appr, expires); err != nil {
		return err
	}
	if err := l.begin(ctx, now, markStem(b, req, appr)); err != nil {
		return err
	}
	defer l.j.mu.Unlock()
	switch m, err := l.markOf(b, req, appr); {
	case err != nil:
		return err
	case m == MarkConsumed:
		return ErrSpent
	case m == MarkNotResumed:
		return nil
	}
	kept := expires
	if kept.Before(now) {
		kept = now
	}
	return l.mark(LedgerEntry{Mark: MarkNotResumed, Binding: b, RequestID: req, ApprovalID: appr, Written: now, ForgetAfter: kept})
}

// checkMarked refuses a call that names no approval within its bounds, or no
// expiry of it: a mark that could not say how long it is kept is never made.
func checkMarked(b approval.Binding, req, appr string, expires time.Time) error {
	if err := checkMarkNames(b, req, appr); err != nil {
		return err
	}
	if expires.IsZero() {
		return fmt.Errorf("%w: no expiry of the approval", ErrLedgerEntry)
	}
	return nil
}

// markOf is the mark of one approval, the consumed one first, read from the
// names alone: only this process writes them, under the lock. The caller began
// with the marks' stem, so none of them is one a power loss could still take.
func (l *Ledger) markOf(b approval.Binding, req, appr string) (Mark, error) {
	for _, m := range []Mark{MarkConsumed, MarkNotResumed} {
		name := markName(b, req, appr, m)
		info, err := l.root.Lstat(name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			continue
		case err != nil:
			return MarkUnknown, err
		case !info.Mode().IsRegular():
			return MarkUnknown, fmt.Errorf("%w: the ledger's mark of %q is not a regular file", ErrForeignFile, cause(req))
		}
		return m, nil
	}
	return MarkUnknown, nil
}

// refuseLoose refuses an answer that rests on a mark whose name begins with one
// of prefixes and may not be on disk.
func (l *Ledger) refuseLoose(prefixes []string) error {
	for name, why := range l.loose {
		if slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(name, p) }) {
			return fmt.Errorf("the ledger answers from this mark once it is opened again: %w", why)
		}
	}
	return nil
}

// mark files e under its name, which markOf found free.
func (l *Ledger) mark(e LedgerEntry) error {
	e.SchemaVersion = LedgerSchemaVersion
	body, err := encodeMark(e, l.j.opts.maxEntryBytes)
	if err != nil {
		return err
	}
	if l.entries >= l.j.opts.maxEntries {
		return fmt.Errorf("%w: the ledger holds %d marks, limit %d", ErrTooManyEntries, l.entries, l.j.opts.maxEntries)
	}
	name := markName(e.Binding, e.RequestID, e.ApprovalID, e.Mark)
	err = l.createOwn(name, body)
	switch {
	case err == nil:
		l.entries++
	case errors.Is(err, ErrMaybeRecorded):
		l.entries++
		l.loose[name] = err
	}
	return err
}

// Lookup answers every mark under b, keyed by request id. Where one request
// has marks under two approval ids, MarkConsumed wins. A mark under b that will
// not decode, or that disagrees with its name, refuses the whole lookup: it may
// be the one that refuses an execution.
func (l *Ledger) Lookup(ctx context.Context, b approval.Binding, now time.Time) (map[string]Mark, error) {
	if b == "" || len(b) > MaxLedgerBindingBytes {
		return nil, fmt.Errorf("%w: a binding of %d bytes, limit %d", ErrLedgerEntry, len(b), MaxLedgerBindingBytes)
	}
	prefix := bindingPrefix(b)
	if err := l.begin(ctx, now, prefix); err != nil {
		return nil, err
	}
	defer l.j.mu.Unlock()
	names, _, err := l.list()
	if err != nil {
		return nil, err
	}
	out := make(map[string]Mark)
	for _, name := range names {
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		e, err := l.readMark(name)
		if err != nil {
			return nil, err
		}
		if out[e.RequestID] != MarkConsumed {
			out[e.RequestID] = e.Mark
		}
	}
	return out, nil
}

// readMark reads the mark filed under name and holds it to that name.
func (l *Ledger) readMark(name string) (LedgerEntry, error) {
	raw, err := l.readBounded(name, headerBytes+l.j.opts.maxEntryBytes)
	if err != nil {
		return LedgerEntry{}, err
	}
	e, err := decodeMark(raw, l.j.opts.maxEntryBytes)
	if err != nil {
		return LedgerEntry{}, fmt.Errorf("the ledger's %q: %w", cause(name), err)
	}
	if markName(e.Binding, e.RequestID, e.ApprovalID, e.Mark) != name {
		return LedgerEntry{}, fmt.Errorf("%w: the ledger's %q holds another mark", ErrNameMismatch, cause(name))
	}
	return e, nil
}

// close releases the ledger directory.
func (l *Ledger) close() error {
	if l == nil {
		return nil
	}
	return l.root.Close()
}
