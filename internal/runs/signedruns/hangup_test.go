package signedruns_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// caller is the client of one call at a time, which hangs up where a double
// below calls hangUp.
type caller struct{ hangUp context.CancelFunc }

// resolve presents token on p under a context the caller may end.
func (c *caller) resolve(t *testing.T, p *runs.Plane, token string) error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c.hangUp = cancel
	_, err := p.Resolve(ctx, token, who("A"), later)
	if ctx.Err() == nil {
		t.Fatal("the caller did not hang up, so the call shows nothing")
	}
	return err
}

// hangsUpAtJudge is a judge asked once its caller is already gone.
type hangsUpAtJudge struct {
	to runs.Judge
	c  *caller
}

func (j hangsUpAtJudge) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	j.c.hangUp()
	return j.to.Judge(ctx, r)
}

// hangsUpAtLookup is a roster whose caller goes away while it answers.
type hangsUpAtLookup struct {
	trust.Roster
	c *caller
}

func (r hangsUpAtLookup) Lookup(ctx context.Context, keyID string) trust.Answer {
	r.c.hangUp()
	return r.Roster.Lookup(ctx, keyID)
}

// hangUps are the moments a caller goes away at, each a judge over the
// authority's roster.
var hangUps = map[string]func(*testing.T, trust.Roster, *caller) runs.Judge{
	"before the judge is asked": func(t *testing.T, r trust.Roster, c *caller) runs.Judge {
		t.Helper()
		return hangsUpAtJudge{judgeOver(t, r, r, operators.Bounds{}), c}
	},
	"during the authenticator's lookup": func(t *testing.T, r trust.Roster, c *caller) runs.Judge {
		t.Helper()
		return judgeOver(t, hangsUpAtLookup{r, c}, r, operators.Bounds{})
	},
	"during the authorizer's lookup": func(t *testing.T, r trust.Roster, c *caller) runs.Judge {
		t.Helper()
		return judgeOver(t, r, hangsUpAtLookup{r, c}, operators.Bounds{})
	},
}

func causeIs(err error, cause runs.Cause, target error) bool {
	var r *runs.Refusal
	return errors.As(err, &r) && r.Cause == cause && (target == nil || errors.Is(err, target))
}

// TestAClosedRecordIsJudgedThoughItsCallerHangsUp: alice's closed record is
// taken and its close carried whenever the caller goes away, with nothing in
// doubt. The control, her open record, is judged under the caller's context,
// so the authority gives that call no answer.
func TestAClosedRecordIsJudgedThoughItsCallerHangsUp(t *testing.T) {
	for name, judge := range hangUps {
		t.Run(name, func(t *testing.T) {
			w, a := newWorld(t), newAuthority(t)
			rec, token, _ := w.closed(t)
			_, openToken := w.open(t, "alice", "A")
			c := &caller{}
			p := planeOf(t, w.dir, judge(t, a.port(t, a.roster), c))
			if err := c.resolve(t, p, openToken); !causeIs(err, runs.CauseUnreadable, runs.ErrAuthority) {
				t.Errorf("the control, an open record = %v, want unreadable, ErrAuthority", err)
			}
			if err := c.resolve(t, p, token); !causeIs(err, runs.CauseClosed, nil) {
				t.Errorf("the closed record = %v, want closed", err)
			}
			wantCarried(t, "a close whose caller hung up", w, rec.ID, true)
			if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
				t.Errorf("closes_in_doubt = %d, want 0: the authority answered", n)
			}
		})
	}
}

// TestACallGoneBeforeItsRecordIsReadChangesNothing: a call whose context has
// ended before it reaches the directory reads no record, so there is no close
// to carry or to doubt.
func TestACallGoneBeforeItsRecordIsReadChangesNothing(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	rec, token, _ := w.closed(t)
	p := a.plane(t, w.dir)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := p.Resolve(ctx, token, who("A"), later); !causeIs(err, runs.CauseUnreadable, context.Canceled) {
		t.Fatalf("Resolve under an ended context = %v, want unreadable, context.Canceled", err)
	}
	wantCarried(t, "a record nobody read", w, rec.ID, false)
	if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
		t.Errorf("closes_in_doubt = %d, want 0", n)
	}
	wantRefused(t, "the next call", p, token, runs.CauseClosed, nil)
	wantCarried(t, "the close the next call took", w, rec.ID, true)
}

// TestForgedClosesWhoseCallersHangUpLeaveTheBoundFree: 64 closes mallory
// signs are each presented by a caller that hangs up. None is carried or in
// doubt, an open run resolves, and so does the first run's genuine open
// record put back.
func TestForgedClosesWhoseCallersHangUpLeaveTheBoundFree(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, mineToken := w.open(t, "alice", "A")
	c := &caller{}
	p := planeOf(t, w.dir, hangsUpAtJudge{a.judge(t), c})
	var first runs.Record
	var firstToken string
	var open []byte
	for i := range 64 {
		rec, token := w.open(t, "alice", "A")
		if i == 0 {
			first, firstToken, open = rec, token, readFile(t, recordFile(w, rec.ID))
		}
		w.closeAs(t, "mallory", rec.ID)
		if err := c.resolve(t, p, token); !causeIs(err, runs.CauseUnreadable, runs.ErrUnauthenticated) {
			t.Fatalf("forged close %d = %v, want unreadable, ErrUnauthenticated", i, err)
		}
		wantCarried(t, "a forged close", w, rec.ID, false)
	}
	if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
		t.Errorf("closes_in_doubt = %d, want 0", n)
	}
	c.hangUp = func() {}
	wantResolved(t, "an open run", p, mineToken, mine.ID)
	write(t, recordFile(w, first.ID), open)
	wantResolved(t, "the genuine open record put back", p, firstToken, first.ID)
}

// lateRoster answers only once the call to it has ended.
type lateRoster struct{ trust.Roster }

func (r lateRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	<-ctx.Done()
	return r.Roster.Lookup(ctx, keyID)
}

// TestACloseALatePortLeavesUnjudgedIsHeldInDoubt: the port's own bound ends
// the lookup of a closed record, which no caller can, and the close is then
// in doubt.
func TestACloseALatePortLeavesUnjudgedIsHeldInDoubt(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	_, token, _ := w.closed(t)
	roster := a.port(t, a.roster)
	p := planeOf(t, w.dir, judgeOver(t, lateRoster{roster}, roster, operators.Bounds{Timeout: time.Millisecond}))
	wantRefused(t, "a closed record a late port was asked of", p, token, runs.CauseUnreadable, runs.ErrAuthority)
	if n := p.SignedCounts()["closes_in_doubt_now"]; n != 1 {
		t.Errorf("closes_in_doubt_now = %d, want 1", n)
	}
}
