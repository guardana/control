package change_test

import (
	"context"
	"encoding/base64"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// TestApplyChangesOneEntryAndKeepsTheOldFile holds both files to their bytes
// and modes, spelled here.
func TestApplyChangesOneEntryAndKeepsTheOldFile(t *testing.T) {
	for _, mode := range []fs.FileMode{0o600, 0o644, 0o400} {
		r := newRig(t)
		chmod(t, r.client, mode)
		out := r.apply(t)
		if want := (change.Outcome{Did: "applied", Path: r.client, Backup: r.backup(t)}); !reflect.DeepEqual(out, want) {
			t.Errorf("%+v, want %+v", out, want)
		}
		r.showsNothing(t, out, nil)
		holds(t, r.client, changed, mode)
		holds(t, r.backup(t), `{
  "kind": "mcp-setup-backup/v1alpha1",
  "plan_sha256": "`+sum(read(t, r.PlanFile))+`",
  "path": "`+r.client+`",
  "before_sha256": "`+sum(file)+`",
  "after_sha256": "`+sum(changed)+`",
  "mode": "`+map[fs.FileMode]string{0o600: "0600", 0o644: "0644", 0o400: "0400"}[mode]+`",
  "created_at": "2030-01-02T03:04:05Z",
  "file_base64": "`+base64.StdEncoding.EncodeToString([]byte(file))+`"
}
`, 0o600)
		r.leaves(t, filepath.Base(r.backup(t)))
	}
}

// TestTheLargestFileIsChangedAndPutBack: a file at its bound fits a backup.
func TestTheLargestFileIsChangedAndPutBack(t *testing.T) {
	body := file + strings.Repeat(" ", 1<<20-len(file))
	r := newRigOf(t, body)
	r.apply(t)
	holds(t, r.client, changed+strings.Repeat(" ", 1<<20-len(file)), 0o600)
	r.undo(t)
	holds(t, r.client, body, 0o600)
}

// TestApplyRefusesALink: a link is neither followed nor replaced, whatever it
// leads to.
func TestApplyRefusesALink(t *testing.T) {
	elsewhere := func(t *testing.T, r *rig, path string) string {
		away := filepath.Join(r.base, "away")
		rename(t, path, away)
		return away
	}
	for name, c := range map[string]struct {
		lay  func(*testing.T, *rig)
		want []error
	}{
		"at the file": {func(t *testing.T, r *rig) { link(t, elsewhere(t, r, r.client), r.client) }, []error{change.ErrFile, files.ErrLink}},
		"to a file beside it": {func(t *testing.T, r *rig) {
			rename(t, r.client, filepath.Join(r.project, "real"))
			link(t, "real", r.client)
		}, []error{change.ErrFile, files.ErrLink}},
		"to nothing":    {func(t *testing.T, r *rig) { remove(t, r.client); link(t, "gone", r.client) }, []error{change.ErrFile, files.ErrLink}},
		"a second name": {func(t *testing.T, r *rig) { hardLink(t, r.client, filepath.Join(r.base, "second")) }, []error{change.ErrNames}},
		"at the project": {func(t *testing.T, r *rig) { link(t, elsewhere(t, r, r.project), r.project) },
			[]error{change.ErrProject, files.ErrLink}},
		"at the state directory": {func(t *testing.T, r *rig) { link(t, elsewhere(t, r, r.State), r.State) },
			[]error{change.ErrState, files.ErrLink}},
		"with a separator after it": {func(t *testing.T, r *rig) {
			link(t, elsewhere(t, r, r.State), r.State)
			r.State += string(filepath.Separator)
		}, []error{change.ErrState, files.ErrLink}},
		"at the backup": {func(t *testing.T, r *rig) {
			r.apply(t)
			write(t, r.client, file)
			link(t, elsewhere(t, r, r.backup(t)), r.backup(t))
		}, []error{change.ErrBackup, files.ErrLink}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.lay(t, r)
			r.refuses(t, change.Apply, c.want...)
		})
	}
}

// TestTheFileReadIsTheOneJudged: another file with the same bytes was not
// judged, so nothing of it is kept.
func TestTheFileReadIsTheOneJudged(t *testing.T) {
	r := newRig(t)
	change.SetAfterJudged(t, func() {
		write(t, filepath.Join(r.base, "same"), file)
		rename(t, filepath.Join(r.base, "same"), r.client)
	})
	r.fails(t, change.Apply, change.ErrChanged, files.ErrNotJudged)
	holds(t, r.client, file, 0o600)
	r.leaves(t)
}

func hardLink(t testing.TB, from, to string) {
	t.Helper()
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
}

// TestALinkPutInOnceTheFileWasJudgedIsRefused holds the link, and the file it
// leads to, as they were put there.
func TestALinkPutInOnceTheFileWasJudgedIsRefused(t *testing.T) {
	for name, seam := range map[string]func(change.TestCleanup, func()){
		"before the open":     change.SetAfterJudged,
		"before the exchange": change.SetBeforeExchange,
	} {
		for _, dir := range []string{"work", "."} {
			r := newRig(t)
			away := filepath.Join(r.base, dir, "real")
			seam(t, func() { rename(t, r.client, away); link(t, away, r.client) })
			r.fails(t, change.Apply)
			holds(t, away, file, 0o600)
			if to, err := os.Readlink(r.client); err != nil || to != away {
				t.Errorf("%s: the name leads to %q, %v", name, to, err)
			}
		}
	}
}

// TestADirectoryPutInOnceItWasWalkedToIsRefused: the one opened is a copy
// that would pass, behind a link.
func TestADirectoryPutInOnceItWasWalkedToIsRefused(t *testing.T) {
	for want, dir := range map[error]func(*rig) string{
		change.ErrProject: func(r *rig) string { return r.project },
		change.ErrState:   func(r *rig) string { return r.State },
	} {
		r := newRig(t)
		other := filepath.Join(r.base, "other")
		if err := os.Mkdir(other, 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(other, filepath.Base(r.client)), file)
		change.SetAfterWalk(t, func(path string) {
			if path == dir(r) {
				rename(t, path, path+".away")
				link(t, other, path)
			}
		})
		r.fails(t, change.Apply, want, files.ErrNotJudged)
		holds(t, filepath.Join(other, filepath.Base(r.client)), file, 0o600)
		if got := names(t, other); len(got) != 1 {
			t.Errorf("the other directory holds %q", got)
		}
	}
}

func TestApplyRefusesWhatIsNoFile(t *testing.T) {
	r := newRig(t)
	remove(t, r.client)
	r.refuses(t, change.Apply, change.ErrChanged, fs.ErrNotExist)
	if err := os.Mkdir(r.client, 0o700); err != nil {
		t.Fatal(err)
	}
	r.refuses(t, change.Apply, change.ErrFile, files.ErrNotRegular)
	remove(t, r.client)
	write(t, r.client, file+strings.Repeat(" ", 1<<20+1-len(file)))
	r.refuses(t, change.Apply, change.ErrFile, files.ErrTooLarge)
}

// TestApplyRefusesAnUnsafeOwnerOrMode: each check of an owner is the one that
// asks for the account at its turn.
func TestApplyRefusesAnUnsafeOwnerOrMode(t *testing.T) {
	uid := os.Geteuid()
	for turn, want := range map[int]error{1: change.ErrPlanFile, 2: change.ErrFile, 3: change.ErrState, 4: change.ErrBackup} {
		r := newRig(t)
		r.apply(t)
		write(t, r.client, file)
		asked := 0
		change.SetAccount(t, func() int {
			if asked++; asked == turn {
				return uid + 1
			}
			return uid
		})
		r.refuses(t, change.Apply, want, files.ErrOwner)
	}
	for mode, bad := range map[fs.FileMode]bool{
		0o600: false, 0o644: false, 0o400: false, 0o444: false, 0o755: false, 0o664: true, 0o646: true, 0o666: true, 0o620: true, 0o602: true,
		0o640: true, 0o604: true, 0o610: true, 0o645: true, 0o600 | fs.ModeSetuid: true,
	} {
		r := newRig(t)
		change.SetAccount(t, os.Geteuid)
		chmod(t, r.client, mode)
		if bad {
			r.refuses(t, change.Apply, change.ErrFileMode)
			continue
		}
		r.apply(t)
		holds(t, r.client, changed, mode)
		r.undo(t)
		holds(t, r.client, file, mode)
	}
}

// TestAnEditBetweenPlanAndApplyIsRefused: the other writer's bytes remain,
// whenever they came.
func TestAnEditBetweenPlanAndApplyIsRefused(t *testing.T) {
	edited := swap(t, file, "/data", "/date")
	t.Run("before", func(t *testing.T) {
		r := newRig(t)
		write(t, r.client, edited)
		r.refuses(t, change.Apply, change.ErrChanged)
		r.leaves(t)
	})
	inPlace := func(t *testing.T, r *rig) { write(t, r.client, edited) }
	replaced := func(t *testing.T, r *rig) {
		write(t, filepath.Join(r.base, "new"), edited)
		rename(t, filepath.Join(r.base, "new"), r.client)
	}
	for name, edit := range map[string]func(*testing.T, *rig){"in place": inPlace, "by a rename": replaced} {
		for at, seam := range map[string]func(change.TestCleanup, func()){
			"before the open": change.SetAfterJudged, "once the backup is kept": change.SetAfterBackup, "before the exchange": change.SetBeforeExchange,
		} {
			t.Run(name+" "+at, func(t *testing.T) {
				r := newRig(t)
				seam(t, func() { edit(t, r) })
				r.fails(t, change.Apply, change.ErrChanged)
				holds(t, r.client, edited, 0o600)
				if got := names(t, r.project); len(got) != 1 {
					t.Errorf("the project holds %q", got)
				}
			})
		}
	}
	t.Run("a file taken away", func(t *testing.T) {
		r := newRig(t)
		change.SetBeforeExchange(t, func() { remove(t, r.client) })
		r.fails(t, change.Apply, change.ErrChanged)
		if got := names(t, r.project); got != nil {
			t.Errorf("the project holds %q", got)
		}
	})
}

// TestAPlanThatWouldBeAnotherIsRefused changes one thing the plan was made
// from, the client's file excepted.
func TestAPlanThatWouldBeAnotherIsRefused(t *testing.T) {
	home := func(body string) func(*testing.T, *rig) {
		return func(t *testing.T, r *rig) {
			write(t, r.path(t, r.home, clients.HomeStateJSON), strings.ReplaceAll(body, "@", r.project))
		}
	}
	config := func(pairs ...string) func(*testing.T, *rig) {
		return func(t *testing.T, r *rig) { write(t, r.config, swap(t, planeYAML, pairs...)) }
	}
	state, _ := clients.Find(clients.HomeStateJSON)
	for name, c := range map[string]struct {
		change func(*testing.T, *rig)
		want   []error
		says   string
	}{
		"nothing":                       {func(*testing.T, *rig) {}, nil, ""},
		"other projects in the home":    {home(`{"projects":{"/x":{},"/y":{}}}`), nil, ""},
		"a comment in the plane's file": {config("mode: OBSERVE\n", "mode: OBSERVE # as it was\n"), nil, "the plane's configuration"},
		"the plane's port":              {config("127.0.0.1:8080", "127.0.0.1:8081"), nil, "the plane's configuration"},
		"the plane's mode":              {config("OBSERVE", "ENFORCE"), nil, "the plane's configuration"},
		"the plane on every address":    {config("127.0.0.1:8080", "0.0.0.0:8080"), []error{change.ErrNotLoopback}, ""},
		"the plane's server":            {config("- files-server", "- other-server"), []error{change.ErrAnotherServer}, ""},
		"a plane that asks for a token": {config("  agent:\n", tokenFile+"  agent:\n"), []error{change.ErrTokenNeeded}, ""},
		"a plane that asks for a run":   {config("approvals:\n", runsDir+"approvals:\n"), []error{change.ErrRunToken}, ""},
		"the plane's file taken away":   {func(t *testing.T, r *rig) { remove(t, r.config) }, []error{change.ErrPlane}, ""},
		"a local server":                {home(`{"projects":{"@":{"mcpServers":{"files":{"command":"` + marker + `"}}}}}`), nil, "local-server"},
		"another spelling":              {home(`{"projects":{"@/":{}}}`), nil, "project-spelled-another-way"},
		"a home file that is no JSON":   {home(`{"` + marker), nil, "home-file-refused"},
		"a home file moved":             {func(_ *testing.T, r *rig) { r.env[state.MovedBy] = "/" + marker }, nil, "home-file-maybe-moved"},
		"an environment not known":      {func(_ *testing.T, r *rig) { r.LookupEnv = nil }, nil, "home-file-maybe-moved"},
		"no home":                       {func(t *testing.T, r *rig) { remove(t, r.home) }, []error{inventory.ErrRoot}, ""},
		"an administrator's file": {func(t *testing.T, _ *rig) {
			root := t.TempDir()
			change.SetManagedRoot(t, root)
			write(t, managedAt(t, root, change.System), marker)
		}, nil, "managed-file"},
	} {
		for _, dry := range []bool{true, false} {
			t.Run(name, func(t *testing.T) {
				r := newRig(t)
				r.DryRun = dry
				c.change(t, r)
				if c.want == nil && c.says == "" {
					r.apply(t)
					return
				}
				r.refuses(t, change.Apply, append(c.want, change.ErrStale)...)
				if _, err := change.Apply(context.Background(), r.Request); !strings.Contains(err.Error(), c.says) {
					t.Errorf("%v does not say %q", err, c.says)
				}
			})
		}
	}
}

// TestAForgedPlanIsNotApplied: each plan reads, and says of the file what the
// file does not.
func TestAForgedPlanIsNotApplied(t *testing.T) {
	for name, spoil := range map[string]func(*change.Plan){
		"another digest after": func(p *change.Plan) { p.After = sum("another file") },
		"an old entry of its own": func(p *change.Plan) {
			p.Old.Variables = p.Old.Variables[:1]
			p.Inventory.Files[0].Servers[1].Variables = p.Old.Variables
			p.NotPassed = nil
			p.Notes = slices.DeleteFunc(p.Notes, func(n change.Note) bool { return n == change.NoteVariables })
		},
	} {
		r := newRig(t)
		spoil(&r.plan)
		write(t, r.PlanFile, readsBack(t, r.plan))
		t.Run(name, func(t *testing.T) { r.refuses(t, change.Apply, change.ErrStale) })
	}
}

// TestAPlanKeepsTheOperatorsWord: a plan made on the word that two servers are
// one, and one that names a token's variable, are applied as they were made.
func TestAPlanKeepsTheOperatorsWord(t *testing.T) {
	r := newRig(t, "- files-server", "- other-server", "  agent:\n", tokenFile+"  agent:\n", "OBSERVE", "ENFORCE")
	r.apply(t)
	const entry = `{"type":"http","url":"http://127.0.0.1:8080/mcp","headers":{"Authorization":"Bearer ${PLANE_TOKEN}"}}`
	holds(t, r.client, swap(t, file, filesEntry, entry), 0o600)
}

func TestAPlanThatIsNotApplicableIsNotApplied(t *testing.T) {
	r := newRig(t)
	pl, err := change.ReadPlane(r.config)
	if err != nil {
		t.Fatal(err)
	}
	o := r.options(t, pl)
	o.Managed = change.ManagedPresent
	r.planned(t, o)
	r.refuses(t, change.Apply, change.ErrNotApplicable)
	write(t, r.client, changed)
	r.refuses(t, change.Apply, change.ErrNotApplicable)
}

// TestThePlansFileIsTheOperatorsAlone: whoever writes the plan chooses where
// the client goes.
func TestThePlansFileIsTheOperatorsAlone(t *testing.T) {
	for name, c := range map[string]struct {
		lay  func(*testing.T, *rig)
		want []error
	}{
		"group may write it":  {func(t *testing.T, r *rig) { chmod(t, r.PlanFile, 0o660) }, []error{change.ErrPlanFile, files.ErrMode}},
		"others may write it": {func(t *testing.T, r *rig) { chmod(t, r.PlanFile, 0o602) }, []error{change.ErrPlanFile, files.ErrMode}},
		"it is gone":          {func(t *testing.T, r *rig) { remove(t, r.PlanFile) }, []error{change.ErrPlanFile, fs.ErrNotExist}},
		"it is a directory":   {func(_ *testing.T, r *rig) { r.PlanFile = r.State }, []error{change.ErrPlanFile, files.ErrNotRegular}},
		"it is a link to it": {func(t *testing.T, r *rig) {
			at := filepath.Join(r.base, "link.json")
			link(t, r.PlanFile, at)
			r.PlanFile = at
		}, []error{change.ErrPlanFile, files.ErrLink}},
		"it is too large": {func(t *testing.T, r *rig) {
			body := read(t, r.PlanFile)
			write(t, r.PlanFile, body+strings.Repeat(" ", 1<<20+1-len(body)))
		}, []error{change.ErrPlanFile, files.ErrTooLarge}},
		"it is no plan":           {func(t *testing.T, r *rig) { write(t, r.PlanFile, `{"kind":"`+inventory.Kind+`"}`) }, []error{change.ErrKind}},
		"it is a plan and more":   {func(t *testing.T, r *rig) { write(t, r.PlanFile, read(t, r.PlanFile)+marker) }, []error{change.ErrMalformed, mcpsetup.ErrTrailing}},
		"its project is relative": {func(t *testing.T, r *rig) { t.Chdir(r.base); r.forgeProject(t, "work") }, []error{change.ErrProject}},
		"its project leads back": {func(t *testing.T, r *rig) { r.forgeProject(t, r.base+"/home/../work") },
			[]error{change.ErrProject}},
		"it is another system's": {func(t *testing.T, r *rig) {
			inv, err := inventory.Discover(inventory.Options{Projects: []string{r.project}, Home: r.home, System: "windows", LookupEnv: r.LookupEnv})
			if err != nil {
				t.Fatal(err)
			}
			r.plan.Inventory, r.plan.Path = inv, inv.Files[0].Path
			write(t, r.PlanFile, readsBack(t, r.plan))
		}, []error{change.ErrProject}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.lay(t, r)
			r.refuses(t, change.Apply, c.want...)
			r.refuses(t, change.Undo, c.want...)
			if _, _, err := change.Recorded(r.PlanFile, r.State); !errors.Is(err, c.want[0]) {
				t.Errorf("the record is read with %v, want %v", err, c.want[0])
			}
		})
	}
	r := newRig(t)
	chmod(t, r.PlanFile, 0o444)
	r.apply(t)
}

// forgeProject writes the plan with another spelling of its project.
func (r *rig) forgeProject(t *testing.T, project string) {
	t.Helper()
	p := r.plan
	rel := strings.TrimPrefix(p.Path, p.Project)
	p.Inventory.Projects = []string{project}
	p.Inventory.Files = slices.Clone(p.Inventory.Files)
	for i, f := range p.Inventory.Files {
		if f.Project != "" {
			p.Inventory.Files[i].Project, p.Inventory.Files[i].Path = project, project+strings.TrimPrefix(f.Path, p.Project)
		}
	}
	p.Project, p.Path = project, project+rel
	write(t, r.PlanFile, readsBack(t, p))
}

// TestASecondApplyWritesNothing: not to the file, not beside it and not to the
// backup, which it says is there or is not.
func TestASecondApplyWritesNothing(t *testing.T) {
	for name, c := range map[string]struct {
		lay  func(*testing.T, *rig)
		want error
	}{
		"with the backup":          {func(*testing.T, *rig) {}, nil},
		"without it":               {func(t *testing.T, r *rig) { remove(t, r.backup(t)) }, change.ErrNoBackup},
		"without its directory":    {func(t *testing.T, r *rig) { rename(t, r.State, r.State+".away") }, change.ErrState},
		"with one open to others":  {func(t *testing.T, r *rig) { chmod(t, r.backup(t), 0o644) }, change.ErrBackup},
		"with the plane elsewhere": {func(t *testing.T, r *rig) { remove(t, r.config) }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.apply(t)
			c.lay(t, r)
			before, info := tree(t, r.base), stat(t, r.client)
			for range 2 {
				out := r.apply(t)
				want := change.Outcome{Did: "already-applied", Path: r.client, Backup: r.backup(t), NoUndo: out.NoUndo}
				if c.want != nil {
					want.Backup = ""
				}
				if !reflect.DeepEqual(out, want) || !errors.Is(out.NoUndo, c.want) {
					t.Errorf("%+v, want %+v with %v", out, want, c.want)
				}
				r.showsNothing(t, out, out.NoUndo)
				r.DryRun = true
			}
			unchanged(t, r.base, before)
			if !os.SameFile(info, stat(t, r.client)) {
				t.Error("the file was replaced")
			}
		})
	}
}

func stat(t testing.TB, path string) fs.FileInfo {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// TestADryRunWritesNothing says what would be done, and refuses what would be
// refused.
func TestADryRunWritesNothing(t *testing.T) {
	r := newRig(t)
	r.DryRun = true
	before := tree(t, r.base)
	if out := r.apply(t); !reflect.DeepEqual(out, change.Outcome{Did: "would-apply", Path: r.client, Backup: r.backup(t)}) {
		t.Errorf("%+v", out)
	}
	unchanged(t, r.base, before)
	chmod(t, r.State, 0o750)
	r.refuses(t, change.Apply, change.ErrState)
	chmod(t, r.State, 0o700)
	write(t, r.backup(t), "{}")
	r.refuses(t, change.Apply, change.ErrBackupMalformed)
	remove(t, r.backup(t))

	r.DryRun = false
	r.apply(t)
	r.DryRun = true
	before = tree(t, r.base)
	if out := r.undo(t); !reflect.DeepEqual(out, change.Outcome{Did: "would-undo", Path: r.client, Backup: r.backup(t)}) {
		t.Errorf("%+v", out)
	}
	unchanged(t, r.base, before)
	remove(t, r.backup(t))
	r.refuses(t, change.Undo, change.ErrNoBackup)
}
