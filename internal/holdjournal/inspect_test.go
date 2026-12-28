package holdjournal_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// treeOf is every file under dir with its bytes, mode and times, so two of one
// directory differ where anything in it was written.
func treeOf(t *testing.T, dir string) string {
	t.Helper()
	var out strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(&out, path, info.Mode(), info.Size(), info.ModTime().UnixNano())
		if d.Type().IsRegular() {
			raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary directory
			fmt.Fprintf(&out, "%q %v\n", raw, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// tornJournal is a journal directory holding one held entry, one of another
// project and four torn ones, whose file names it returns sorted.
func tornJournal(t *testing.T) (dir string, torn []string) {
	t.Helper()
	dir = newDir(t)
	j := openJournal(t, dir)
	record(t, j, "req-held")
	foreign := heldEntry("req-foreign")
	foreign.IDs.ProjectID = "proj-9"
	if err := j.Record(context.Background(), foreign); err != nil {
		t.Fatal(err)
	}
	for _, req := range []string{"req-a", "req-b", "req-c", "req-d"} {
		record(t, j, req)
		path := entryFileOf(t, dir, req)
		raw := readFile(t, path)
		writeFile(t, path, raw[:len(raw)-1])
		torn = append(torn, filepath.Base(path))
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(torn)
	return dir, torn
}

// TestAnInspectionNamesTheFirstUnreadableEntriesAndCountsTheRest: four entries
// that cannot be read, beside one held and one of another project that can. All
// four are counted, the first three by name are named with their cause, and
// nothing in the directory is written. With the four gone the count is zero.
func TestAnInspectionNamesTheFirstUnreadableEntriesAndCountsTheRest(t *testing.T) {
	dir, torn := tornJournal(t)
	reader, err := holdjournal.OpenReadOnly(dir, holdjournal.WithOwner("tenant-3", "proj-2"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = reader.Close() }()
	before := treeOf(t, dir)
	for i, e := range expectUnreadable(t, reader, 4, 3) {
		if e.Name != torn[i] || e.Kind != holdjournal.UnreadableDamaged || !errors.Is(e.Cause, holdjournal.ErrTruncated) {
			t.Errorf("named %d is %+v, want %s damaged, truncated", i, e, torn[i])
		}
	}
	if after := treeOf(t, dir); after != before {
		t.Errorf("the inspection changed the directory:\n%s\nthen\n%s", before, after)
	}
	removeAll(t, dir, torn...)
	expectUnreadable(t, reader, 0, 0)
}

// expectUnreadable holds j to total unreadable entries in a complete
// inspection, and returns the named ones, which are to be as many as named.
func expectUnreadable(t *testing.T, j *holdjournal.Journal, total, named int) []holdjournal.UnreadableEntry {
	t.Helper()
	got, err := j.InspectUnreadable(context.Background())
	if err != nil || got.Total != total || !got.Complete || len(got.Named) != named {
		t.Fatalf("InspectUnreadable = %+v, %v; want %d, %d of them named, complete", got, err, total, named)
	}
	return got.Named
}

// TestAnInspectionReadsNoMoreThanTheJournalsBound: at the bound every entry is
// read; one past it the last is not, and the inspection says so rather than
// report the unread one as readable.
func TestAnInspectionReadsNoMoreThanTheJournalsBound(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	for _, req := range []string{"req-a", "req-b", "req-c"} {
		record(t, j, req)
	}
	last := entryFileOf(t, dir, "req-c")
	writeFile(t, last, []byte("not an entry"))
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	for bound, want := range map[int]holdjournal.Unreadable{3: {Total: 1, Complete: true}, 2: {Total: 0, Complete: false}} {
		reader, err := holdjournal.OpenReadOnly(dir, holdjournal.WithMaxEntries(bound))
		if err != nil {
			t.Fatal(err)
		}
		got, err := reader.InspectUnreadable(context.Background())
		if err != nil || got.Total != want.Total || got.Complete != want.Complete {
			t.Errorf("under a bound of %d: %+v, %v; want total %d, complete %t", bound, got, err, want.Total, want.Complete)
		}
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// TestAnInspectionThatCannotRunSaysSo: a name that is not the journal's, a
// context already done and a closed journal are errors, never no unreadable
// entries.
func TestAnInspectionThatCannotRunSaysSo(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	done, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := j.InspectUnreadable(done); !errors.Is(err, context.Canceled) {
		t.Errorf("under a context that is done: %v, want context.Canceled", err)
	}
	stray := filepath.Join(dir, "stray.json")
	writeFile(t, stray, []byte("{}"))
	if _, err := j.InspectUnreadable(context.Background()); !errors.Is(err, holdjournal.ErrForeignFile) {
		t.Errorf("beside a foreign name: %v, want ErrForeignFile", err)
	}
	if err := errors.Join(os.Remove(stray), j.Close()); err != nil {
		t.Fatal(err)
	}
	if _, err := j.InspectUnreadable(context.Background()); !errors.Is(err, holdjournal.ErrClosed) {
		t.Errorf("on a closed journal: %v, want ErrClosed", err)
	}
}
