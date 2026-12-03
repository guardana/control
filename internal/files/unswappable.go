package files

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// ReadUnswappable is ReadRegular of a file no other account can put a file
// of its own in place of. It refuses, with ErrLink, a symbolic link at the
// name and, with ErrSharedDir, a file whose directory's permission bits
// include any of forbidden unless that directory is sticky. The directory is
// judged and the file opened through one handle to it, and an Lstat of the
// name must describe the file opened, so the file read is in the directory
// judged and is not reached through a link.
func ReadUnswappable(path string, limit int64, forbidden fs.FileMode) ([]byte, error) {
	if !PermissionBits {
		return nil, ErrNoPermissionBits
	}
	dir, name := filepath.Dir(path), filepath.Base(path)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	d, err := root.Stat(".")
	if err != nil {
		return nil, err
	}
	if perm := d.Mode().Perm(); perm&forbidden != 0 && d.Mode()&fs.ModeSticky == 0 {
		return nil, fmt.Errorf("%w: %q, mode %04o", ErrSharedDir, dir, perm)
	}
	entry, err := root.Lstat(name)
	switch {
	case err != nil:
		return nil, err
	case entry.Mode()&fs.ModeSymlink != 0:
		return nil, ErrLink
	}
	beforeUnswappableOpen(root, name)
	f, err := root.OpenFile(name, os.O_RDONLY|nonBlocking, 0)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && !os.SameFile(opened, entry) {
		err = fmt.Errorf("%w: %s", ErrNotJudged, path)
	}
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return readOpened(f, limit, forbidden, anyOwner)
}

// beforeUnswappableOpen runs between ReadUnswappable's Lstat of the name and
// its open; a test puts another entry there.
var beforeUnswappableOpen = func(*os.Root, string) {}
