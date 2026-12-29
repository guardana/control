package holdjournal_test

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/holdjournal"
)

// restarted opens the journal and its ledger in dir as a plane coming back
// does, after a read-only pass as doctor's, and holds that no unfinished write
// is left in either directory. The read-only pass refuses a directory whose
// first start was killed before it stood as a journal, and the plane takes it.
func restarted(t *testing.T, dir string) (*holdjournal.Journal, *holdjournal.Ledger) {
	t.Helper()
	ro, err := holdjournal.OpenReadOnly(dir)
	switch {
	case !stands(t, dir, "journal.meta"):
		if !errors.Is(err, holdjournal.ErrNotAJournal) {
			t.Errorf("inspecting a directory with no marker: %v, want ErrNotAJournal", err)
		}
	case err != nil:
		t.Fatalf("inspecting what the cut left: %v", err)
	default:
		if _, err := ro.InspectLedger(); err != nil {
			t.Errorf("inspecting the ledger the cut left: %v", err)
		}
		if err := ro.Close(); err != nil {
			t.Fatal(err)
		}
	}
	j, l := openLedger(t, dir)
	if left := unfinished(t, dir); left != "none" {
		t.Errorf("the restart left unfinished writes: %s", left)
	}
	return j, l
}

// unfinished is which of the two directories under dir hold a write nobody put
// in place.
func unfinished(t *testing.T, dir string) string {
	t.Helper()
	in := func(sub string) bool {
		return slices.ContainsFunc(entriesIn(t, filepath.Join(dir, sub)), func(e os.DirEntry) bool {
			return strings.HasSuffix(e.Name(), ".part")
		})
	}
	switch journals, ledgers := in(""), in(ledgerSub); {
	case journals && ledgers:
		return "both"
	case journals:
		return "the journal's"
	case ledgers:
		return "the ledger's"
	}
	return "none"
}

func stands(t *testing.T, dir, path string) bool {
	t.Helper()
	_, err := os.Lstat(filepath.Join(dir, path))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

const cutRequest = "req-cut"

// entryAfter is where the entry of cutRequest stands in the journal under
// dir after a restart: held, interrupted or none. A held one is still
// closable and an interrupted one leaves its state for nothing, so neither can
// be taken for a hold a retry may resume.
func entryAfter(t *testing.T, dir string) string {
	t.Helper()
	j, _ := restarted(t, dir)
	ctx := context.Background()
	got, err := j.List(ctx, 10)
	if err != nil || !got.Complete || len(got.Held)+got.Interrupted > 1 {
		t.Fatalf("listing after the restart: %+v, %v; want one entry at most, read whole", got, err)
	}
	switch {
	case len(got.Held) == 1:
		if id := got.Held[0].IDs.RequestID; id != cutRequest {
			t.Errorf("the entry names %q", id)
		}
		if err := errors.Join(j.Mark(ctx, cutRequest, holdjournal.StateClosing), j.Forget(ctx, cutRequest)); err != nil {
			t.Errorf("closing the held entry: %v", err)
		}
		return "held"
	case got.Interrupted == 1:
		if err := j.Mark(ctx, cutRequest, holdjournal.StateResuming); !errors.Is(err, holdjournal.ErrFlip) {
			t.Errorf("resuming an interrupted entry: %v, want ErrFlip", err)
		}
		return "interrupted"
	}
	record(t, j, cutRequest)
	return "none"
}

// markAfter is what a retry's spend of the cut approval finds in the ledger
// under dir after a restart: spent, given up, or unspent, which spends it now.
func markAfter(t *testing.T, dir string) string {
	t.Helper()
	_, l := restarted(t, dir)
	// Whatever the cut left, it left no mark kept for less than its approval.
	if n, err := l.Prune(context.Background(), expiry(), time.Nanosecond); n != 0 || err != nil {
		t.Errorf("a prune at the approval's expiry after the restart = %d, %v; want 0, nil", n, err)
	}
	switch err := spendCut(l); {
	case err == nil:
		return "unspent"
	case errors.Is(err, holdjournal.ErrSpent):
		return "spent"
	case errors.Is(err, holdjournal.ErrSettled):
		return "given up"
	default:
		t.Fatalf("a spend after the restart: %v", err)
		return ""
	}
}

// startAfter is how far a cut start got in dir. Whatever it left, the next
// start opens both directories and an approval can be spent in them.
func startAfter(t *testing.T, dir string) string {
	t.Helper()
	got := "nothing"
	switch {
	case stands(t, dir, filepath.Join(ledgerSub, "ledger.meta")):
		got = "the ledger's marker"
	case stands(t, dir, ledgerSub):
		got = "an empty ledger"
	case stands(t, dir, "journal.meta"):
		got = "the journal's marker"
	}
	_, l := restarted(t, dir)
	if err := spendCut(l); err != nil {
		t.Errorf("a spend in the ledger the next start opened over %s: %v", got, err)
	}
	return got
}

// sweptAfter is the unfinished writes a cut start left in dir, which the next
// start sweeps, with the spend beside them standing.
func sweptAfter(t *testing.T, dir string) string {
	t.Helper()
	left := unfinished(t, dir)
	if found := markAfter(t, dir); found != "spent" {
		t.Errorf("with %s left the approval reads %s, want spent", left, found)
	}
	return left
}

func spendCut(l *holdjournal.Ledger) error {
	return l.Spend(context.Background(), ledgerBinding, cutRequest, "appr-cut", "duty-officer", expiry(), base())
}

func settleCut(l *holdjournal.Ledger) error {
	return l.Settle(context.Background(), ledgerBinding, cutRequest, "appr-cut", expiry(), base())
}

// pruneCut forgets the one mark of the cut approval, at the first moment past
// that approval's expiry.
func pruneCut(l *holdjournal.Ledger) error {
	n, err := l.Prune(context.Background(), expiry().Add(time.Nanosecond), time.Hour)
	if err == nil && n != 1 {
		err = errors.New("the prune forgot no mark")
	}
	return err
}

// cutWrite is one write of the journal or the ledger, the operations it takes
// in order, and what a restart finds after each: element n of killed and lost
// is what stands once n of them were done, after a kill and after a power
// loss. A power loss that may leave either of two states names both.
type cutWrite struct {
	name string
	// begin brings the watched directory to where the write starts and
	// returns the write.
	begin        func(t *testing.T, d *disk) func() error
	ops          []string
	after        func(t *testing.T, dir string) string
	killed, lost []string
}

var (
	createOps  = []string{"write", "sync", "link", "unlink", "sync the directory"}
	replaceOps = []string{"write", "sync", "rename", "sync the directory"}
)

// on is a write of a journal that a plane opened and brought to where before
// leaves it.
func on(before func(t *testing.T, j *holdjournal.Journal), write func(j *holdjournal.Journal) error) func(t *testing.T, d *disk) func() error {
	return func(t *testing.T, d *disk) func() error {
		t.Helper()
		j := openJournal(t, d.dir)
		before(t, j)
		return func() error { return write(j) }
	}
}

func asOpened(*testing.T, *holdjournal.Journal) {}

// withLedger is the state every write but a start is cut in: a plane that
// opened its ledger and then held the call.
func withLedger(states ...holdjournal.State) func(t *testing.T, j *holdjournal.Journal) {
	return func(t *testing.T, j *holdjournal.Journal) {
		t.Helper()
		if _, err := j.Ledger(); err != nil {
			t.Fatal(err)
		}
		record(t, j, cutRequest)
		for _, s := range states {
			mark(t, j, cutRequest, s)
		}
	}
}

func withSpend(t *testing.T, j *holdjournal.Journal) {
	t.Helper()
	withLedger()(t, j)
	if err := onLedger(spendCut)(j); err != nil {
		t.Fatal(err)
	}
}

func onLedger(call func(l *holdjournal.Ledger) error) func(j *holdjournal.Journal) error {
	return func(j *holdjournal.Journal) error {
		l, err := j.Ledger()
		if err != nil {
			return err
		}
		return call(l)
	}
}

// firstOpen is the open that makes an empty directory a journal.
func firstOpen(t *testing.T, d *disk) func() error {
	return func() error {
		j, err := holdjournal.Open(d.dir)
		if err == nil {
			t.Cleanup(func() { _ = j.Close() })
		}
		return err
	}
}

// startOverUnfinished is a start over a spent mark and one unfinished write in
// each directory.
func startOverUnfinished(t *testing.T, d *disk) func() error {
	t.Helper()
	j := openJournal(t, d.dir)
	withSpend(t, j)
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"", ledgerSub} {
		writeFile(t, filepath.Join(d.dir, sub, "tmp.TORN.part"), []byte("half a write"))
	}
	d.settle(t)
	return func() error {
		j, err := holdjournal.Open(d.dir)
		if err != nil {
			return err
		}
		t.Cleanup(func() { _ = j.Close() })
		_, err = j.Ledger()
		return err
	}
}

func cutWrites() []cutWrite {
	ctx := context.Background()
	return slices.Concat([]cutWrite{
		{
			name: "Record",
			begin: on(asOpened, func(j *holdjournal.Journal) error {
				return j.Record(ctx, heldEntry(cutRequest))
			}),
			ops: createOps, after: entryAfter,
			killed: []string{"none", "none", "none", "held", "held", "held"},
			lost:   []string{"none", "none", "none", "held or none", "held or none", "held"},
		},
		{
			name: "Mark",
			begin: on(withLedger(), func(j *holdjournal.Journal) error {
				return j.Mark(ctx, cutRequest, holdjournal.StateResuming)
			}),
			ops: replaceOps, after: entryAfter,
			killed: []string{"held", "held", "held", "interrupted", "interrupted"},
			lost:   []string{"held", "held", "held", "held or interrupted", "interrupted"},
		},
		{
			name: "Forget",
			begin: on(withLedger(holdjournal.StateResuming), func(j *holdjournal.Journal) error {
				return j.Forget(ctx, cutRequest)
			}),
			ops: []string{"unlink", "sync the directory"}, after: entryAfter,
			killed: []string{"interrupted", "none", "none"},
			lost:   []string{"interrupted", "interrupted or none", "none"},
		},
		{
			name:  "Spend",
			begin: on(withLedger(), onLedger(spendCut)),
			ops:   createOps, after: markAfter,
			killed: []string{"unspent", "unspent", "unspent", "spent", "spent", "spent"},
			lost:   []string{"unspent", "unspent", "unspent", "spent or unspent", "spent or unspent", "spent"},
		},
		{
			name:  "Settle",
			begin: on(withLedger(), onLedger(settleCut)),
			ops:   createOps, after: markAfter,
			killed: []string{"unspent", "unspent", "unspent", "given up", "given up", "given up"},
			lost:   []string{"unspent", "unspent", "unspent", "given up or unspent", "given up or unspent", "given up"},
		},
		{
			// A mark the power loss brings back only refuses.
			name:  "Prune",
			begin: on(withSpend, onLedger(pruneCut)),
			ops:   []string{"unlink", "sync the directory"}, after: markAfter,
			killed: []string{"spent", "unspent", "unspent"},
			lost:   []string{"spent", "spent or unspent", "unspent"},
		},
	}, cutStarts())
}

// cutStarts are the writes of a start. The ledger's directory is made before
// the first operation of its own.
func cutStarts() []cutWrite {
	const (
		nothing, journals = "nothing", "the journal's marker"
		empty, ledgers    = "an empty ledger", "the ledger's marker"
	)
	return []cutWrite{
		{
			name:  "the journal's first open",
			begin: firstOpen,
			ops:   createOps, after: startAfter,
			killed: []string{nothing, nothing, nothing, journals, journals, journals},
			lost:   []string{nothing, nothing, nothing, nothing + " or " + journals, nothing + " or " + journals, journals},
		},
		{
			name:  "the ledger's first open",
			begin: on(asOpened, onLedger(func(*holdjournal.Ledger) error { return nil })),
			ops:   slices.Concat([]string{"sync the directory"}, createOps, []string{"sync the directory"}), after: startAfter,
			killed: []string{empty, empty, empty, empty, ledgers, ledgers, ledgers, ledgers},
			lost: []string{empty + " or " + journals, empty, empty, empty,
				empty + " or " + ledgers, empty + " or " + ledgers, ledgers, ledgers},
		},
		{
			name:  "a start over unfinished writes",
			begin: startOverUnfinished,
			ops:   []string{"unlink", "sync the directory", "unlink", "sync the directory"}, after: sweptAfter,
			killed: []string{"both", "the ledger's", "the ledger's", "none", "none"},
			lost:   []string{"both", "both or the ledger's", "the ledger's", "none or the ledger's", "none"},
		},
	}
}

// TestAWriteCutAtAnyStepLeavesTheStateBeforeItOrAfterIt: each write is killed
// after each of its operations, none and all included, and a plane comes back
// over what the kill left and over each state a power loss may have. A write
// that returned stands after every one; one that did not stands whole or not
// at all.
func TestAWriteCutAtAnyStepLeavesTheStateBeforeItOrAfterIt(t *testing.T) {
	for _, c := range cutWrites() {
		for n := range len(c.ops) + 1 {
			done := "nothing"
			if n > 0 {
				done = c.ops[n-1]
			}
			t.Run(c.name+" killed after "+done, func(t *testing.T) { c.cutAfter(t, n) })
		}
	}
}

func (c cutWrite) cutAfter(t *testing.T, n int) {
	d := watchDisk(t, newDir(t))
	write := c.begin(t, d)
	returned, err := d.kill(n, write)
	if err != nil || returned != (n == len(c.ops)) || !slices.Equal(d.took, c.ops[:n]) {
		t.Fatalf("the write took %q, returned %t with %v; want it cut after %q", d.took, returned, err, c.ops[:n])
	}
	killed, losses := d.killed(t), d.losses(t)
	if got := c.after(t, killed.lay(t)); got != c.killed[n] {
		t.Errorf("after a kill the restart finds %s, want %s", got, c.killed[n])
	}
	if got := found(t, losses, c.after); got != c.lost[n] {
		t.Errorf("after a power loss the restart finds %s, want %s", got, c.lost[n])
	}
}

// found is what a restart finds over each of losses, every answer once.
func found(t *testing.T, losses []onDisk, after func(t *testing.T, dir string) string) string {
	t.Helper()
	var all []string
	for _, left := range losses {
		all = append(all, after(t, left.lay(t)))
	}
	slices.Sort(all)
	return strings.Join(slices.Compact(all), " or ")
}

// TestAFailedCreateSaysWhetherItsFileMayStand: a create the disk refuses at
// each operation. One refused up to the link filed nothing and can be made
// again. One refused after it, or at a link that landed all the same, answers
// ErrMaybeRecorded, never a success, and its file stands: the entry is held for
// a later plane to close, and the approval reads spent or given up after a
// restart and refuses until then.
func TestAFailedCreateSaysWhetherItsFileMayStand(t *testing.T) {
	for _, c := range cutWrites() {
		if c.name != "Record" && c.name != "Spend" && c.name != "Settle" {
			continue
		}
		link := slices.Index(c.ops, "link")
		for n, op := range c.ops {
			t.Run(c.name+" refused at "+op, func(t *testing.T) { c.refusedAt(t, n, nil, n > link) })
		}
		t.Run(c.name+" refused by a link that landed", func(t *testing.T) { c.refusedAt(t, link, errRefused, true) })
	}
}

// TestARecordsOwnLinkThatAnswersExistsMayStand: the link of an entry lands and
// answers that the name exists, as a file system asked twice may. Nothing filed
// that name before, so the entry may stand: it takes its room under the bound,
// leaves held as a filed one does, and is held for a later plane until then. The
// control is a second entry of that request, which was there already and takes
// no room.
func TestARecordsOwnLinkThatAnswersExistsMayStand(t *testing.T) {
	ctx := context.Background()
	d := watchDisk(t, newDir(t))
	j := openJournal(t, d.dir, holdjournal.WithMaxEntries(2))
	d.failAt, d.landed = slices.Index(createOps, "link")+1, fs.ErrExist
	_, err := d.kill(len(createOps), func() error { return j.Record(ctx, heldEntry(cutRequest)) })
	if !errors.Is(err, holdjournal.ErrMaybeRecorded) || errors.Is(err, holdjournal.ErrRecorded) {
		t.Fatalf("Record: %v, want ErrMaybeRecorded alone", err)
	}
	if err := j.Record(ctx, heldEntry(cutRequest)); !errors.Is(err, holdjournal.ErrRecorded) || errors.Is(err, holdjournal.ErrMaybeRecorded) {
		t.Errorf("a second entry of the request: %v, want ErrRecorded alone", err)
	}
	record(t, j, "req-other")
	if err := j.Record(ctx, heldEntry("req-third")); !errors.Is(err, holdjournal.ErrTooManyEntries) {
		t.Errorf("a third entry under a bound of two: %v, want ErrTooManyEntries", err)
	}
	mark(t, j, cutRequest, holdjournal.StateClosing)
	if err := j.Forget(ctx, cutRequest); err != nil {
		t.Fatal(err)
	}
	record(t, j, "req-third")
}

func (c cutWrite) refusedAt(t *testing.T, n int, landed error, mayStand bool) {
	d := watchDisk(t, newDir(t))
	write := c.begin(t, d)
	d.failAt, d.landed = n+1, landed
	returned, err := d.kill(len(c.ops), write)
	if !returned || !errors.Is(err, errRefused) || errors.Is(err, holdjournal.ErrMaybeRecorded) != mayStand {
		t.Fatalf("the write returned %t with %v; want the disk's refusal, ErrMaybeRecorded %t", returned, err, mayStand)
	}
	if c.name == "Spend" && mayStand {
		if err := write(); !errors.Is(err, holdjournal.ErrMaybeRecorded) {
			t.Errorf("the spend again on the same handle: %v, want ErrMaybeRecorded", err)
		}
	}
	want := c.killed[0]
	if mayStand {
		want = c.killed[len(c.ops)]
	}
	left := d.killed(t).lay(t)
	d.over = true
	if got := c.after(t, left); got != want {
		t.Errorf("the restart finds %s, want %s", got, want)
	}
}

// TestASpendCutBeforeItIsDurableAndRetriedIsRefused: the process is killed
// with the spend's mark linked and its directory not yet synced. The retry
// after the restart is refused as spent, though the killed spend never
// answered, and the refusal files no second mark.
func TestASpendCutBeforeItIsDurableAndRetriedIsRefused(t *testing.T) {
	dir := newDir(t)
	d := watchDisk(t, dir)
	cutAtTheLink(t, d, spendCut)
	_, l := restarted(t, dir)
	for range 2 {
		if err := spendCut(l); !errors.Is(err, holdjournal.ErrSpent) {
			t.Fatalf("the retry's spend: %v, want ErrSpent", err)
		}
	}
	if err := settleCut(l); !errors.Is(err, holdjournal.ErrSpent) {
		t.Errorf("giving the approval up after the cut: %v, want ErrSpent", err)
	}
	if got := ledgerFiles(t, dir); len(got) != 2 {
		t.Errorf("the ledger holds %v, want its marker and the one mark", got)
	}
}

// cutAtTheLink kills a plane in call once its mark is linked and before its
// directory is synced.
func cutAtTheLink(t *testing.T, d *disk, call func(l *holdjournal.Ledger) error) {
	t.Helper()
	j := openJournal(t, d.dir)
	withLedger()(t, j)
	if returned, _ := d.kill(3, func() error { return onLedger(call)(j) }); returned {
		t.Fatal("the call returned; the case needs it killed after the link")
	}
	// The kernel drops a killed process's lock; a close writes nothing.
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestAMarkAnswerIsDurableThoughAKilledPlaneMadeIt: a plane is killed with a
// mark linked and not synced, the next one finds it and answers from it, and
// then the power goes. The approval still reads what that answer said, so a
// given-up approval is never spent and a spent one never spent again.
func TestAMarkAnswerIsDurableThoughAKilledPlaneMadeIt(t *testing.T) {
	for _, c := range []struct {
		mark   string
		call   func(l *holdjournal.Ledger) error
		answer error
	}{
		{"given up", settleCut, nil},
		{"spent", spendCut, holdjournal.ErrSpent},
	} {
		t.Run(c.mark, func(t *testing.T) {
			dir := newDir(t)
			d := watchDisk(t, dir)
			cutAtTheLink(t, d, c.call)
			_, l := openLedger(t, dir)
			if err := c.call(l); !errors.Is(err, c.answer) {
				t.Fatalf("the call again after the kill: %v, want %v", err, c.answer)
			}
			if got := found(t, d.losses(t), markAfter); got != c.mark {
				t.Errorf("after that answer and a power loss the approval reads %s, want %s", got, c.mark)
			}
		})
	}
}

// TestAMarkThatMayStandAnswersOnlyFromALedgerOpenedAgain: a mark is linked and
// the disk then refuses the sync behind it, or the link lands and answers an
// error. The call says the mark may stand. The disk refuses nothing after that,
// which proves nothing of what it dropped: the same call, the call that would
// file the other mark and a lookup on that ledger still answer that alone and
// file nothing. The next open answers from the mark, and the approval reads so
// after a power loss.
func TestAMarkThatMayStandAnswersOnlyFromALedgerOpenedAgain(t *testing.T) {
	lookup := func(l *holdjournal.Ledger) error {
		_, err := l.Lookup(context.Background(), ledgerBinding, base())
		return err
	}
	for _, c := range []struct {
		name, mark string
		call, ask  func(l *holdjournal.Ledger) error
		answer     error
	}{
		{"a give-up, given up again", "given up", settleCut, settleCut, nil},
		{"a give-up, looked up", "given up", settleCut, lookup, nil},
		{"a give-up, then spent", "given up", settleCut, spendCut, holdjournal.ErrSettled},
		{"a spend, spent again", "spent", spendCut, spendCut, holdjournal.ErrSpent},
		{"a spend, then given up", "spent", spendCut, settleCut, holdjournal.ErrSpent},
	} {
		for _, f := range []struct {
			name   string
			at     string
			landed error
		}{
			{"a refused sync", "sync the directory", nil},
			{"a link that landed and answered an error", "link", errRefused},
			{"a link that landed and answered that the name exists", "link", fs.ErrExist},
		} {
			t.Run(c.name+" after "+f.name, func(t *testing.T) {
				d := watchDisk(t, newDir(t))
				j, l := openLedger(t, d.dir)
				d.failAt, d.landed = slices.Index(createOps, f.at)+1, f.landed
				if _, err := d.kill(len(createOps), func() error { return c.call(l) }); !errors.Is(err, holdjournal.ErrMaybeRecorded) {
					t.Fatalf("the call: %v, want ErrMaybeRecorded", err)
				}
				for range 2 {
					err := c.ask(l)
					if !errors.Is(err, holdjournal.ErrMaybeRecorded) || errors.Is(err, holdjournal.ErrSpent) || errors.Is(err, holdjournal.ErrSettled) {
						t.Errorf("asked again on that ledger: %v, want ErrMaybeRecorded alone", err)
					}
				}
				if got := ledgerFiles(t, d.dir); len(got) != 2 {
					t.Errorf("asking again left %v in the ledger, want its marker and the one mark", got)
				}
				if err := j.Close(); err != nil {
					t.Fatal(err)
				}
				_, l = openLedger(t, d.dir)
				if err := c.ask(l); !errors.Is(err, c.answer) {
					t.Errorf("asked on the ledger opened again: %v, want %v", err, c.answer)
				}
				if got := found(t, d.losses(t), markAfter); got != c.mark {
					t.Errorf("after that answer and a power loss the approval reads %s, want %s", got, c.mark)
				}
			})
		}
	}
}

// TestAMarkThatMayStandRefusesItsOwnBindingAlone: beside such a mark another
// approval is spent and looked up as before. The mark takes its room under the
// bound, and once a prune forgets it its binding answers again.
func TestAMarkThatMayStandRefusesItsOwnBindingAlone(t *testing.T) {
	ctx := context.Background()
	d := watchDisk(t, newDir(t))
	_, l := openLedger(t, d.dir, holdjournal.WithMaxEntries(2))
	d.failAt = len(createOps)
	if _, err := d.kill(len(createOps), func() error { return spendCut(l) }); !errors.Is(err, holdjournal.ErrMaybeRecorded) {
		t.Fatalf("a spend whose directory sync is refused: %v, want ErrMaybeRecorded", err)
	}
	spend := func(req string) error {
		return l.Spend(ctx, "bind-other", req, "appr-"+req, "duty-officer", expiry().Add(time.Minute), base().Add(time.Minute))
	}
	if err := spend("req-other"); err != nil {
		t.Errorf("a spend under another binding: %v", err)
	}
	marks, err := l.Lookup(ctx, "bind-other", base())
	if err != nil || !maps.Equal(marks, map[string]holdjournal.Mark{"req-other": holdjournal.MarkConsumed}) {
		t.Errorf("a lookup of another binding: %v, %v; want its one spend", marks, err)
	}
	if err := spend("req-third"); !errors.Is(err, holdjournal.ErrTooManyEntries) {
		t.Errorf("a third mark under a bound of two: %v, want ErrTooManyEntries", err)
	}
	if err := pruneCut(l); err != nil {
		t.Fatal(err)
	}
	if marks, err := l.Lookup(ctx, ledgerBinding, base()); err != nil || len(marks) != 0 {
		t.Errorf("a lookup once the mark is forgotten: %v, %v; want none", marks, err)
	}
}

// TestAPruneThatIsNotDurableSaysSo: the mark is unlinked and the sync behind it
// refused. The prune counts the removal and answers the refusal beside it.
func TestAPruneThatIsNotDurableSaysSo(t *testing.T) {
	d := watchDisk(t, newDir(t))
	j := openJournal(t, d.dir)
	if err := onLedger(spendCut)(j); err != nil {
		t.Fatal(err)
	}
	d.failAt = 2
	pruned := 0
	_, err := d.kill(2, func() error {
		return onLedger(func(l *holdjournal.Ledger) (err error) {
			pruned, err = l.Prune(context.Background(), expiry().Add(time.Nanosecond), time.Hour)
			return err
		})(j)
	})
	if pruned != 1 || !errors.Is(err, errRefused) || !slices.Equal(d.took, []string{"unlink", "sync the directory"}) {
		t.Errorf("the prune took %q and answered %d, %v; want one removal and the refusal of its sync", d.took, pruned, err)
	}
}

// TestASpendStandsThoughNoEntryFollowedTheLedgersStart: a spend that answered
// is still spent after a power loss with nothing else written since the ledger
// was opened, whether that start made the ledger's directory or found one that
// a start killed before its sync had left. The control records an entry
// between the two, which syncs the journal's directory by itself.
func TestASpendStandsThoughNoEntryFollowedTheLedgersStart(t *testing.T) {
	for name, before := range map[string]func(t *testing.T, d *disk, j *holdjournal.Journal) *holdjournal.Journal{
		"no entry since the ledger was made": func(_ *testing.T, _ *disk, j *holdjournal.Journal) *holdjournal.Journal { return j },
		"an entry recorded since": func(t *testing.T, _ *disk, j *holdjournal.Journal) *holdjournal.Journal {
			withLedger()(t, j)
			return j
		},
		"the directory of a start killed before its sync": func(t *testing.T, d *disk, j *holdjournal.Journal) *holdjournal.Journal {
			if returned, _ := d.kill(0, onLedgerStart(j)); returned {
				t.Fatal("the ledger's start returned; the case needs it killed")
			}
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			if got := ledgerFiles(t, d.dir); len(got) != 0 {
				t.Fatalf("the killed start left %v in the ledger's directory, want it made and empty", got)
			}
			return openJournal(t, d.dir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newDir(t)
			d := watchDisk(t, dir)
			j := before(t, d, openJournal(t, dir))
			if err := onLedger(spendCut)(j); err != nil {
				t.Fatalf("Spend: %v", err)
			}
			if got := found(t, d.losses(t), markAfter); got != "spent" {
				t.Errorf("after a power loss the approval reads %s, want spent", got)
			}
		})
	}
}

func onLedgerStart(j *holdjournal.Journal) func() error {
	return func() error {
		_, err := j.Ledger()
		return err
	}
}

// TestALedgerThatIsNotDurableIsNotOpened: each directory sync of the ledger's
// first start and of a later one is refused: the journal's directory, then the
// ledger's own. No handle is given out and nothing is spent; the next call
// syncs again, and a spend through it survives a power loss.
func TestALedgerThatIsNotDurableIsNotOpened(t *testing.T) {
	first := slices.Concat([]string{"sync the directory"}, createOps, []string{"sync the directory"})
	for _, c := range []struct {
		name string
		// failAt is which operation the disk refuses; ops is what the start
		// takes up to it.
		before func(t *testing.T, j *holdjournal.Journal)
		ops    []string
		// left is how many names the refused start leaves in the ledger.
		left int
	}{
		{"the journal's directory", asOpened, first[:1], 0},
		{"the first marker's", asOpened, first[:6], 1},
		{"the ledger's directory, just made", asOpened, first, 1},
		{"the journal's directory, a later start", withSettled, []string{"sync the directory"}, 2},
		{"the ledger's directory, a later start", withSettled, []string{"sync the directory", "sync the directory"}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := newDir(t)
			d := watchDisk(t, dir)
			j := openJournal(t, dir)
			c.before(t, j)
			if err := j.Close(); err != nil {
				t.Fatal(err)
			}
			j = openJournal(t, dir)
			d.failAt = len(c.ops)
			var l *holdjournal.Ledger
			_, err := d.kill(len(c.ops), func() (err error) {
				l, err = j.Ledger()
				return err
			})
			if !slices.Equal(d.took, c.ops) || !errors.Is(err, errRefused) || l != nil {
				t.Fatalf("Ledger took %q and answered %v, %v; want no handle and the disk's refusal at the last of %q", d.took, l, err, c.ops)
			}
			if got := ledgerFiles(t, dir); len(got) != c.left {
				t.Errorf("the refused start left %v in the ledger, want %d name(s)", got, c.left)
			}
			if err := onLedger(spendCut)(j); err != nil {
				t.Fatalf("a spend once the disk takes the sync: %v", err)
			}
			if got := found(t, d.losses(t), markAfter); got != "spent" {
				t.Errorf("after a power loss the approval reads %s, want spent", got)
			}
		})
	}
}

// withSettled leaves the ledger holding one mark, of another approval than the
// cut one.
func withSettled(t *testing.T, j *holdjournal.Journal) {
	t.Helper()
	err := onLedger(func(l *holdjournal.Ledger) error {
		return l.Settle(context.Background(), ledgerBinding, "req-other", "appr-other", expiry(), base())
	})(j)
	if err != nil {
		t.Fatal(err)
	}
}

// TestAMarkWithoutTheLedgersMarkerRefusesTheLedger: a disk that kept a mark
// and lost ledger.meta leaves a directory nobody can call a ledger, so neither
// a plane nor an inspection takes it, and it is never made one again by
// writing the marker back. With no mark beside it the marker is written anew.
func TestAMarkWithoutTheLedgersMarkerRefusesTheLedger(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	marker := filepath.Join(dir, ledgerSub, "ledger.meta")
	lose := func() {
		t.Helper()
		if err := errors.Join(j.Close(), os.Remove(marker)); err != nil {
			t.Fatal(err)
		}
		j = openJournal(t, dir)
	}
	if err := onLedgerStart(j)(); err != nil {
		t.Fatal(err)
	}
	lose()
	if err := onLedger(spendCut)(j); err != nil {
		t.Fatalf("a spend in a ledger that lost its marker and held no mark: %v", err)
	}
	lose()
	if l, err := j.Ledger(); !errors.Is(err, holdjournal.ErrNotAJournal) || l != nil {
		t.Errorf("a ledger with a mark and no marker opened as %v, %v; want ErrNotAJournal", l, err)
	}
	if _, err := j.InspectLedger(); !errors.Is(err, holdjournal.ErrNotAJournal) {
		t.Errorf("inspecting it: %v, want ErrNotAJournal", err)
	}
	if stands(t, dir, filepath.Join(ledgerSub, "ledger.meta")) {
		t.Error("the refused open wrote the marker back")
	}
}
