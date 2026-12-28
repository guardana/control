//go:build unix

package runs_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/runs"
)

// closedRun is a run alice opened and closed.
type closedRun struct {
	id, token string
	// open is the record the close replaced.
	open []byte
}

func newClosedRun(t *testing.T, dir string, a *runs.Admin) closedRun {
	t.Helper()
	rec, token := openSignedRoot(t, a, "alice")
	open := readBytes(t, recordPath(dir, rec.ID))
	closeSigned(t, a, rec.ID, opened.Add(time.Minute))
	return closedRun{rec.ID, token, open}
}

// requireAnswered is the answer of a call that has one, once every other
// goroutine of the bubble waits.
func requireAnswered(t *testing.T, what string, got <-chan error) error {
	t.Helper()
	synctest.Wait()
	select {
	case err := <-got:
		return err
	default:
		t.Fatalf("%s still waits, want it answered", what)
		return nil
	}
}

// TestCallersOfOneClosedRecordShareOneJudging: 101 callers present one closed
// record. The judge is asked once, all are told that the run is closed, and
// the record and its close are counted once.
func TestCallersOfOneClosedRecordShareOneJudging(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		run := newClosedRun(t, dir, a)
		j := holdBack(alicesJudge)
		defer j.open()
		p := signedPlane(t, dir, j)
		all := present(p, run.token)
		synctest.Wait()
		for range 100 {
			all = append(all, present(p, run.token)...)
		}
		synctest.Wait()
		if n := j.asked.Load(); n != 1 {
			t.Errorf("the judge was asked %d times about one record under judgement, want once", n)
		}
		requireCounted(t, "with 101 callers of one record", p, 0, 0, 1)
		j.open()
		for _, got := range all {
			requireTold(t, "a caller of the closed record", <-got, runs.CauseClosed, nil)
		}
		if n := p.SignedCounts(); n["judged"] != 1 || n["closes_carried"] != 1 {
			t.Errorf("SignedCounts = %v, want one record judged and one close carried", n)
		}
		requireCounted(t, "with every caller answered", p, 0, 0, 0)
	})
}

// TestCallersShareARefusalOfTheRecordToo: the judge has no answer for a
// record two callers present. Both are told so, and one doubt is counted.
func TestCallersShareARefusalOfTheRecordToo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		run := newClosedRun(t, dir, a)
		j := holdBack(noAnswer)
		defer j.open()
		p := signedPlane(t, dir, j)
		all := present(p, run.token, run.token)
		synctest.Wait()
		j.open()
		for _, got := range all {
			requireTold(t, "a caller of the closed record", <-got, runs.CauseUnreadable, runs.ErrAuthority)
		}
		if n := p.SignedCounts(); n["refused_authority"] != 1 || n["closes_in_doubt"] != 1 {
			t.Errorf("SignedCounts = %v, want one record with no answer and one close in doubt", n)
		}
	})
}

// TestACallerThatLeavesASharedJudgingIsLetGo: a caller that waits for another
// call's judging goes away. It is answered at once, and the judging goes on
// for the call that stays.
func TestACallerThatLeavesASharedJudgingIsLetGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		run := newClosedRun(t, dir, a)
		j := holdBack(alicesJudge)
		defer j.open()
		p := signedPlane(t, dir, j)
		stays := present(p, run.token)[0]
		synctest.Wait()
		ctx, leave := context.WithCancel(context.Background())
		defer leave()
		leaves := presentAs(ctx, p, alice, run.token)[0]
		synctest.Wait()
		leave()
		requireTold(t, "the caller that left", requireAnswered(t, "the caller that left", leaves), runs.CauseUnreadable, context.Canceled)
		requireCounted(t, "after one caller left", p, 0, 0, 1)
		j.open()
		requireTold(t, "the caller that stayed", <-stays, runs.CauseClosed, nil)
		if !closeCarried(t, dir, run.id) {
			t.Error("the close is not in state/ after the judging")
		}
	})
}

// TestACloseCountsWhileItIsJudged: a run's closed record is under judgement
// when its open record is put back. The open one, a child of the run never
// admitted and a lookup of the run are refused, and once the close is taken
// the open one is refused as put back.
func TestACloseCountsWhileItIsJudged(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		rec, token := openSignedRoot(t, a, "alice")
		_, child := openSignedChild(t, a, rec.ID, opened)
		open := readBytes(t, recordPath(dir, rec.ID))
		closeSigned(t, a, rec.ID, opened.Add(time.Minute))
		j := holdBack(alicesJudge)
		defer j.open()
		p := signedPlane(t, dir, j)
		closed := present(p, token)[0]
		synctest.Wait()
		writeFile(t, recordPath(dir, rec.ID), open)
		for what, used := range map[string]string{"the open record put back": token, "a child's first call": child} {
			_, err := p.Resolve(t.Context(), used, alice, presentedAt)
			requireTold(t, what+" while the close is judged", err, runs.CauseClosed, runs.ErrCloseInDoubt)
		}
		if _, err := p.Lookup(t.Context(), rec.ID); err == nil {
			t.Error("Lookup of the open record put back while the close is judged = nil, want ErrCloseInDoubt")
		}
		j.open()
		requireTold(t, "the closed record", <-closed, runs.CauseClosed, nil)
		_, err := p.Resolve(t.Context(), token, alice, presentedAt)
		requireTold(t, "the open record once the close is taken", err, runs.CauseClosed, runs.ErrReplayed)
	})
}

// TestAGenuineCloseIsNotJudgedAsAForgedOne: a closed record mallory signed is
// under judgement when alice's own of the same run is presented. Hers is
// judged by itself and its close carried before mallory's has an answer.
func TestAGenuineCloseIsNotJudgedAsAForgedOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		run := newClosedRun(t, dir, a)
		genuine := readBytes(t, recordPath(dir, run.id))
		writeFile(t, recordPath(dir, run.id), run.open)
		if _, _, err := a.CloseSigned(t.Context(), run.id, opened.Add(time.Minute), testSigner("mallory"), takeKey("alice", "mallory")); err != nil {
			t.Fatal(err)
		}
		mallorys := holdBack(alicesJudge)
		defer mallorys.open()
		p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
			if r.KeyID == "key-mallory" {
				return mallorys.Judge(ctx, r)
			}
			return alicesJudge.Judge(ctx, r)
		}))
		forged := present(p, run.token)[0]
		synctest.Wait()
		writeFile(t, recordPath(dir, run.id), genuine)
		got := present(p, run.token)[0]
		requireTold(t, "alice's closed record", requireAnswered(t, "alice's closed record", got), runs.CauseClosed, nil)
		if !closeCarried(t, dir, run.id) {
			t.Error("alice's close is not in state/ while mallory's is judged")
		}
		mallorys.open()
		requireTold(t, "mallory's closed record", <-forged, runs.CauseUnreadable, runs.ErrUnauthenticated)
	})
}

// TestAnAncestorsCloseIsJudgedOnceForBoth: a grandchild's first call has the
// closed record of its parent under judgement when the parent's own token is
// presented. One judging answers both.
func TestAnAncestorsCloseIsJudgedOnceForBoth(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		root, _ := openSignedRoot(t, a, "alice")
		parent, parentToken := openSignedChild(t, a, root.ID, opened)
		_, below := openSignedChild(t, a, parent.ID, opened)
		closeSigned(t, a, parent.ID, opened.Add(time.Minute))
		j := holdBack(alicesJudge)
		defer j.open()
		p := signedPlane(t, dir, j)
		child := present(p, below)[0]
		synctest.Wait()
		own := present(p, parentToken)[0]
		synctest.Wait()
		if n := j.asked.Load(); n != 1 {
			t.Errorf("the judge was asked %d times about the parent's record, want once", n)
		}
		j.open()
		requireTold(t, "the grandchild", <-child, runs.CauseClosed, runs.ErrParentClosed)
		requireTold(t, "the closed parent", <-own, runs.CauseClosed, nil)
	})
}

// TestACloseCountsWhoeverPresentsIt: a genuine closed record is presented by
// a caller the run is not. The caller is told no more than that, and the close
// is carried, or held where state/ takes no write, so the run's open record
// put back is refused to the run's own caller.
func TestACloseCountsWhoeverPresentsIt(t *testing.T) {
	bob := alice
	bob.PrincipalID = "bob"
	for name, writes := range map[string]bool{"state/ takes the close": true, "state/ takes no write": false} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			run := newClosedRun(t, dir, a)
			p := signedPlane(t, dir, alicesJudge)
			carried, failed := uint64(1), uint64(0)
			if !writes {
				refuseWrites(t, dir)
				carried, failed = 0, 1
			}
			_, err := p.Resolve(t.Context(), run.token, bob, presentedAt)
			requireTold(t, "the closed record under another identity", err, runs.CauseIdentity, nil)
			if got := closeCarried(t, dir, run.id); got != writes {
				t.Errorf("state/ holds the close = %v, want %v", got, writes)
			}
			if n := p.SignedCounts(); n["closes_carried"] != carried || n["carry_failed"] != failed {
				t.Errorf("SignedCounts = %v, want %d closes carried and %d not", n, carried, failed)
			}
			writeFile(t, recordPath(dir, run.id), run.open)
			_, err = p.Resolve(t.Context(), run.token, alice, presentedAt)
			requireTold(t, "the open record put back", err, runs.CauseClosed, runs.ErrReplayed)
		})
	}
}

// TestAJudgeThatPanicsAnswersNothing: the judge panics over a closed record
// three callers present. The one whose call it was sees the panic, the others
// are refused as over a record nobody judged, the record is under judgement no
// longer, and the next call has it judged.
func TestAJudgeThatPanicsAnswersNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		run := newClosedRun(t, dir, a)
		var broken atomic.Bool
		broken.Store(true)
		j := holdBack(judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
			if broken.CompareAndSwap(true, false) {
				var none *runs.Refusal
				_ = none.Cause
			}
			return alicesJudge.Judge(ctx, r)
		}))
		defer j.open()
		p := signedPlane(t, dir, j)
		panicked := make(chan any, 1)
		go func() {
			defer func() { panicked <- recover() }()
			_, _ = p.Resolve(context.Background(), run.token, alice, presentedAt)
		}()
		synctest.Wait()
		others := present(p, run.token, run.token)
		synctest.Wait()
		j.open()
		if <-panicked == nil {
			t.Error("the judge's panic did not reach the call that asked it")
		}
		for _, got := range others {
			requireTold(t, "a caller whose judging panicked", <-got, runs.CauseUnreadable, runs.ErrUnjudged)
		}
		requireCounted(t, "after the panic", p, 0, 0, 0)
		if closeCarried(t, dir, run.id) {
			t.Error("state/ holds a close no judge took")
		}
		asked := j.asked.Load()
		_, err := p.Resolve(t.Context(), run.token, alice, presentedAt)
		requireTold(t, "the next call", err, runs.CauseClosed, nil)
		if n := j.asked.Load() - asked; n != 1 {
			t.Errorf("the judge was asked %d times at the next call, want once", n)
		}
	})
}

// TestARecordIsUnderJudgementUntilItsCloseIsKept: the judge has answered for
// a closed record and the plane has not kept the close yet, whether it is to
// be carried, held for a state/ that takes no write, or in doubt. The record
// still counts toward the bound and its run's open record put back is refused.
func TestARecordIsUnderJudgementUntilItsCloseIsKept(t *testing.T) {
	for name, c := range map[string]struct {
		answer        runs.Judge
		writes        bool
		counted       string
		held, doubted int
	}{
		"to be carried": {alicesJudge, true, "judged", 0, 0},
		"to be held":    {alicesJudge, false, "judged", 1, 0},
		"in doubt":      {noAnswer, true, "refused_authority", 0, 1},
	} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			run := newClosedRun(t, dir, a)
			j := holdBack(judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
				if r.Record.Closed() {
					return c.answer.Judge(ctx, r)
				}
				return alicesJudge.Judge(ctx, r)
			}))
			defer j.open()
			p := signedPlane(t, dir, j)
			called := present(p, run.token)[0]
			requireSoon(t, "the judge asked", func() bool { return j.asked.Load() == 1 })
			if !c.writes {
				refuseWrites(t, dir)
			}
			writeFile(t, recordPath(dir, run.id), run.open)
			release := sync.OnceFunc(p.BlockCarries())
			defer release()
			before := p.SignedCounts()[c.counted]
			j.open()
			requireSoon(t, "the answer counted", func() bool { return p.SignedCounts()[c.counted] > before })
			for end := time.Now().Add(100 * time.Millisecond); time.Now().Before(end); time.Sleep(time.Millisecond) {
				_, err := p.Lookup(t.Context(), run.id)
				if _, _, judging := p.CountedCloses(); judging != 1 || err == nil {
					t.Fatalf("before the close is kept, %d records are under judgement and Lookup of the open record = %v; want 1 and ErrCloseInDoubt", judging, err)
				}
			}
			release()
			<-called
			requireCounted(t, "once the close is kept", p, c.held, c.doubted, 0)
		})
	}
}

func requireSoon(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s: not within 30s", what)
		}
	}
}

// mostCounted is the most closes a plane was ever seen to count at once.
type mostCounted struct {
	mu sync.Mutex
	n  int
}

func (m *mostCounted) look(p *runs.Plane) {
	held, doubts, judging := p.CountedCloses()
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n = max(m.n, held+doubts+judging)
}

// lookOn looks at p without a pause until stop is called.
func (m *mostCounted) lookOn(p *runs.Plane) (stop func()) {
	var stopped atomic.Bool
	var looking sync.WaitGroup
	looking.Go(func() {
		for !stopped.Load() {
			m.look(p)
		}
	})
	return func() { stopped.Store(true); looking.Wait() }
}

// TestTheClosesCountedStayUnderTheBound: two callers for each of 100 closed
// runs, of which the judge takes some, gives no answer for some and refuses
// the rest, while state/ takes no write. The closes held, those in doubt and
// the records under judgement are read together at each question to the judge
// and without a pause beside the calls, and are never over 64.
func TestTheClosesCountedStayUnderTheBound(t *testing.T) {
	dir, a := newSigned(t)
	closed, tokens := openClosed(t, a, 100)
	answers := map[string]runs.Judge{}
	for i, id := range closed {
		answers[id] = []runs.Judge{alicesJudge, noAnswer, alicesJudge, noAnswer, takeKey("bob")}[i%5]
	}
	var most mostCounted
	var p *runs.Plane
	p = signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		most.look(p)
		return answers[r.Record.ID].Judge(ctx, r)
	}))
	refuseWrites(t, dir)
	stop := most.lookOn(p)
	defer stop()
	for range 3 {
		for _, got := range append(present(p, tokens...), present(p, tokens...)...) {
			<-got
		}
	}
	// One after another none is refused for a record beside it, so those to be
	// kept fill the bound.
	for _, token := range tokens {
		_, _ = p.Resolve(t.Context(), token, alice, presentedAt)
	}
	stop()
	if most.n != maxCounted {
		t.Errorf("at most %d closes counted at once, want %d: 80 of the 100 are to be kept", most.n, maxCounted)
	}
	held, doubts, judging := p.CountedCloses()
	if held == 0 || doubts == 0 || held+doubts != maxCounted || judging != 0 {
		t.Errorf("%d closes held, %d in doubt and %d under judgement at the end; want some of the first two, 64 together, and none", held, doubts, judging)
	}
}
