package reaction_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stoplist"
)

// pacedVoucher is a rosterVoucher that answers each question after the
// nanoseconds it holds then, or refuses, as the operator ports do, when the
// read's context ends first. A test changes them while Run polls.
type pacedVoucher struct {
	*rosterVoucher
	after *atomic.Int64
}

func (v pacedVoucher) VouchContext(ctx context.Context, kind reaction.SignedKind, env reaction.Envelope) (reaction.Signer, error) {
	select {
	case <-time.After(time.Duration(v.after.Load())):
		return v.Vouch(kind, env)
	case <-ctx.Done():
		return reaction.Signer{}, fmt.Errorf("%w: %w", reaction.ErrUnanswered, ctx.Err())
	}
}

// pacedList is the options of a poller that reads a signed list stopping run-1
// every interval, under a pacedVoucher, and what paces it.
func pacedList(t *testing.T, interval time.Duration) (stoplist.Options, *atomic.Int64) {
	t.Helper()
	after := new(atomic.Int64)
	r := vouchedRoute(t, pacedVoucher{newRosterVoucher(), after})
	header, _ := signedHeaderLine(t, r, headerOpts{key: strangerKey()})
	dir := filepath.Join(t.TempDir(), "stops")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, stoplist.FileName), joinLines(header, signedStop(t, sProject)), 0o600); err != nil {
		t.Fatal(err)
	}
	return stoplist.Options{Dir: dir, Route: r, Interval: interval, Owner: stoplist.AnyOwner}, after
}

// movingClock is a plane's clock that reads sNow when it is made and moves
// with the time of the bubble it is made in.
func movingClock() func() time.Time {
	began := time.Now()
	return func() time.Time { return sNow.Add(time.Since(began)) }
}

// TestTheFirstReadAnswersForThreeIntervalsFromItsStart: a first read whose
// voucher takes two seconds, which the start bound allows, is dated at its
// start and answers for three poll intervals from there, not three times the
// bound, so by the end of a start this slow it is stale already.
func TestTheFirstReadAnswersForThreeIntervalsFromItsStart(t *testing.T) {
	const interval = 100 * time.Millisecond
	o, after := pacedList(t, interval)
	synctest.Test(t, func(t *testing.T) {
		o.Clock = movingClock()
		after.Store(int64(time.Second))
		p, err := stoplist.Open(o)
		if err != nil {
			t.Fatal(err)
		}
		s := p.Current()
		if took := o.Clock().Sub(sNow); s.State() != reaction.Stopped || !s.ReadAt().Equal(sNow) || took != 2*time.Second {
			t.Fatalf("a first read of %v: %v, read at %v; want stopped, read at its start, %v", took, s.State(), s.ReadAt(), sNow)
		}
		last := sNow.Add(3 * interval)
		if at := s.At(last); at.State() != reaction.Stopped {
			t.Errorf("three intervals from its start: %v %q, want stopped", at.State(), at.Cause())
		}
		for what, now := range map[string]time.Time{"past three intervals": last.Add(1), "at the end of the start": o.Clock()} {
			if at := s.At(now); at.State() != reaction.Unknown || at.Cause() != reaction.CauseStale {
				t.Errorf("%s: %v %q, want unknown with %q", what, at.State(), at.Cause(), reaction.CauseStale)
			}
		}
	})
}

// TestALaterPollIsHeldToOneInterval: once the poller is open, a voucher slower
// than the interval leaves a poll, the one Run makes on entry and the one it
// makes on a tick Unknown after one interval, whatever the start allowed: a
// longer wait would leave a new stop unseen behind the last read.
func TestALaterPollIsHeldToOneInterval(t *testing.T) {
	const interval = 100 * time.Millisecond
	const prompt, slow = int64(time.Millisecond), int64(2 * time.Second)
	o, after := pacedList(t, interval)
	synctest.Test(t, func(t *testing.T) {
		o.Clock = movingClock()
		after.Store(prompt)
		p, err := stoplist.Open(o)
		if err != nil {
			t.Fatal(err)
		}
		wantState := func(what string, s reaction.Snapshot, state reaction.State, cause reaction.Cause) {
			t.Helper()
			if s.State() != state || s.Cause() != cause {
				t.Errorf("%s: %v %q %s, want %v %q", what, s.State(), s.Cause(), s.Detail(), state, cause)
			}
		}
		after.Store(slow)
		began := time.Now()
		wantState("a later poll", p.Poll(), reaction.Unknown, reaction.CauseUnanswered)
		if took := time.Since(began); took != interval {
			t.Errorf("the poll took %v, want one interval, %v", took, interval)
		}
		after.Store(prompt)
		wantState("a poll answered inside the interval", p.Poll(), reaction.Stopped, "")

		after.Store(slow)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { p.Run(ctx); close(done) }()
		time.Sleep(interval + 10*time.Millisecond)
		wantState("the poll Run makes on entry", p.Current(), reaction.Unknown, reaction.CauseUnanswered)
		after.Store(prompt)
		time.Sleep(interval)
		wantState("a tick answered inside the interval", p.Current(), reaction.Stopped, "")
		after.Store(slow)
		time.Sleep(2 * interval)
		wantState("a tick past the interval", p.Current(), reaction.Unknown, reaction.CauseUnanswered)
		cancel()
		<-done
	})
}
