package spool

import (
	"errors"
	"os"
	"syscall"
	"testing"
)

// TestSyncDirReturnsWhatTheKernelAnswers: the kernel refuses an fsync of a
// directory in /proc, which can be opened and closed without an error, so an
// error out of syncDir is that of an fsync it made. The kernel is asked first,
// without syncDir: where it refuses nothing the test proves nothing and fails.
func TestSyncDirReturnsWhatTheKernelAnswers(t *testing.T) {
	const dir = "/proc/self"
	d, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	refusal := syscall.Fsync(int(d.Fd()))
	if err := d.Close(); err != nil {
		t.Fatalf("closing %s = %v, so an error out of syncDir need not be the fsync's", dir, err)
	}
	if refusal == nil {
		t.Fatalf("the kernel answers an fsync of %s without an error; the test needs a directory where it refuses one", dir)
	}

	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close() //nolint:errcheck // read only; nothing to lose on close
	if err := syncDir(root); !errors.Is(err, refusal) {
		t.Errorf("syncDir over %s = %v, want the kernel's refusal of the fsync, %v", dir, err, refusal)
	}
}
