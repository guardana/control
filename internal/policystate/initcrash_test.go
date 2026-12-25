package policystate_test

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/policystate"
)

// initWrites is how a test has an init create a file and replace one.
type initWrites struct{ create, replace writeAs }

// cutInit runs the kind's init of its floor in dir through writes, one of
// which dies.
func (k crashKind) cutInit(t *testing.T, dir string, writes initWrites) {
	t.Helper()
	restoreCreate, restoreReplace := policystate.SetCreate(writes.create), policystate.SetReplace(writes.replace)
	err := k.init(t.Context(), dir)
	restoreReplace()
	restoreCreate()
	if !errors.Is(err, errCrash) {
		t.Fatalf("an init through a write that died: %v, want the write's error", err)
	}
}

// expectRefused expects the kind's floor in dir to be neither read nor
// raised, each answering want.
func (k crashKind) expectRefused(t *testing.T, what, dir string, want error) {
	t.Helper()
	if got, err := k.read(t.Context(), dir); !errors.Is(err, want) {
		t.Errorf("%s: the floor reads %+v, %v; want %v", what, got, err, want)
	}
	k.expectRaise(t, what, dir, floorAt{serial: 1, digest: d3, count: 1}, want)
}

// expectNames expects dir to hold exactly the files want.
func expectNames(t *testing.T, what, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s: the directory holds %q, want %q", what, got, want)
	}
}

// diesLinked is a create that dies once the name is made and before its
// temporary file, the same file under another name, is removed.
func diesLinked(root *os.Root, name string, body []byte, perm fs.FileMode) error {
	return errors.Join(files.CreateNoReplaceIn(root, name, body, perm), root.Link(name, leftover), errCrash)
}

// TestACrashBeforeAnInitsMarkerLeavesNoFloor: a directory with no marker is
// no floor directory, so nothing reads or raises a floor in it, and the init
// run again makes one.
func TestACrashBeforeAnInitsMarkerLeavesNoFloor(t *testing.T) {
	for _, k := range crashKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			dir := newDir(t)
			k.cutInit(t, dir, initWrites{cutAt(k.marker, files.CreateNoReplaceIn, diesBefore), files.ReplaceIn})
			expectNames(t, "after the crash", dir, leftover)
			k.expectRefused(t, "after the crash", dir, policystate.ErrNotStateDir)
			if err := k.init(t.Context(), dir); err != nil {
				t.Fatalf("the init run again: %v", err)
			}
			k.expectFloor(t, "after the init run again", dir, floorAt{})
		})
	}
}

// TestACrashBetweenAnInitsMarkerAndItsFloorFileRefuses: a floor directory
// whose floor file is missing answers no read and no raise, and no init
// makes the file, since a floor whose file was removed looks the same.
func TestACrashBetweenAnInitsMarkerAndItsFloorFileRefuses(t *testing.T) {
	for _, k := range crashKinds(t) {
		for what, c := range map[string]struct {
			create writeAs
			left   []string
		}{
			"once the marker is made":         {cutAt(k.marker, files.CreateNoReplaceIn, diesAfter(files.CreateNoReplaceIn)), []string{k.marker}},
			"while the floor file is written": {cutAt(k.file, files.CreateNoReplaceIn, diesBefore), []string{leftover, k.marker}},
		} {
			t.Run(k.name+", "+what, func(t *testing.T) {
				dir := newDir(t)
				k.cutInit(t, dir, initWrites{c.create, files.ReplaceIn})
				expectNames(t, "after the crash", dir, c.left...)
				k.expectRefused(t, "after the crash", dir, policystate.ErrNoFloor)
				if err := k.init(t.Context(), dir); !errors.Is(err, policystate.ErrFloorRemoved) {
					t.Errorf("the init run again: %v, want ErrFloorRemoved", err)
				}
				expectNames(t, "after the init run again", dir, c.left...)
				k.expectRefused(t, "after the init run again", dir, policystate.ErrNoFloor)
			})
		}
	}
}

// TestACrashOnceAnInitsFloorFileIsNamedLeavesTheEmptyFloor: the floor holds
// no serial, takes a raise beside the temporary file, and no init run again
// empties what was raised.
func TestACrashOnceAnInitsFloorFileIsNamedLeavesTheEmptyFloor(t *testing.T) {
	for _, k := range crashKinds(t) {
		t.Run(k.name, func(t *testing.T) {
			dir := newDir(t)
			k.cutInit(t, dir, initWrites{cutAt(k.file, files.CreateNoReplaceIn, diesLinked), files.ReplaceIn})
			expectNames(t, "after the crash", dir, leftover, k.marker, k.file)
			k.expectFloor(t, "after the crash", dir, floorAt{})
			five := floorAt{serial: 5, digest: d5}
			if k.name == "stops" || k.name == "detector" {
				five.count = 7
			}
			k.expectRaise(t, "after the crash", dir, five, nil)
			if err := k.init(t.Context(), dir); !errors.Is(err, policystate.ErrExists) {
				t.Errorf("the init run again: %v, want ErrExists", err)
			}
			k.expectFloor(t, "after the init run again", dir, five)
		})
	}
}

// secondIDs are the kinds whose directory lists several ids, each as the
// floor already there and the one a second init adds.
func secondIDs(t *testing.T) [][2]crashKind {
	return [][2]crashKind{
		{storeKind(t, policystate.KindPlane, idA, fileA), storeKind(t, policystate.KindPlane, idB, fileB)},
		{storeKind(t, policystate.KindSigner, idA, fileA), storeKind(t, policystate.KindSigner, idB, fileB)},
		{authorityKind(rosterA, authorityFileA), authorityKind(rosterB, authorityFileB)},
		{routeKind(routeA, routeFileA), routeKind(routeB, routeFileB)},
	}
}

// TestACrashWhileAnInitAddsAnIDLeavesTheFirstFloorAsItWas: at every step the
// floor already in the directory reads and refuses as before, and the id
// being added has no floor.
func TestACrashWhileAnInitAddsAnIDLeavesTheFirstFloorAsItWas(t *testing.T) {
	five := floorAt{serial: 5, digest: d5}
	for _, ids := range secondIDs(t) {
		first, added := ids[0], ids[1]
		for what, c := range map[string]struct {
			writes initWrites
			again  error
		}{
			"before the marker lists it":      {initWrites{files.CreateNoReplaceIn, cutAt(added.marker, files.ReplaceIn, diesBefore)}, nil},
			"once the marker lists it":        {initWrites{files.CreateNoReplaceIn, cutAt(added.marker, files.ReplaceIn, diesAfter(files.ReplaceIn))}, policystate.ErrFloorRemoved},
			"while its floor file is written": {initWrites{cutAt(added.file, files.CreateNoReplaceIn, diesBefore), files.ReplaceIn}, policystate.ErrFloorRemoved},
		} {
			t.Run(first.name+", "+what, func(t *testing.T) {
				dir := newDir(t)
				if err := first.init(t.Context(), dir); err != nil {
					t.Fatalf("init of the first id: %v", err)
				}
				first.expectRaise(t, "before the crash", dir, five, nil)
				added.cutInit(t, dir, c.writes)
				added.expectRefused(t, "after the crash", dir, policystate.ErrNoFloor)
				first.expectFloor(t, "after the crash", dir, five)
				if err := added.init(t.Context(), dir); !errors.Is(err, c.again) {
					t.Errorf("the init run again: %v, want %v", err, c.again)
				}
				first.expectFloor(t, "after the init run again", dir, five)
				first.expectRaise(t, "after the init run again", dir, floorAt{serial: 4, digest: d3}, first.below)
			})
		}
	}
}
