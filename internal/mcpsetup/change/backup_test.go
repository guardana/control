package change_test

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
)

// backupDocument is a backup in the format's own words. The body reads
// {"mcpServers":{}} in base64.
var backupDocument = `{
  "kind": "mcp-setup-backup/v1alpha1",
  "plan_sha256": "` + strings.Repeat("a1", 32) + `",
  "path": "/work/a/.mcp.json",
  "before_sha256": "` + sum(`{"mcpServers":{}}`) + `",
  "after_sha256": "` + strings.Repeat("b2", 32) + `",
  "mode": "0644",
  "created_at": "2030-01-02T03:04:05Z",
  "file_base64": "eyJtY3BTZXJ2ZXJzIjp7fX0="
}
`

func TestTheBackupsFormatIsReadAndWrittenAsItIs(t *testing.T) {
	want := change.Backup{
		Kind: "mcp-setup-backup/v1alpha1", PlanSHA256: strings.Repeat("a1", 32), Path: "/work/a/.mcp.json",
		Before: sum(`{"mcpServers":{}}`), After: strings.Repeat("b2", 32), Mode: "0644", CreatedAt: made, File: []byte(`{"mcpServers":{}}`),
	}
	b, err := change.ReadBackup([]byte(backupDocument))
	if err != nil || !reflect.DeepEqual(b, want) {
		t.Fatalf("read %+v with %v, want %+v", b, err, want)
	}
	if raw, err := change.EncodeBackup(b); err != nil || string(raw) != backupDocument {
		t.Errorf("written as\n%s with %v", raw, err)
	}
}

// TestReadBackupRefusesAnotherDocument changes one thing of a document that
// reads.
func TestReadBackupRefusesAnotherDocument(t *testing.T) {
	malformed := change.ErrBackupMalformed
	for name, c := range map[string]struct {
		old, with string
		want      error
	}{
		"a later kind":           {`v1alpha1`, `v1alpha2`, change.ErrBackupKind},
		"a plan":                 {`mcp-setup-backup`, `mcp-setup-plan`, change.ErrBackupKind},
		"no kind":                {`"kind": "mcp-setup-backup/v1alpha1",`, ``, malformed},
		"a member it lacks":      {`"path"`, `"MARKER": 1, "path"`, malformed},
		"a member twice":         {`"mode": "0644"`, `"mode": "0644", "mode": "0644"`, malformed},
		"another case":           {`"path"`, `"Path"`, malformed},
		"a member left out":      {`"mode": "0644",`, ``, malformed},
		"a null":                 {`"eyJtY3BTZXJ2ZXJzIjp7fX0="`, `null`, malformed},
		"a number for a path":    {`"/work/a/.mcp.json"`, `7`, malformed},
		"a second document":      {"\n}\n", "\n}\n{}", malformed},
		"a comment":              {`"path"`, `/* MARKER */ "path"`, malformed},
		"no digest of the plan":  {strings.Repeat("a1", 32), ``, malformed},
		"a short digest":         {strings.Repeat("a1", 32), strings.Repeat("a1", 31), malformed},
		"a digest in capitals":   {strings.Repeat("b2", 32), strings.Repeat("B2", 32), malformed},
		"a relative path":        {`"/work/a/.mcp.json"`, `"work/a/.mcp.json"`, malformed},
		"a path with a way back": {`"/work/a/.mcp.json"`, `"/work/../a/.mcp.json"`, malformed},
		"a change of nothing":    {strings.Repeat("b2", 32), sum(`{"mcpServers":{}}`), malformed},
		"another digest before":  {sum(`{"mcpServers":{}}`), sum(`MARKER`), malformed},
		"a mode others write":    {`"0644"`, `"0646"`, malformed},
		"a mode of the group's":  {`"0644"`, `"0640"`, malformed},
		"a mode past the nine":   {`"0644"`, `"4644"`, malformed},
		"a mode in another way":  {`"0644"`, `"644"`, malformed},
		"a mode in words":        {`"0644"`, `"rw-r--r--"`, malformed},
		"another zone":           {`05Z"`, `05+01:00"`, malformed},
		"no zone in another way": {`05Z"`, `05+00:00"`, malformed},
		"no time":                {`2030-01-02T03:04:05Z`, `0001-01-01T00:00:00Z`, malformed},
		"a time in words":        {`2030-01-02T03:04:05Z`, `MARKER`, malformed},
		"no base64":              {`eyJtY3BTZXJ2ZXJzIjp7fX0=`, `MARKER!`, malformed},
		"base64 with no end":     {`eyJtY3BTZXJ2ZXJzIjp7fX0=`, `eyJtY3BTZXJ2ZXJzIjp7fX0`, malformed},
		"base64 on two lines":    {`eyJtY3BTZXJ2`, `eyJtY3BTZXJ2\n`, malformed},
		"base64 with odd bits":   {`fX0=`, `fX1=`, malformed},
		"other bytes":            {`eyJt`, `eyJu`, malformed},
		"no bytes":               {`eyJtY3BTZXJ2ZXJzIjp7fX0=`, ``, malformed},
	} {
		b, err := change.ReadBackup([]byte(swap(t, backupDocument, c.old, c.with)))
		if !errors.Is(err, c.want) || !reflect.DeepEqual(b, change.Backup{}) {
			t.Errorf("%s: read %+v with %v, want %v", name, b, err, c.want)
			continue
		}
		refuseMarker(t, err.Error())
	}
	_, err := change.ReadBackup([]byte(`{"kind":"mcp-setup-plan/v1alpha1"}`))
	if err == nil || !strings.HasSuffix(err.Error(), "than mcp-setup-backup/v1alpha1: it is mcp-setup-plan/v1alpha1") {
		t.Errorf("another kind is not named: %v", err)
	}
}

func TestABackupIsBounded(t *testing.T) {
	fill := func(n int) []byte { return []byte(backupDocument + strings.Repeat(" ", n-len(backupDocument))) }
	if _, err := change.ReadBackup(fill(2 << 20)); err != nil {
		t.Errorf("2 MiB: %v", err)
	}
	if _, err := change.ReadBackup(fill(2<<20 + 1)); !errors.Is(err, change.ErrBackupTooLarge) {
		t.Errorf("2 MiB and a byte: %v", err)
	}
	// The path takes up what the base64 of a file leaves, four bytes at a time.
	b, err := change.ReadBackup([]byte(backupDocument))
	if err != nil {
		t.Fatal(err)
	}
	b.File = []byte(strings.Repeat(" ", 3<<18))
	b.Before = sum(string(b.File))
	raw, err := change.EncodeBackup(b)
	if err != nil {
		t.Fatal(err)
	}
	b.Path += strings.Repeat("p", 2<<20-len(raw))
	if raw, err := change.EncodeBackup(b); err != nil || len(raw) != 2<<20 {
		t.Fatalf("%d bytes with %v, want 2 MiB", len(raw), err)
	}
	b.Path += "p"
	if raw, err := change.EncodeBackup(b); !errors.Is(err, change.ErrBackupTooLarge) || raw != nil {
		t.Errorf("2 MiB and a byte: %d bytes with %v", len(raw), err)
	}
}

func TestEncodeBackupRefusesWhatItWouldNotRead(t *testing.T) {
	for name, spoil := range map[string]func(*change.Backup){
		"nothing":          func(b *change.Backup) { *b = change.Backup{} },
		"another kind":     func(b *change.Backup) { b.Kind = change.Kind },
		"no time":          func(b *change.Backup) { b.CreatedAt = time.Time{} },
		"a time of a zone": func(b *change.Backup) { b.CreatedAt = made.In(time.FixedZone("", 60)) },
		"a later year":     func(b *change.Backup) { b.CreatedAt = made.AddDate(9000, 0, 0) },
		"a path not UTF-8": func(b *change.Backup) { b.Path += "\xff" },
		"other bytes":      func(b *change.Backup) { b.File = []byte(marker) },
	} {
		b, err := change.ReadBackup([]byte(backupDocument))
		if err != nil {
			t.Fatal(err)
		}
		spoil(&b)
		raw, err := change.EncodeBackup(b)
		if err == nil || raw != nil {
			t.Errorf("%s: written as %s", name, raw)
			continue
		}
		refuseMarker(t, err.Error(), base64.StdEncoding.EncodeToString([]byte(err.Error())))
	}
}

// TestTheBackupsDirectoryIsTheOwnersAlone: it holds the credentials of the old
// file, and a project's directory is often committed.
func TestTheBackupsDirectoryIsTheOwnersAlone(t *testing.T) {
	inProject := func(path string) func(*testing.T, *rig) {
		return func(t *testing.T, r *rig) {
			r.State = filepath.Join(r.project, path)
			if err := os.MkdirAll(r.State, 0o700); err != nil {
				t.Fatal(err)
			}
			chmod(t, r.State, 0o700)
		}
	}
	for name, c := range map[string]struct {
		lay  func(*testing.T, *rig)
		want []error
	}{
		"group may list it":    {func(t *testing.T, r *rig) { chmod(t, r.State, 0o750) }, []error{change.ErrState, files.ErrMode}},
		"others may pass it":   {func(t *testing.T, r *rig) { chmod(t, r.State, 0o701) }, []error{change.ErrState, files.ErrMode}},
		"it is gone":           {func(t *testing.T, r *rig) { remove(t, r.State) }, []error{change.ErrState, os.ErrNotExist}},
		"none is named":        {func(t *testing.T, r *rig) { t.Chdir(r.State); r.State = "" }, []error{change.ErrState}},
		"it is a file":         {func(_ *testing.T, r *rig) { r.State = r.PlanFile }, []error{change.ErrState}},
		"it is the project":    {inProject("."), []error{change.ErrStateInProject}},
		"it is in the project": {inProject("a"), []error{change.ErrStateInProject}},
		"it is far in it":      {inProject("a/b/c"), []error{change.ErrStateInProject}},
		"a link leads in there": {func(t *testing.T, r *rig) {
			inProject("a/b")(t, r)
			link(t, filepath.Join(r.project, "a"), filepath.Join(r.base, "way"))
			r.State = filepath.Join(r.base, "way", "b")
		}, []error{change.ErrStateInProject}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.lay(t, r)
			r.refuses(t, change.Apply, c.want...)
			r.DryRun = true
			r.refuses(t, change.Apply, c.want...)
		})
	}
}

// TestADirectoryIsTheProjectByAnotherSpelling where the file system takes two
// spellings for one name.
func TestADirectoryIsTheProjectByAnotherSpelling(t *testing.T) {
	if !takesForOne(t, "name", "NAME") {
		t.Skip("the file system tells the case of a name")
	}
	r := newRig(t)
	if err := os.Mkdir(filepath.Join(r.project, "a"), 0o700); err != nil {
		t.Fatal(err)
	}
	r.State = filepath.Join(r.base, "WORK", "a")
	if _, err := os.Lstat(r.State); err != nil {
		t.Fatalf("the project's directory is not there in capitals: %v", err)
	}
	r.refuses(t, change.Apply, change.ErrStateInProject)
}

// TestALinkMayLeadToTheBackupsDirectory, as one does to a temporary directory
// on some systems. A directory beside the project with a longer name of the
// same beginning is not in it.
func TestALinkMayLeadToTheBackupsDirectory(t *testing.T) {
	r := newRig(t)
	link(t, r.base, filepath.Join(r.base, "way"))
	rename(t, r.State, r.project+"-state")
	r.State = r.project + "-state"
	want := r.backup(t)
	r.State = filepath.Join(r.base, "way", filepath.Base(r.State))
	if out := r.apply(t); out.Backup != want {
		t.Errorf("the backup is said to stand at %s, want %s", out.Backup, want)
	}
	holds(t, r.client, changed, 0o600)
}

// TestAnotherBackupUnderTheNameIsKept and stops the change.
func TestAnotherBackupUnderTheNameIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		pairs []string
		want  error
	}{
		"another time":        {[]string{"2030-01-02T03:04:05Z", "2029-01-02T03:04:05.5Z"}, nil},
		"other white space":   {[]string{"\n}\n", "}\n"}, change.ErrOtherBackup},
		"another mode":        {[]string{`"0600"`, `"0644"`}, change.ErrOtherBackup},
		"another path":        {[]string{"/work/", "/wark/"}, change.ErrOtherBackup},
		"another file after":  {[]string{sum(changed), sum("another")}, change.ErrOtherBackup},
		"one that is no such": {[]string{`"path"`, `"MARKER"`}, change.ErrBackupMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.apply(t)
			kept := swap(t, read(t, r.backup(t)), c.pairs...)
			write(t, r.backup(t), kept)
			write(t, r.client, file)
			for _, dry := range []bool{true, false} {
				r.DryRun = dry
				if c.want == nil {
					r.apply(t)
				} else {
					r.refuses(t, change.Apply, c.want)
				}
				holds(t, r.backup(t), kept, 0o600)
			}
		})
	}
}

// TestABackupAnotherApplyWroteMeanwhile is held to what one written before is.
func TestABackupAnotherApplyWroteMeanwhile(t *testing.T) {
	for with, want := range map[string]error{`"0600"`: nil, `"0644"`: change.ErrOtherBackup} {
		r := newRig(t)
		r.apply(t)
		kept := swap(t, read(t, r.backup(t)), `"0600"`, with)
		remove(t, r.backup(t))
		write(t, r.client, file)
		r.Now = made.Add(time.Hour)
		change.SetBeforeBackup(t, func() { write(t, r.backup(t), kept) })
		if want == nil {
			r.apply(t)
		} else {
			r.fails(t, change.Apply, want)
			holds(t, r.client, file, 0o600)
		}
		holds(t, r.backup(t), kept, 0o600)
		r.leaves(t, filepath.Base(r.backup(t)))
	}
}

// TestABackupThatCannotBeWrittenStopsTheChange: the file is not changed until
// the backup is kept.
func TestABackupThatCannotBeWrittenStopsTheChange(t *testing.T) {
	if !files.PermissionBits || os.Geteuid() == 0 {
		t.Skip("no permission bits hold here")
	}
	r := newRig(t)
	chmod(t, r.State, 0o500)
	r.refuses(t, change.Apply, change.ErrBackup, os.ErrPermission)
	chmod(t, r.State, 0o700)
	r.Now = time.Time{}
	r.refuses(t, change.Apply, change.ErrBackupMalformed)
}

// TestTheParsersRefusalReachesTheReader of a backup, and says where and not
// what.
func TestTheParsersRefusalReachesTheReader(t *testing.T) {
	_, err := change.ReadBackup(fmt.Appendf(nil, "{\n%q: }", marker))
	if !errors.Is(err, change.ErrBackupMalformed) || !errors.Is(err, mcpsetup.ErrSyntax) || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("%v", err)
	}
	refuseMarker(t, err.Error())
}
