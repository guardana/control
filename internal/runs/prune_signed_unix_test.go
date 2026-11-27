//go:build unix

package runs_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// TestASignedArchiveReadsAsASignedLayoutNoPlaneOpens: the archive of a signed
// layout holds records/ alone, with records/'s marker and the pruned records
// byte for byte; the operator's reader lists them as it lists the live
// layout, and neither kind of plane opens it.
func TestASignedArchiveReadsAsASignedLayoutNoPlaneOpens(t *testing.T) {
	dir, a := newSigned(t)
	rec, _ := openSignedRoot(t, a, "alice")
	child, _, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: alice, Parent: rec.ID, TTL: time.Minute, Now: opened}, testSigner("alice"), alicesJudge)
	if err != nil {
		t.Fatal(err)
	}
	kept := []string{rec.ID + ".run.json", child.ID + ".run.json", "runs.meta"}
	before := readAll(t, filepath.Join(dir, "records"), kept)
	archive := filepath.Join(t.TempDir(), "archive")
	cut := opened.Add(2 * time.Hour)
	if got, err := a.Prune(t.Context(), runs.PruneRequest{ExpiredBefore: cut, Archive: archive, Now: cut}); err != nil || got.Runs != 2 {
		t.Fatalf("Prune = %+v, %v; want the tree of 2 runs", got, err)
	}
	expectRecordsAlone(t, archive, kept, before)
	r, err := runs.OpenAdmin(t.Context(), archive)
	if err != nil {
		t.Fatalf("the archive does not open as the live layout does: %v", err)
	}
	defer func() { _ = r.Close() }()
	l, err := r.List(t.Context(), 10)
	want := []string{rec.ID, child.ID}
	slices.Sort(want)
	if err != nil || !r.Signed() || !slices.Equal(listedIDs(l), want) {
		t.Errorf("the archive lists %v (signed %v), %v; want %v", listedIDs(l), r.Signed(), err, want)
	}
	if _, err := runs.OpenSignedPlane(archive, ownedHere); !errors.Is(err, runs.ErrLayout) {
		t.Errorf("a signed plane on the archive = %v, want ErrLayout", err)
	}
	if _, err := runs.OpenPlane(archive); !errors.Is(err, runs.ErrLayout) {
		t.Errorf("a plane on the archive = %v, want ErrLayout", err)
	}
}

// expectRecordsAlone holds archive to records/ alone, both of its owner's
// alone, records/ holding exactly before's names with their bytes.
func expectRecordsAlone(t *testing.T, archive string, names []string, before map[string][]byte) {
	t.Helper()
	if got := namesIn(t, archive); !slices.Equal(got, []string{"records"}) {
		t.Errorf("the archive holds %v, want records/ alone", got)
	}
	archived := filepath.Join(archive, "records")
	names = slices.Sorted(slices.Values(names))
	if got := namesIn(t, archived); !slices.Equal(got, names) {
		t.Errorf("the archive's records/ holds %v, want %v", got, names)
	}
	if after := readAll(t, archived, names); !mapsEqual(after, before) {
		t.Error("the archive's records/ differs from the records pruned")
	}
	for _, path := range []string{archive, archived} {
		if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: %v, %v; want mode 0700", path, info, err)
		}
	}
}

func listedIDs(l runs.Listing) []string {
	var ids []string
	for _, r := range l.Records {
		ids = append(ids, r.ID)
	}
	return ids
}

// TestASignedPruneRefusesAnArchiveUnderTheLayout: an archive whose path
// reaches anywhere under the layout's directory, however it is spelled, is
// refused by name before anything is made or removed, and the plane still
// starts.
func TestASignedPruneRefusesAnArchiveUnderTheLayout(t *testing.T) {
	dir, a := newSigned(t)
	rec, _ := openSignedRoot(t, a, "alice")
	links := t.TempDir()
	toState, toTop := filepath.Join(links, "state"), filepath.Join(links, "top")
	if err := errors.Join(os.Symlink(filepath.Join(dir, "state"), toState), os.Symlink(dir, toTop)); err != nil {
		t.Fatal(err)
	}
	cut := opened.Add(2 * time.Hour)
	for name, archive := range map[string]string{
		"in state/":                   filepath.Join(dir, "state", "archive"),
		"deep in records/":            filepath.Join(dir, "records", "x", "y"),
		"through a linked parent":     filepath.Join(toState, "archive"),
		"through a linked top":        filepath.Join(toTop, "state", "archive"),
		"through a link and then ..":  toState + "/../state/archive",
		"beside records/ past a link": toState + "/../archive",
		"the layout itself":           dir,
	} {
		_, err := a.Prune(t.Context(), runs.PruneRequest{ExpiredBefore: cut, Archive: archive, Now: cut})
		want := fmt.Sprintf("%q is under the runs directory %q", archive, dir)
		if !errors.Is(err, runs.ErrArchive) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: Prune = %v, want ErrArchive saying %s", name, err, want)
		}
	}
	if names := namesIn(t, filepath.Join(dir, "state")); len(names) != 0 {
		t.Errorf("state/ holds %v after the refusals, want nothing", names)
	}
	if _, err := os.Lstat(recordPath(dir, rec.ID)); err != nil {
		t.Errorf("a refused prune removed the record: %v", err)
	}
	signedPlane(t, dir, alicesJudge)
}
