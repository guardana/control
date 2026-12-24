package enforce_test

import (
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/enforceclient"
)

// clientPastExpiry is a reference client whose nth reading of the clock it
// shares with the receiver finds that by has passed.
func (r *rig) clientPastExpiry(t *testing.T, nth int64, by time.Duration) *enforceclient.Client {
	t.Helper()
	var reads atomic.Int64
	c, err := enforceclient.New(enforceclient.Config{Socket: r.socket, Token: runA, Timeout: 5 * time.Second, Now: func() time.Time {
		if reads.Add(1) == nth {
			r.clock.advance(by)
		}
		return r.clock.read()
	}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// The receiver has expired the handle when the client's abort arrives: the
// client ran nothing, takes the unknown handle as the end, and the sweep
// closes the execution as abandoned.
func TestAnExecutionThatExpiresUnrunEndsAbandoned(t *testing.T) {
	for _, tc := range []struct {
		name string
		nth  int64
	}{
		{"before the client reads the answer", 1},
		{"between the answer and the tool", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := defaults()
			r := newRig(t, o)
			var tl tool
			ans, err := r.clientPastExpiry(t, tc.nth, o.lifetime).Call(t.Context(), "refund", []byte(refund), tl.exec)
			if tl.ran != 0 || ans.Ran || !errors.Is(err, enforceclient.ErrAborted) || errors.Is(err, enforceclient.ErrRefused) {
				t.Fatalf("ran %d times, %v; want no run and an abort alone", tl.ran, err)
			}
			if n := r.runs.asked.Load(); n != 2 {
				t.Fatalf("%d requests, want the admit and one abort", n)
			}
			r.settle(t)
			if s := r.a.Stats(); s.Aborted != 0 || s.Completed != 0 {
				t.Fatalf("stats %+v; the receiver took an abort of an expired handle", s)
			}
			if n := r.a.Sweep(t.Context(), r.clock.read()); n != 1 || r.abandoned(t) != 1 {
				t.Fatalf("the sweep abandoned %d, recorded %d", n, r.abandoned(t))
			}
			want := []controlv1.EventKind{kindProposed, kindDecided, kindStarted, kindFailed}
			if got := r.kinds(); !slices.Equal(got, want) {
				t.Fatalf("trail %v, want %v", got, want)
			}
		})
	}
}

// The client and the receiver put the last usable instant at the same place.
func TestAnExecutionRunsUpToTheInstantBeforeItsExpiry(t *testing.T) {
	o := defaults()
	r := newRig(t, o)
	var tl tool
	ans, err := r.clientPastExpiry(t, 1, o.lifetime-time.Nanosecond).Call(t.Context(), "refund", []byte(refund), tl.exec)
	if err != nil || tl.ran != 1 || ans.Ending != recorded || r.count(kindDone) != 1 {
		t.Fatalf("ran %d times, ending %s, %v; trail %v", tl.ran, ans.Ending, err, r.kinds())
	}
}
