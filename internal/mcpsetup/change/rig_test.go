package change_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// changed is file with its one entry changed.
var changed = strings.Replace(file, filesEntry, routed, 1)

// made is when each backup of a rig is made.
var made = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// rig is a setup with a plan in a file and a directory for its backup, all of
// it under one directory.
type rig struct {
	*setup
	base, client, config string
	change.Request
	plan change.Plan
}

func newRig(t testing.TB, pairs ...string) *rig {
	t.Helper()
	return newRigOf(t, file, pairs...)
}

func newRigOf(t testing.TB, body string, pairs ...string) *rig {
	t.Helper()
	change.SetManagedRoot(t, t.TempDir())
	s := newSetup(t, body)
	pl, config, err := planeAt(t, swap(t, planeYAML, pairs...))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{setup: s, base: filepath.Dir(s.project), client: s.path(t, s.project, clients.ProjectMCPJSON), config: config}
	r.PlanFile, r.State, r.Now = filepath.Join(r.base, "plan.json"), filepath.Join(r.base, "state"), made
	r.LookupEnv = func(name string) (string, bool) { v, set := s.env[name]; return v, set }
	if err := os.Mkdir(r.State, 0o700); err != nil {
		t.Fatal(err)
	}
	o := s.options(t, pl)
	if pl.Facts().Authenticator == "token_file" {
		o.AnotherServer, o.TokenVariable = true, "PLANE_TOKEN"
	}
	r.planned(t, o)
	return r
}

// planned makes the plan and writes its file.
func (r *rig) planned(t testing.TB, o change.Options) {
	t.Helper()
	r.plan = build(t, o)
	write(t, r.PlanFile, readsBack(t, r.plan))
}

// backup is where the plan's backup belongs.
func (r *rig) backup(t testing.TB) string {
	t.Helper()
	return filepath.Join(r.State, sum(read(t, r.PlanFile))[:32]+".backup.json")
}

func (r *rig) apply(t testing.TB) change.Outcome {
	t.Helper()
	out, err := change.Apply(context.Background(), r.Request)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (r *rig) undo(t testing.TB) change.Outcome {
	t.Helper()
	out, err := change.Undo(context.Background(), r.Request)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// act is Apply or Undo.
type act func(context.Context, change.Request) (change.Outcome, error)

// refuses holds an act to a refusal by each of want that changes no file.
func (r *rig) refuses(t *testing.T, do act, want ...error) {
	t.Helper()
	before := tree(t, r.base)
	r.fails(t, do, want...)
	unchanged(t, r.base, before)
}

// unchanged fails for each entry under root that is not as it was before.
func unchanged(t testing.TB, root string, before map[string]string) {
	t.Helper()
	after := tree(t, root)
	for _, path := range slices.Sorted(maps.Keys(after)) {
		if after[path] != before[path] {
			t.Errorf("%s is %q, was %q", path, after[path], before[path])
		}
	}
	for path := range before {
		if _, there := after[path]; !there {
			t.Errorf("%s is gone", path)
		}
	}
}

// fails holds an act to a refusal by each of want.
func (r *rig) fails(t *testing.T, do act, want ...error) {
	t.Helper()
	out, err := do(context.Background(), r.Request)
	if err == nil || !reflect.DeepEqual(out, change.Outcome{}) {
		t.Fatalf("%+v with %v, want a refusal", out, err)
	}
	for _, w := range want {
		if !errors.Is(err, w) {
			t.Errorf("%v, want %v", err, w)
		}
	}
	r.showsNothing(t, out, err)
}

// showsNothing holds what an act answers to nothing of the old file, as it is
// and as a backup spells it.
func (r *rig) showsNothing(t *testing.T, out change.Outcome, err error) {
	t.Helper()
	text := fmt.Sprintf("%+v %#v %v", out, out, err)
	refuseMarker(t, text)
	if strings.Contains(text, base64.StdEncoding.EncodeToString([]byte(r.file))[:24]) {
		t.Errorf("printed the backup's bytes: %s", text)
	}
}

// holds fails unless the file at path has the body and the mode.
func holds(t testing.TB, path, body string, mode fs.FileMode) {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := read(t, path); got != body || info.Mode() != mode {
		t.Errorf("%s holds %v\n%q\nwant %v\n%q", path, info.Mode(), got, mode, body)
	}
}

func read(t testing.TB, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// tree is every entry under root as it stands: its mode, when it was written
// to and what it holds.
func tree(t testing.TB, root string) map[string]string {
	t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		text := fmt.Sprintf("%v %v %d ", info.Mode(), info.ModTime(), info.Size())
		if info.Mode().IsRegular() && info.Mode().Perm()&0o400 != 0 {
			text += sum(read(t, path))
		}
		all[path] = text
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return all
}

// names is what the directory holds.
func names(t testing.TB, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, e := range entries {
		all = append(all, e.Name())
	}
	return all
}

// leaves fails unless the project and the state directory hold these names.
func (r *rig) leaves(t testing.TB, state ...string) {
	t.Helper()
	if got := names(t, r.project); !slices.Equal(got, []string{filepath.Base(r.client)}) {
		t.Errorf("the project holds %q", got)
	}
	if got := names(t, r.State); !slices.Equal(got, state) {
		t.Errorf("the state directory holds %q, want %q", got, state)
	}
}

func chmod(t testing.TB, path string, mode fs.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func link(t testing.TB, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

func rename(t testing.TB, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func remove(t testing.TB, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
