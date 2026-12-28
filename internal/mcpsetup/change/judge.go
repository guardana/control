package change

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// othersBits are the permission bits of everybody but the owner.
const othersBits = 0o077

// thisAccount is the account whose files are changed. A test names another.
var thisAccount = os.Geteuid

// afterWalk runs between the walk to a directory and its open, where a test
// puts another directory in its place.
var afterWalk = func(string) {}

// afterJudged runs between the judgement of a file and its open, where a test puts another entry in its place.
var afterJudged = func() {}

// opened is the client's file in its project's directory, which is opened
// once, as it was judged and read.
type opened struct {
	root *os.Root
	// dir is what the directory is, and info what was judged at name.
	dir  fs.FileInfo
	name string
	info fs.FileInfo
	raw  []byte
	// left is what an exchange left beside the file, by path, and more how much
	// it left past those.
	left []string
	more int
	// changed is the refusal of a file that is another one than was judged.
	changed Error
}

func (o *opened) close() { _ = o.root.Close() }

// openFile opens the plan's project, judges the file in it and reads it.
func openFile(p Plan, changed Error) (*opened, error) {
	table, _ := clients.Find(target)
	root, dir, err := openProject(p)
	if err != nil {
		return nil, err
	}
	o := &opened{root: root, dir: dir, name: filepath.Base(p.Path), changed: changed}
	left, more, err := inventory.Leftovers(root)
	if err != nil {
		o.close()
		return nil, fmt.Errorf("%w: %w", ErrProject, err)
	}
	o.more = more
	for _, name := range left {
		o.left = append(o.left, filepath.Join(p.Project, name))
	}
	if err := o.read(int64(table.MaxBytes)); err != nil {
		o.close()
		return nil, o.naming(err)
	}
	return o, nil
}

// naming is the error with what an exchange left beside the file, which an act
// that is refused leaves there too.
func (o *opened) naming(err error) error {
	if len(o.left) == 0 {
		return err
	}
	named := strings.Join(o.left, ", ")
	if o.more > 0 {
		named += fmt.Sprintf(" and %d more", o.more)
	}
	return fmt.Errorf("%w; an exchange that was cut short left a file that may hold the old one: %s", err, named)
}

// openProject opens the plan's project, to which no link leads: a plan names
// it with every link resolved. The path of its file has to be the one this
// system has for it, in its shortest form.
func openProject(p Plan) (*os.Root, fs.FileInfo, error) {
	table, _ := clients.Find(target)
	name, known := table.Path(runtime.GOOS)
	if !known || !filepath.IsAbs(p.Project) || filepath.Join(p.Project, name) != p.Path {
		return nil, nil, ErrProject.of("the paths of the plan are not this system's")
	}
	root, dir, err := openUnlinked(p.Project)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrProject, err)
	}
	return root, dir, nil
}

// openUnlinked opens the directory at path, which is refused when a link
// stands anywhere on the way to it. The directory opened is the one found
// there.
func openUnlinked(path string) (*os.Root, fs.FileInfo, error) {
	var last fs.FileInfo
	_, err := files.WalkJudged(path, files.WalkJudge{
		Dir:  func(_ string, info fs.FileInfo) error { last = info; return nil },
		Link: func(string, fs.FileInfo) error { return files.ErrLink },
	})
	if err != nil {
		return nil, nil, err
	}
	afterWalk(path)
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	dir, err := root.Stat(".")
	if err == nil && !os.SameFile(dir, last) {
		err = files.ErrNotJudged
	}
	if err != nil {
		return nil, nil, errors.Join(err, root.Close())
	}
	return root, dir, nil
}

// read judges the client's file and reads it.
func (o *opened) read(limit int64) error {
	info, raw, err := readOwn(o.root, o.name, limit, func(info fs.FileInfo) error {
		if !oneName(info) {
			return ErrNames
		}
		return judgeMode(info.Mode())
	})
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, files.ErrNotJudged):
		return fmt.Errorf("%w: %w", o.changed, err)
	case err != nil:
		return fmt.Errorf("%w: %w", ErrFile, err)
	}
	o.info, o.raw = info, raw
	return nil
}

// readOwn reads the entry at name, refused unless it is a regular file of this
// account's that judge has nothing against. A link is refused and not
// followed, and the file read is the very one that was judged.
func readOwn(root *os.Root, name string, limit int64, judge func(fs.FileInfo) error) (fs.FileInfo, []byte, error) {
	info, err := root.Lstat(name)
	switch {
	case err != nil:
		return nil, nil, err
	case info.Mode()&fs.ModeSymlink != 0:
		return nil, nil, files.ErrLink
	case !info.Mode().IsRegular():
		return nil, nil, files.ErrNotRegular
	}
	if err := files.CheckOwnedBy(info, thisAccount()); err != nil {
		return nil, nil, err
	}
	if err := judge(info); err != nil {
		return nil, nil, err
	}
	afterJudged()
	raw, err := files.ReadRegularInOf(root, name, limit, info)
	return info, raw, err
}

// judgeOthers refuses a file or a directory that anybody but its owner may use.
func judgeOthers(info fs.FileInfo) error {
	if perm := info.Mode().Perm(); perm&othersBits != 0 {
		return fmt.Errorf("%w: %s", files.ErrMode, modeString(perm))
	}
	return nil
}

// judgeMode refuses a mode the new file could not have without letting
// somebody else in or out: a bit past the nine, a bit that lets group or
// others write, and one that sets the two apart, since the new file may
// belong to another group.
func judgeMode(mode fs.FileMode) error {
	group, others := mode>>3&7, mode&7
	if mode&^fs.ModePerm != 0 || mode&0o022 != 0 || group != others {
		return ErrFileMode.of(modeString(mode.Perm()))
	}
	return nil
}

// openState opens the directory backups are kept in. Links may lead to it,
// and it may not be one; it is this account's, nobody else may use it, and it
// is not in the project, however the two are spelled.
func openState(path string, project fs.FileInfo) (*stateDir, error) {
	if path == "" {
		return nil, ErrState.of("none is named")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrState, err)
	}
	above, err := files.WalkJudged(filepath.Dir(path), files.WalkJudge{Dir: passed, Link: passed})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrState, err)
	}
	path = filepath.Join(above, filepath.Base(path))
	root, dir, err := openUnlinked(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrState, err)
	}
	s := &stateDir{root: root, path: path}
	if err := s.judge(dir, project); err != nil {
		s.close()
		return nil, err
	}
	return s, nil
}

func passed(string, fs.FileInfo) error { return nil }

func (s *stateDir) judge(dir, project fs.FileInfo) error {
	if err := files.CheckOwnedBy(dir, thisAccount()); err != nil {
		return fmt.Errorf("%w: %w", ErrState, err)
	}
	if err := judgeOthers(dir); err != nil {
		return fmt.Errorf("%w: %w", ErrState, err)
	}
	inside, err := isUnder(s.path, project)
	switch {
	case err != nil:
		return fmt.Errorf("%w: %w", ErrState, err)
	case inside:
		return ErrStateInProject
	}
	return nil
}

// isUnder reports whether the directory at path, which holds no link, is dir
// or stands in it at any depth.
func isUnder(path string, dir fs.FileInfo) (bool, error) {
	for {
		at, err := os.Lstat(path)
		if err != nil {
			return false, err
		}
		if os.SameFile(at, dir) {
			return true, nil
		}
		up := filepath.Dir(path)
		if up == path {
			return false, nil
		}
		path = up
	}
}
