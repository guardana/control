//go:build unix

package spool

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// linkToItself moves the file at path aside within its directory and puts a
// symbolic link to it at path, which an open follows to the very same file.
func linkToItself(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(path)+".moved", path); err != nil {
		t.Fatal(err)
	}
}

// TestAStartRefusesAFileSwappedInBeforeItsSync: the last segment or the
// quarantine that a start read, and that no longer stands at its name when the
// start forces it to disk, refuses the start: a link leading to the very file
// read, put there before the sync looks at the name, and another file of the
// same bytes, put there between that look and the open. A sync of either would
// report the file read as forced to disk under a name that does not hold it.
func TestAStartRefusesAFileSwappedInBeforeItsSync(t *testing.T) {
	for _, file := range []string{segmentFileName(1), quarantineName} {
		for name, atTheLook := range map[string]bool{"a link before the look": true, "another file before the open": false} {
			t.Run(file+", "+name, func(t *testing.T) {
				dir := t.TempDir()
				s, _, _ := quarantined(t, dir, nil)
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				path, swapped := filepath.Join(dir, file), false
				opts := Options{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
				if atTheLook {
					opts.syncDir = func(*os.Root) error {
						linkToItself(t, path)
						swapped = true
						return nil
					}
				} else {
					opts.openFile = func(root *os.Root, opened string, flag int) (segmentFile, error) {
						if opened == file && !swapped {
							copyOver(t, path)
							swapped = true
						}
						return openOSFile(root, opened, flag)
					}
				}
				again, err := Open(opts)
				if err == nil {
					_ = again.Close()
				}
				if !swapped || !errors.Is(err, ErrForeignFile) {
					t.Errorf("Open = %v with the file swapped %v, want ErrForeignFile after the swap", err, swapped)
				}
			})
		}
	}
}
