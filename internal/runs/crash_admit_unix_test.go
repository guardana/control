//go:build unix

package runs_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// syncHook is FailFileSyncOf or FailSyncAfterMaking.
type syncHook func(name string, fail func() error) (restore func())

// killCut is a point a plane is killed at once it made an empty file in
// state/. unsynced says the file may not outlive a loss of power there.
type killCut struct {
	hook     syncHook
	before   func(t *testing.T, dir string)
	unsynced bool
}

// killCuts are the points between the creation of a file in state/ and the
// return of the call that made it.
var killCuts = map[string]killCut{
	"before its own sync":         {hook: runs.FailFileSyncOf, unsynced: true},
	"before the directory's sync": {hook: runs.FailSyncAfterMaking, unsynced: true},
	"after both syncs":            {hook: runs.FailSyncAfterMaking, before: syncState},
}

func syncState(t *testing.T, dir string) {
	t.Helper()
	d, err := os.Open(filepath.Join(dir, "state")) //nolint:gosec // G304: a directory under the test's own
	if err == nil {
		err = errors.Join(d.Sync(), d.Close())
	}
	if err != nil {
		t.Error(err)
	}
}

// killed runs call until it reaches the cut for the file name in dir's
// state/, where its goroutine ends: nothing after the cut runs but the
// release of its locks and handles, none of which writes.
func (c killCut) killed(t *testing.T, dir, name string, call func()) {
	t.Helper()
	reached, returned := false, false
	restore := c.hook(name, func() error {
		reached = true
		if c.before != nil {
			c.before(t, dir)
		}
		runtime.Goexit()
		return nil
	})
	done := make(chan struct{})
	go func() {
		defer close(done)
		call()
		returned = true
	}()
	<-done
	restore()
	if !reached || returned {
		t.Fatalf("the cut at %s was reached = %v and the call returned = %v, want it killed there", name, reached, returned)
	}
}

// admitRig is a signed layout with a root and two children of it, neither
// of them called yet.
type admitRig struct {
	dir                                 string
	admin                               *runs.Admin
	parent, child, sibling              runs.Record
	parentToken, childToken, otherToken string
}

func newAdmitRig(t *testing.T) admitRig {
	t.Helper()
	var r admitRig
	r.dir, r.admin = newSigned(t)
	r.parent, r.parentToken = openSignedRoot(t, r.admin, "alice")
	r.child, r.childToken = openSignedChild(t, r.admin, r.parent.ID, opened)
	r.sibling, r.otherToken = openSignedChild(t, r.admin, r.parent.ID, opened)
	return r
}

// restartAt is when the plane that follows a killed one serves: after the
// parent's close and before any run expires.
var restartAt = opened.Add(3 * time.Minute)

// killFirstCall kills a plane at c, for the file name, during the child's
// first call.
func (r admitRig) killFirstCall(t *testing.T, c killCut, name string) {
	t.Helper()
	p := signedPlane(t, r.dir, alicesJudge)
	c.killed(t, r.dir, name, func() {
		_, _ = p.Resolve(context.WithoutCancel(t.Context()), r.childToken, alice, opened.Add(time.Minute))
	})
}

// restart closes the parent and starts the next plane under j, which
// carries that close.
func (r admitRig) restart(t *testing.T, j runs.Judge) *runs.Plane {
	t.Helper()
	closeSigned(t, r.admin, r.parent.ID, opened.Add(2*time.Minute))
	p := signedPlane(t, r.dir, j)
	if s, err := p.CarryCloses(t.Context(), 10, restartAt); err != nil || s.Carried != 1 {
		t.Fatalf("CarryCloses at the restart = %+v, %v; want the parent's close carried", s, err)
	}
	return p
}

// TestASeenAKilledPlaneLeftStands: the child's first call passed every
// check when the plane was killed over its .seen. The parent is closed and
// the plane restarted: the child runs on, as one admitted before the close,
// while its sibling, never called, is refused.
func TestASeenAKilledPlaneLeftStands(t *testing.T) {
	for name, c := range killCuts {
		t.Run(name, func(t *testing.T) {
			r := newAdmitRig(t)
			r.killFirstCall(t, c, r.child.ID+".seen")
			requireSeen(t, r.dir, r.child.ID, true)
			p := r.restart(t, alicesJudge)
			for range 2 {
				if run, err := p.Resolve(t.Context(), r.childToken, alice, restartAt); err != nil || run.ID != r.child.ID || run.Root != r.parent.ID {
					t.Fatalf("the child after the restart = %+v, %v; want it resolved under %s", run, err, r.parent.ID)
				}
			}
			_, err := p.Resolve(t.Context(), r.otherToken, alice, restartAt)
			requireParentClosed(t, err)
		})
	}
}

// TestASeenLostWithThePowerLetsNoChildIn: the machine lost power before the
// .seen was forced to disk, and the file with it. The child is then one the
// plane never admitted.
func TestASeenLostWithThePowerLetsNoChildIn(t *testing.T) {
	for name, c := range killCuts {
		if !c.unsynced {
			continue
		}
		t.Run(name, func(t *testing.T) {
			r := newAdmitRig(t)
			r.killFirstCall(t, c, r.child.ID+".seen")
			if err := os.Remove(seenPath(r.dir, r.child.ID)); err != nil {
				t.Fatal(err)
			}
			_, err := r.restart(t, alicesJudge).Resolve(t.Context(), r.childToken, alice, restartAt)
			requireParentClosed(t, err)
			requireSeen(t, r.dir, r.child.ID, false)
		})
	}
}

// TestAPlaneKilledOverTheRootsLockAdmittedNoChild: the root's lock file
// comes before the child's .seen, so a plane killed over it leaves no .seen,
// and the child is refused once the parent's close is carried.
func TestAPlaneKilledOverTheRootsLockAdmittedNoChild(t *testing.T) {
	for name, c := range killCuts {
		t.Run(name, func(t *testing.T) {
			r := newAdmitRig(t)
			r.killFirstCall(t, c, r.parent.ID+".lock")
			requireSeen(t, r.dir, r.child.ID, false)
			_, err := r.restart(t, alicesJudge).Resolve(t.Context(), r.childToken, alice, restartAt)
			requireParentClosed(t, err)
			requireSeen(t, r.dir, r.child.ID, false)
		})
	}
}

// refusingTheChild is alice's judge, except that it answers with refusal for
// a record of run id.
func refusingTheChild(id string, refusal error) runs.Judge {
	return judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.ID == id {
			return runs.SignedBy{}, refusal
		}
		return alicesJudge.Judge(ctx, r)
	})
}

// leftSeenCase is a call of a child whose .seen a killed plane left, once its
// parent's close is carried, and the refusal it has to get. What is unset is
// as in a call that is admitted.
type leftSeenCase struct {
	spoil   func(t *testing.T, r admitRig)
	refusal error
	token   func(t *testing.T, r admitRig) string
	who     runs.Identity
	at      time.Time
	cause   runs.Cause
	target  error
}

func (c leftSeenCase) requireRefused(t *testing.T) {
	t.Helper()
	r := newAdmitRig(t)
	r.killFirstCall(t, killCuts["before its own sync"], r.child.ID+".seen")
	j := alicesJudge
	if c.refusal != nil {
		j = refusingTheChild(r.child.ID, c.refusal)
	}
	p := r.restart(t, j)
	if c.spoil != nil {
		c.spoil(t, r)
	}
	token := r.childToken
	if c.token != nil {
		token = c.token(t, r)
	}
	if c.who == (runs.Identity{}) {
		c.who = alice
	}
	if c.at.IsZero() {
		c.at = restartAt
	}
	run, err := p.Resolve(t.Context(), token, c.who, c.at)
	if causeOf(t, err) != c.cause || c.target != nil && !errors.Is(err, c.target) || errors.Is(err, runs.ErrParentClosed) || run != (runs.Run{}) {
		t.Errorf("Resolve = %+v, %v; want %s and %v, never its parent's close", run, err, c.cause, c.target)
	}
}

// TestASeenAKilledPlaneLeftExcusesNoOtherCheck: the child of
// TestASeenAKilledPlaneLeftStands, whose .seen excuses it from its parent's
// close alone, is refused by every other check a call goes through.
func TestASeenAKilledPlaneLeftExcusesNoOtherCheck(t *testing.T) {
	bob := alice
	bob.PrincipalID = "bob"
	elsewhere := alice
	elsewhere.ProjectID = "project-b"
	remove := func(path string) func(*testing.T, admitRig) {
		return func(t *testing.T, r admitRig) {
			t.Helper()
			if err := os.Remove(filepath.Join(r.dir, path)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, c := range map[string]leftSeenCase{
		"a malformed token":    {token: func(_ *testing.T, r admitRig) string { return r.childToken + "A" }, cause: runs.CauseMalformed},
		"another run's secret": {token: func(t *testing.T, r admitRig) string { t.Helper(); return withSecretOf(t, r.childToken, r.otherToken) }, cause: runs.CauseUnknown},
		"no record": {spoil: func(t *testing.T, r admitRig) {
			t.Helper()
			remove(filepath.Join("records", r.child.ID+".run.json"))(t, r)
		}, cause: runs.CauseUnknown},
		"another principal":      {who: bob, cause: runs.CauseIdentity},
		"another project":        {who: elsewhere, cause: runs.CauseIdentity},
		"its own expiry":         {at: opened.Add(10 * time.Minute), cause: runs.CauseExpired},
		"its own close":          {spoil: func(t *testing.T, r admitRig) { t.Helper(); closeSigned(t, r.admin, r.child.ID, restartAt) }, cause: runs.CauseClosed},
		"a record nobody signed": {refusal: runs.ErrUnauthenticated, cause: runs.CauseUnreadable, target: runs.ErrUnauthenticated},
		"a judge with no answer": {refusal: runs.ErrAuthority, cause: runs.CauseUnreadable, target: runs.ErrAuthority},
		"its root's state removed": {spoil: func(t *testing.T, r admitRig) {
			t.Helper()
			remove(filepath.Join("state", r.parent.ID+".state.json"))(t, r)
		}, cause: runs.CauseUnreadable, target: os.ErrNotExist},
	} {
		t.Run(name, c.requireRefused)
	}
}

// TestAnOpenRecordPutBackBesideALeftSeenIsReplayed: the child whose .seen a
// killed plane left is closed and its close taken; the .seen does not vouch
// for its open record put back, nor after another restart.
func TestAnOpenRecordPutBackBesideALeftSeenIsReplayed(t *testing.T) {
	r := newAdmitRig(t)
	open := readBytes(t, recordPath(r.dir, r.child.ID))
	r.killFirstCall(t, killCuts["after both syncs"], r.child.ID+".seen")
	p := r.restart(t, alicesJudge)
	closeSigned(t, r.admin, r.child.ID, restartAt)
	resolveClosed(t, p, []string{r.childToken}, restartAt)
	writeFile(t, recordPath(r.dir, r.child.ID), open)
	for what, p := range map[string]*runs.Plane{"the plane that took the close": p, "the next plane": signedPlane(t, r.dir, alicesJudge)} {
		if _, err := p.Resolve(t.Context(), r.childToken, alice, restartAt); causeOf(t, err) != runs.CauseClosed || !errors.Is(err, runs.ErrReplayed) {
			t.Errorf("%s: the open record put back = %v, want closed, ErrReplayed", what, err)
		}
	}
	requireSeen(t, r.dir, r.child.ID, true)
}

// TestACarryKilledPartWayKeepsTheRunClosed: a plane is killed as a call, or
// its start, writes the close of a closed run. Where <id>.closed stands the
// run's open record put back is refused after a restart. Where the power went
// with it, the restart carries the close again from the closed record.
func TestACarryKilledPartWayKeepsTheRunClosed(t *testing.T) {
	for by, carry := range map[string]func(*runs.Plane, string){
		"a call":  func(p *runs.Plane, token string) { _, _ = p.Resolve(context.Background(), token, alice, restartAt) },
		"a start": func(p *runs.Plane, _ string) { _, _ = p.CarryCloses(context.Background(), 10, restartAt) },
	} {
		for name, c := range killCuts {
			for _, lost := range []bool{false, true} {
				if lost && !c.unsynced {
					continue
				}
				what := by + " " + name
				if lost {
					what += ", the file lost"
				}
				t.Run(what, func(t *testing.T) { killedCarry(t, c, carry, lost) })
			}
		}
	}
}

func killedCarry(t *testing.T, c killCut, carry func(*runs.Plane, string), lost bool) {
	t.Helper()
	dir, a := newSigned(t)
	rec, token := openSignedRoot(t, a, "alice")
	open := readBytes(t, recordPath(dir, rec.ID))
	closeSigned(t, a, rec.ID, opened.Add(time.Minute))
	first := signedPlane(t, dir, alicesJudge)
	c.killed(t, dir, rec.ID+".closed", func() { carry(first, token) })
	if !closeCarried(t, dir, rec.ID) {
		t.Fatal("the killed plane left no close in state/")
	}
	if lost {
		if err := os.Remove(filepath.Join(dir, "state", rec.ID+".closed")); err != nil {
			t.Fatal(err)
		}
	} else {
		writeFile(t, recordPath(dir, rec.ID), open)
	}
	next := signedPlane(t, dir, alicesJudge)
	s, err := next.CarryCloses(t.Context(), 10, restartAt)
	if err != nil || lost && s.Carried != 1 || !lost && s.Refused["replayed"] != 1 {
		t.Fatalf("CarryCloses at the restart = %+v, %v; want the lost close carried again, or the open record refused", s, err)
	}
	writeFile(t, recordPath(dir, rec.ID), open)
	if _, err := next.Resolve(t.Context(), token, alice, restartAt); causeOf(t, err) != runs.CauseClosed || !errors.Is(err, runs.ErrReplayed) {
		t.Errorf("the open record put back after the restart = %v, want closed, ErrReplayed", err)
	}
}
