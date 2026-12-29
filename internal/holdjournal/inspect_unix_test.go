//go:build unix

package holdjournal_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// framedEntry frames body as an entry is on disk: a mark's frame with an
// entry's first eight bytes.
func framedEntry(body string) []byte {
	return append([]byte("HOLDJRNL"), framedMark(body)[8:]...)
}

// TestAnInspectionSortsEachCauseByWhatEndsIt: one entry spoiled in each way,
// alone in its journal, reads as the kind an operator acts on.
func TestAnInspectionSortsEachCauseByWhatEndsIt(t *testing.T) {
	in := func(change func(body string) string) func(t *testing.T, path string) {
		return func(t *testing.T, path string) {
			t.Helper()
			body := string(readFile(t, path)[16:])
			changed := change(body)
			if changed == body {
				t.Fatal("the case changes nothing")
			}
			writeFile(t, path, framedEntry(changed))
		}
	}
	swap := func(old, with string) func(string) string {
		return func(body string) string { return strings.Replace(body, old, with, 1) }
	}
	mode := func(m fs.FileMode) func(t *testing.T, path string) {
		return func(t *testing.T, path string) {
			t.Helper()
			if err := os.Chmod(path, m); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		spoil func(t *testing.T, path string)
		kind  holdjournal.UnreadableKind
		want  error
	}{
		"group-writable":                 {mode(0o620), holdjournal.UnreadableAccess, holdjournal.ErrForeignFile},
		"another major":                  {in(swap(`"schema_version":"1.1"`, `"schema_version":"2.0"`)), holdjournal.UnreadableNewer, holdjournal.ErrSchemaVersion},
		"a later member":                 {in(swap(`{`, `{"later":1,`)), holdjournal.UnreadableNewer, holdjournal.ErrUnknownField},
		"a later member of the approval": {in(swap(`"approvalId"`, `"later":1,"approvalId"`)), holdjournal.UnreadableNewer, holdjournal.ErrUnknownField},
		"a later state's name":           {in(swap(`"APPROVAL_STATE_PENDING"`, `"APPROVAL_STATE_LATER"`)), holdjournal.UnreadableNewer, holdjournal.ErrUnknownField},
		"a later state's number":         {in(swap(`"APPROVAL_STATE_PENDING"`, `99`)), holdjournal.UnreadableNewer, holdjournal.ErrUnknownField},
		"a cut body":                     {in(func(b string) string { return b[:len(b)-1] }), holdjournal.UnreadableDamaged, holdjournal.ErrMalformed},
		"an approval of another type":    {in(swap(`"approvalId":"appr-req-1"`, `"approvalId":7`)), holdjournal.UnreadableDamaged, holdjournal.ErrMalformed},
		"a later member beside a type it cannot hold": {
			in(swap(`"approvalId":"appr-req-1"`, `"later":1,"approvalId":7`)), holdjournal.UnreadableDamaged, holdjournal.ErrMalformed,
		},
		"past the bound":   {in(func(b string) string { return b + strings.Repeat(" ", holdjournal.DefaultMaxEntryBytes) }), holdjournal.UnreadableTooLarge, holdjournal.ErrEntryTooLarge},
		"another request":  {in(func(b string) string { return strings.ReplaceAll(b, "req-1", "req-2") }), holdjournal.UnreadableDamaged, holdjournal.ErrNameMismatch},
		"no state it has":  {in(swap(`"state":"held"`, `"state":"lost"`)), holdjournal.UnreadableDamaged, holdjournal.ErrMalformed},
		"a number for one": {in(swap(`"state":"held"`, `"state":1`)), holdjournal.UnreadableDamaged, holdjournal.ErrFieldType},
		"no binding":       {in(swap(`"binding":"bind-req-1"`, `"binding":""`)), holdjournal.UnreadableDamaged, holdjournal.ErrEntry},
		"a changed byte": {func(t *testing.T, path string) {
			t.Helper()
			writeFile(t, path, bytes.Replace(readFile(t, path), []byte("held"), []byte("hold"), 1))
		}, holdjournal.UnreadableDamaged, holdjournal.ErrCorrupt},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newDir(t)
			j := openJournal(t, dir)
			record(t, j, "req-1")
			c.spoil(t, entryFileOf(t, dir, "req-1"))
			expectOneUnreadable(t, j, c.kind, c.want)
		})
	}
	t.Run("a mode nobody reads", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("the superuser reads a file whatever its mode")
		}
		dir := newDir(t)
		j := openJournal(t, dir)
		record(t, j, "req-1")
		mode(0)(t, filepath.Join(dir, entryFiles(t, dir)[0]))
		expectOneUnreadable(t, j, holdjournal.UnreadableAccess, fs.ErrPermission)
	})
	t.Run("another account's", func(t *testing.T) {
		j := openJournal(t, newDir(t))
		record(t, j, "req-1")
		defer holdjournal.SetOwnerWanted(func(info fs.FileInfo) int {
			if info.IsDir() {
				return os.Geteuid()
			}
			return os.Geteuid() + 1
		})()
		expectOneUnreadable(t, j, holdjournal.UnreadableAccess, holdjournal.ErrOwner)
	})
}

func expectOneUnreadable(t *testing.T, j *holdjournal.Journal, kind holdjournal.UnreadableKind, want error) {
	t.Helper()
	got, err := j.InspectUnreadable(context.Background())
	if err != nil || got.Total != 1 || len(got.Named) != 1 {
		t.Fatalf("InspectUnreadable = %+v, %v; want one entry named", got, err)
	}
	if e := got.Named[0]; e.Kind != kind || !errors.Is(e.Cause, want) {
		t.Errorf("the entry is of kind %d, %v; want %d, %v", e.Kind, e.Cause, kind, want)
	}
}

// TestAnInspectionPassesAnEntryForgottenAsItRead: a running plane forgets an
// entry between the listing and its read. That entry is gone, not unreadable;
// one torn in the same gap is still counted.
func TestAnInspectionPassesAnEntryForgottenAsItRead(t *testing.T) {
	for name, c := range map[string]struct {
		change func(path string) error
		total  int
	}{
		"forgotten": {os.Remove, 0},
		"torn":      {func(path string) error { return os.Truncate(path, 20) }, 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newDir(t)
			j := openJournal(t, dir)
			record(t, j, "req-a")
			record(t, j, "req-b")
			first, second := filepath.Base(entryFileOf(t, dir, "req-a")), entryFileOf(t, dir, "req-b")
			changed := false
			defer holdjournal.SetOwnerWanted(func(info fs.FileInfo) int {
				if info.Name() == first && !changed {
					changed = true
					if err := c.change(second); err != nil {
						t.Error(err)
					}
				}
				return os.Geteuid()
			})()
			got, err := j.InspectUnreadable(context.Background())
			if err != nil || got.Total != c.total || !got.Complete || !changed {
				t.Errorf("InspectUnreadable = %+v, %v, changed %t; want %d unreadable, complete", got, err, changed, c.total)
			}
		})
	}
}
