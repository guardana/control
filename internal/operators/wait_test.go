package operators_test

import (
	"context"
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

// TestACallWaitsForASlotWithinItsTimeout: the one slot is taken when a call
// comes. Under WaitForSlot it takes the slot freed a nanosecond before the
// timeout, is busy at the timeout itself where none is freed, and canceled
// when its caller goes first. Without it the call is busy at once.
func TestACallWaitsForASlotWithinItsTimeout(t *testing.T) {
	w := newWorld(t, standard())
	alice, statement := authenticated(t, w, "alice"), answer(t, "alice")
	key := w.roster.Lookup(t.Context(), idOf("alice"))
	const timeout = time.Second
	for name, c := range map[string]struct {
		waits             bool
		freed, gone, took time.Duration
		want              operators.Cause
	}{
		"a slot freed in time":         {true, timeout - 1, time.Hour, timeout - 1, operators.CauseNone},
		"a slot freed too late":        {true, timeout + 1, time.Hour, timeout, operators.CauseBusy},
		"a caller that goes meanwhile": {true, timeout - 1, timeout / 2, timeout / 2, operators.CauseCanceled},
		"a call that does not wait":    {false, timeout - 1, time.Hour, 0, operators.CauseBusy},
	} {
		for port, call := range map[string]func(context.Context, *testing.T, trust.Roster) func() operators.Cause{
			"an authenticator": func(ctx context.Context, t *testing.T, r trust.Roster) func() operators.Cause {
				a := authenticator(t, r, operators.Bounds{Timeout: timeout, InFlight: 1})
				go a.Authenticate(t.Context(), operators.ActApprove, statement)
				return func() operators.Cause { return a.Authenticate(ctx, operators.ActApprove, statement).Cause() }
			},
			"an authorizer": func(ctx context.Context, t *testing.T, r trust.Roster) func() operators.Cause {
				z := authorizer(t, r, operators.Bounds{Timeout: timeout, InFlight: 1})
				go z.Authorize(t.Context(), alice, approve("t1", "A"))
				return func() operators.Cause { return z.Authorize(ctx, alice, approve("t1", "A")).Cause() }
			},
		} {
			t.Run(name+", "+port, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					ctx, cancel := context.WithTimeout(t.Context(), c.gone)
					defer cancel()
					if c.waits {
						ctx = operators.WaitForSlot(ctx)
					}
					r := &fakeRoster{answer: key, release: make(chan struct{}), deaf: true}
					ask := call(ctx, t, r)
					synctest.Wait()
					time.AfterFunc(c.freed, func() { close(r.release) })
					began := time.Now()
					cause := ask()
					if took := time.Since(began); cause != c.want || took != c.took {
						t.Errorf("cause %q after %s, want %q after %s", cause, took, c.want, c.took)
					}
					time.Sleep(2 * timeout)
				})
			})
		}
	}
}

// turnsRoster takes the next of turns over each lookup, whatever becomes of
// the caller.
type turnsRoster struct {
	fakeRoster
	turns chan time.Duration
}

func (r *turnsRoster) Lookup(context.Context, string) trust.Answer {
	time.Sleep(<-r.turns)
	return r.answer
}

// TestOneTimeoutBoundsTheWaitAndTheAnswer: a call waits half its timeout for
// the one slot, held by a call that waited for it or by one that did not, and
// the roster answers its question after the timeout. It is late at the
// timeout, not a whole timeout after it got the slot.
func TestOneTimeoutBoundsTheWaitAndTheAnswer(t *testing.T) {
	w := newWorld(t, standard())
	statement, key := answer(t, "alice"), w.roster.Lookup(t.Context(), idOf("alice"))
	const timeout = time.Second
	for name, holder := range map[string]func(context.Context) context.Context{
		"held by a call that waits":         operators.WaitForSlot,
		"held by a call that does not wait": func(ctx context.Context) context.Context { return ctx },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := &turnsRoster{fakeRoster{answer: key}, make(chan time.Duration, 2)}
				r.turns <- timeout / 2
				r.turns <- timeout * 3 / 4
				a := authenticator(t, r, operators.Bounds{Timeout: timeout, InFlight: 1})
				go a.Authenticate(holder(t.Context()), operators.ActApprove, statement)
				synctest.Wait()
				began := time.Now()
				cause := a.Authenticate(operators.WaitForSlot(t.Context()), operators.ActApprove, statement).Cause()
				if took := time.Since(began); cause != operators.CauseLate || took != timeout {
					t.Errorf("cause %q after %s, want %q after %s", cause, took, operators.CauseLate, timeout)
				}
				time.Sleep(timeout)
			})
		})
	}
}
