package trust_test

import (
	"testing"

	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/trust"
)

// TestAReadOnlyPortNeverTakesAnOlderRosterAfterTheFloorRefusedTheOneHeld:
// the floor is good, then cannot be read, then comes back lower while the
// roster file is an older one that still names bob, whom the roster held
// revoked.
func TestAReadOnlyPortNeverTakesAnOlderRosterAfterTheFloorRefusedTheOneHeld(t *testing.T) {
	r := newRig(t, signed(t, doc(3, "alice")))
	reader := readOnlyPort(t, r.path, r.floor)
	wantNoKey(t, "bob at serial 3", reader.Lookup(t.Context(), idOf("bob")), trust.StateUnknownKey, trust.CauseUnknownKey)
	putBack := moveFloorAway(t, r)
	wantNoKey(t, "alice while the floor cannot be read", reader.Lookup(t.Context(), idOf("alice")), trust.StateUnavailable, trust.CauseFloor)
	if err := policystate.InitAuthority(t.Context(), r.floor, "roster-a"); err != nil {
		t.Fatal(err)
	}
	older := signed(t, doc(2, "alice", "bob"))
	wantKey(t, "the control, bob through a port started under the lowered floor", otherPort(t, r, r.floor, older).Lookup(t.Context(), idOf("bob")), "bob")
	writeRoster(t, r.path, older)
	for range 2 {
		wantNoKey(t, "bob after the older roster is put back", reader.Lookup(t.Context(), idOf("bob")), trust.StateUnknownKey, trust.CauseUnknownKey)
	}
	putBack()
	writeRoster(t, r.path, signed(t, doc(3, "alice")))
	wantKey(t, "alice once the right floor is back", reader.Lookup(t.Context(), idOf("alice")), "alice")
	wantNoKey(t, "bob once the right floor is back", reader.Lookup(t.Context(), idOf("bob")), trust.StateUnknownKey, trust.CauseUnknownKey)
}

// TestStatusJudgesTheFloorWhenItIsAsked: no lookup runs between the floor's
// change and the status, as on an idle plane, and a status counts nothing.
func TestStatusJudgesTheFloorWhenItIsAsked(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice", "bob")))
	want := func(what string, health trust.Health, last trust.Cause) {
		t.Helper()
		s := r.roster.Status(t.Context())
		if s.Health != health || s.Last != last || s.Serial != 1 || s.Counts[trust.CauseBelowFloor] != 0 || s.Counts[trust.CauseFloor] != 0 {
			t.Errorf("%s: Status = %+v; want health %d, last %q, serial 1 held and nothing counted", what, s, health, last)
		}
	}
	want("the control", trust.HealthUsable, trust.CauseNone)
	putBack := moveFloorAway(t, r)
	want("a floor that cannot be read", trust.HealthUnavailable, trust.CauseFloor)
	putBack()
	want("the floor back", trust.HealthUsable, trust.CauseNone)
	otherPort(t, r, r.floor, signed(t, doc(2, "alice")))
	want("a floor another port raised", trust.HealthUnavailable, trust.CauseBelowFloor)
}

// TestARefusedNewRosterIsCountedUnderAFloorThatRefusesTheOneHeld: the floor
// is at serial 2, the port holds serial 1, and what its file offers next is
// refused for a cause of its own, counted beside the floor's.
func TestARefusedNewRosterIsCountedUnderAFloorThatRefusesTheOneHeld(t *testing.T) {
	otherID := doc(2, "alice")
	otherID["rosterId"] = "roster-z"
	for name, c := range map[string]struct {
		offered trust.Envelope
		cause   trust.Cause
	}{
		"signed by a key that is not the root": {signBody(t, trust.PayloadType, canonical(t, doc(2, "alice")), "mallory"), trust.CauseRefused},
		"of another roster id":                 {signed(t, otherID), trust.CauseOtherRoster},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, signed(t, doc(1, "alice")))
			otherPort(t, r, r.floor, signed(t, doc(2, "alice")))
			writeRoster(t, r.path, c.offered)
			wantNoKey(t, "alice", r.lookup(t, "alice"), trust.StateUnavailable, trust.CauseBelowFloor)
			s := r.roster.Status(t.Context())
			if s.Last != trust.CauseBelowFloor || s.Counts[c.cause] != 1 || s.Counts[trust.CauseBelowFloor] != 1 {
				t.Errorf("Status = %+v; want the floor's cause last, and it and %q counted once each", s, c.cause)
			}
		})
	}
}

// TestOneCauseMetTwiceAtOneLookupIsCountedOnce: the file offers serial 2 and
// the port holds serial 1, both under a floor at serial 3.
func TestOneCauseMetTwiceAtOneLookupIsCountedOnce(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice")))
	otherPort(t, r, r.floor, signed(t, doc(3, "alice")))
	writeRoster(t, r.path, signed(t, doc(2, "alice")))
	wantNoKey(t, "alice", r.lookup(t, "alice"), trust.StateUnavailable, trust.CauseBelowFloor)
	if n := r.roster.Status(t.Context()).Counts[trust.CauseBelowFloor]; n != 1 {
		t.Errorf("roster_below_floor counted %d times at one lookup, want 1", n)
	}
}
