package spool_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/spool"
)

// TestTheSpoolLeavesTheCheckpointLogBesideIt: a directory named NestedDir
// is the checkpoint log's and the spool opens beside it; a regular file of
// that name, a link to a directory and a directory of another name are
// still foreign.
func TestTheSpoolLeavesTheCheckpointLogBesideIt(t *testing.T) {
	if spool.NestedDir != "checkpoints" {
		t.Fatalf("NestedDir = %q", spool.NestedDir)
	}
	opts := func(dir string) spool.Options {
		return spool.Options{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
	}
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "checkpoints"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := spool.Open(opts(dir))
	if err != nil {
		t.Fatalf("Open beside the checkpoint log = %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	for name, make := range map[string]func(string) error{
		"a file named checkpoints": func(d string) error { return os.WriteFile(filepath.Join(d, "checkpoints"), nil, 0o600) },
		"a link named checkpoints": func(d string) error { return os.Symlink(t.TempDir(), filepath.Join(d, "checkpoints")) },
		"another directory":        func(d string) error { return os.Mkdir(filepath.Join(d, "other"), 0o700) },
	} {
		d := t.TempDir()
		if err := make(d); err != nil {
			t.Fatal(err)
		}
		if _, err := spool.Open(opts(d)); !errors.Is(err, spool.ErrForeignFile) {
			t.Errorf("%s: Open = %v, want ErrForeignFile", name, err)
		}
	}
}
