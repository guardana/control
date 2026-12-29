//go:build unix

package recovery_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/guardana/control/internal/recovery"
)

// refusedRestore restores dir over p, whose tree the refusal must leave as it
// was, and returns the refusal.
func refusedRestore(t *testing.T, p *plane, dir string) error {
	t.Helper()
	before := tree(t, p.root)
	_, err := recovery.Restore(t.Context(), p.cfg, dir, restoreAt)
	if err == nil {
		t.Fatal("the restore succeeded")
	}
	if after := tree(t, p.root); fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatal("a refused restore changed the plane's tree")
	}
	return err
}

// TestABackupFileThatCannotBeReadIsNotCalledTampered: a file, its directory
// or the manifest closed to the reading account is ErrUnread, naming the file
// and the system's reason, and the same backup restores once it is opened.
func TestABackupFileThatCannotBeReadIsNotCalledTampered(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a file its mode closes")
	}
	for _, c := range []struct {
		closed, named string
		mode          fs.FileMode
	}{
		{"pause/pause.json", "pause/pause.json", 0o600},
		{"pause", "pause/pause.json", 0o700},
		{recovery.ManifestName, recovery.ManifestName, 0o600},
	} {
		t.Run(c.closed, func(t *testing.T) {
			p, dir, _ := backedUp(t)
			at := filepath.Join(dir, filepath.FromSlash(c.closed))
			if err := os.Chmod(at, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(at, c.mode) })
			err := refusedRestore(t, p, dir)
			if !errors.Is(err, recovery.ErrUnread) || errors.Is(err, recovery.ErrTampered) || !errors.Is(err, fs.ErrPermission) {
				t.Errorf("err = %v, want ErrUnread and the system's reason", err)
			}
			if !strings.HasPrefix(err.Error(), c.named+": ") {
				t.Errorf("err = %v, want it to name %s first", err, c.named)
			}
			if err := os.Chmod(at, c.mode); err != nil {
				t.Fatal(err)
			}
			if _, err := recovery.Restore(t.Context(), p.cfg, dir, restoreAt); err != nil {
				t.Errorf("the control, the same backup opened again: %v", err)
			}
		})
	}
}

// refusedWhileClosed restores dir over p while at has the mode closed, and
// gives at the mode open again before it returns the refusal, which must have
// made no write, left the plane's tree as it was and no temporary directory.
func refusedWhileClosed(t *testing.T, p *plane, dir, at string, closed, open fs.FileMode) error {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a file its mode closes")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	writes := 0
	defer recovery.SetKillPoint(func(string) error { writes++; return nil })()
	before := tree(t, p.root)
	if err := os.Chmod(at, closed); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(at, open) })
	_, refusal := recovery.Restore(t.Context(), p.cfg, dir, restoreAt)
	if err := os.Chmod(at, open); err != nil {
		t.Fatal(err)
	}
	if refusal == nil {
		t.Fatal("the restore succeeded")
	}
	if after := tree(t, p.root); writes != 0 || fmt.Sprint(after) != fmt.Sprint(before) {
		t.Fatalf("a refused restore made %d writes or changed the plane's tree", writes)
	}
	left, err := os.ReadDir(tmp)
	if err != nil || len(left) != 0 {
		t.Fatalf("a refused restore left %v in the temporary directory, %v", left, err)
	}
	return refusal
}

// TestALiveStopListThatCannotBeReadIsNotCalledTheBackups: the plane's own
// stop list, or its directory, closed to the reading account refuses the
// restore of a good backup, naming the live file and not the backup.
func TestALiveStopListThatCannotBeReadIsNotCalledTheBackups(t *testing.T) {
	for _, c := range []struct {
		closed string
		mode   fs.FileMode
	}{
		{"stops/stops.jsonl", 0o600},
		{"stops", 0o700},
	} {
		t.Run(c.closed, func(t *testing.T) {
			p, dir, _ := stopsPlane(t)
			err := refusedWhileClosed(t, p, dir, p.path(c.closed), 0, c.mode)
			if errors.Is(err, recovery.ErrUnread) || !errors.Is(err, fs.ErrPermission) {
				t.Errorf("err = %v, want the system's reason and not ErrUnread", err)
			}
			if live := p.path("stops/stops.jsonl"); !strings.Contains(err.Error(), live) || strings.Contains(err.Error(), "of the backup") {
				t.Errorf("err = %v, want it to name %s and no file of the backup", err, live)
			}
			if _, err := recovery.Restore(t.Context(), p.cfg, dir, restoreAt); err != nil {
				t.Errorf("the control, the same plane opened again: %v", err)
			}
		})
	}
}

// TestABackupDirectoryThatCannotBeListedIsUnread: a directory of the backup
// whose names the system keeps from this account is ErrUnread, though every
// file the manifest names was read.
func TestABackupDirectoryThatCannotBeListedIsUnread(t *testing.T) {
	for _, c := range []struct {
		name, at string
		closed   fs.FileMode
	}{
		{"a listed directory that is only searched", "pause", 0o100},
		{"an added closed directory", "extra", 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, dir, _ := backedUp(t)
			at := filepath.Join(dir, c.at)
			if err := os.MkdirAll(at, 0o700); err != nil {
				t.Fatal(err)
			}
			err := refusedWhileClosed(t, p, dir, at, c.closed, 0o700)
			if !errors.Is(err, recovery.ErrUnread) || errors.Is(err, recovery.ErrTampered) || !errors.Is(err, fs.ErrPermission) {
				t.Errorf("err = %v, want ErrUnread and the system's reason", err)
			}
			if !strings.Contains(err.Error(), at) {
				t.Errorf("err = %v, want it to name %s", err, at)
			}
			if _, err := recovery.Restore(t.Context(), p.cfg, dir, restoreAt); err != nil {
				t.Errorf("the control, the same backup opened again: %v", err)
			}
		})
	}
}

// TestALinkToAClosedDirectoryIsUnread: a class directory replaced by a link
// is ErrUnread while the link's target is closed, and ErrUnlisted once the
// file behind it can be read.
func TestALinkToAClosedDirectoryIsUnread(t *testing.T) {
	p, dir, _ := backedUp(t)
	at := filepath.Join(dir, "pause")
	target := filepath.Join(t.TempDir(), "pause")
	if err := os.Rename(at, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
	if err := refusedWhileClosed(t, p, dir, target, 0, 0o700); !errors.Is(err, recovery.ErrUnread) || errors.Is(err, recovery.ErrTampered) {
		t.Errorf("err = %v, want ErrUnread", err)
	}
	if err := refusedRestore(t, p, dir); !errors.Is(err, recovery.ErrUnlisted) {
		t.Errorf("the control, the link's target opened again: err = %v, want ErrUnlisted", err)
	}
}

// TestABackupPathTheSystemRefusesIsUnread: a reason other than the file's
// mode is ErrUnread too, here a name longer than the system takes.
func TestABackupPathTheSystemRefusesIsUnread(t *testing.T) {
	p, dir, rec := backedUp(t)
	long := strings.Repeat("n", 300)
	editManifest(t, dir, func(s string) string { return strings.ReplaceAll(s, rec.ID+".run.json", long) })
	err := refusedRestore(t, p, dir)
	if !errors.Is(err, recovery.ErrUnread) || errors.Is(err, recovery.ErrTampered) || !errors.Is(err, syscall.ENAMETOOLONG) {
		t.Errorf("err = %v, want ErrUnread and the system's reason", err)
	}
}

// TestABackupFileThatIsNotTheManifestsIsTampered: where the file the manifest
// names is not there, or something else stands in its place or on its way,
// the refusal is ErrTampered and never ErrUnread.
func TestABackupFileThatIsNotTheManifestsIsTampered(t *testing.T) {
	remove := func(t *testing.T, path string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
	}
	link := func(t *testing.T, to, path string) {
		t.Helper()
		if err := os.Symlink(to, path); err != nil {
			t.Fatal(err)
		}
	}
	for name, spoil := range map[string]func(t *testing.T, dir, file string){
		"no file":        func(t *testing.T, _, file string) { remove(t, file) },
		"no directory":   func(t *testing.T, dir, _ string) { remove(t, dir) },
		"other bytes":    func(t *testing.T, _, file string) { appendTo(t, file, " ") },
		"a changed bit":  func(t *testing.T, _, file string) { flipBit(t, file, `"p1"`) },
		"a directory":    func(t *testing.T, _, file string) { remove(t, file); mkdir(t, file) },
		"a link to it":   func(t *testing.T, _, file string) { moveAway(t, file); link(t, file+".away", file) },
		"a looping link": func(t *testing.T, _, file string) { remove(t, file); link(t, file, file) },
		"a file for its directory": func(t *testing.T, dir, _ string) {
			remove(t, dir)
			if err := os.WriteFile(dir, nil, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		"a looping link for its directory": func(t *testing.T, dir, _ string) { remove(t, dir); link(t, dir, dir) },
	} {
		t.Run(name, func(t *testing.T) {
			p, backup, _ := backedUp(t)
			dir := filepath.Join(backup, "pause")
			spoil(t, dir, filepath.Join(dir, "pause.json"))
			if err := refusedRestore(t, p, backup); !errors.Is(err, recovery.ErrTampered) || errors.Is(err, recovery.ErrUnread) {
				t.Errorf("err = %v, want ErrTampered alone", err)
			}
		})
	}
}

// flipBit changes the lowest bit of the first letter of the quoted name in
// the file at path, which stays of the same length and as well formed.
func flipBit(t *testing.T, path, name string) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	if n := bytes.Count(raw, []byte(name)); n != 1 {
		t.Fatalf("%s holds %s %d times, want once: %s", path, name, n, raw)
	}
	raw[bytes.Index(raw, []byte(name))+1] ^= 1
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func moveAway(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+".away"); err != nil {
		t.Fatal(err)
	}
}
