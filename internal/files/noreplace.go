package files

import (
	"errors"
	"fmt"
	"os"
)

// RenameNoReplaceIn renames the entry from to the name to in the directory
// root holds, in one step that refuses with ErrExists, changing nothing, when
// anything stands at to, an empty directory included. A platform or file
// system that cannot make that refusal answers ErrNoRenameNoReplace and
// renames nothing.
func RenameNoReplaceIn(root *os.Root, from, to string) error {
	if !oneName(from) || !oneName(to) {
		return fmt.Errorf("%w: %q, %q", ErrNotOneName, from, to)
	}
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(renameNoReplace(d, from, to), d.Close())
}
