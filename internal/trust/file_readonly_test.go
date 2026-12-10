package trust_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/trust"
)

// readOnlyPort opens a port over the roster at path that only reads the
// floor at floor.
func readOnlyPort(t *testing.T, path, floor string) trust.Roster {
	t.Helper()
	roster, err := trust.Open(t.Context(), trust.Config{Root: public("root"), RosterID: "roster-a", Path: path, FloorDir: floor,
		FloorReadOnly: true, Clock: func() time.Time { return clockAt(t, "2026-10-30T12:00:00Z") }})
	if err != nil {
		t.Fatal(err)
	}
	return roster
}

// floorFiles is every file of the floor directory with its bytes and
// modification time.
func floorFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name())) //nolint:gosec // G304: a file of the test's own floor
		if err != nil {
			t.Fatal(err)
		}
		out[e.Name()] = info.ModTime().String() + " " + string(raw)
	}
	return out
}

// TestAReadOnlyPortJudgesTheFloorAndNeverRaisesIt: under a floor a writing
// port raised to serial 5, a port that only reads it refuses serial 4 and
// another serial 5, and takes the floor's own serial 5 and serial 6, which
// leaves the floor at serial 5 with every file as it was; a writing port
// takes serial 6 into the floor.
func TestAReadOnlyPortJudgesTheFloorAndNeverRaisesIt(t *testing.T) {
	r := newRig(t, signed(t, doc(5, "alice", "bob")))
	wantKey(t, "bob at serial 5", r.lookup(t, "bob"), "bob")
	dir := filepath.Dir(r.path)
	at := func(name string, serial int64, names ...string) string {
		path := filepath.Join(dir, name)
		writeRoster(t, path, signed(t, doc(serial, names...)))
		return path
	}
	before := floorFiles(t, r.floor)
	for name, c := range map[string]struct {
		path string
		want trust.Cause
	}{
		"a lower serial":                         {at("serial-4.json", 4, "alice", "bob"), trust.CauseBelowFloor},
		"the floor's serial with another digest": {at("forked-5.json", 5, "alice"), trust.CauseForked},
	} {
		wantNoKey(t, name, readOnlyPort(t, c.path, r.floor).Lookup(t.Context(), idOf("bob")), trust.StateUnavailable, c.want)
	}
	wantKey(t, "bob at the floor's own serial", readOnlyPort(t, r.path, r.floor).Lookup(t.Context(), idOf("bob")), "bob")
	above := at("serial-6.json", 6, "alice", "carol")
	wantKey(t, "carol at serial 6", readOnlyPort(t, above, r.floor).Lookup(t.Context(), idOf("carol")), "carol")
	if f, err := policystate.ReadAuthority(r.floor, "roster-a"); err != nil || f.Serial != 5 {
		t.Errorf("the floor after a read-only port took serial 6 = %+v, %v; want serial 5", f, err)
	}
	after := floorFiles(t, r.floor)
	for name, was := range before {
		if after[name] != was {
			t.Errorf("a read-only port changed the floor's %s: %q -> %q", name, was, after[name])
		}
	}
	if len(after) != len(before) {
		t.Errorf("a read-only port changed the floor's files: %v -> %v", before, after)
	}
	writeRoster(t, r.path, signed(t, doc(6, "alice", "carol")))
	wantKey(t, "carol at serial 6 through the writing port", r.lookup(t, "carol"), "carol")
	if f, err := policystate.ReadAuthority(r.floor, "roster-a"); err != nil || f.Serial != 6 {
		t.Errorf("the floor after the writing port took serial 6 = %+v, %v; want serial 6", f, err)
	}
}

// TestAReadOnlyPortRefusesAFloorItCannotRead: a floor directory not there
// and one listing another roster id are each unavailable.
func TestAReadOnlyPortRefusesAFloorItCannotRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "roster.json")
	writeRoster(t, path, signed(t, doc(1, "alice")))
	other := filepath.Join(dir, "floor-z")
	if err := policystate.InitAuthority(t.Context(), other, "roster-z"); err != nil {
		t.Fatal(err)
	}
	for name, floor := range map[string]string{"a floor not there": filepath.Join(dir, "absent"), "a floor of another roster id": other} {
		wantNoKey(t, name, readOnlyPort(t, path, floor).Lookup(t.Context(), idOf("alice")), trust.StateUnavailable, trust.CauseFloor)
	}
}
