//go:build unix

package pause

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"
)

// slowJudge takes every signed file once after has passed, or refuses, as the
// signed authority does, when the read's context ends first. Zero never
// answers.
type slowJudge struct{ after *time.Duration }

func (j slowJudge) Judge(ctx context.Context, f Signed) (SignedBy, error) {
	var due <-chan time.Time
	if *j.after > 0 {
		due = time.After(*j.after)
	}
	select {
	case <-due:
		return takes(f)
	case <-ctx.Done():
		return SignedBy{}, fmt.Errorf("%w: %w", ErrAuthority, ctx.Err())
	}
}

// slowlyJudged is the options of a poller that reads a signed file pausing
// nothing every interval, under a slowJudge of after.
func slowlyJudged(t *testing.T, interval time.Duration, after *time.Duration) Options {
	t.Helper()
	p := newSignedPlane(t)
	p.write(t, "alice", p.header(t, "alice", 1), Document{})
	return Options{Path: p.path, Interval: interval, Clock: time.Now, Judge: slowJudge{after}, PlaneOwned: true}
}

// TestTheFirstReadIsHeldToTheStartBound: under an interval shorter than five
// seconds the first read has five, and under a longer one the interval; a
// judge that answers just inside it starts the poller, and one that never
// answers ends in ErrNotServable at the bound.
func TestTheFirstReadIsHeldToTheStartBound(t *testing.T) {
	for _, c := range []struct{ interval, bound time.Duration }{
		{100 * time.Millisecond, 5 * time.Second},
		{time.Second, 5 * time.Second},
		{8 * time.Second, 8 * time.Second},
	} {
		after := c.bound - time.Millisecond
		o := slowlyJudged(t, c.interval, &after)
		synctest.Test(t, func(t *testing.T) {
			p, err := Open(o)
			if err != nil {
				t.Errorf("interval %v, a judge answering after %v: %v", c.interval, after, err)
			} else if s := p.Current(); s.State() != Clear {
				t.Errorf("interval %v: the first read = %s, %q", c.interval, s.State(), s.Cause())
			}
			after = 0
			began := time.Now()
			if p, err := Open(o); !errors.Is(err, ErrNotServable) || p != nil {
				t.Errorf("interval %v, a judge that never answers: %v, %v; want ErrNotServable", c.interval, p, err)
			}
			if took := time.Since(began); took != c.bound {
				t.Errorf("interval %v: the start gave up after %v, want %v", c.interval, took, c.bound)
			}
		})
	}
}

// TestALaterPollIsHeldToOneInterval: once the poller is open, a judge slower
// than the interval leaves a poll, and the one Run makes on entry, Unknown
// after one interval, whatever the start allowed: a longer wait would leave
// a new pause unseen behind the last read.
func TestALaterPollIsHeldToOneInterval(t *testing.T) {
	const interval = 100 * time.Millisecond
	const slow = 2 * time.Second
	after := time.Millisecond
	o := slowlyJudged(t, interval, &after)
	synctest.Test(t, func(t *testing.T) {
		p, err := Open(o)
		if err != nil {
			t.Fatal(err)
		}
		after = slow
		began := time.Now()
		wantUnknown(t, "a later poll", p.Poll(), CauseAuthority)
		if took := time.Since(began); took != interval {
			t.Errorf("the poll took %v, want one interval, %v", took, interval)
		}
		after = time.Millisecond
		if s := p.Poll(); s.State() != Clear {
			t.Fatalf("a poll answered inside the interval = %s, %q", s.State(), s.Cause())
		}
		after = slow
		ctx, cancel := context.WithCancel(t.Context())
		go p.Run(ctx)
		time.Sleep(interval + time.Millisecond)
		wantUnknown(t, "the poll Run makes on entry", p.Current(), CauseAuthority)
		cancel()
	})
}
