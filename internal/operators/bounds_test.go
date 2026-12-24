package operators_test

import (
	"errors"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
)

// The bounds docs/status.md states, written out so that moving a constant
// fails here.
const (
	statedTimeout  = 30 * time.Second
	statedInFlight = 256
)

func TestTheOperatorBoundsAreTheNumbersStated(t *testing.T) {
	if operators.MaxTimeout != statedTimeout || operators.MaxInFlight != statedInFlight || operators.MaxStatementBytes != 20480 {
		t.Errorf("a wait of %s, %d calls and a statement of %d bytes; want %s, %d and 20480",
			operators.MaxTimeout, operators.MaxInFlight, operators.MaxStatementBytes, statedTimeout, statedInFlight)
	}
}

// TestTheAuthorizersBoundsAreChecked: an authorizer starts at each bound and
// is refused just past it, and below zero.
func TestTheAuthorizersBoundsAreChecked(t *testing.T) {
	w := newWorld(t, standard())
	for _, c := range []struct {
		name   string
		bounds operators.Bounds
		want   error
	}{
		{"both bounds at their limits", operators.Bounds{Timeout: statedTimeout, InFlight: statedInFlight}, nil},
		{"a timeout a nanosecond over", operators.Bounds{Timeout: statedTimeout + 1}, operators.ErrConfig},
		{"one call too many", operators.Bounds{InFlight: statedInFlight + 1}, operators.ErrConfig},
		{"a negative timeout", operators.Bounds{Timeout: -1}, operators.ErrConfig},
		{"a negative number of calls", operators.Bounds{InFlight: -1}, operators.ErrConfig},
	} {
		if _, err := operators.NewAuthorizer("roster", w.roster, c.bounds); !errors.Is(err, c.want) {
			t.Errorf("%s = %v, want %v", c.name, err, c.want)
		}
	}
}

// TestAnAuthorizerHoldsItsCallsToItsBound: a call the roster never answers
// ends unavailable at the timeout and keeps its slot, so the next one is
// refused as busy and neither permits anything.
func TestAnAuthorizerHoldsItsCallsToItsBound(t *testing.T) {
	alice := authenticated(t, newWorld(t, standard()), "alice")
	stuck := &fakeRoster{release: make(chan struct{}), deaf: true}
	defer close(stuck.release)
	z := authorizer(t, stuck, operators.Bounds{Timeout: 20 * time.Millisecond, InFlight: 1})
	wantPerm(t, "the first call", z.Authorize(t.Context(), alice, approve("t1", "A")), operators.PermUnavailable, operators.CauseLate)
	wantPerm(t, "a call while the first still holds its slot", z.Authorize(t.Context(), alice, approve("t1", "A")), operators.PermUnavailable, operators.CauseBusy)
	if s := z.Status(); s.Counts[operators.CauseLate] != 1 || s.Counts[operators.CauseBusy] != 1 {
		t.Errorf("Status = %+v", s)
	}
}
