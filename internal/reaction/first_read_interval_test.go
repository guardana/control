package reaction_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stoplist"
)

// slowKind is a rosterVoucher that answers each question about a document
// of kind delay late, and every other at once.
type slowKind struct {
	*rosterVoucher
	kind  reaction.SignedKind
	delay *time.Duration
}

func (v slowKind) Vouch(kind reaction.SignedKind, env reaction.Envelope) (reaction.Signer, error) {
	if kind == v.kind {
		time.Sleep(*v.delay)
	}
	return v.rosterVoucher.Vouch(kind, env)
}

// TestALiftFirstReadPastThePollsIntervalIsUnknown: a list accepted with a
// stop and no lift, then a lift appended whose signer the voucher answers
// for only past the poll's interval, makes the poll unknown, the ports' own
// cause, rather than clear.
func TestALiftFirstReadPastThePollsIntervalIsUnknown(t *testing.T) {
	delay := new(time.Duration)
	r := vouchedRoute(t, slowKind{rosterVoucher: newRosterVoucher(), kind: reaction.VouchLift, delay: delay})
	header, head := signedHeaderLine(t, r, headerOpts{key: strangerKey()})
	stop := signedStop(t, sProject)
	dir := filepath.Join(t.TempDir(), "stops")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, stoplist.FileName)
	if err := os.WriteFile(file, joinLines(header, stop), 0o600); err != nil {
		t.Fatal(err)
	}
	p, err := stoplist.Open(stoplist.Options{Dir: dir, Route: r, Interval: 100 * time.Millisecond, Clock: func() time.Time { return sNow },
		Owner: stoplist.AnyOwner})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if s := p.Current(); s.State() != reaction.Stopped {
		t.Fatalf("the list with its stop: %v %q %s", s.State(), s.Cause(), s.Detail())
	}
	if err := os.WriteFile(file, joinLines(header, stop, liftOf(t, head, strangerKey(), 2)), 0o600); err != nil {
		t.Fatal(err)
	}
	*delay = 150 * time.Millisecond
	if s := p.Poll(); s.State() != reaction.Unknown || s.Cause() != reaction.CauseUnanswered {
		t.Errorf("a lift answered for past the interval: %v %q %s, want unknown with %q", s.State(), s.Cause(), s.Detail(), reaction.CauseUnanswered)
	}
	*delay = 0
	if s := p.Poll(); s.State() != reaction.Clear {
		t.Errorf("the lift answered for at once: %v %q %s, want clear", s.State(), s.Cause(), s.Detail())
	}
}

// lateVoucher is a rosterVoucher that, asked within a context, answers each
// question after has passed, or refuses, as the operator ports do, when the
// context ends first. Zero never answers.
type lateVoucher struct {
	*rosterVoucher
	after *time.Duration
}

func (v lateVoucher) VouchContext(ctx context.Context, kind reaction.SignedKind, env reaction.Envelope) (reaction.Signer, error) {
	var due <-chan time.Time
	if *v.after > 0 {
		due = time.After(*v.after)
	}
	select {
	case <-due:
		return v.Vouch(kind, env)
	case <-ctx.Done():
		return reaction.Signer{}, fmt.Errorf("%w: %w", reaction.ErrUnanswered, ctx.Err())
	}
}

// TestTheFirstReadIsHeldToTheStartBound: under an interval shorter than five
// seconds the first read of a signed list has five, and under a longer one
// the interval. The read asks about the route and then the header: answers
// that together come just inside the bound start the poller, and ones that
// together come just past it, or never, end in ErrNotServable at the bound.
func TestTheFirstReadIsHeldToTheStartBound(t *testing.T) {
	for _, c := range []struct{ interval, bound time.Duration }{
		{100 * time.Millisecond, 5 * time.Second},
		{time.Second, 5 * time.Second},
		{8 * time.Second, 8 * time.Second},
	} {
		after := new(time.Duration)
		*after = time.Millisecond
		r := vouchedRoute(t, lateVoucher{newRosterVoucher(), after})
		header, _ := signedHeaderLine(t, r, headerOpts{key: strangerKey()})
		dir := filepath.Join(t.TempDir(), "stops")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, stoplist.FileName), joinLines(header, signedStop(t, sProject)), 0o600); err != nil {
			t.Fatal(err)
		}
		o := stoplist.Options{Dir: dir, Route: r, Interval: c.interval, Clock: func() time.Time { return sNow }, Owner: stoplist.AnyOwner}
		synctest.Test(t, func(t *testing.T) {
			*after = c.bound/2 - time.Millisecond
			p, err := stoplist.Open(o)
			if err != nil {
				t.Errorf("interval %v, two answers after %v each: %v", c.interval, *after, err)
			} else if s := p.Current(); s.State() != reaction.Stopped {
				t.Errorf("interval %v: the first read = %v %q %s, want stopped", c.interval, s.State(), s.Cause(), s.Detail())
			}
			for _, *after = range []time.Duration{c.bound/2 + time.Millisecond, 0} {
				began := time.Now()
				p, err := stoplist.Open(o)
				if !errors.Is(err, stoplist.ErrNotServable) || p != nil || !strings.Contains(err.Error(), string(reaction.CauseUnanswered)) {
					t.Errorf("interval %v, two answers after %v each: %v, %v; want ErrNotServable, %q", c.interval, *after, p, err, reaction.CauseUnanswered)
				}
				if took := time.Since(began); took != c.bound {
					t.Errorf("interval %v, two answers after %v each: the start gave up after %v, want %v", c.interval, *after, took, c.bound)
				}
			}
		})
	}
}
