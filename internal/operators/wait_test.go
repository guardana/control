package operators_test

import (
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/trust"
)

// TestACallWaitsToItsBoundAndNoLonger: an authenticator and an authorizer
// take a roster's answer that comes a nanosecond inside the configured
// timeout, the longest one included, and give up at the timeout itself on
// one that comes a nanosecond after it.
func TestACallWaitsToItsBoundAndNoLonger(t *testing.T) {
	w := newWorld(t, standard())
	alice, statement := authenticated(t, w, "alice"), answer(t, "alice")
	key := w.roster.Lookup(t.Context(), idOf("alice"))
	ports := map[string]func(*testing.T, trust.Roster, operators.Bounds) operators.Cause{
		"an authenticator": func(t *testing.T, r trust.Roster, b operators.Bounds) operators.Cause {
			return authenticator(t, r, b).Authenticate(t.Context(), operators.ActApprove, statement).Cause()
		},
		"an authorizer": func(t *testing.T, r trust.Roster, b operators.Bounds) operators.Cause {
			return authorizer(t, r, b).Authorize(t.Context(), alice, approve("t1", "A")).Cause()
		},
	}
	for name, call := range ports {
		for _, timeout := range []time.Duration{time.Second, statedTimeout} {
			synctest.Test(t, func(t *testing.T) {
				for _, c := range []struct {
					answers, took time.Duration
					want          operators.Cause
				}{
					{timeout - 1, timeout - 1, operators.CauseNone},
					{timeout + 1, timeout, operators.CauseLate},
				} {
					r := &fakeRoster{answer: key, release: make(chan struct{}), deaf: true}
					time.AfterFunc(c.answers, func() { close(r.release) })
					began := time.Now()
					cause := call(t, r, operators.Bounds{Timeout: timeout})
					if took := time.Since(began); cause != c.want || took != c.took {
						t.Errorf("%s bounded to %s, answered after %s: cause %q after %s, want %q after %s",
							name, timeout, c.answers, cause, took, c.want, c.took)
					}
					// A late call holds its goroutine until the roster answers.
					time.Sleep(time.Second)
				}
			})
		}
	}
}
