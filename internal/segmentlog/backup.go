package segmentlog

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/guardana/control/internal/recordlog"
)

// copied runs once a backup or a restore has written its copy, named by its
// path, and before the copy is opened to check it; a test changes it there.
var copied = func(string) {}

// Backup copies the log in dir, of any kind, into dest, a directory it makes
// mode 0700 that must not exist: an empty lock file, each sealed segment as
// its manifest names it, the live segment to its last whole line, and the
// manifest. It is refused while a writer holds the log or whether one does is
// unknown, as Holding asks it without making a file, and it writes nothing
// in dir. The copy is opened to read, as the log it copied, and refused and
// removed unless it holds what was read. dir and dest are each named as
// DirOf names them. It returns the manifest of the log as copied.
func Backup(dir, dest string, maxLine int) (Manifest, error) {
	from, to, err := dirsOf(dir, dest)
	if err != nil {
		return Manifest{}, err
	}
	v, err := inspectFree(from, maxLine)
	if err != nil {
		return Manifest{}, err
	}
	t, err := openTarget(to, v)
	if err != nil {
		return Manifest{}, err
	}
	defer t.close()
	if err := t.fill(v, t.name); err != nil {
		return Manifest{}, err
	}
	return v.Manifest(), nil
}

// Restore copies the log in src, as Backup does, into a new directory beside
// dir in dir's parent, opens that copy to read and checks it holds what src
// held, as bound to its tenant, project, log id and kind, and only then
// renames it to dir, which must not exist. A src a writer holds, or whose
// live segment ends in part of a line, which no backup does, is refused. A
// copy refused is removed and dir is left absent. src and dir are each named
// as DirOf names them.
func Restore(src, dir string, maxLine int) (Manifest, error) {
	from, to, err := dirsOf(src, dir)
	if err != nil {
		return Manifest{}, err
	}
	v, err := inspectFree(from, maxLine)
	if err != nil {
		return Manifest{}, err
	}
	if v.live.tail != 0 {
		return Manifest{}, fmt.Errorf("%w: %s: %d byte(s) after the last newline; a backup ends in a whole line",
			ErrLiveTorn, strconv.Quote(from), v.live.tail)
	}
	t, err := openTarget(to, v)
	if err != nil {
		return Manifest{}, err
	}
	defer t.close()
	tmp := "." + t.name + ".restore-" + rand.Text()
	if err := t.fill(v, tmp); err != nil {
		return Manifest{}, err
	}
	if err := t.settle(tmp); err != nil {
		return Manifest{}, errors.Join(err, t.parent.RemoveAll(tmp))
	}
	return v.Manifest(), nil
}

// dirsOf names from and to as DirOf does.
func dirsOf(from, to string) (string, string, error) {
	a, err := DirOf(from)
	if err != nil {
		return "", "", err
	}
	b, err := DirOf(to)
	if err != nil {
		return "", "", err
	}
	return a, b, nil
}

// inspectFree reads the log in dir, of any kind, refusing it while a writer
// holds it or whether one does is unknown, and when it holds a segment its
// manifest does not name.
func inspectFree(dir string, maxLine int) (*view, error) {
	v, err := inspect(settings{Kind: recordlog.KindSegments, Dir: dir, AnyKind: true, MaxLineBytes: maxLine})
	if err != nil {
		return nil, err
	}
	if err := v.namesEverySegment(); err != nil {
		return nil, err
	}
	held, err := v.Holding().Held()
	switch {
	case err != nil:
		return nil, fmt.Errorf("%w: %s: %w", ErrHeld, strconv.Quote(dir), err)
	case held:
		return nil, fmt.Errorf("%w: %s", ErrHeld, strconv.Quote(dir))
	}
	return v, nil
}

// namesEverySegment refuses a directory, the one v read, holding a sealed
// segment's file the manifest names neither sealed nor pruned.
func (v *view) namesEverySegment() error {
	root, err := v.openInspected()
	if err != nil {
		return err
	}
	all, err := names(root)
	if err = errors.Join(err, root.Close()); err != nil {
		return err
	}
	for _, name := range all {
		if seq, sealed := segmentSeq(name); sealed && (seq <= v.dropped || seq > v.dropped+len(v.segs)) {
			return fmt.Errorf("%w: %s holds %s, which it does not name", ErrManifest, strconv.Quote(v.cfg.Dir), name)
		}
	}
	return nil
}

// target is the directory a copy goes to: its parent, judged and open, the
// parent's path and the copy's name in it.
type target struct {
	parent *os.Root
	dir    string
	name   string
}

// openTarget opens the parent of to and refuses a to that exists, or whose
// parent is the directory of the log v read, so a copy writes nothing in it.
func openTarget(to string, v *view) (*target, error) {
	parent, err := openParent(filepath.Dir(to))
	if err != nil {
		return nil, err
	}
	t := &target{parent: parent, dir: filepath.Dir(to), name: filepath.Base(to)}
	info, err := parent.Stat(".")
	switch {
	case err != nil:
	case os.SameFile(info, v.dir):
		err = fmt.Errorf("%w: %s is inside the log it copies", ErrTarget, strconv.Quote(to))
	default:
		err = t.absent(t.name)
	}
	if err != nil {
		return nil, errors.Join(err, parent.Close())
	}
	return t, nil
}

func (t *target) close() { _ = t.parent.Close() }

// absent refuses a name the parent holds.
func (t *target) absent(name string) error {
	_, err := t.parent.Lstat(name)
	switch {
	case err == nil:
		return fmt.Errorf("%w: %s exists", ErrTarget, strconv.Quote(filepath.Join(t.dir, name)))
	case errors.Is(err, fs.ErrNotExist):
		return nil
	}
	return err
}

// fill makes the directory name in the parent, copies the log v read into
// it and checks the copy, removing the directory when either fails.
func (t *target) fill(v *view, name string) error {
	if err := t.parent.Mkdir(name, 0o700); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%w: %s exists", ErrTarget, strconv.Quote(filepath.Join(t.dir, name)))
		}
		return err
	}
	made, err := t.parent.Lstat(name)
	if err == nil {
		err = t.copyAndCheck(v, name, made)
	}
	if err != nil {
		return errors.Join(err, t.parent.RemoveAll(name))
	}
	return syncRoot(t.parent)
}

func (t *target) copyAndCheck(v *view, name string, made fs.FileInfo) error {
	root, err := openChild(t.parent, name, filepath.Join(t.dir, name))
	if err != nil {
		return err
	}
	live, err := copyLog(v, root)
	if err = errors.Join(err, root.Close()); err != nil {
		return err
	}
	path := filepath.Join(t.dir, name)
	copied(path)
	return checkCopy(v, path, made, live)
}

// settle renames the checked copy tmp to the target's name, refusing a name
// that came to exist meanwhile.
func (t *target) settle(tmp string) error {
	if err := t.absent(t.name); err != nil {
		return err
	}
	if err := t.parent.Rename(tmp, t.name); err != nil {
		return err
	}
	return syncRoot(t.parent)
}

// copyLog writes the log v read into the empty directory root holds and
// returns the digest of the live segment's lines as copied.
func copyLog(v *view, root *os.Root) (Digest, error) {
	if err := writeNew(root, LockName, bytes.NewReader(nil)); err != nil {
		return Digest{}, err
	}
	for _, s := range v.segs {
		if s.State != StateSealed {
			continue
		}
		if err := copySegment(v, root, s, s.Bytes, nil); err != nil {
			return Digest{}, err
		}
	}
	h := sha256.New()
	if err := copySegment(v, root, v.liveSegment(), v.live.bytes, h); err != nil {
		return Digest{}, err
	}
	body, err := encodeManifest(v.tenant, v.project, v.logID, v.logKind, v.dropped, v.segs)
	if err != nil {
		return Digest{}, err
	}
	if err := writeNew(root, ManifestName, bytes.NewReader(body)); err != nil {
		return Digest{}, err
	}
	var sum Digest
	h.Sum(sum[:0])
	return sum, syncRoot(root)
}

// copySegment copies the first n bytes of segment s, as v opens it, under
// its file name, hashing them into h when it is set.
func copySegment(v *view, root *os.Root, s Segment, n int64, h io.Writer) error {
	c, err := v.Open(s)
	if err != nil {
		return err
	}
	var r io.Reader = io.NewSectionReader(c, 0, n)
	if h != nil {
		r = io.TeeReader(r, h)
	}
	return errors.Join(writeNew(root, s.File, r), c.Close())
}

// writeNew writes r under name, which must not exist, mode 0600, synced.
func writeNew(root *os.Root, name string, r io.Reader) error {
	f, err := openJudged(root, name, os.O_WRONLY|os.O_CREATE)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	return errors.Join(err, f.Sync(), f.Close())
}

// checkCopy opens the copy at path to read, as bound to the tenant, project,
// log id and kind of the log v read, and refuses it unless it is the
// directory made, names what v named, holds each sealed segment as named,
// and holds the live segment's whole lines with the digest live and nothing
// after them.
func checkCopy(v *view, path string, made fs.FileInfo, live Digest) error {
	c, err := inspect(settings{Kind: recordlog.KindSegments, Dir: path, Tenant: v.tenant, Project: v.project,
		LogID: v.logID, LogKind: v.logKind, MaxLineBytes: v.cfg.MaxLineBytes})
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCopy, err)
	}
	if !os.SameFile(c.dir, made) {
		return fmt.Errorf("%w: %s is not the directory made", ErrCopy, strconv.Quote(path))
	}
	want, err := encodeManifest(v.tenant, v.project, v.logID, v.logKind, v.dropped, v.segs)
	if err != nil {
		return err
	}
	got, err := encodeManifest(c.tenant, c.project, c.logID, c.logKind, c.dropped, c.segs)
	if err != nil {
		return err
	}
	if !bytes.Equal(got, want) || c.live != (stats{lines: v.live.lines, bytes: v.live.bytes, first: v.live.first,
		last: v.live.last}) {
		return fmt.Errorf("%w: it names other segments than the log copied", ErrCopy)
	}
	for _, s := range c.segs {
		if s.State == StateSealed {
			if err := openAndClose(c, s); err != nil {
				return fmt.Errorf("%w: %w", ErrCopy, err)
			}
		}
	}
	return checkLive(c, live)
}

// checkLive refuses a copy whose live segment's lines are not those copied.
func checkLive(c *view, live Digest) error {
	f, err := c.Open(c.liveSegment())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrCopy, err)
	}
	h := sha256.New()
	_, err = io.Copy(h, io.NewSectionReader(f, 0, f.Size()))
	if err = errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("%w: %w", ErrCopy, err)
	}
	var got Digest
	h.Sum(got[:0])
	if got != live {
		return fmt.Errorf("%w: %s does not hold the lines copied", ErrCopy, LiveName)
	}
	return nil
}

func openAndClose(v *view, s Segment) error {
	c, err := v.Open(s)
	if err != nil {
		return err
	}
	return c.Close()
}
