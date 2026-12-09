package operators_test

import (
	"context"
	"testing"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/trust"
)

// TestALookupAnswersWhetherTheRosterNamesTheKey: a key the roster names at
// any level is named, a key it does not name is unknown, and a roster that
// does not answer, none at all, and the zero lookup are unavailable; each
// answer is for the key asked about.
func TestALookupAnswersWhetherTheRosterNamesTheKey(t *testing.T) {
	w := newWorld(t, standard())
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	cases := []struct {
		name   string
		roster trust.Roster
		ctx    context.Context
		key    string
		state  trust.State
		cause  operators.Cause
	}{
		{"alice, who operates", w.roster, t.Context(), "alice", trust.StateKey, operators.CauseNone},
		{"bob, who reads A", w.roster, t.Context(), "bob", trust.StateKey, operators.CauseNone},
		{"a key the roster does not name", w.roster, t.Context(), "zed", trust.StateUnknownKey, operators.CauseNone},
		{"an ended context", w.roster, ended, "alice", trust.StateUnavailable, operators.CauseCanceled},
		{"a roster that is unavailable", &fakeRoster{answer: trust.Unavailable(trust.CauseExpired)}, t.Context(), "alice",
			trust.StateUnavailable, operators.CauseRosterUnavailable},
		{"no roster", nil, t.Context(), "alice", trust.StateUnavailable, operators.CauseRosterUnavailable},
	}
	for _, c := range cases {
		got := operators.LookupKey(c.ctx, c.roster, public(c.key))
		if got.State() != c.state || got.Cause() != c.cause || got.KeyID() != idOf(c.key) {
			t.Errorf("%s = %d %q for %q, want %d %q for %q", c.name, got.State(), got.Cause(), got.KeyID(), c.state, c.cause, idOf(c.key))
		}
	}
	var zero operators.KeyLookup
	if zero.State() != trust.StateUnavailable || zero.KeyID() != "" {
		t.Errorf("the zero lookup = %d for %q", zero.State(), zero.KeyID())
	}
}
