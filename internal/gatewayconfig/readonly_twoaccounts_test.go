//go:build twoaccounts && linux

package gatewayconfig

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/guardana/control/internal/files"
)

// otherAccount is the uid of the second account the "Two accounts" job made
// (ADR-0081). Only that job builds this file, so a process that is not root,
// or no such account, fails the test and never skips it.
func otherAccount(t *testing.T) int {
	t.Helper()
	const name = "GUARDANA_TEST_OTHER_UID"
	if os.Geteuid() != 0 {
		t.Fatalf("this test runs as root, which mounts; euid is %d", os.Geteuid())
	}
	uid, err := strconv.ParseUint(os.Getenv(name), 10, 31)
	if err != nil || uid == 0 {
		t.Fatalf("%s=%q names no account other than root: %v", name, os.Getenv(name), err)
	}
	return int(uid)
}

// walkRefused checks that the walk to dir is refused as want, naming dir and
// saying why.
func walkRefused(t *testing.T, dir string, want error, why string) {
	t.Helper()
	_, err := resolveJudged(dir)
	if !errors.Is(err, want) || !strings.Contains(err.Error(), dir) || !strings.Contains(err.Error(), why) {
		t.Errorf("the walk to %s = %v; want %v, naming it and saying %q", dir, err, want, why)
	}
}

// TestARealReadOnlyMountIsTakenUntilItIsWritable: a directory of root's that
// every account may write is taken while its mount is read-only and refused
// once the same mount is writable, as the kernel itself reports the mount. It
// covers a directory another account owns, which the walk refuses.
func TestARealReadOnlyMountIsTakenUntilItIsWritable(t *testing.T) {
	other := otherAccount(t)
	dir := mkdirMode(t, filepath.Join(t.TempDir(), "conf"), 0o755)
	if err := os.Chown(dir, other, -1); err != nil {
		t.Fatal(err)
	}
	walkRefused(t, dir, files.ErrOwner, "uid "+strconv.Itoa(other))

	const flags = syscall.MS_NOSUID | syscall.MS_NODEV | syscall.MS_NOEXEC
	if err := syscall.Mount("tmpfs", dir, "tmpfs", flags|syscall.MS_RDONLY, "mode=0777,uid=0,gid=0,size=64k"); err != nil {
		t.Fatalf("root could not mount a tmpfs read-only at %s, so the read-only exemption was not exercised: %v", dir, err)
	}
	t.Cleanup(func() {
		if err := syscall.Unmount(dir, 0); err != nil {
			t.Errorf("unmounting %s: %v", dir, err)
		}
	})
	if got, err := resolveJudged(dir); err != nil || got != dir {
		t.Errorf("the walk to %s on a read-only mount = %q, %v; want it taken", dir, got, err)
	}

	if err := syscall.Mount("tmpfs", dir, "tmpfs", flags|syscall.MS_REMOUNT, ""); err != nil {
		t.Fatalf("root could not remount %s read-write, so the refusal was not exercised: %v", dir, err)
	}
	walkRefused(t, dir, files.ErrMode, "nor on a read-only mount")
}
