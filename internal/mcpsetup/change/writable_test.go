//go:build unix

package change_test

import (
	"io/fs"
	"path/filepath"
	"slices"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestWhoMayWriteTheProjectsDirectory by its permission bits, and not known of
// one that is not there.
func TestWhoMayWriteTheProjectsDirectory(t *testing.T) {
	s := newSetup(t, file)
	o := s.options(t, plane(t))
	noted := func(want ...change.Note) {
		t.Helper()
		got := slices.DeleteFunc(slices.Clone(build(t, o).Notes), func(n change.Note) bool {
			return n != change.NoteProjectShared && n != change.NoteProjectNotJudged
		})
		if !slices.Equal(got, want) {
			t.Errorf("written by %q: notes %q, want %q", o.WritableBy, got, want)
		}
	}
	for mode, want := range map[fs.FileMode]change.Writable{
		0o700: "owner-alone", 0o755: "owner-alone", 0o705: "owner-alone",
		0o720: "group-or-others", 0o702: "group-or-others", 0o777: "group-or-others", 0o777 | fs.ModeSticky: "group-or-others",
	} {
		chmod(t, s.project, mode)
		if got := change.ProjectWritable(s.project); got != want {
			t.Errorf("mode %v: %q, want %q", mode, got, want)
		}
	}
	chmod(t, s.project, 0o700)
	noted()
	o.WritableBy = change.WritableByOthers
	noted(change.NoteProjectShared)
	o.WritableBy = change.ProjectWritable(filepath.Join(s.project, "gone"))
	noted(change.NoteProjectNotJudged)
	o.WritableBy = ""
	noted(change.NoteProjectNotJudged)
}
