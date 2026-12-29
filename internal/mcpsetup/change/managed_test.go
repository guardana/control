package change_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// managedAt is where the administrator's one known file of system stands under
// root.
func managedAt(t testing.TB, root, system string) string {
	t.Helper()
	table, _ := clients.Find(clients.ProjectMCPJSON)
	paths := table.ManagedPaths(system)
	if len(paths) != 1 {
		t.Fatalf("%d paths on %s", len(paths), system)
	}
	return filepath.Join(root, paths[0])
}

// TestAnAdministratorsFileIsLookedForAndNeverRead: only a path that was looked
// at and holds nothing is an absent file, whatever stands there otherwise.
func TestAnAdministratorsFileIsLookedForAndNeverRead(t *testing.T) {
	put := func(lay func(path string) error) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := lay(path); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]struct {
		lay  func(*testing.T, string)
		want change.Managed
	}{
		"nothing":                {func(*testing.T, string) {}, "absent"},
		"an empty directory":     {put(func(string) error { return nil }), "absent"},
		"a file":                 {put(func(p string) error { return os.WriteFile(p, nil, 0o600) }), "present"},
		"a file nobody may read": {put(func(p string) error { return os.WriteFile(p, []byte(marker), 0) }), "present"},
		"a directory":            {put(func(p string) error { return os.Mkdir(p, 0o700) }), "present"},
		"a link to nothing":      {put(func(p string) error { return os.Symlink(filepath.Join(t.TempDir(), "gone"), p) }), "present"},
		"a file for its directory": {func(t *testing.T, path string) {
			write(t, filepath.Dir(path), "")
		}, "not-looked-for"},
	} {
		for _, system := range []string{"linux", "darwin"} {
			root := t.TempDir()
			c.lay(t, managedAt(t, root, system))
			if got := change.ManagedUnder(root, system); got != c.want {
				t.Errorf("%s on %s: %s, want %s", name, system, got, c.want)
			}
		}
	}
}

func TestADirectoryThatCannotBeSearchedHidesNothing(t *testing.T) {
	if !files.PermissionBits || os.Geteuid() == 0 {
		t.Skip("no permission bits hold here")
	}
	root := t.TempDir()
	path := managedAt(t, root, "linux")
	write(t, path, "{}")
	chmod(t, filepath.Dir(path), 0)
	t.Cleanup(func() { chmod(t, filepath.Dir(path), 0o700) })
	if got := change.ManagedUnder(root, "linux"); got != change.ManagedNotLookedFor {
		t.Errorf("%s, want not-looked-for", got)
	}
}

// TestASystemWithNoKnownPathIsNotLookedAt: no path is not an absent file.
func TestASystemWithNoKnownPathIsNotLookedAt(t *testing.T) {
	for _, system := range []string{"freebsd", ""} {
		if got := change.ManagedUnder(t.TempDir(), system); got != change.ManagedNotLookedFor {
			t.Errorf("%q: %s, want not-looked-for", system, got)
		}
	}
}

// TestManagedFileLooksOnThisSystem goes through the exported function: a plan
// built with what it says is applicable, and is not once the file is there.
func TestManagedFileLooksOnThisSystem(t *testing.T) {
	if !slices.Contains([]string{"linux", "darwin"}, change.System) {
		t.Skipf("the paths of %s do not stand under another root", change.System)
	}
	root := t.TempDir()
	change.SetManagedRoot(t, root)
	s := newSetup(t, file)
	o := s.options(t, plane(t))
	o.Managed = change.ManagedFile()
	p := build(t, o)
	if !p.Applicable || !slices.Contains(p.Notes, change.NoteManagedSettings) {
		t.Errorf("applicable %v with %+v and notes %v", p.Applicable, p.Shadow, p.Notes)
	}
	write(t, managedAt(t, root, change.System), "{}")
	o.Managed = change.ManagedFile()
	p = build(t, o)
	if p.Applicable || !slices.Equal(p.Shadow.Because, []change.Reason{"managed-file"}) || slices.Contains(p.Notes, change.NoteManagedSettings) {
		t.Errorf("applicable %v with %+v and notes %v", p.Applicable, p.Shadow, p.Notes)
	}
	readsBack(t, p)
}
