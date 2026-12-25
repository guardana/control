package trust_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/trust"
)

// otherPort opens a second writing port over the floor at floor, whose own
// roster file holds env, as a second plane sharing the floor would.
func otherPort(t *testing.T, r *rig, floor string, env trust.Envelope) trust.Roster {
	t.Helper()
	path := filepath.Join(t.TempDir(), "roster.json")
	writeRoster(t, path, env)
	port, err := trust.Open(t.Context(), trust.Config{Root: public("root"), RosterID: "roster-a", Path: path, FloorDir: floor,
		Clock: func() time.Time { return r.now }})
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// replaceFloor puts a fresh floor of roster-a at no serial in the place of
// r's, as a restore would, and returns what puts the first one back.
func replaceFloor(t *testing.T, r *rig) (putBack func()) {
	t.Helper()
	putBack = moveFloorAway(t, r)
	if err := policystate.InitAuthority(t.Context(), r.floor, "roster-a"); err != nil {
		t.Fatal(err)
	}
	return putBack
}

// moveFloorAway leaves no floor directory where r reads one, and returns
// what puts it back in the place of whatever stands there by then.
func moveFloorAway(t *testing.T, r *rig) (putBack func()) {
	t.Helper()
	away := filepath.Join(t.TempDir(), "floor")
	if err := os.Rename(r.floor, away); err != nil {
		t.Fatal(err)
	}
	return func() {
		t.Helper()
		if err := os.RemoveAll(r.floor); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(away, r.floor); err != nil {
			t.Fatal(err)
		}
	}
}

func wantFloor(t *testing.T, what string, r *rig, serial int64) {
	t.Helper()
	if f, err := policystate.ReadAuthority(r.floor, "roster-a"); err != nil || f.Serial != serial {
		t.Errorf("%s: the floor = %+v, %v; want serial %d", what, f, err, serial)
	}
}

// wantHeldRefused holds r's port to answering no key for any name while its
// status names the roster it still holds, unusable, with the floor's cause.
func wantHeldRefused(t *testing.T, what string, r *rig, held int64, cause trust.Cause) {
	t.Helper()
	for _, name := range []string{"alice", "bob", "mallory"} {
		wantNoKey(t, what+", "+name, r.lookup(t, name), trust.StateUnavailable, cause)
	}
	if s := r.roster.Status(t.Context()); s.Health != trust.HealthUnavailable || s.Last != cause || s.Counts[cause] < 3 || s.Serial != held {
		t.Errorf("%s: Status = %+v, want unavailable, %q last and counted, serial %d still held", what, s, cause, held)
	}
}

// TestAFloorAnotherPortRaisedStopsTheRosterHeld: a second port over the same
// floor takes serial 2, which revokes bob, while this port's roster file
// still names him at serial 1.
func TestAFloorAnotherPortRaisedStopsTheRosterHeld(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice", "bob")))
	wantKey(t, "bob at serial 1", r.lookup(t, "bob"), "bob")
	second := signed(t, doc(2, "alice"))
	wantNoKey(t, "bob through the port that took serial 2", otherPort(t, r, r.floor, second).Lookup(t.Context(), idOf("bob")),
		trust.StateUnknownKey, trust.CauseUnknownKey)
	wantHeldRefused(t, "serial 1 held under a floor at 2", r, 1, trust.CauseBelowFloor)
	wantFloor(t, "after the refusals", r, 2)
	writeRoster(t, r.path, second)
	wantKey(t, "alice once the file holds serial 2", r.lookup(t, "alice"), "alice")
	wantNoKey(t, "bob once the file holds serial 2", r.lookup(t, "bob"), trust.StateUnknownKey, trust.CauseUnknownKey)
}

// TestARosterFileRespelledStillMeetsTheFloor: the file's bytes change and
// the roster they carry does not.
func TestARosterFileRespelledStillMeetsTheFloor(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice", "bob")))
	raw, err := os.ReadFile(r.path)
	if err != nil {
		t.Fatal(err)
	}
	var spaced bytes.Buffer
	if err := json.Indent(&spaced, raw, "", "    "); err != nil || bytes.Equal(spaced.Bytes(), raw) {
		t.Fatalf("respelling the roster file: %v, or it did not change", err)
	}
	if err := os.WriteFile(r.path, spaced.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	wantKey(t, "bob from the respelled file", r.lookup(t, "bob"), "bob")
	if s := r.roster.Status(t.Context()); s.Last != trust.CauseNone {
		t.Fatalf("the respelled file was refused with %q", s.Last)
	}
	wantKey(t, "alice through the port that took serial 2", otherPort(t, r, r.floor, signed(t, doc(2, "alice"))).Lookup(t.Context(), idOf("alice")), "alice")
	wantHeldRefused(t, "the respelled serial 1 under a floor at 2", r, 1, trust.CauseBelowFloor)
}

// TestAFloorAtTheSerialHeldWithAnotherDigestStopsTheRosterHeld: the floor is
// replaced by one another serial 1, without bob, was taken into.
func TestAFloorAtTheSerialHeldWithAnotherDigestStopsTheRosterHeld(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice", "bob")))
	wantKey(t, "bob at serial 1", r.lookup(t, "bob"), "bob")
	putBack := replaceFloor(t, r)
	fork := signed(t, doc(1, "alice"))
	wantKey(t, "alice through the port that took the other serial 1", otherPort(t, r, r.floor, fork).Lookup(t.Context(), idOf("alice")), "alice")
	wantHeldRefused(t, "a floor forked from the roster held", r, 1, trust.CauseForked)
	writeRoster(t, r.path, fork)
	wantHeldRefused(t, "the fork offered to the port that holds the first", r, 1, trust.CauseForked)
	putBack()
	wantKey(t, "bob once the first floor is back", r.lookup(t, "bob"), "bob")
}

// TestAFloorUnreadableForAWhileStopsTheRosterHeldForThatWhile covers a floor
// directory not there and a floor file that holds no floor.
func TestAFloorUnreadableForAWhileStopsTheRosterHeldForThatWhile(t *testing.T) {
	damage := func(t *testing.T, r *rig) func() {
		t.Helper()
		floors, err := filepath.Glob(filepath.Join(r.floor, "*.authority.json"))
		if err != nil || len(floors) != 1 {
			t.Fatalf("the floor files = %v, %v; want one", floors, err)
		}
		was, err := os.ReadFile(floors[0])
		if err != nil {
			t.Fatal(err)
		}
		write := func(raw []byte) {
			t.Helper()
			if err := os.WriteFile(floors[0], raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		write([]byte("{}"))
		return func() { t.Helper(); write(was) }
	}
	for name, breakFloor := range map[string]func(*testing.T, *rig) func(){"no floor directory": moveFloorAway, "a floor file of no floor": damage} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, signed(t, doc(1, "alice", "bob")))
			wantKey(t, "bob before", r.lookup(t, "bob"), "bob")
			mend := breakFloor(t, r)
			wantHeldRefused(t, "while the floor cannot be read", r, 1, trust.CauseFloor)
			mend()
			wantKey(t, "bob once the floor can be read", r.lookup(t, "bob"), "bob")
			if s := r.roster.Status(t.Context()); s.Health != trust.HealthUsable || s.Last != trust.CauseNone {
				t.Errorf("Status once the floor can be read = %+v, want usable with no cause", s)
			}
		})
	}
}

// TestAFloorAtNoSerialStopsTheRosterHeldAndIsNotRaisedToIt: the lookup only
// reads the floor, so the roster held never fills an empty one; a newer
// roster does.
func TestAFloorAtNoSerialStopsTheRosterHeldAndIsNotRaisedToIt(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice", "bob")))
	wantKey(t, "bob at serial 1", r.lookup(t, "bob"), "bob")
	replaceFloor(t, r)
	wantHeldRefused(t, "a floor at no serial", r, 1, trust.CauseFloorNoSerial)
	if f, err := policystate.ReadAuthority(r.floor, "roster-a"); err != nil || f.HasSerial() {
		t.Errorf("the floor at no serial after the lookups = %+v, %v; want it still at no serial", f, err)
	}
	writeRoster(t, r.path, signed(t, doc(2, "alice")))
	wantKey(t, "alice at serial 2", r.lookup(t, "alice"), "alice")
	wantFloor(t, "after serial 2 is taken", r, 2)
}

// TestAnOlderRosterIsNeverTakenAfterTheFloorRefusedTheOneHeld: the floor is
// good, then cannot be read, then comes back lower, and by then the roster
// file is an older one that still names bob. A port started there takes it.
func TestAnOlderRosterIsNeverTakenAfterTheFloorRefusedTheOneHeld(t *testing.T) {
	older := signed(t, doc(2, "alice", "bob"))
	setup := func(t *testing.T) *rig {
		t.Helper()
		r := newRig(t, signed(t, doc(3, "alice")))
		wantNoKey(t, "bob at serial 3", r.lookup(t, "bob"), trust.StateUnknownKey, trust.CauseUnknownKey)
		moveFloorAway(t, r)
		wantHeldRefused(t, "while the floor cannot be read", r, 3, trust.CauseFloor)
		if err := policystate.InitAuthority(t.Context(), r.floor, "roster-a"); err != nil {
			t.Fatal(err)
		}
		return r
	}
	t.Run("a floor at the older serial", func(t *testing.T) {
		r := setup(t)
		wantKey(t, "the control, bob through a port started under the lowered floor", otherPort(t, r, r.floor, older).Lookup(t.Context(), idOf("bob")), "bob")
		writeRoster(t, r.path, older)
		for range 2 {
			wantNoKey(t, "bob after the older roster is put back", r.lookup(t, "bob"), trust.StateUnknownKey, trust.CauseUnknownKey)
			wantKey(t, "alice from the roster held", r.lookup(t, "alice"), "alice")
		}
		if s := r.roster.Status(t.Context()); s.Serial != 3 || s.Last != trust.CauseBelowFloor {
			t.Errorf("Status after the older roster = %+v, want serial 3 held and roster_below_floor last", s)
		}
		wantFloor(t, "after the older roster is refused", r, 2)
	})
	t.Run("a floor at no serial", func(t *testing.T) {
		r := setup(t)
		writeRoster(t, r.path, older)
		wantHeldRefused(t, "the older roster under a floor at no serial", r, 3, trust.CauseFloorNoSerial)
		if f, err := policystate.ReadAuthority(r.floor, "roster-a"); err != nil || f.HasSerial() {
			t.Errorf("the floor = %+v, %v; want the older roster never raised it", f, err)
		}
		wantKey(t, "the control, bob through a port started there", otherPort(t, r, r.floor, older).Lookup(t.Context(), idOf("bob")), "bob")
	})
}
