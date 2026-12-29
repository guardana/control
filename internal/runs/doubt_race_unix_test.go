//go:build unix

package runs_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// refuseWrites makes state/ take no write, and returns what makes it take
// them again. The superuser writes it whatever its mode, so it skips there.
func refuseWrites(t *testing.T, dir string) (allow func()) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("the superuser writes a directory whatever its mode")
	}
	state := filepath.Join(dir, "state")
	mode := func(m os.FileMode) {
		if err := os.Chmod(state, m); err != nil {
			t.Error(err)
		}
	}
	mode(0o500)
	t.Cleanup(func() { mode(0o700) })
	return func() { mode(0o700) }
}

// swapRecord replaces the record of run id in one step, so a reader finds
// one record or the other, whole.
func swapRecord(t *testing.T, dir, id string, raw []byte) {
	t.Helper()
	tmp := filepath.Join(filepath.Dir(dir), "swap")
	writeFile(t, tmp, raw)
	if err := os.Rename(tmp, recordPath(dir, id)); err != nil {
		t.Fatal(err)
	}
}

// requireClosedAbove requires a refusal as closed for the run's own close or
// one above it, whichever way the plane held it when it was read.
func requireClosedAbove(t *testing.T, what string, err error) {
	t.Helper()
	var r *runs.Refusal
	if !errors.As(err, &r) || r.Cause != runs.CauseClosed ||
		!errors.Is(err, runs.ErrCloseInDoubt) && !errors.Is(err, runs.ErrReplayed) && !errors.Is(err, runs.ErrParentClosed) {
		t.Errorf("%s: Resolve = %v, want closed as in doubt, replayed or below a closed run", what, err)
	}
}

// raceRounds and raceTime bound a race test, whichever comes first.
const (
	raceRounds = 100
	raceTime   = 4 * time.Second
)

// TestACallRacingTheEndOfADoubtIsRefused: state/ takes no write, a run is in
// doubt, and calls keep presenting its open record, or a child never
// admitted, while its closed record is put in place and the judge starts to
// answer for it. No call gets past the close, not even to a write state/ then
// refuses.
func TestACallRacingTheEndOfADoubtIsRefused(t *testing.T) {
	for name, child := range map[string]bool{"its open record": false, "a child below it": true} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			allow := refuseWrites(t, dir)
			rounds, passed, admitted := 0, 0, 0
			for end := time.Now().Add(raceTime); rounds < raceRounds && time.Now().Before(end); rounds++ {
				allow()
				past, in := raceTheEndOfADoubt(t, dir, a, child)
				if past {
					passed++
				}
				if in {
					admitted++
				}
			}
			if passed > 0 {
				t.Errorf("a call got past the close in %d of %d rounds, and was admitted in %d", passed, rounds, admitted)
			}
		})
	}
}

// silentUntil takes what alice's judge takes, and gives no answer for a closed
// record until answers is set.
func silentUntil(answers *atomic.Bool) runs.Judge {
	return judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.Closed() && !answers.Load() {
			return runs.SignedBy{}, runs.ErrAuthority
		}
		return alicesJudge.Judge(ctx, r)
	})
}

// raceTheEndOfADoubt is one round on a plane and a run of its own, whose root
// the plane started before the close. It reports whether a call got past the
// close, admitted or refused only by the write state/ did not take, and
// whether one was admitted.
func raceTheEndOfADoubt(t *testing.T, dir string, a *runs.Admin, child bool) (past, in bool) {
	t.Helper()
	run, token := openSignedRoot(t, a, "alice")
	used := token
	if child {
		_, used = openSignedChild(t, a, run.ID, opened)
	}
	var answers atomic.Bool
	p := signedPlane(t, dir, silentUntil(&answers))
	defer func() { _ = p.Close() }()
	at := opened.Add(2 * time.Minute)
	if _, err := p.Resolve(t.Context(), token, alice, at); err != nil {
		t.Fatal(err)
	}
	open := readBytes(t, recordPath(dir, run.ID))
	closeSigned(t, a, run.ID, opened.Add(time.Minute))
	closed := readBytes(t, recordPath(dir, run.ID))
	requireUnjudged(t, p, token, at)
	swapRecord(t, dir, run.ID, open)
	refuseWrites(t, dir)
	var stop, passed, admitted atomic.Bool
	var other atomic.Pointer[error]
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for !stop.Load() {
				_, err := p.Resolve(context.Background(), used, alice, at)
				if err == nil {
					admitted.Store(true)
				}
				r := (*runs.Refusal)(nil)
				closed := errors.As(err, &r) && r.Cause == runs.CauseClosed
				if err == nil || !closed && errors.Is(err, fs.ErrPermission) {
					passed.Store(true)
				} else if !closed {
					other.CompareAndSwap(nil, &err)
				}
			}
		})
	}
	time.Sleep(200 * time.Microsecond)
	answers.Store(true)
	swapRecord(t, dir, run.ID, closed)
	resolveClosed(t, p, []string{token}, at)
	stop.Store(true)
	wg.Wait()
	if err := other.Load(); err != nil {
		t.Logf("refused otherwise: %v", *err)
	}
	return passed.Load(), admitted.Load()
}

// queued is how long a goroutine is given to come to wait on the closes the
// plane holds. One that is late weakens a round, and never fails it.
const queued = 5 * time.Millisecond

// gateJudge takes what alice's judge takes, gives no answer for a closed
// record while silent, and calls reached, once, when asked for the open
// record of run id.
type gateJudge struct {
	silent  bool
	id      string
	reached func()
}

func (j *gateJudge) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	if r.Record.Closed() && j.silent {
		return runs.SignedBy{}, runs.ErrAuthority
	}
	if f := j.reached; f != nil && r.Record.ID == j.id && !r.Record.Closed() {
		j.reached = nil
		f()
	}
	return alicesJudge.Judge(ctx, r)
}

// closeMove is a way the close of run id leaves the plane's memory, or moves
// within it, while the next call that reads it waits. It starts with the
// closes blocked and state/ taking no write, lets both go, and reports
// whether the close moved as named.
type closeMove struct {
	held bool
	run  func(p *runs.Plane, id string, release, allow func()) bool
}

// carryBehind carries the close once the reader waits, so the carry changes
// the memory right after the reader's first look at it.
func carryBehind(p *runs.Plane, id string, release func(), between func()) error {
	time.Sleep(queued)
	carried := make(chan error, 1)
	go func() { carried <- p.CarryClose(id) }()
	time.Sleep(queued)
	between()
	release()
	return <-carried
}

var closeMoves = map[string]closeMove{
	"from doubt to held, state/ taking no write": {run: func(p *runs.Plane, id string, release, allow func()) bool {
		return carryBehind(p, id, release, allow) != nil
	}},
	"from doubt to state/": {run: func(p *runs.Plane, id string, release, allow func()) bool {
		allow()
		return carryBehind(p, id, release, func() {}) == nil
	}},
	"from held to state/": {held: true, run: func(p *runs.Plane, id string, release, allow func()) bool {
		allow()
		time.Sleep(queued)
		again := make(chan func())
		go func() { again <- p.BlockCloses() }()
		time.Sleep(queued)
		// The second block can take the closes before the first has handed
		// them on. The first then ends only once the second lets go, and
		// the round does not count as moved as named.
		handed := make(chan struct{})
		go func(first func()) { first(); close(handed) }(release)
		release = <-again
		time.Sleep(queued)
		defer func() { release(); <-handed }()
		inOrder := false
		select {
		case <-handed:
			inOrder = true
		default:
		}
		return p.EndHeldWrite(id) == nil && inOrder
	}},
}

// TestACloseThatMovesBetweenACallsReadsIsSeen: a call that already took its
// record reads the plane's memory and state/ while the close moves from one
// to the other, one step behind the call. The run's open record, and a
// grandchild whose walk reaches the run, are refused as closed, and the
// grandchild leaves no .seen.
func TestACloseThatMovesBetweenACallsReadsIsSeen(t *testing.T) {
	for name, move := range closeMoves {
		for _, below := range []bool{false, true} {
			what := name + ", its open record"
			if below {
				what = name + ", a grandchild"
			}
			t.Run(what, func(t *testing.T) {
				asNamed := 0
				for range 5 {
					if moveUnderACall(t, move, below) {
						asNamed++
					}
				}
				if asNamed == 0 {
					t.Error("the close moved as named in no round, so the test shows nothing")
				}
			})
		}
	}
}

// moveUnderACall is one round, and reports whether the close moved as named.
func moveUnderACall(t *testing.T, move closeMove, below bool) bool {
	t.Helper()
	dir, a := newSigned(t)
	run, token := openSignedRoot(t, a, "alice")
	child, _ := openSignedChild(t, a, run.ID, opened)
	grand, grandToken := openSignedChild(t, a, child.ID, opened)
	open := readBytes(t, recordPath(dir, run.ID))
	closeSigned(t, a, run.ID, opened.Add(time.Minute))
	j := &gateJudge{silent: !move.held, id: run.ID}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	allow := refuseWrites(t, dir)
	if _, err := p.Resolve(t.Context(), token, alice, at); err == nil {
		t.Fatal("the closed record resolved")
	}
	j.silent = false
	writeFile(t, recordPath(dir, run.ID), open)
	used := token
	if below {
		used, j.id = grandToken, child.ID
	}
	moved := make(chan bool, 1)
	var reached atomic.Bool
	j.reached = func() {
		reached.Store(true)
		release := p.BlockCloses()
		go func() { moved <- move.run(p, run.ID, release, allow) }()
	}
	_, err := p.Resolve(t.Context(), used, alice, at)
	if !reached.Load() {
		t.Fatalf("the judge was never asked for the record that starts the move: Resolve = %v", err)
	}
	var asNamed bool
	select {
	case asNamed = <-moved:
	case <-time.After(30 * time.Second):
		t.Fatalf("the close did not finish moving in 30s: Resolve = %v", err)
	}
	requireClosedAbove(t, "a call as the close moved", err)
	requireSeen(t, dir, grand.ID, false)
	_, err = p.Resolve(t.Context(), used, alice, at)
	requireClosedAbove(t, "the next call", err)
	return asNamed
}
