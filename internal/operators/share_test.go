package operators_test

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/trust"
)

// shareTimeout bounds each call of these tests, on synctest's clock.
const shareTimeout = time.Second

// heldRoster is a deaf fakeRoster that counts the lookups under way.
type heldRoster struct {
	fakeRoster
	under atomic.Int64
}

func (r *heldRoster) Lookup(ctx context.Context, id string) trust.Answer {
	r.under.Add(1)
	defer r.under.Add(-1)
	return r.fakeRoster.Lookup(ctx, id)
}

// hold has the roster keep each question from now on until letGo.
func (r *heldRoster) hold() { r.release = make(chan struct{}) }

func (r *heldRoster) letGo() {
	select {
	case <-r.release:
	default:
		close(r.release)
	}
}

// share is a port over a roster that keeps each question until letGo.
type share struct {
	roster *heldRoster
	ask    func(context.Context) operators.Cause
}

// shares runs test over an authenticator and an authorizer of each number of
// slots, with the number of them callers that wait may hold.
func shares(t *testing.T, test func(t *testing.T, s share, slots, waiting int)) {
	w := newWorld(t, standard())
	alice, statement := authenticated(t, w, "alice"), answer(t, "alice")
	key := w.roster.Lookup(t.Context(), idOf("alice"))
	for _, c := range []struct{ slots, waiting int }{{1, 1}, {2, 1}, {3, 1}, {4, 2}, {operators.DefaultInFlight, 8}} {
		for name, port := range map[string]func(*testing.T, trust.Roster, operators.Bounds) func(context.Context) operators.Cause{
			"an authenticator": func(t *testing.T, r trust.Roster, b operators.Bounds) func(context.Context) operators.Cause {
				a := authenticator(t, r, b)
				return func(ctx context.Context) operators.Cause {
					return a.Authenticate(ctx, operators.ActApprove, statement).Cause()
				}
			},
			"an authorizer": func(t *testing.T, r trust.Roster, b operators.Bounds) func(context.Context) operators.Cause {
				z := authorizer(t, r, b)
				return func(ctx context.Context) operators.Cause { return z.Authorize(ctx, alice, approve("t1", "A")).Cause() }
			},
		} {
			t.Run(fmt.Sprintf("%s of %d", name, c.slots), func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					r := &heldRoster{fakeRoster: fakeRoster{answer: key, deaf: true}}
					r.hold()
					defer r.letGo()
					test(t, share{r, port(t, r, operators.Bounds{Timeout: shareTimeout, InFlight: c.slots})}, c.slots, c.waiting)
				})
			})
		}
	}
}

// askAll asks n questions at once under ctx and returns their causes.
func (s share) askAll(ctx context.Context, n int) <-chan operators.Cause {
	out := make(chan operators.Cause, n)
	for range n {
		go func() { out <- s.ask(ctx) }()
	}
	return out
}

// requireUnder requires n lookups under way once every call that can go on
// has.
func (s share) requireUnder(t *testing.T, what string, n int) {
	t.Helper()
	synctest.Wait()
	if got := s.roster.under.Load(); got != int64(n) {
		t.Fatalf("%s: %d questions under way, want %d", what, got, n)
	}
}

// requireCauses requires n causes in out, each want.
func requireCauses(t *testing.T, what string, out <-chan operators.Cause, n int, want operators.Cause) {
	t.Helper()
	for range n {
		if got := <-out; got != want {
			t.Fatalf("%s: cause %q, want %q", what, got, want)
		}
	}
}

// TestCallersThatWaitLeaveTheOthersHalfTheSlots: in each of two rounds, four
// callers that wait come for each slot. Half the slots go to them, one of a
// port that has one. The others stand free for callers that do not wait, one
// more of whom is busy at once, and every caller that waits is answered in
// the end.
func TestCallersThatWaitLeaveTheOthersHalfTheSlots(t *testing.T) {
	shares(t, func(t *testing.T, s share, slots, waiting int) {
		for _, round := range []string{"the first round", "the second round"} {
			s.roster.hold()
			waits := s.askAll(operators.WaitForSlot(t.Context()), 4*slots)
			s.requireUnder(t, round+", callers that wait", waiting)
			others := s.askAll(t.Context(), slots-waiting)
			s.requireUnder(t, round+", the others beside them", slots)
			if cause := s.ask(t.Context()); cause != operators.CauseBusy {
				t.Fatalf("%s: one more caller: cause %q, want %q", round, cause, operators.CauseBusy)
			}
			s.roster.letGo()
			requireCauses(t, round+", a caller that does not wait", others, slots-waiting, operators.CauseNone)
			requireCauses(t, round+", a caller that waits", waits, 4*slots, operators.CauseNone)
			synctest.Wait()
		}
	})
}

// TestLateCallersThatWaitedKeepTheirShare: the roster lets go of no question.
// The callers that waited are given up on at the timeout, and their questions
// go on holding the share of the slots such callers have: more of them get no
// slot, and the rest still stand free for the others.
func TestLateCallersThatWaitedKeepTheirShare(t *testing.T) {
	shares(t, func(t *testing.T, s share, slots, waiting int) {
		waits := s.askAll(operators.WaitForSlot(t.Context()), waiting)
		s.requireUnder(t, "callers that wait", waiting)
		requireCauses(t, "a caller that waits", waits, waiting, operators.CauseLate)
		more := s.askAll(operators.WaitForSlot(t.Context()), slots)
		s.requireUnder(t, "more callers that wait", waiting)
		requireCauses(t, "one more caller that waits", more, slots, operators.CauseBusy)
		others := s.askAll(t.Context(), slots-waiting)
		s.requireUnder(t, "the others beside them", slots)
		s.roster.letGo()
		requireCauses(t, "a caller that does not wait", others, slots-waiting, operators.CauseNone)
	})
}

// TestACallerThatLeavesWhileItWaitsIsCanceled: a caller goes while it waits
// among more callers than may wait for a slot, or for a slot others hold. It
// is canceled there and then, never busy, and leaves its place to the next.
func TestACallerThatLeavesWhileItWaitsIsCanceled(t *testing.T) {
	shares(t, func(t *testing.T, s share, slots, waiting int) {
		others := s.askAll(t.Context(), slots)
		s.requireUnder(t, "callers that do not wait", slots)
		began := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), shareTimeout/2)
		defer cancel()
		requireCauses(t, "a caller that left", s.askAll(operators.WaitForSlot(ctx), 2*waiting), 2*waiting, operators.CauseCanceled)
		if took := time.Since(began); took != shareTimeout/2 {
			t.Errorf("the callers that left were answered after %s, want %s", took, shareTimeout/2)
		}
		next := s.askAll(operators.WaitForSlot(t.Context()), waiting)
		synctest.Wait()
		s.roster.letGo()
		requireCauses(t, "a caller that does not wait", others, slots, operators.CauseNone)
		requireCauses(t, "the next caller that waits", next, waiting, operators.CauseNone)
	})
}
