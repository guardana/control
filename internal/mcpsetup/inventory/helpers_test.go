package inventory_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// system is the one every test here looks at: each file of the table has a
// path on it, with slashes on every platform the tests run on.
const system = "linux"

// kinds is every file of the table, in the order they are listed in.
var kinds = []clients.Kind{
	clients.ProjectMCPJSON, clients.ProjectDirMCPJSON,
	clients.HomeStateJSON, clients.HomeDirMCPJSON, clients.DesktopAppJSON,
}

// notMoved is an environment in which no variable is set.
func notMoved(string) (string, bool) { return "", false }

// dirs is an empty project and an empty home directory, by paths no link is in.
func dirs(t testing.TB) (project, home string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	project, home = filepath.Join(base, "work"), filepath.Join(base, "home")
	for _, d := range []string{project, home} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return project, home
}

// at is where the file of the kind stands under root, its directory made.
func at(t testing.TB, root string, kind clients.Kind) string {
	t.Helper()
	f, found := clients.Find(kind)
	rel, known := f.Path(system)
	if !found || !known {
		t.Fatalf("no path for %s", kind)
	}
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func discover(t testing.TB, home string, projects ...string) inventory.Inventory {
	t.Helper()
	inv, err := inventory.Discover(inventory.Options{Projects: projects, Home: home, LookupEnv: notMoved, System: system})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// file is the one file of the kind in inv.
func file(t testing.TB, inv inventory.Inventory, kind clients.Kind) inventory.File {
	t.Helper()
	var found []inventory.File
	for _, f := range inv.Files {
		if f.FileKind == kind {
			found = append(found, f)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d files of kind %s, want one", len(found), kind)
	}
	return found[0]
}
