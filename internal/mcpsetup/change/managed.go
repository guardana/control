package change

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/guardana/control/internal/mcpsetup/clients"
)

// managedRoot stands before each path an administrator's file is looked for
// at. A test names a directory of its own.
var managedRoot = ""

// ManagedFile is whether an administrator's file takes over the servers of the
// client whose file a plan changes. It is absent only when every known path
// was looked at and nothing stands there. What stands there is never opened,
// so anything at all is present.
func ManagedFile() Managed { return ManagedFileUnder(managedRoot) }

// ManagedFileUnder is ManagedFile with root before each path that is looked at,
// and ManagedFile itself for an empty one.
func ManagedFileUnder(root string) Managed { return managedUnder(root, runtime.GOOS) }

func managedUnder(root, system string) Managed {
	table, _ := clients.Find(target)
	paths := table.ManagedPaths(system)
	if len(paths) == 0 {
		return ManagedNotLookedFor
	}
	found := ManagedAbsent
	for _, path := range paths {
		switch _, err := os.Lstat(filepath.Join(root, path)); {
		case err == nil:
			return ManagedPresent
		case !errors.Is(err, fs.ErrNotExist):
			found = ManagedNotLookedFor
		}
	}
	return found
}
