package signedruns_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// TestARunInDoubtIsJudgedAtItsNextCall: one close is in doubt, far below the
// bound, when the authority answers again and the open record is put back. The
// run's next call has the record that raised the doubt judged: a genuine close
// is carried and the call refused as replayed, and a forged one is dropped and
// the run resolves.
func TestARunInDoubtIsJudgedAtItsNextCall(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		for _, forged := range []bool{false, true} {
			w, a := newWorld(t), newAuthority(t)
			rec, token, open := w.closed(t)
			if forged {
				write(t, recordFile(w, rec.ID), withSignatureOf(t, readFile(t, recordFile(w, rec.ID)), open))
			}
			p := a.plane(t, w.dir)
			end := begin(t, a)
			wantRefused(t, "the closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
			end()
			write(t, recordFile(w, rec.ID), open)
			if _, err := p.Resolve(t.Context(), token, who("A"), later); forged && err != nil {
				t.Errorf("the open record put back over a forged close = %v, want the run", err)
			} else if !forged && !causeIs(err, runs.CauseClosed, runs.ErrReplayed) {
				t.Errorf("the open record put back over alice's close = %v, want closed, ErrReplayed", err)
			}
			wantCarried(t, "the close", w, rec.ID, !forged)
		}
	})
}

// TestAPlaneThatStopsJudgesItsDoubts: a genuine close is in doubt when the
// authority answers again and its open record is put back, and nothing calls
// the run before the plane stops. The stop carries the close, so the next
// plane refuses the record.
func TestAPlaneThatStopsJudgesItsDoubts(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token, open := w.closed(t)
		p := a.plane(t, w.dir)
		end := begin(t, a)
		wantRefused(t, "alice's close with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
		end()
		write(t, recordFile(w, rec.ID), open)
		if err := p.Close(); err != nil {
			t.Errorf("Close = %v, want nil: the authority answers", err)
		}
		next := a.plane(t, w.dir)
		if _, err := next.CarryCloses(t.Context(), 100, later); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, "the open record on the next plane", next, token, runs.CauseClosed, runs.ErrReplayed)
	})
}

// TestAPlaneThatStopsSaysHowManyClosesItForgets: two closes are in doubt
// when the plane stops and the authority still gives no answer.
func TestAPlaneThatStopsSaysHowManyClosesItForgets(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		p := a.plane(t, w.dir)
		_, first, _ := w.closed(t)
		_, second, _ := w.closed(t)
		begin(t, a)
		for _, token := range []string{first, second} {
			wantRefused(t, "a closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
		}
		if err := p.Close(); err == nil || !strings.Contains(err.Error(), "2 that nothing could judge") {
			t.Errorf("Close with two closes in doubt = %v, want an error that says 2", err)
		}
	})
}

// silentForGenuine gives no answer for a closed record a judge would take,
// while silent, as ports do that go silent between two questions.
type silentForGenuine struct {
	to     runs.Judge
	silent bool
}

func (j *silentForGenuine) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	by, err := j.to.Judge(ctx, r)
	if err == nil && j.silent && r.Record.Closed() {
		return runs.SignedBy{}, runs.ErrAuthority
	}
	return by, err
}

// TestAForgedCloseEndsOnlyItsOwnDoubtInAPass: a genuine and a forged close of
// one run are in doubt when a pass proves the forged one forged and gets no
// answer for the genuine one. The open record put back stays refused, and is
// refused for the close carried once there is one.
func TestAForgedCloseEndsOnlyItsOwnDoubtInAPass(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	rec, token, open := w.closed(t)
	genuine := readFile(t, recordFile(w, rec.ID))
	j := &silentForGenuine{to: a.judge(t), silent: true}
	p := planeOf(t, w.dir, j)
	end := outages["a floor that cannot be read"](t, a)
	for _, raw := range [][]byte{withSignatureOf(t, genuine, open), genuine} {
		write(t, recordFile(w, rec.ID), raw)
		wantRefused(t, "a closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
	}
	end()
	write(t, recordFile(w, rec.ID), open)
	// A pass that comes to the genuine record first ends there, and which one
	// it comes to first is not fixed.
	for i := 0; p.SignedCounts()["closes_in_doubt_now"] == 2; i++ {
		if i == 1000 {
			t.Fatal("no pass of 1000 came to the forged record first")
		}
		wantRefused(t, "the open record put back", p, token, runs.CauseClosed, runs.ErrCloseInDoubt)
	}
	wantRefused(t, "the open record once the forged close is dropped", p, token, runs.CauseClosed, runs.ErrCloseInDoubt)
	wantCarried(t, "a close with no answer", w, rec.ID, false)
	j.silent = false
	wantRefused(t, "the open record once the genuine close is judged", p, token, runs.CauseClosed, runs.ErrReplayed)
	wantCarried(t, "the genuine close", w, rec.ID, true)
}

// childOf opens a run of alice's below parent.
func (w *world) childOf(t *testing.T, parent string) (runs.Record, string) {
	t.Helper()
	rec, token, err := w.admin.OpenSigned(t.Context(), runs.OpenRequest{Who: who("A"), Parent: parent, TTL: 30 * time.Minute, Now: now},
		signer("alice"), judgeFunc(func(runs.SignedRecord) {}))
	if err != nil {
		t.Fatal(err)
	}
	return rec, token
}

// TestAChildBelowARunInDoubtHasItJudged: the root's closed record is in doubt
// when the authority answers again and its open record is put back. A child
// never admitted, or a child of that one, is the first to call: it is refused
// below a genuine close, which is carried, and runs once a forged one is
// dropped.
func TestAChildBelowARunInDoubtHasItJudged(t *testing.T) {
	for name, c := range map[string]struct{ forged, deep bool }{
		"genuine": {false, false}, "forged": {true, false},
		"genuine, below its child": {false, true}, "forged, below its child": {true, true},
	} {
		forged := c.forged
		t.Run(name, func(t *testing.T) {
			w, a := newWorld(t), newAuthority(t)
			root, rootToken := w.open(t, "alice", "A")
			child, childToken := w.childOf(t, root.ID)
			if c.deep {
				child, childToken = w.childOf(t, child.ID)
			}
			open := readFile(t, recordFile(w, root.ID))
			w.closeAs(t, "alice", root.ID)
			if forged {
				write(t, recordFile(w, root.ID), withSignatureOf(t, readFile(t, recordFile(w, root.ID)), open))
			}
			p := a.plane(t, w.dir)
			end := outages["a floor that cannot be read"](t, a)
			wantRefused(t, "the root's closed record with no authority", p, rootToken, runs.CauseUnreadable, runs.ErrAuthority)
			end()
			write(t, recordFile(w, root.ID), open)
			if forged {
				wantResolved(t, "the child below a root whose close was forged", p, childToken, child.ID)
			} else {
				wantRefused(t, "the child below a closed root", p, childToken, runs.CauseClosed, runs.ErrParentClosed)
			}
			wantCarried(t, "the root's close", w, root.ID, !forged)
		})
	}
}

// TestOneCloseInManySpellingsIsJudgedOnce: one genuine close is read 64 times
// with no authority, each time in other bytes, so 64 records of one run are in
// doubt. The pass asks about one, and its close is carried once.
func TestOneCloseInManySpellingsIsJudgedOnce(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, mineToken := w.open(t, "alice", "A")
	rec, token, _ := w.closed(t)
	genuine := readFile(t, recordFile(w, rec.ID))
	asked := 0
	judge := a.judge(t)
	p := planeOf(t, w.dir, judgeAsked(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.Closed() {
			asked++
		}
		return judge.Judge(ctx, r)
	}))
	end := outages["a floor that cannot be read"](t, a)
	for i := range 64 {
		write(t, recordFile(w, rec.ID), append(bytes.Clone(genuine), bytes.Repeat([]byte("\n"), i)...))
		wantRefused(t, "a spelling of the closed record", p, token, runs.CauseUnreadable, runs.ErrAuthority)
	}
	end()
	asked = 0
	wantResolved(t, "an open run at the bound", p, mineToken, mine.ID)
	if n := p.SignedCounts(); asked != 1 || n["closes_carried"] != 1 || n["closes_in_doubt_now"] != 0 {
		t.Errorf("%d questions about closed records and SignedCounts = %v; want one, one close carried and none in doubt", asked, n)
	}
}

// judgeAsked is a judge of these tests that sees the context it is asked
// under.
type judgeAsked func(context.Context, runs.SignedRecord) (runs.SignedBy, error)

func (f judgeAsked) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	return f(ctx, r)
}

// lateCounted answers each lookup only once its time is up, and counts them.
type lateCounted struct {
	trust.Roster
	asked *atomic.Int64
}

func (r lateCounted) Lookup(ctx context.Context, keyID string) trust.Answer {
	r.asked.Add(1)
	<-ctx.Done()
	return r.Roster.Lookup(ctx, keyID)
}

// lateStart starts a plane over eight records of another project, one open
// record of A, one closed one whose close state/ holds and, where uncarried,
// one whose close it does not hold, with an authenticator that answers late.
// It returns the start's outcome, how often the authenticator was asked and
// the id of the last run.
func lateStart(t *testing.T, uncarried bool) (s runs.Survey, asked int64, closed string, err error) {
	t.Helper()
	w, a := newWorld(t), newAuthority(t)
	w.closed(t)
	if _, err := a.plane(t, w.dir).CarryCloses(t.Context(), 100, later); err != nil {
		t.Fatal(err)
	}
	w.open(t, "alice", "A")
	for range 8 {
		w.open(t, "carol", "B")
	}
	if uncarried {
		rec, _, _ := w.closed(t)
		closed = rec.ID
	}
	var n atomic.Int64
	roster := a.port(t, a.roster)
	p := planeOf(t, w.dir, judgeOver(t, lateCounted{roster, &n}, roster, operators.Bounds{Timeout: time.Millisecond}))
	s, err = p.CarryCloses(t.Context(), 100, later)
	if s.Open != 0 || s.Closed != 0 || s.Carried != 0 {
		t.Errorf("CarryCloses = %+v, want no record counted as open, closed or carried", s)
	}
	return s, n.Load(), closed, err
}

// TestAStartAsksALatePortOnce: the authenticator answers late for the first
// record. The start asks it about no other and goes on, with every record
// counted as unanswered. With a close of A that state/ does not hold among
// them it asks once as well, and refuses.
func TestAStartAsksALatePortOnce(t *testing.T) {
	t.Run("every close carried", func(t *testing.T) {
		s, asked, _, err := lateStart(t, false)
		if asked != 1 {
			t.Errorf("the start asked a late port %d times, want once", asked)
		}
		if err != nil || s.Refused["other_scope"] != 8 || s.Refused["authority"] != 2 {
			t.Errorf("CarryCloses = %+v, %v; want 8 records of another scope, 2 unanswered and the start gone on", s, err)
		}
	})
	t.Run("a close not carried", func(t *testing.T) {
		_, asked, closed, err := lateStart(t, true)
		if asked != 1 {
			t.Errorf("the start asked a late port %d times, want once", asked)
		}
		if !errors.Is(err, runs.ErrAuthority) || !strings.Contains(err.Error(), closed) {
			t.Errorf("CarryCloses over a close nobody was asked about = %v, want ErrAuthority naming %s", err, closed)
		}
	})
}

// TestASettlingPassHoldsNoOtherChild: a child's call has the closes in doubt
// of its root judged, and the judge does not come to an answer. A child already
// admitted below another root resolves meanwhile.
func TestASettlingPassHoldsNoOtherChild(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	root, rootToken, open := w.closed(t)
	genuine := readFile(t, recordFile(w, root.ID))
	write(t, recordFile(w, root.ID), open)
	_, child := w.childOf(t, root.ID)
	write(t, recordFile(w, root.ID), genuine)
	elsewhere, _ := w.open(t, "alice", "A")
	other, otherToken := w.childOf(t, elsewhere.ID)
	var silent atomic.Bool
	asked, answer := make(chan struct{}), make(chan struct{})
	letGo := sync.OnceFunc(func() { close(answer) })
	defer letGo()
	judge := a.judge(t)
	p := planeOf(t, w.dir, judgeAsked(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		switch {
		case r.Record.Closed() && silent.Load():
			return runs.SignedBy{}, runs.ErrAuthority
		case r.Record.Closed():
			close(asked)
			<-answer
		}
		return judge.Judge(ctx, r)
	}))
	wantResolved(t, "the other child, admitted", p, otherToken, other.ID)
	silent.Store(true)
	wantRefused(t, "the root's closed record with no answer", p, rootToken, runs.CauseUnreadable, runs.ErrAuthority)
	write(t, recordFile(w, root.ID), open)
	silent.Store(false)
	called := make(chan error, 1)
	go func() { _, err := p.Resolve(context.Background(), child, who("A"), later); called <- err }()
	select {
	case <-asked:
	case err := <-called:
		t.Fatalf("the child of the closed root = %v before any pass asked the judge, want a pass of its call", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no pass asked the judge in 10s, want one of the child's call")
	}
	resolved := make(chan error, 1)
	go func() { _, err := p.Resolve(context.Background(), otherToken, who("A"), later); resolved <- err }()
	select {
	case err := <-resolved:
		if err != nil {
			t.Errorf("the other child during the pass = %v, want it resolved", err)
		}
	case <-time.After(10 * time.Second):
		t.Error("the other child still waits for the pass after 10s")
	}
	letGo()
	if err := <-called; !causeIs(err, runs.CauseClosed, runs.ErrParentClosed) {
		t.Errorf("the child of the closed root = %v, want closed, ErrParentClosed", err)
	}
}
