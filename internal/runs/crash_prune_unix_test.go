//go:build unix

package runs_test

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// pruneCut is when every run of a killed prune's tree has expired.
var pruneCut = opened.Add(2 * time.Hour)

// tree3 is an expired tree of a root, its child and its grandchild, root
// first, whose files stand in files beside the marker alone.
type tree3 struct {
	files  string
	admin  *runs.Admin
	ids    []string
	tokens []string
}

// recordSteps is the names of the tree's records as a prune removes them:
// the runs last first, each with what a crash left at its temporary name,
// then the root's.
func (r tree3) recordSteps() []string {
	root, child, grand := r.ids[0], r.ids[1], r.ids[2]
	return []string{
		grand + ".run.json", grand + ".run.tmp",
		child + ".run.json", child + ".run.tmp",
		root + ".run.tmp", root + ".run.json",
	}
}

func (r tree3) prune(t *testing.T, archived func(), archive string) (runs.Pruned, error) {
	t.Helper()
	req := runs.PruneRequest{Scope: ofAlice, ExpiredBefore: pruneCut, Archive: archive, Now: pruneCut}
	return r.admin.PruneStoppedAfterArchive(t.Context(), req, func() error { archived(); return nil })
}

// pruneKilledAt runs a prune that removes everything before steps[i] and
// nothing from there on, and holds the directory to exactly that and the
// archive to the tree whole as before gives it. It returns what stands.
func (r tree3) pruneKilledAt(t *testing.T, steps []string, i int, records string, before map[string][]byte) []string {
	t.Helper()
	archive := filepath.Join(t.TempDir(), "archive")
	restore := func() {}
	got, err := r.prune(t, func() { restore = stopAt(t, filepath.Join(r.files, steps[i])) }, archive)
	restore()
	if err == nil || len(got.Trees) != 0 {
		t.Fatalf("the prune stopped at %s = %+v, %v; want an error and no tree pruned", steps[i], got, err)
	}
	left := slices.Clone(steps[i:])
	slices.Sort(left)
	if names := namesIn(t, r.files); !slices.Equal(names, append(left, "runs.meta")) {
		t.Fatalf("stopped at %s the prune left %v, want %v and the marker", steps[i], names, left)
	}
	if after := readAll(t, filepath.Join(archive, records), namesOf(before)); !mapsEqual(after, before) {
		t.Errorf("the archive does not hold the tree as it was")
	}
	return left
}

func namesOf(files map[string][]byte) []string {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	return names
}

// recordsAmong is how many records names holds.
func recordsAmong(names []string) int {
	n := 0
	for _, name := range names {
		if strings.HasSuffix(name, ".run.json") {
			n++
		}
	}
	return n
}

// requireNoneServed holds p to refusing every run of the tree at the cutoff:
// as expired where its record is among left, and as unknown where it went.
func (r tree3) requireNoneServed(t *testing.T, p *runs.Plane, left []string) {
	t.Helper()
	for i, id := range r.ids {
		want := runs.CauseUnknown
		if slices.Contains(left, id+".run.json") {
			want = runs.CauseExpired
		}
		if _, err := p.Resolve(t.Context(), r.tokens[i], alice, pruneCut); causeOf(t, err) != want {
			t.Errorf("Resolve of run %d of the tree = %v, want %s", i, err, want)
		}
	}
}

// requireRerun prunes again into a new archive: a tree whose root's record
// stands goes with the records it has left, and any other is not found.
func (r tree3) requireRerun(t *testing.T, left []string) {
	t.Helper()
	got, err := r.prune(t, func() {}, filepath.Join(t.TempDir(), "again"))
	var trees []string
	if slices.Contains(left, r.ids[0]+".run.json") {
		trees = r.ids[:1]
	}
	if err != nil || !slices.Equal(got.Trees, trees) || got.Runs != recordsAmong(left) || len(got.Refused) != 0 || got.Foreign != 0 {
		t.Fatalf("the prune run again = %+v, %v; want the trees %v with %d runs and nothing refused", got, err, trees, recordsAmong(left))
	}
}

func newTree3(t *testing.T) (string, tree3) {
	t.Helper()
	dir, a, _ := setup(t)
	root, rootToken := openRoot(t, a)
	child, childToken := openUnder(t, a, root.ID, alice)
	grand, grandToken := openUnder(t, a, child.ID, alice)
	r := tree3{files: dir, admin: a, ids: []string{root.ID, child.ID, grand.ID}, tokens: []string{rootToken, childToken, grandToken}}
	for _, name := range []string{grand.ID + ".run.tmp", child.ID + ".run.tmp", root.ID + ".run.tmp", root.ID + ".state.tmp"} {
		writeFile(t, filepath.Join(dir, name), []byte("torn"))
	}
	return dir, r
}

// strandedTemporaries is, by the step a prune was killed at, what the next
// prune does not find of a run below the root: the temporary file of the one
// run whose record went just before.
func (r tree3) strandedTemporaries() map[int][]string {
	return map[int][]string{1: {r.ids[2] + ".run.tmp"}, 3: {r.ids[1] + ".run.tmp"}}
}

// TestAPruneKilledInsideARemovalIsFinishedByTheNext: stopped at each file up
// to the root's record, a prune leaves the root with the runs it did not
// reach, all expired, and run again it removes them and the state.
//
// It finds a tree by its records, so it neither removes nor names a file
// whose run's record went first: the root's state and lock, and what a crash
// left at a child's temporary name. No run is served from any of them.
func TestAPruneKilledInsideARemovalIsFinishedByTheNext(t *testing.T) {
	const steps = 9
	for i := range steps {
		dir, r := newTree3(t)
		root := r.ids[0]
		names := append(r.recordSteps(), root+".state.tmp", root+".state.json", root+".lock")
		if len(names) != steps {
			t.Fatalf("the removal has the steps %v, want %d", names, steps)
		}
		stranded := r.strandedTemporaries()
		stranded[6] = []string{root + ".lock", root + ".state.json", root + ".state.tmp"}
		stranded[7] = []string{root + ".lock", root + ".state.json"}
		stranded[8] = []string{root + ".lock"}
		t.Run("at the "+strings.TrimPrefix(names[i], "run-")[32:]+" of step "+string(rune('1'+i)), func(t *testing.T) {
			before := readAll(t, dir, []string{r.ids[0] + ".run.json", r.ids[1] + ".run.json", r.ids[2] + ".run.json", root + ".state.json", "runs.meta"})
			left := r.pruneKilledAt(t, names, i, ".", before)
			r.requireNoneServed(t, openPlane(t, dir), left)
			r.requireRerun(t, left)
			want := append(stranded[i], "runs.meta")
			if after := namesIn(t, dir); !slices.Equal(after, want) {
				t.Errorf("after the second prune the directory holds %v, want %v", after, want)
			}
		})
	}
}

// TestASignedPruneKilledInsideARemovalIsFinishedByTheNext: a signed prune
// removes records/ alone, the root's record last, so stopped at any file it
// leaves a tree the next prune finds and removes, short of the temporary
// file of a run whose record went just before. state/, the plane's, is as it
// was throughout.
func TestASignedPruneKilledInsideARemovalIsFinishedByTheNext(t *testing.T) {
	for i := range 6 {
		dir, a := newSigned(t)
		root, rootToken := openSignedRoot(t, a, "alice")
		child, childToken := openSignedChild(t, a, root.ID, opened)
		grand, grandToken := openSignedChild(t, a, child.ID, opened)
		r := tree3{files: filepath.Join(dir, "records"), admin: a, ids: []string{root.ID, child.ID, grand.ID}, tokens: []string{rootToken, childToken, grandToken}}
		steps := r.recordSteps()
		t.Run("at the "+strings.TrimPrefix(steps[i], "run-")[32:]+" of step "+string(rune('1'+i)), func(t *testing.T) {
			p := signedPlane(t, dir, alicesJudge)
			for _, token := range r.tokens {
				if _, err := p.Resolve(t.Context(), token, alice, opened); err != nil {
					t.Fatalf("a call of the live tree: %v", err)
				}
			}
			for _, id := range r.ids {
				writeFile(t, filepath.Join(r.files, id+".run.tmp"), []byte("torn"))
			}
			state := describeTree(t, filepath.Join(dir, "state"))
			before := readAll(t, r.files, []string{root.ID + ".run.json", child.ID + ".run.json", grand.ID + ".run.json", "runs.meta"})
			left := r.pruneKilledAt(t, steps, i, "records", before)
			next := signedPlane(t, dir, alicesJudge)
			if s, err := next.CarryCloses(t.Context(), 10, pruneCut); err != nil || s.Expired != recordsAmong(left) || s.Records != s.Expired {
				t.Errorf("CarryCloses at the restart = %+v, %v; want the records left, all expired", s, err)
			}
			r.requireNoneServed(t, next, left)
			r.requireRerun(t, left)
			want := append(r.strandedTemporaries()[i], "runs.meta")
			if after := namesIn(t, r.files); !slices.Equal(after, want) {
				t.Errorf("after the second prune records/ holds %v, want %v", after, want)
			}
			if after := describeTree(t, filepath.Join(dir, "state")); after != state {
				t.Errorf("state/ changed under the prunes, from\n%s\nto\n%s", state, after)
			}
		})
	}
}
