package recovery_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/recovery"
)

// The approvals block of a directory plane, and of the same plane under the
// memory authority, which reads no directory.
const (
	directoryApprovals = "  authority: directory\n  dir: approvals\n  hold_journal_dir: holds\n"
	memoryApprovals    = "  authority: memory\n"
)

// treeAndDirs is every entry under dir by its slash path: a directory by its
// mode, a file by its mode and its bytes.
func treeAndDirs(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = info.Mode().String()
		if d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(p) //nolint:gosec // G304: a file under the test's own directory
		out[filepath.ToSlash(rel)] += " " + string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// reconfigure rewrites one text of p's configuration and loads it again.
func reconfigure(t *testing.T, p *plane, from, to string) {
	t.Helper()
	edit(t, p.path("plane.yaml"), from, to)
	p.load(t)
}

// backupNaming is a backup of p taken while its configuration says to where
// it said from. Every path and every byte of state in it is p's own, so what
// the manifest names is all that can refuse it.
func backupNaming(t *testing.T, p *plane, from, to string) string {
	t.Helper()
	reconfigure(t, p, from, to)
	dir := filepath.Join(t.TempDir(), "backup")
	if _, err := recovery.Backup(t.Context(), p.cfg, dir, t0); err != nil {
		t.Fatalf("Backup of %q: %v", to, err)
	}
	reconfigure(t, p, to, from)
	return dir
}

// countedRestore restores dir into p and returns how many writes the restore
// came to, whether or not one of them went through.
func countedRestore(t *testing.T, p *plane, dir string) (writes int, err error) {
	t.Helper()
	defer recovery.SetKillPoint(func(string) error {
		writes++
		return nil
	})()
	_, err = recovery.Restore(t.Context(), p.cfg, dir, restoreAt)
	return writes, err
}

// refusedUntouched fails unless a restore of dir into p is refused as want,
// saying says, before its first write, with p's tree and the temporary
// directory left as they were.
func refusedUntouched(t *testing.T, p *plane, dir string, want error, says string) {
	t.Helper()
	temporary := t.TempDir()
	t.Setenv("TMPDIR", temporary)
	before := treeAndDirs(t, p.root)
	writes, err := countedRestore(t, p, dir)
	if !errors.Is(err, want) || !strings.Contains(err.Error(), says) {
		t.Errorf("Restore = %v, want %v saying %q", err, want, says)
	}
	if writes != 0 {
		t.Errorf("the refused restore came to %d writes", writes)
	}
	if after := treeAndDirs(t, p.root); !maps.Equal(after, before) {
		t.Errorf("the refused restore changed the plane's tree:\n%v\nwas\n%v", after, before)
	}
	if left := treeAndDirs(t, temporary); len(left) != 1 {
		t.Errorf("the refused restore left %v in the temporary directory", left)
	}
}

type foreignCase struct{ name, from, to, says string }

var foreignScopes = []foreignCase{
	{"another tenant", "tenant_id: acme\n", "tenant_id: globex\n", "the backup is of globex/orders, the configuration names acme/orders"},
	{"another project", "project_id: orders\n", "project_id: billing\n", "the backup is of acme/billing, the configuration names acme/orders"},
}

// TestADirectoryRestoreRefusesAForeignBackup: a plane that lost its floors,
// runs and pauses, which a restore would write again, refuses a backup of
// another tenant or project before anything is written; the control is its
// own backup, of the same bytes, which restores all three.
func TestADirectoryRestoreRefusesAForeignBackup(t *testing.T) {
	for _, c := range foreignScopes {
		t.Run(c.name, func(t *testing.T) {
			p, own, rec := backedUp(t)
			foreign := backupNaming(t, p, c.from, c.to)
			removeAll(t, p, "floors", "runs", "pause/pause.json")
			refusedUntouched(t, p, foreign, recovery.ErrOtherPlane, c.says)
			if writes, err := countedRestore(t, p, own); err != nil || writes == 0 {
				t.Fatalf("the plane's own backup, the control: %d writes, %v", writes, err)
			}
			requireStamped(t, p)
			if got, _ := p.run(t, rec.ID); !got.ClosedAt.Equal(restoreAt) {
				t.Errorf("the control's run closed at %v", got.ClosedAt)
			}
		})
	}
}

// TestASignedRestoreRefusesAForeignBackup: the same under the signed
// authority, where a backup of another plane of the same tenant and project
// is refused too.
func TestASignedRestoreRefusesAForeignBackup(t *testing.T) {
	otherPlane := foreignCase{"another plane", "plane_id: plane-a\n", "plane_id: plane-b\n", "the backup is of plane plane-b, the configuration names plane-a"}
	for _, c := range append([]foreignCase{otherPlane}, foreignScopes...) {
		t.Run(c.name, func(t *testing.T) {
			p, own, rec := signedPlane(t)
			foreign := backupNaming(t, p, c.from, c.to)
			removeAll(t, p, "floors", "trust/floors", "pausefloor")
			refusedUntouched(t, p, foreign, recovery.ErrOtherPlane, c.says)
			if writes, err := countedRestore(t, p, own); err != nil || writes == 0 {
				t.Fatalf("the plane's own backup, the control: %d writes, %v", writes, err)
			}
			requireSignedFloors(t, p)
			if _, err := os.Lstat(p.path("runs/state/" + rec.ID + ".closed")); err != nil {
				t.Errorf("the control's run was not closed: %v", err)
			}
		})
	}
}

// TestAMemoryRestoreRefusesEveryBackup: the memory authority backs nothing
// up, so the backups are of the same plane under directory. A plane under
// memory refuses the foreign ones and its own alike, for its authority and
// before anything is written; the control is the plane's own backup once its
// configuration says directory again.
func TestAMemoryRestoreRefusesEveryBackup(t *testing.T) {
	p, own, _ := backedUp(t)
	backups := map[string]string{"its own": own}
	for _, c := range foreignScopes {
		backups[c.name] = backupNaming(t, p, c.from, c.to)
	}
	removeAll(t, p, "floors", "runs", "pause/pause.json")
	reconfigure(t, p, directoryApprovals, memoryApprovals)
	for name, dir := range backups {
		t.Run(name, func(t *testing.T) {
			refusedUntouched(t, p, dir, recovery.ErrMemory, `approvals.authority is "memory"`)
		})
	}
	reconfigure(t, p, memoryApprovals, directoryApprovals)
	if writes, err := countedRestore(t, p, own); err != nil || writes == 0 {
		t.Fatalf("the same backup under directory, the control: %d writes, %v", writes, err)
	}
	requireStamped(t, p)
}
