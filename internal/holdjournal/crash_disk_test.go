package holdjournal_test

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// disk watches the journal's writes to stop one between two operations, and
// knows what a power loss may leave of them: each name of a directory as it
// stood at that directory's last sync or after any operation since, in every
// combination with the others, and each file with the bytes of its last sync
// or those it holds now.
//
// Not modelled: a file sync or a directory sync that answers and forced
// nothing, a file whose unsynced bytes were kept in part, and a name or a
// byte lost that a sync had forced to disk.
type disk struct {
	dir string
	// stop is how many operations of the armed write run before the process
	// is killed; a write with no more than that many returns.
	stop  int
	armed bool
	took  []string
	// failAt is which operation of an armed write the disk refuses, counted
	// from one; zero refuses none.
	failAt int
	// landed is what that operation answers though it was done; nil leaves it
	// undone.
	landed error
	// over is set once the power went: what a restart writes is not watched.
	over  bool
	files []*watched
	// seen is every listing of the journal's directory, under "", and of the
	// ledger's since its last sync, that sync's own first.
	seen map[string][]listing
}

// watched is one file's bytes, as last synced and as they are.
type watched struct {
	info        fs.FileInfo
	synced, now []byte
}

// listing is a directory's names at one moment; a directory's own is nil.
type listing map[string]*watched

// onDisk is the files a crash leaves, by path under the journal's directory. A
// directory's path ends in a slash.
type onDisk map[string][]byte

const ledgerSub = "ledger"

var errRefused = errors.New("the disk refused the operation")

// watchDisk watches the writes under dir, which it takes as wholly on disk.
func watchDisk(t *testing.T, dir string) *disk {
	t.Helper()
	d := &disk{dir: dir}
	d.settle(t)
	t.Cleanup(holdjournal.SetStep(func(in, op, name string, do func() error) error {
		return d.run(t, in, op, name, do)
	}))
	return d
}

// settle takes what both directories hold now as forced to disk.
func (d *disk) settle(t *testing.T) {
	d.seen = map[string][]listing{}
	for _, sub := range []string{"", ledgerSub} {
		l := d.list(t, sub)
		for _, f := range l {
			if f != nil {
				f.synced = f.now
			}
		}
		d.seen[sub] = []listing{l}
	}
}

// run takes one operation of a write. A killed process runs none of the code
// after it, so the goroutine ends here: only its deferred calls run, and those
// release locks and write nothing.
func (d *disk) run(t *testing.T, in, op, name string, do func() error) error {
	if d.over {
		if op == "sync" || op == "sync the directory" {
			return nil
		}
		return do()
	}
	sub := ""
	if filepath.Base(in) == ledgerSub {
		sub = ledgerSub
	}
	path := filepath.Join(d.dir, sub, name)
	if op == "write" {
		// The file was just made, and its inode may be one a removed file had.
		d.watch(t, path)
	}
	if d.armed {
		if len(d.took) == d.stop {
			runtime.Goexit()
		}
		d.took = append(d.took, op)
		if len(d.took) == d.failAt {
			if d.landed == nil {
				return errRefused
			}
			if err := do(); err != nil {
				return err
			}
			d.done(t, sub, op, path)
			return d.landed
		}
	}
	if err := do(); err != nil {
		return err
	}
	d.done(t, sub, op, path)
	return nil
}

// done notes what an operation on path, under sub, left.
func (d *disk) done(t *testing.T, sub, op, path string) {
	switch op {
	case "write", "sync":
		f := d.fileOf(t, path)
		f.now = readFile(t, path)
		if op == "sync" {
			f.synced = f.now
		}
	case "sync the directory":
		d.seen[sub] = nil
	}
	d.seen[sub] = append(d.seen[sub], d.list(t, sub))
}

// watch notes the file at path, with nothing of it synced.
func (d *disk) watch(t *testing.T, path string) *watched {
	info, err := os.Lstat(path)
	if err != nil {
		t.Errorf("the file to watch: %v", err)
	}
	f := &watched{info: info, now: readFile(t, path)}
	d.files = append(d.files, f)
	return f
}

// fileOf is the newest note of the file at path.
func (d *disk) fileOf(t *testing.T, path string) *watched {
	info, err := os.Lstat(path)
	if err != nil {
		t.Errorf("a watched file: %v", err)
	}
	for _, f := range slices.Backward(d.files) {
		if os.SameFile(f.info, info) {
			return f
		}
	}
	return d.watch(t, path)
}

func (d *disk) list(t *testing.T, sub string) listing {
	out := listing{}
	for _, e := range entriesIn(t, filepath.Join(d.dir, sub)) {
		if e.IsDir() {
			out[e.Name()] = nil
			continue
		}
		out[e.Name()] = d.fileOf(t, filepath.Join(d.dir, sub, e.Name()))
	}
	return out
}

// entriesIn lists dir, and nothing where there is no such directory.
func entriesIn(t *testing.T, dir string) []os.DirEntry {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("listing a directory: %v", err)
	}
	return entries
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

// killed is what a process killed now leaves: everything it did.
func (d *disk) killed(t *testing.T) onDisk {
	t.Helper()
	left := onDisk{}
	for _, sub := range []string{"", ledgerSub} {
		for name, f := range d.list(t, sub) {
			maps.Copy(left, leftAs(filepath.Join(sub, name), f, false))
		}
	}
	return left
}

// losses is everything a power loss now may leave. It ends the watch.
func (d *disk) losses(t *testing.T) []onDisk {
	t.Helper()
	d.over = true
	inner := combined(ledgerSub, append(d.seen[ledgerSub], d.list(t, ledgerSub)))
	var all []onDisk
	for _, left := range combined("", append(d.seen[""], d.list(t, ""))) {
		if _, kept := left[ledgerSub+"/"]; !kept {
			all = append(all, left)
			continue
		}
		for _, in := range inner {
			with := maps.Clone(left)
			maps.Copy(with, in)
			all = append(all, with)
		}
	}
	return all
}

// combined is every combination of the states each name under sub had in one
// of seen.
func combined(sub string, seen []listing) []onDisk {
	var names []string
	for _, l := range seen {
		names = slices.AppendSeq(names, maps.Keys(l))
	}
	slices.Sort(names)
	all := []onDisk{{}}
	for _, name := range slices.Compact(names) {
		var states []onDisk
		add := func(s onDisk) {
			if !slices.ContainsFunc(states, func(o onDisk) bool { return maps.EqualFunc(o, s, bytes.Equal) }) {
				states = append(states, s)
			}
		}
		for _, l := range seen {
			f, there := l[name]
			if !there {
				add(onDisk{})
				continue
			}
			add(leftAs(filepath.Join(sub, name), f, true))
			add(leftAs(filepath.Join(sub, name), f, false))
		}
		var next []onDisk
		for _, left := range all {
			for _, s := range states {
				with := maps.Clone(left)
				maps.Copy(with, s)
				next = append(next, with)
			}
		}
		all = next
	}
	return all
}

// leftAs is f standing at path with its synced bytes or those it holds now.
func leftAs(path string, f *watched, synced bool) onDisk {
	switch {
	case f == nil:
		return onDisk{path + "/": nil}
	case synced:
		return onDisk{path: f.synced}
	}
	return onDisk{path: f.now}
}

// lay writes left into a directory of its own, which a restart then opens.
func (left onDisk) lay(t *testing.T) string {
	t.Helper()
	dir := newDir(t)
	if _, made := left[ledgerSub+"/"]; made {
		if err := os.Mkdir(filepath.Join(dir, ledgerSub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for path, body := range left {
		if path != ledgerSub+"/" {
			writeFile(t, filepath.Join(dir, path), body)
		}
	}
	return dir
}
