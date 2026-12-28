//go:build unix

package change_test

import (
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestTheBackupIsTheOwnersAloneUnderAnyMask: the mask of the process takes no
// bit away here and adds none.
func TestTheBackupIsTheOwnersAloneUnderAnyMask(t *testing.T) {
	for _, mask := range []int{0, 0o777} {
		r := newRig(t)
		chmod(t, r.client, 0o644)
		saved := syscall.Umask(mask)
		out, err := change.Apply(t.Context(), r.Request)
		syscall.Umask(saved)
		if err != nil {
			t.Fatal(err)
		}
		if mode := stat(t, out.Backup).Mode(); mode != 0o600 {
			t.Errorf("mask %04o: the backup's mode is %v", mask, mode)
		}
		holds(t, r.client, changed, 0o644)
	}
}

// TestTheWaitForAnotherWriterEnds: whoever can read the file can hold a lock
// of it.
func TestTheWaitForAnotherWriterEnds(t *testing.T) {
	r := newRig(t)
	change.SetReplaceWait(t, 50*time.Millisecond)
	f, err := os.Open(r.client)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	r.fails(t, change.Apply, change.ErrWrite, files.ErrLockHeld)
	holds(t, r.client, file, 0o600)
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	r.finishes(t, change.DidApply)
}

// TestApplyRefusesAPipe without waiting for its other end.
func TestApplyRefusesAPipe(t *testing.T) {
	r := newRig(t)
	remove(t, r.client)
	if err := syscall.Mkfifo(r.client, 0o600); err != nil {
		t.Fatal(err)
	}
	r.refuses(t, change.Apply, change.ErrFile, files.ErrNotRegular)
}
