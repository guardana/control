package change_test

import (
	"io/fs"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestUndoPutsTheOldFileBack byte for byte, keeps the backup, and does nothing
// the second time or before the first apply.
func TestUndoPutsTheOldFileBack(t *testing.T) {
	r := newRig(t)
	nothing := change.Outcome{Did: "nothing-to-undo", Path: r.client}
	before := tree(t, r.base)
	if out := r.undo(t); !reflect.DeepEqual(out, nothing) {
		t.Errorf("%+v before the first apply", out)
	}
	unchanged(t, r.base, before)
	for range 2 {
		r.apply(t)
		backup := read(t, r.backup(t))
		remove(t, r.config)
		out := r.undo(t)
		if !reflect.DeepEqual(out, change.Outcome{Did: "undone", Path: r.client, Backup: r.backup(t)}) {
			t.Errorf("%+v", out)
		}
		r.showsNothing(t, out, nil)
		holds(t, r.client, file, 0o600)
		holds(t, r.backup(t), backup, 0o600)
		r.leaves(t, filepath.Base(r.backup(t)))
		before = tree(t, r.base)
		if out := r.undo(t); !reflect.DeepEqual(out, nothing) {
			t.Errorf("the second undo: %+v", out)
		}
		unchanged(t, r.base, before)
		// The next round applies the plan again, at a later time.
		write(t, r.config, planeYAML)
		r.Now = r.Now.Add(time.Hour)
	}
	if _, b, err := change.Recorded(r.PlanFile, r.State); err != nil || !b.CreatedAt.Equal(made) {
		t.Errorf("the backup is of %v with %v, want the first apply's time", b.CreatedAt, err)
	}
}

func TestUndoRefusesALaterEdit(t *testing.T) {
	t.Run("before it", func(t *testing.T) {
		r := newRig(t)
		r.apply(t)
		write(t, r.client, changed+" ")
		r.refuses(t, change.Undo, change.ErrEdited)
		holds(t, r.client, changed+" ", 0o600)
		remove(t, r.client)
		r.refuses(t, change.Undo, change.ErrEdited)
	})
	for name, seam := range map[string]func(change.TestCleanup, func()){
		"before the open": change.SetAfterJudged, "before the exchange": change.SetBeforeExchange,
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.apply(t)
			seam(t, func() { write(t, r.client, changed+" ") })
			r.fails(t, change.Undo, change.ErrEdited)
			holds(t, r.client, changed+" ", 0o600)
		})
	}
}

// TestUndoRefusesWhatApplyRefuses of the file and of the directory for
// backups, and any backup but the one Apply kept.
func TestUndoRefusesWhatApplyRefuses(t *testing.T) {
	other := func(pairs ...string) func(*testing.T, *rig) {
		return func(t *testing.T, r *rig) {
			body := read(t, r.backup(t))
			remove(t, r.backup(t))
			write(t, r.backup(t), swap(t, body, pairs...))
		}
	}
	for name, c := range map[string]struct {
		lay  func(*testing.T, *rig)
		want []error
	}{
		"a link at the file": {func(t *testing.T, r *rig) {
			rename(t, r.client, filepath.Join(r.base, "away"))
			link(t, filepath.Join(r.base, "away"), r.client)
		}, []error{change.ErrFile, files.ErrLink}},
		"a second name":             {func(t *testing.T, r *rig) { hardLink(t, r.client, filepath.Join(r.base, "second")) }, []error{change.ErrNames}},
		"a file group may read":     {func(t *testing.T, r *rig) { chmod(t, r.client, 0o640) }, []error{change.ErrFileMode}},
		"an open state directory":   {func(t *testing.T, r *rig) { chmod(t, r.State, 0o750) }, []error{change.ErrState, files.ErrMode}},
		"no backup":                 {func(t *testing.T, r *rig) { remove(t, r.backup(t)) }, []error{change.ErrNoBackup}},
		"a backup group may read":   {func(t *testing.T, r *rig) { chmod(t, r.backup(t), 0o640) }, []error{change.ErrBackup, files.ErrMode}},
		"a backup others may write": {func(t *testing.T, r *rig) { chmod(t, r.backup(t), 0o602) }, []error{change.ErrBackup, files.ErrMode}},
		"a backup that is a link": {func(t *testing.T, r *rig) {
			rename(t, r.backup(t), filepath.Join(r.base, "away"))
			link(t, filepath.Join(r.base, "away"), r.backup(t))
		}, []error{change.ErrBackup, files.ErrLink}},
		"a backup that is a directory": {func(t *testing.T, r *rig) {
			remove(t, r.backup(t))
			write(t, filepath.Join(r.backup(t), "x"), "")
		}, []error{change.ErrBackup, files.ErrNotRegular}},
		"a backup that is too large": {func(t *testing.T, r *rig) {
			body := read(t, r.backup(t))
			write(t, r.backup(t), body+strings.Repeat(" ", 2<<20+1-len(body)))
		}, []error{change.ErrBackup, files.ErrTooLarge}},
		"a backup of another file":       {other("/work/", "/wark/"), []error{change.ErrOtherBackup}},
		"a backup of another plan":       {func(t *testing.T, r *rig) { other(sum(read(t, r.PlanFile)), sum("another"))(t, r) }, []error{change.ErrOtherBackup}},
		"a backup of another change":     {other(sum(changed), sum("another")), []error{change.ErrOtherBackup}},
		"a backup of other bytes":        {other(`"file_base64": "ey`, `"file_base64": "eS`), []error{change.ErrBackupMalformed}},
		"a backup of consistent others":  {func(t *testing.T, r *rig) { r.forgeBackup(t) }, []error{change.ErrOtherBackup}},
		"a backup of a mode that widens": {other(`"mode": "0600"`, `"mode": "0666"`), []error{change.ErrBackupMalformed}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.apply(t)
			c.lay(t, r)
			r.refuses(t, change.Undo, c.want...)
		})
	}
}

// forgeBackup puts a backup under the plan's name that holds another file and
// its digest.
func (r *rig) forgeBackup(t *testing.T) {
	t.Helper()
	b, err := change.ReadBackup([]byte(read(t, r.backup(t))))
	if err != nil {
		t.Fatal(err)
	}
	b.File, b.Before = []byte("another"), sum("another")
	raw, err := change.EncodeBackup(b)
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.backup(t), string(raw))
}

// TestUndoLetsNobodyReadMore: the old file may hold what the new one does not.
func TestUndoLetsNobodyReadMore(t *testing.T) {
	for _, c := range []struct{ was, is, want fs.FileMode }{
		{0o600, 0o644, 0o600}, {0o644, 0o600, 0o600}, {0o644, 0o644, 0o644}, {0o755, 0o644, 0o644},
	} {
		r := newRig(t)
		chmod(t, r.client, c.was)
		r.apply(t)
		chmod(t, r.client, c.is)
		r.undo(t)
		holds(t, r.client, file, c.want)
	}
}

// TestRecordedIsWhatWasApplied, whatever became of the client's file.
func TestRecordedIsWhatWasApplied(t *testing.T) {
	r := newRig(t)
	if p, b, err := change.Recorded(r.PlanFile, r.State); err == nil || !reflect.DeepEqual(p, change.Plan{}) || !reflect.DeepEqual(b, change.Backup{}) {
		t.Errorf("before the apply: %+v and a backup of %s with %v", p, b.CreatedAt, err)
	}
	r.apply(t)
	write(t, r.client, "")
	p, b, err := change.Recorded(r.PlanFile, r.State)
	want := change.Backup{
		Kind: "mcp-setup-backup/v1alpha1", PlanSHA256: sum(read(t, r.PlanFile)), Path: r.client,
		Before: sum(file), After: sum(changed), Mode: "0600", CreatedAt: made, File: []byte(file),
	}
	if err != nil || !reflect.DeepEqual(p, r.plan) || !reflect.DeepEqual(b, want) {
		t.Errorf("the plan and the backup of %s differ, with %v", b.CreatedAt, err)
	}
}
