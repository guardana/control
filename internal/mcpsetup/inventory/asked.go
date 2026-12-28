package inventory

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/guardana/control/internal/files"
)

// asked is the projects of an inventory, as the project paths a home file
// names are held against them.
type asked struct {
	projects []string
	// spelled is each path a project was reached by, and dirs what stands at
	// each project's own.
	spelled []string
	dirs    []fs.FileInfo
}

// counted is how many of those paths are no project asked about, may be one
// spelled another way, and could not be judged.
type counted struct{ other, spelled, unjudged int }

func (a asked) count(names []string) counted {
	var n counted
	for _, name := range names {
		if slices.Contains(a.projects, name) {
			continue
		}
		switch same, err := a.has(name); {
		case err != nil:
			n.unjudged++
		case same:
			n.spelled++
		default:
			n.other++
		}
	}
	return n
}

// has reports whether name leads to a project asked about. The file system
// says so: it takes a link, another case and another form of a letter for the
// same directory wherever it does so for the client. An error is a name of
// which that is not known. Nothing is opened.
func (a asked) has(name string) (bool, error) {
	if slices.ContainsFunc(a.spelled, func(s string) bool { return filepath.Clean(name) == filepath.Clean(s) }) {
		return true, nil
	}
	if !filepath.IsAbs(name) {
		return false, fs.ErrInvalid
	}
	info, err := os.Stat(name)
	// Under what is now a file stands nothing either.
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(a.dirs, func(dir fs.FileInfo) bool { return os.SameFile(dir, info) }), nil
}

// Leftovers is the names in the directory of the temporary files an exchange
// makes, at most MaxLeftovers of them, in order, and how many more there are.
// One that stands there while nothing is being exchanged was left by an
// exchange that was cut short, and may hold the bytes of the file it stands
// beside.
func Leftovers(dir *os.Root) (names []string, more int, err error) {
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return nil, 0, err
	}
	for _, e := range entries {
		switch {
		case !files.IsTemp(e.Name()):
		case len(names) < MaxLeftovers:
			names = append(names, e.Name())
		default:
			more++
		}
	}
	return names, more, nil
}

// findLeftovers lists what stands beside the file of each project. An error is
// a project that no longer opens, or whose directory cannot be listed.
func (inv *Inventory) findLeftovers() error {
	for _, project := range inv.Projects {
		root, err := os.OpenRoot(project)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrRoot, err)
		}
		names, more, err := Leftovers(root)
		if err = errors.Join(err, root.Close()); err != nil {
			return fmt.Errorf("%w: %w", ErrRoot, err)
		}
		inv.moreLeftovers += more
		for _, name := range names {
			inv.Leftovers = append(inv.Leftovers, under(inv.System, project, name))
		}
	}
	return nil
}
