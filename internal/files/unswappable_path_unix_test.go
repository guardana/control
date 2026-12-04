//go:build unix

package files_test

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"github.com/guardana/control/internal/files"
)

// dirAt makes dir and gives it mode, set after the make so the umask cannot
// narrow it, and returns it.
func dirAt(t *testing.T, dir string, mode os.FileMode) string {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, mode); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: as t.TempDir leaves it
	return dir
}

// logAt writes body at path, mode 0644, and returns path.
func logAt(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o644); err != nil { //nolint:gosec // G302: a log others may read and only its owner write
		t.Fatal(err)
	}
	return path
}

// resolved is dir with every link in it followed, as the walk names it.
func resolved(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func refusedNaming(t *testing.T, what string, raw []byte, err, want error, named string) {
	t.Helper()
	if !errors.Is(err, want) || raw != nil || !strings.Contains(err.Error(), strconv.Quote(named)) {
		t.Errorf("%s: %q, %v; want %v naming %q", what, raw, err, want, named)
	}
}

func readAs(t *testing.T, what, path, want string) {
	t.Helper()
	raw, err := files.ReadUnswappable(path, 1<<10, 0o022)
	if err != nil || string(raw) != want {
		t.Errorf("%s: %q, %v; want %q read", what, raw, err, want)
	}
}

// An account that may write a directory higher up the path renames the
// input's directory away and puts one of its own, or a link, in its place;
// every directory on the path is judged, so neither is read, and neither is
// the layout before the swap.
func TestReadUnswappableJudgesEveryDirectoryOnThePath(t *testing.T) {
	base := t.TempDir()
	anc := dirAt(t, filepath.Join(base, "anc"), 0o777)
	logs := dirAt(t, filepath.Join(anc, "logs"), 0o755)
	path := logAt(t, filepath.Join(logs, "proc.jsonl"), "operator\n")
	raw, err := files.ReadUnswappable(path, 1<<10, 0o022)
	refusedNaming(t, "before the swap", raw, err, files.ErrSharedDir, resolved(t, anc))

	if err := os.Rename(logs, filepath.Join(anc, "old")); err != nil {
		t.Fatal(err)
	}
	dirAt(t, logs, 0o755)
	logAt(t, path, "forged\n")
	raw, err = files.ReadUnswappable(path, 1<<10, 0o022)
	refusedNaming(t, "the parent renamed away", raw, err, files.ErrSharedDir, resolved(t, anc))

	other := dirAt(t, filepath.Join(base, "elsewhere"), 0o755)
	logAt(t, filepath.Join(other, "proc.jsonl"), "via-link\n")
	if err := os.Rename(logs, filepath.Join(anc, "old2")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, logs); err != nil {
		t.Fatal(err)
	}
	raw, err = files.ReadUnswappable(path, 1<<10, 0o022)
	refusedNaming(t, "the parent a link", raw, err, files.ErrSharedDir, resolved(t, anc))
}

// A directory reached through a link is judged as any other: a link to a
// layout under a directory others may write leads to a refusal naming it.
func TestReadUnswappableJudgesTheDirectoriesALinkLeadsTo(t *testing.T) {
	base := t.TempDir()
	shared := dirAt(t, filepath.Join(base, "shared"), 0o777)
	inner := dirAt(t, filepath.Join(shared, "inner"), 0o755)
	logAt(t, filepath.Join(inner, "proc.jsonl"), "{}\n")
	link := filepath.Join(base, "link")
	if err := os.Symlink(inner, link); err != nil {
		t.Fatal(err)
	}
	raw, err := files.ReadUnswappable(filepath.Join(link, "proc.jsonl"), 1<<10, 0o022)
	refusedNaming(t, "through a link", raw, err, files.ErrSharedDir, resolved(t, shared))
}

// A chain only its owner may write is read, through a link of its owner's
// too, and so is one under a sticky directory others may write; the path to
// the test's own temporary directory, which on Darwin passes the links /var
// and /tmp into /private, is read as well.
func TestReadUnswappableReadsAPathNoOtherAccountCanChange(t *testing.T) {
	base := t.TempDir()
	chain := dirAt(t, filepath.Join(base, "a"), 0o755)
	chain = dirAt(t, filepath.Join(chain, "b"), 0o755)
	readAs(t, "a 0755 chain", logAt(t, filepath.Join(chain, "proc.jsonl"), "chain\n"), "chain\n")

	link := filepath.Join(base, "link")
	if err := os.Symlink(filepath.Join(base, "a"), link); err != nil {
		t.Fatal(err)
	}
	readAs(t, "a link of the owner's", filepath.Join(link, "b", "proc.jsonl"), "chain\n")

	sticky := dirAt(t, filepath.Join(base, "sticky"), 0o777|os.ModeSticky)
	logs := dirAt(t, filepath.Join(sticky, "logs"), 0o755)
	readAs(t, "a sticky ancestor", logAt(t, filepath.Join(logs, "proc.jsonl"), "sticky\n"), "sticky\n")

	tmp := sharedTmp(t)
	own, err := os.MkdirTemp(tmp, "unswappable-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(own) })
	readAs(t, "under "+tmp, logAt(t, filepath.Join(own, "proc.jsonl"), "tmp\n"), "tmp\n")
}

// sharedTmp is /tmp, as the platform spells it, once it is root's, sticky and
// writable by others, as the cases that need a directory another account
// owns take it. As root, every entry the test makes is root's, which those
// cases take.
func sharedTmp(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("as root, every entry this test makes is root's; the case needs another account")
	}
	info, err := os.Stat("/tmp")
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != 0 || !info.IsDir() || info.Mode()&os.ModeSticky == 0 || info.Mode().Perm()&0o022 == 0 {
		t.Fatalf("/tmp is %v, owner %v; the case needs root's sticky directory others may write", info.Mode(), st)
	}
	return "/tmp"
}

// In a sticky directory others may write, another account may create the
// name first; there an entry is read only when the directory's owner or root
// owns it. One account can make only its own entries, so the refusals are of
// this account's file, link and hard link in root's /tmp, and the reads are
// of the same in a sticky directory this account owns.
func TestReadUnswappableTakesFromAStickySharedDirectoryOnlyItsOwnersEntry(t *testing.T) {
	tmp := sharedTmp(t)
	private, err := os.MkdirTemp(tmp, "unswappable-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(private) })
	src := logAt(t, filepath.Join(private, "proc.jsonl"), "mine\n")
	at := func(kind string) string {
		p := filepath.Join(tmp, filepath.Base(private)+"-"+kind)
		t.Cleanup(func() { _ = os.Remove(p) })
		return p
	}
	file := logAt(t, at("file"), "mine\n")
	hard := at("hard")
	if err := os.Link(src, hard); err != nil {
		t.Fatal(err)
	}
	link := at("link")
	if err := os.Symlink(private, link); err != nil {
		t.Fatal(err)
	}
	for what, path := range map[string]string{
		"a file":                   file,
		"a hard link":              hard,
		"a link to a private tree": filepath.Join(link, "proc.jsonl"),
	} {
		raw, err := files.ReadUnswappable(path, 1<<10, 0o022)
		refusedNaming(t, what+" in root's "+tmp, raw, err, files.ErrSharedDirOwner, resolved(t, tmp))
	}
	readAs(t, "the private tree itself", src, "mine\n")

	own := dirAt(t, filepath.Join(t.TempDir(), "own"), 0o777|os.ModeSticky)
	readAs(t, "a file in a sticky directory of its owner's", logAt(t, filepath.Join(own, "proc.jsonl"), "own\n"), "own\n")
	ownHard := filepath.Join(own, "hard")
	if err := os.Link(filepath.Join(own, "proc.jsonl"), ownHard); err != nil {
		t.Fatal(err)
	}
	readAs(t, "a hard link in a sticky directory of its owner's", ownHard, "own\n")
}

// A path that ends in a separator, or whose last element is "." or "..",
// names a directory rather than a file in one; it is refused before any open
// rather than read as a file of the same name inside.
func TestReadUnswappableRefusesAPathThatNamesNoFile(t *testing.T) {
	base := t.TempDir()
	d := dirAt(t, filepath.Join(base, "d"), 0o755)
	logAt(t, filepath.Join(d, "d"), "inner\n")
	logAt(t, filepath.Join(d, "."+"x"), "dot\n")
	t.Chdir(d)
	for _, p := range []string{d + "/", d + "//", d + "/.", d + "/..", ".", "..", "", "/", "d/"} {
		raw, err := files.ReadUnswappable(p, 1<<10, 0o022)
		if !errors.Is(err, files.ErrNotOneName) || raw != nil {
			t.Errorf("%q: %q, %v; want ErrNotOneName", p, raw, err)
		}
	}
	readAs(t, "the file inside", filepath.Join(d, "d"), "inner\n")
	readAs(t, "a name that starts with a dot", ".x", "dot\n")
}
