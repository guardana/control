package inbox

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/guardana/control/internal/approvals"
)

// answerFileMode is the mode an answer file is filed with. Nobody but its
// owner may write it, so no other member of the inbox's group can empty an
// answer, a rejection among them; the plane's account reads it.
const answerFileMode fs.FileMode = 0o644

// The temporary name an answer is written under before it is linked into
// place; the listing never reads it, since it does not end in the answer suffix.
// Between the prefix and the suffix stands one rand.Text, whose length and
// alphabet the prune holds a name to.
const (
	tmpPrefix    = "tmp."
	tmpSuffix    = ".part"
	tmpRandomLen = 26
	tmpAlphabet  = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

// isTmpName reports whether name is exactly of the form File writes under.
func isTmpName(name string) bool {
	random, prefixed := strings.CutPrefix(name, tmpPrefix)
	random, suffixed := strings.CutSuffix(random, tmpSuffix)
	return prefixed && suffixed && len(random) == tmpRandomLen && strings.Trim(random, tmpAlphabet) == ""
}

// beforeLink, where a test sets it, runs between File's write of a temporary
// name and its link.
var beforeLink func(tmp string)

// File files raw under name in the inbox, where name is an answer file name.
// The file is written whole under a temporary name and linked into place,
// so the plane never reads half an answer and nothing ever replaces one: a
// name the inbox holds already is refused with approvals.ErrAnswerFiled. An inbox that
// others may write and is not sticky is refused as OpenInbox refuses it. A
// failure after the link takes the answer back and reports
// approvals.ErrOutcomeUnknown: the plane may have read it in between. A prune
// that took the temporary name first is such a failure, or a failed link. So is
// a link of any other file than the one written here.
func (in *Inbox) File(name string, raw []byte) error {
	if in == nil || in.root == nil {
		return approvals.ErrClosed
	}
	id, label, ok := cutAnswerName(name)
	if !ok || approvals.CheckApprovalID(id) != nil || !answerLabel(label) {
		return fmt.Errorf("%w: not an answer file name", approvals.ErrRecordName)
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if err := in.judge(); err != nil {
		return err
	}
	tmp := tmpPrefix + rand.Text() + tmpSuffix
	f, err := in.root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, answerFileMode)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	// The mode is set on the descriptor: the umask may have taken the read
	// bit the plane's account needs.
	err = errors.Join(err, f.Chmod(answerFileMode), f.Sync())
	written, statErr := f.Stat()
	if err = errors.Join(err, statErr); err != nil {
		return errors.Join(err, f.Close(), in.root.Remove(tmp))
	}
	return in.link(f, written, tmp, name)
}

// link puts the file f wrote under tmp in place as name, and closes f. f stays
// open until what was linked is compared with written, since a file system may
// give the number of a pruned and closed file to a later one.
func (in *Inbox) link(f *os.File, written fs.FileInfo, tmp, name string) error {
	if beforeLink != nil {
		beforeLink(tmp)
	}
	err := in.root.Link(tmp, name)
	if errors.Is(err, fs.ErrExist) {
		return errors.Join(approvals.ErrAnswerFiled, f.Close(), in.root.Remove(tmp))
	}
	if err != nil {
		return errors.Join(err, f.Close(), in.root.Remove(tmp))
	}
	if err := in.holds(name, written); err != nil {
		return errors.Join(err, f.Close(), in.root.Remove(tmp), in.root.Remove(name))
	}
	// A temporary name already gone is a failure too: a prune took it, and may
	// have taken the answer's name as well.
	if err := errors.Join(f.Close(), in.root.Remove(tmp), in.syncDir()); err != nil {
		// The answer was linked, and the plane may have read it already.
		return errors.Join(fmt.Errorf("%w: the answer was linked and could not be made durable, so it may have been read", approvals.ErrOutcomeUnknown),
			err, in.root.Remove(name))
	}
	return nil
}

// holds reports, as approvals.ErrOutcomeUnknown, a name just linked that is
// not the file written: a temporary name a prune freed can be taken by another
// file before the link.
func (in *Inbox) holds(name string, written fs.FileInfo) error {
	linked, err := in.root.Lstat(name)
	switch {
	case err != nil:
		return fmt.Errorf("%w: the answer was linked and what stands under its name cannot be read: %w", approvals.ErrOutcomeUnknown, err)
	case !os.SameFile(written, linked):
		return fmt.Errorf("%w: another file stood under the temporary name and was linked in the answer's place, so it may have been read", approvals.ErrOutcomeUnknown)
	}
	return nil
}

// syncDir forces the inbox's entries to disk.
func (in *Inbox) syncDir() error {
	d, err := in.root.Open(".")
	if err != nil {
		return err
	}
	return errors.Join(d.Sync(), d.Close())
}

// Lstat describes the file at name in the directory the inbox opened, not
// following a link.
func (in *Inbox) Lstat(name string) (fs.FileInfo, error) {
	if in == nil || in.root == nil {
		return nil, approvals.ErrClosed
	}
	return in.root.Lstat(name)
}

// ListsExactly reports whether the directory the inbox opened lists an entry
// spelled exactly name, the answer file name the plane's listing of its
// approval reads. A volume that folds case or normalizes names opens name
// through another spelling, which the plane counts as misnamed, not as name.
// A listing that fails, or that the plane reads as truncated, does not list it.
func (in *Inbox) ListsExactly(name string) bool {
	id, _, ok := cutAnswerName(name)
	if in == nil || in.root == nil || !ok || approvals.CheckApprovalID(id) != nil {
		return false
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	names, _, truncated, err := in.list(id)
	return err == nil && !truncated && slices.Contains(names, name)
}
