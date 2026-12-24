package holdjournal_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// disk watches the journal's writes to stop one between two operations, and
// keeps what a power loss would leave: the names each directory held at its
// last sync, and the bytes each file held at its own.
type disk struct {
	dir string
	// stop is how many operations of the armed write run before the process
	// is killed; a write with no more than that many returns.
	stop  int
	armed bool
	took  []string
	// fail is the operation an armed write is refused, or empty.
	fail string
	// over is set once the power went: what a restart writes is not watched.
	over  bool
	files []syncedFile
	names map[string][]fs.FileInfo
}

// syncedFile is a file and what a power loss leaves of its bytes.
type syncedFile struct {
	info fs.FileInfo
	body []byte
}

var errRefused = errors.New("the disk refused the operation")

func watchDisk(t *testing.T, dir string) *disk {
	t.Helper()
	d := &disk{dir: dir, names: map[string][]fs.FileInfo{}}
	t.Cleanup(holdjournal.SetStep(func(in, op, name string, do func() error) error {
		return d.run(t, in, op, name, do)
	}))
	return d
}

// run takes one operation of a write. A killed process runs none of the code
// after it, so the goroutine ends here: only its deferred calls run, and those
// release locks and write nothing.
func (d *disk) run(t *testing.T, in, op, name string, do func() error) error {
	if d.over {
		return do()
	}
	if d.armed {
		if len(d.took) == d.stop {
			runtime.Goexit()
		}
		d.took = append(d.took, op)
		if op == d.fail {
			return errRefused
		}
	}
	if err := do(); err != nil {
		return err
	}
	sub := ""
	if filepath.Base(in) == "ledger" {
		sub = "ledger"
	}
	switch op {
	case "write", "sync":
		d.wrote(t, filepath.Join(d.dir, sub, name), op == "sync")
	case "sync the directory":
		d.names[sub] = listed(t, filepath.Join(d.dir, sub))
	}
	return nil
}

// wrote notes the file at path, whose bytes a power loss keeps only once
// synced. The newest note of a file is the one that counts.
func (d *disk) wrote(t *testing.T, path string, synced bool) {
	info, err := os.Lstat(path)
	if err != nil {
		t.Errorf("the file just written: %v", err)
		return
	}
	f := syncedFile{info: info}
	if synced {
		if f.body, err = os.ReadFile(path); err != nil { //nolint:gosec // G304: a file under this test's own directory
			t.Errorf("the file just synced: %v", err)
		}
	}
	d.files = append(d.files, f)
}

func listed(t *testing.T, dir string) []fs.FileInfo {
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Errorf("listing the directory just synced: %v", err)
	}
	var out []fs.FileInfo
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Errorf("reading a listed file: %v", err)
			continue
		}
		out = append(out, info)
	}
	return out
}

// kill runs write until stop operations are done and reports whether write
// returned, and with what. A write killed there returns nothing.
func (d *disk) kill(stop int, write func() error) (returned bool, err error) {
	d.stop, d.armed, d.took = stop, true, nil
	done := make(chan struct{})
	go func() {
		defer close(done)
		err = write()
		returned = true
	}()
	<-done
	d.armed = false
	return returned, err
}

// afterPowerLoss is a directory holding what a power loss now would leave. It
// ends the watch.
func (d *disk) afterPowerLoss(t *testing.T) string {
	t.Helper()
	d.over = true
	dir := newDir(t)
	for _, info := range d.names[""] {
		if info.IsDir() {
			sub := filepath.Join(dir, info.Name())
			if err := os.Mkdir(sub, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, inner := range d.names[info.Name()] {
				writeFile(t, filepath.Join(sub, inner.Name()), d.bytesOf(inner))
			}
			continue
		}
		writeFile(t, filepath.Join(dir, info.Name()), d.bytesOf(info))
	}
	return dir
}

func (d *disk) bytesOf(info fs.FileInfo) []byte {
	for _, f := range slices.Backward(d.files) {
		if os.SameFile(f.info, info) {
			return f.body
		}
	}
	return nil
}

// restarted opens the journal and its ledger in dir as a plane coming back
// does, after a read-only pass as doctor's, and holds that no unfinished write
// is left in either directory.
func restarted(t *testing.T, dir string) (*holdjournal.Journal, *holdjournal.Ledger) {
	t.Helper()
	ro, err := holdjournal.OpenReadOnly(dir)
	if err != nil {
		t.Fatalf("inspecting what the cut left: %v", err)
	}
	if _, err := ro.InspectLedger(); err != nil {
		t.Errorf("inspecting the ledger the cut left: %v", err)
	}
	if err := ro.Close(); err != nil {
		t.Fatal(err)
	}
	j, l := openLedger(t, dir)
	for _, sub := range []string{"", "ledger"} {
		for _, info := range listed(t, filepath.Join(dir, sub)) {
			if strings.HasSuffix(info.Name(), ".part") {
				t.Errorf("the restart left the unfinished write %s", filepath.Join(sub, info.Name()))
			}
		}
	}
	return j, l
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

func spendCut(l *holdjournal.Ledger) error {
	return l.Spend(context.Background(), ledgerBinding, cutRequest, "appr-cut", "duty-officer", base())
}

// cutWrite is one write of the journal or the ledger, the operations it takes
// in order, and what a restart finds after each: element n of killed and lost
// is what stands once n of them were done, after a kill and after a power
// loss.
type cutWrite struct {
	name         string
	before       func(t *testing.T, j *holdjournal.Journal)
	write        func(j *holdjournal.Journal) error
	ops          []string
	after        func(t *testing.T, dir string) string
	killed, lost []string
}

var (
	createOps  = []string{"write", "sync", "link", "unlink", "sync the directory"}
	replaceOps = []string{"write", "sync", "rename", "sync the directory"}
)

// withLedger is the state every write but the ledger's own start is cut in: a
// plane that opened its ledger and then held the call.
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

func onLedger(call func(l *holdjournal.Ledger) error) func(j *holdjournal.Journal) error {
	return func(j *holdjournal.Journal) error {
		l, err := j.Ledger()
		if err != nil {
			return err
		}
		return call(l)
	}
}

func cutWrites() []cutWrite {
	ctx := context.Background()
	return []cutWrite{
		{
			name:   "Record",
			before: func(*testing.T, *holdjournal.Journal) {},
			write:  func(j *holdjournal.Journal) error { return j.Record(ctx, heldEntry(cutRequest)) },
			ops:    createOps, after: entryAfter,
			killed: []string{"none", "none", "none", "held", "held", "held"},
			lost:   []string{"none", "none", "none", "none", "none", "held"},
		},
		{
			name:   "Mark",
			before: withLedger(),
			write:  func(j *holdjournal.Journal) error { return j.Mark(ctx, cutRequest, holdjournal.StateResuming) },
			ops:    replaceOps, after: entryAfter,
			killed: []string{"held", "held", "held", "interrupted", "interrupted"},
			lost:   []string{"held", "held", "held", "held", "interrupted"},
		},
		{
			name:   "Forget",
			before: withLedger(holdjournal.StateResuming),
			write:  func(j *holdjournal.Journal) error { return j.Forget(ctx, cutRequest) },
			ops:    []string{"unlink", "sync the directory"}, after: entryAfter,
			killed: []string{"interrupted", "none", "none"},
			lost:   []string{"interrupted", "interrupted", "none"},
		},
		{
			name:   "Spend",
			before: withLedger(),
			write:  onLedger(spendCut),
			ops:    createOps, after: markAfter,
			killed: []string{"unspent", "unspent", "unspent", "spent", "spent", "spent"},
			lost:   []string{"unspent", "unspent", "unspent", "unspent", "unspent", "spent"},
		},
		{
			name:   "Settle",
			before: withLedger(),
			write: onLedger(func(l *holdjournal.Ledger) error {
				return l.Settle(ctx, ledgerBinding, cutRequest, "appr-cut", base())
			}),
			ops: createOps, after: markAfter,
			killed: []string{"unspent", "unspent", "unspent", "given up", "given up", "given up"},
			lost:   []string{"unspent", "unspent", "unspent", "unspent", "unspent", "given up"},
		},
		{
			// Before the first operation the ledger's directory is made and
			// holds nothing.
			name:   "the ledger's start",
			before: func(*testing.T, *holdjournal.Journal) {},
			write:  onLedger(func(*holdjournal.Ledger) error { return nil }),
			ops:    append([]string{"sync the directory"}, createOps...), after: markAfter,
			killed: slices.Repeat([]string{"unspent"}, len(createOps)+2),
			lost:   slices.Repeat([]string{"unspent"}, len(createOps)+2),
		},
	}
}

// TestAWriteCutAtAnyStepLeavesTheStateBeforeItOrAfterIt: each write is killed
// after each of its operations, none and all included, and a plane comes back
// over what the kill left and over what a power loss would have. A write that
// returned stands after both; one that did not stands whole or not at all.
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
	dir := newDir(t)
	d := watchDisk(t, dir)
	j := openJournal(t, dir)
	c.before(t, j)
	returned, err := d.kill(n, func() error { return c.write(j) })
	if err != nil || returned != (n == len(c.ops)) || !slices.Equal(d.took, c.ops[:n]) {
		t.Fatalf("the write took %q, returned %t with %v; want it cut after %q", d.took, returned, err, c.ops[:n])
	}
	lost := d.afterPowerLoss(t)
	// The kernel drops a killed process's lock; a close writes nothing.
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	if got := c.after(t, dir); got != c.killed[n] {
		t.Errorf("after a kill the restart finds %s, want %s", got, c.killed[n])
	}
	if got := c.after(t, lost); got != c.lost[n] {
		t.Errorf("after a power loss the restart finds %s, want %s", got, c.lost[n])
	}
}

// TestAFailedCreateSaysWhetherItsFileMayStand: a create the disk refuses at
// each operation. One refused up to the link filed nothing and can be made
// again. One refused after it answers ErrMaybeRecorded, never a success, and
// its file stands: the entry is held for a later plane to close, and the
// approval reads spent or given up, at once and after a restart.
func TestAFailedCreateSaysWhetherItsFileMayStand(t *testing.T) {
	for _, c := range cutWrites() {
		if c.name != "Record" && c.name != "Spend" && c.name != "Settle" {
			continue
		}
		for n, op := range c.ops {
			t.Run(c.name+" refused at "+op, func(t *testing.T) { c.refusedAt(t, op, n > slices.Index(c.ops, "link")) })
		}
	}
}

func (c cutWrite) refusedAt(t *testing.T, op string, stands bool) {
	dir := newDir(t)
	d := watchDisk(t, dir)
	j := openJournal(t, dir)
	c.before(t, j)
	d.fail = op
	returned, err := d.kill(len(c.ops), func() error { return c.write(j) })
	if !returned || !errors.Is(err, errRefused) || errors.Is(err, holdjournal.ErrMaybeRecorded) != stands {
		t.Fatalf("the write returned %t with %v; want the disk's refusal, ErrMaybeRecorded %t", returned, err, stands)
	}
	if c.name == "Spend" && stands {
		if err := c.write(j); !errors.Is(err, holdjournal.ErrSpent) {
			t.Errorf("the spend again on the same handle: %v, want ErrSpent", err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	want := c.killed[0]
	if stands {
		want = c.killed[len(c.ops)]
	}
	if got := c.after(t, dir); got != want {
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
	j := openJournal(t, dir)
	withLedger()(t, j)
	if returned, _ := d.kill(3, func() error { return onLedger(spendCut)(j) }); returned {
		t.Fatal("the spend returned; the case needs it killed after the link")
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	_, l := restarted(t, dir)
	for range 2 {
		if err := spendCut(l); !errors.Is(err, holdjournal.ErrSpent) {
			t.Fatalf("the retry's spend: %v, want ErrSpent", err)
		}
	}
	if err := l.Settle(context.Background(), ledgerBinding, cutRequest, "appr-cut", base()); !errors.Is(err, holdjournal.ErrSpent) {
		t.Errorf("giving the approval up after the cut: %v, want ErrSpent", err)
	}
	if got := ledgerFiles(t, dir); len(got) != 2 {
		t.Errorf("the ledger holds %v, want its marker and the one mark", got)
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
			if got := markAfter(t, d.afterPowerLoss(t)); got != "spent" {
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

// TestALedgerWhoseDirectoryIsNotDurableIsNotOpened: the sync that makes the
// ledger's directory durable is refused. No handle is given out and nothing
// is spent; the next call syncs again, and a spend through it survives a power
// loss.
func TestALedgerWhoseDirectoryIsNotDurableIsNotOpened(t *testing.T) {
	dir := newDir(t)
	d := watchDisk(t, dir)
	j := openJournal(t, dir)
	d.fail = "sync the directory"
	var l *holdjournal.Ledger
	_, err := d.kill(len(createOps)+1, func() (err error) {
		l, err = j.Ledger()
		return err
	})
	if !errors.Is(err, errRefused) || l != nil {
		t.Fatalf("Ledger with its directory not durable = %v, %v; want no handle and the disk's refusal", l, err)
	}
	if err := spendCut(l); !errors.Is(err, holdjournal.ErrClosed) {
		t.Errorf("a spend with no ledger: %v, want ErrClosed", err)
	}
	if got := ledgerFiles(t, dir); len(got) != 0 {
		t.Errorf("the refused start wrote %v in the ledger", got)
	}
	if err := onLedger(spendCut)(j); err != nil {
		t.Fatalf("a spend once the disk takes the sync: %v", err)
	}
	if got := markAfter(t, d.afterPowerLoss(t)); got != "spent" {
		t.Errorf("after a power loss the approval reads %s, want spent", got)
	}
}
