//go:build unix

package runs_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/runs"
)

// awaitStop returns once Close of p waits for the calls under way.
func awaitStop(p *runs.Plane) {
	for !p.StopWaits() {
		time.Sleep(time.Millisecond)
	}
}

// TestAStopReportsACloseACallUnderWayFailedToCarry: Close already waits for a
// call when that call takes a closed record state/ then refuses. The error
// names the run.
func TestAStopReportsACloseACallUnderWayFailedToCarry(t *testing.T) {
	dir, a := newSigned(t)
	closed, tokens := openClosed(t, a, 1)
	refuseWrites(t, dir)
	asked, answer := make(chan struct{}), make(chan struct{})
	p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		close(asked)
		<-answer
		return alicesJudge.Judge(ctx, r)
	}))
	called := make(chan error, 1)
	go func() {
		_, err := p.Resolve(context.Background(), tokens[0], alice, opened.Add(2*time.Minute))
		called <- err
	}()
	<-asked
	stopped := make(chan error, 1)
	go func() { stopped <- p.Close() }()
	awaitStop(p)
	close(answer)
	if err := <-called; causeOf(t, err) != runs.CauseClosed {
		t.Fatalf("the call over the closed record = %v, want closed", err)
	}
	if err := <-stopped; err == nil || !strings.Contains(err.Error(), closed[0]) {
		t.Errorf("Close after a carry failed in a call it waited for = %v, want an error naming %s", err, closed[0])
	}
	if _, err := os.Lstat(filepath.Join(dir, "state", closed[0]+".closed")); !os.IsNotExist(err) {
		t.Fatalf("the control, the close in state/: %v, want it absent", err)
	}
}

// TestAStopWritesACloseACallUnderWayFailedToCarry: the same call, with state/
// writable again once the carry failed. The stop writes the close, so it is
// in state/ and Close returns no error.
func TestAStopWritesACloseACallUnderWayFailedToCarry(t *testing.T) {
	dir, a := newSigned(t)
	closed, tokens := openClosed(t, a, 1)
	allow := refuseWrites(t, dir)
	asked, answer := make(chan struct{}), make(chan struct{})
	p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.Closed() {
			close(asked)
			<-answer
		}
		return alicesJudge.Judge(ctx, r)
	}))
	// A second call under way keeps the stop waiting until state/ takes writes.
	end, err := p.BeginCall(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	called := make(chan error, 1)
	go func() {
		_, err := p.Resolve(context.Background(), tokens[0], alice, opened.Add(2*time.Minute))
		called <- err
	}()
	<-asked
	stopped := make(chan error, 1)
	go func() { stopped <- p.Close() }()
	awaitStop(p)
	close(answer)
	if err := <-called; causeOf(t, err) != runs.CauseClosed || p.SignedCounts()["carry_failed"] != 1 {
		t.Fatalf("the call over the closed record = %v, want closed and one carry failed", err)
	}
	allow()
	end()
	if err := <-stopped; err != nil {
		t.Errorf("Close once state/ takes the close = %v, want nil", err)
	}
	if !closeCarried(t, dir, closed[0]) {
		t.Error("the close is not in state/ after the stop")
	}
}

// TestACallUnderWayStartsNoPassOnceThePlaneCloses: a call has its run's open
// record judged while the plane closes. The stop's own pass asks about the
// close in doubt once, and the call, which finds it in doubt still, asks
// nothing more and is refused.
func TestACallUnderWayStartsNoPassOnceThePlaneCloses(t *testing.T) {
	dir, a := newSigned(t)
	run, token := openSignedRoot(t, a, "alice")
	open := readBytes(t, recordPath(dir, run.ID))
	closeSigned(t, a, run.ID, opened.Add(time.Minute))
	var closes atomic.Int64
	reached, goOn := make(chan struct{}), make(chan struct{})
	p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.Closed() {
			closes.Add(1)
			return runs.SignedBy{}, runs.ErrAuthority
		}
		close(reached)
		<-goOn
		return alicesJudge.Judge(ctx, r)
	}))
	at := opened.Add(2 * time.Minute)
	requireUnjudged(t, p, token, at)
	writeFile(t, recordPath(dir, run.ID), open)
	called := make(chan error, 1)
	go func() {
		_, err := p.Resolve(context.Background(), token, alice, at)
		called <- err
	}()
	<-reached
	stopped := make(chan error, 1)
	go func() { stopped <- p.Close() }()
	awaitStop(p)
	if n := closes.Load(); n != 2 {
		t.Fatalf("%d questions about the closed record once the stop waits, want the call's and the stop's", n)
	}
	close(goOn)
	requireInDoubt(t, <-called)
	if err := <-stopped; !errors.Is(err, runs.ErrDoubtsForgotten) {
		t.Errorf("Close = %v, want ErrDoubtsForgotten", err)
	}
	if n := closes.Load(); n != 2 {
		t.Errorf("%d questions about the closed record, want 2: the call started a pass of a closing plane", n)
	}
}

// TestAPassEndsAtTheFirstRecordWithNoAnswer: 64 closes are in doubt and the
// judge has no answer still. The next call asks about one of them and is
// refused.
func TestAPassEndsAtTheFirstRecordWithNoAnswer(t *testing.T) {
	j := &settlingJudge{}
	_, p, closed, openToken := doubtsAtTheBound(t, j)
	j.to.Store(&silentJudge{silent: true})
	if _, err := p.Resolve(t.Context(), openToken, alice, opened.Add(2*time.Minute)); !errors.Is(err, runs.ErrUncarried) {
		t.Errorf("Resolve with 64 closes in doubt and no answer = %v, want ErrUncarried", err)
	}
	if n := j.asked.Load(); n != 1 {
		t.Errorf("the pass asked about %d of %d records, want 1", n, len(closed))
	}
}

// unownedClose is a run closed under a key the roster does not name, with its
// token and its open record.
type unownedClose struct {
	id, token    string
	open, closed []byte
}

func closeUnowned(t *testing.T, dir string, a *runs.Admin) unownedClose {
	t.Helper()
	rec, token := openSignedRoot(t, a, "alice")
	open := readBytes(t, recordPath(dir, rec.ID))
	if _, _, err := a.CloseSigned(t.Context(), rec.ID, opened.Add(time.Minute), testSigner("dave"), takeKey("alice", "dave")); err != nil {
		t.Fatal(err)
	}
	return unownedClose{rec.ID, token, open, readBytes(t, recordPath(dir, rec.ID))}
}

// alicesRoster refuses what alice's judge refuses as of a signer the roster
// does not name, and gives no answer for such a record while silent.
type alicesRoster struct{ silent bool }

func (j *alicesRoster) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	by, err := alicesJudge.Judge(ctx, r)
	switch {
	case err == nil:
		return by, nil
	case j.silent:
		return runs.SignedBy{}, runs.ErrAuthority
	}
	return runs.SignedBy{}, errors.Join(err, runs.ErrSignerUnknown)
}

// TestClosesOfUnknownSignersAreBounded: at a bound of two, two runs whose
// closes were in doubt and are then judged as under a key the roster does not
// name are refused, and another open run resolves. A third is one more than
// the plane keeps, so from then on it refuses every open record, the third
// run's among them, and still names a close it carried.
func TestClosesOfUnknownSignersAreBounded(t *testing.T) {
	t.Cleanup(runs.SetMaxUnowned(2))
	dir, a := newSigned(t)
	other, otherToken := openSignedRoot(t, a, "alice")
	carried, carriedTokens := openClosed(t, a, 1)
	unowned := []unownedClose{closeUnowned(t, dir, a), closeUnowned(t, dir, a), closeUnowned(t, dir, a)}
	j := &alicesRoster{}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	resolveClosed(t, p, carriedTokens, at)
	meet := func(u unownedClose) {
		t.Helper()
		j.silent = true
		requireUnjudged(t, p, u.token, at)
		j.silent = false
		if _, err := p.Resolve(t.Context(), u.token, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrSignerUnknown) {
			t.Fatalf("Resolve of a run closed by an unknown signer = %v, want unreadable, ErrSignerUnknown", err)
		}
		writeFile(t, recordPath(dir, u.id), u.open)
	}
	meet(unowned[0])
	meet(unowned[1])
	// The second run's close again, in other bytes, is of a run already kept.
	writeFile(t, recordPath(dir, unowned[1].id), append(unowned[1].closed, '\n'))
	meet(unowned[1])
	for _, u := range unowned[:2] {
		_, err := p.Resolve(t.Context(), u.token, alice, at)
		requireInDoubt(t, err)
	}
	if run, err := p.Resolve(t.Context(), otherToken, alice, at); err != nil || run.ID != other.ID {
		t.Fatalf("another open run at the bound = %+v, %v; want it resolved", run, err)
	}
	meet(unowned[2])
	for what, token := range map[string]string{"the run past the bound": unowned[2].token, "another open run": otherToken} {
		if _, err := p.Resolve(t.Context(), token, alice, at); causeOf(t, err) != runs.CauseUnreadable || !errors.Is(err, runs.ErrUncarried) {
			t.Errorf("%s = %v, want unreadable, ErrUncarried", what, err)
		}
	}
	requirePastTheBound(t, p, other.ID, carried[0], unowned[0].id, unowned[1].id)
}

// requirePastTheBound requires p, which forgot which runs it has to refuse, to
// refuse the lookup of the open run, to answer that of the closed one, whose
// close it carried, and to name at its stop the runs kept and say that it
// forgets more.
func requirePastTheBound(t *testing.T, p *runs.Plane, open, closed string, kept ...string) {
	t.Helper()
	if _, err := p.Lookup(t.Context(), open); !errors.Is(err, runs.ErrUncarried) {
		t.Errorf("Lookup of another open run past the bound = %v, want ErrUncarried", err)
	}
	if _, err := p.Lookup(t.Context(), closed); err != nil {
		t.Errorf("Lookup of a closed run whose close was carried = %v, want its record", err)
	}
	slices.Sort(kept)
	want := fmt.Sprintf("0 that nothing could judge and 2 whose signer the roster does not name: %q, %q; and more it had no room for and cannot name", kept[0], kept[1])
	if err := p.Close(); !errors.Is(err, runs.ErrDoubtsForgotten) || !strings.Contains(err.Error(), want) {
		t.Errorf("Close past the bound = %v, want ErrDoubtsForgotten and %q", err, want)
	}
}

// TestTheStopsOwnPassEndsAtItsBudget: the first of 64 questions of the stop's
// pass is answered only once the pass's time is up. That answer is kept, no
// second question is asked, and Close says 63 are left.
func TestTheStopsOwnPassEndsAtItsBudget(t *testing.T) {
	giveUp := make(chan struct{})
	defer close(giveUp)
	j := &settlingJudge{at: func(ctx context.Context, _ int64) {
		select {
		case <-ctx.Done():
		case <-giveUp:
		}
	}}
	dir, p, closed, _ := doubtsAtTheBound(t, j)
	p.SetSettleBudget(time.Second)
	stopped := make(chan error, 1)
	go func() { stopped <- p.Close() }()
	select {
	case err := <-stopped:
		if !errors.Is(err, runs.ErrDoubtsForgotten) || !strings.Contains(err.Error(), "63 that nothing could judge") {
			t.Errorf("Close = %v, want ErrDoubtsForgotten for 63", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Close still waits for its own pass after 20s")
	}
	requireSettled(t, dir, p, closed, 1)
}

// TestAStopForcesARetriedCloseToDisk: state/ takes the file of a close and no
// sync of it, first in a call that holds the close or at the stop itself. The
// stop tries again, finds the file and forces it too, so it names the close
// while no sync succeeds, and returns nil where one does.
func TestAStopForcesARetriedCloseToDisk(t *testing.T) {
	for name, c := range map[string]struct{ call, heals bool }{
		"held by a call, and no sync succeeds": {call: true},
		"held by a call, and a sync succeeds":  {call: true, heals: true},
		"in doubt, and no sync succeeds":       {},
	} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			closed, tokens := openClosed(t, a, 1)
			j := &silentJudge{silent: !c.call}
			p := signedPlane(t, dir, j)
			failing, syncs := true, 0
			t.Cleanup(runs.FailFileSyncOf(closed[0]+".closed", func() error {
				syncs++
				if failing {
					return errDisk
				}
				return nil
			}))
			_, err := p.Resolve(t.Context(), tokens[0], alice, opened.Add(2*time.Minute))
			if errors.Is(err, errDisk) != c.call {
				t.Fatalf("the call over the closed record = %v, want the failed sync in it: %v", err, c.call)
			}
			j.silent, failing = false, !c.heals
			before := syncs
			err = p.Close()
			if c.heals && (err != nil || syncs == before) {
				t.Errorf("Close = %v after %d more syncs, want nil after one", err, syncs-before)
			}
			if !c.heals && (!errors.Is(err, errDisk) || !strings.Contains(err.Error(), closed[0])) {
				t.Errorf("Close = %v, want the failed sync and %s in it", err, closed[0])
			}
		})
	}
}

const errDisk = runs.Error("the disk takes no write")

// TestAHeldCloseIsForcedToDiskByTheNextCall: the sync of the file, or of
// state/ after it, fails in a call. The next resolve of another run, and the
// closed record read again, each find the file and fail while no sync
// succeeds; the close is counted as carried once one does.
func TestAHeldCloseIsForcedToDiskByTheNextCall(t *testing.T) {
	for name, fail := range map[string]func(string, func() error) func(){
		"the file": runs.FailFileSyncOf, "the directory": runs.FailSyncAfterMaking,
	} {
		t.Run(name, func(t *testing.T) {
			dir, a := newSigned(t)
			closed, tokens := openClosed(t, a, 1)
			_, other := openSignedRoot(t, a, "alice")
			p := signedPlane(t, dir, alicesJudge)
			failing := true
			t.Cleanup(fail(closed[0]+".closed", func() error {
				if failing {
					return errDisk
				}
				return nil
			}))
			at := opened.Add(2 * time.Minute)
			for _, token := range []string{tokens[0], other, tokens[0]} {
				_, _ = p.Resolve(t.Context(), token, alice, at)
			}
			if n := p.SignedCounts(); n["closes_carried"] != 0 || n["carry_failed"] != 4 {
				t.Errorf("closes_carried = %d and carry_failed = %d with no sync done, want 0 and 4", n["closes_carried"], n["carry_failed"])
			}
			failing = false
			if _, err := p.Resolve(t.Context(), other, alice, at); err != nil {
				t.Fatal(err)
			}
			if n := p.SignedCounts()["closes_carried"]; n != 1 {
				t.Errorf("closes_carried = %d once a sync is done, want 1", n)
			}
			if err := p.Close(); err != nil {
				t.Errorf("Close = %v, want nil: the close is on disk", err)
			}
		})
	}
}

// TestAStopThatForgotARunSaysSo: at a bound of one the plane has no room for
// a second run, and the one it kept is then closed by an operator. The stop
// still says that it forgets.
func TestAStopThatForgotARunSaysSo(t *testing.T) {
	t.Cleanup(runs.SetMaxUnowned(1))
	dir, a := newSigned(t)
	kept, forgotten := closeUnowned(t, dir, a), closeUnowned(t, dir, a)
	j := &alicesRoster{}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	for _, u := range []unownedClose{kept, forgotten} {
		j.silent = true
		requireUnjudged(t, p, u.token, at)
		j.silent = false
		_, _ = p.Resolve(t.Context(), u.token, alice, at)
		writeFile(t, recordPath(dir, u.id), u.open)
	}
	closeSigned(t, a, kept.id, opened.Add(time.Minute))
	resolveClosed(t, p, []string{kept.token}, at)
	if n := p.SignedCounts()["closes_signer_unknown_now"]; n != 0 {
		t.Fatalf("closes_signer_unknown_now = %d once the one kept is carried, want 0", n)
	}
	if err := p.Close(); !errors.Is(err, runs.ErrDoubtsForgotten) {
		t.Errorf("Close = %v, want ErrDoubtsForgotten: the plane had no room for %s", err, forgotten.id)
	}
}

// TestARefusalNamesTheCloseItsOwnCallFailedToCarry: the run's own call has its
// close judged and state/ takes no write. The refusal carries that failure
// beside the replay.
func TestARefusalNamesTheCloseItsOwnCallFailedToCarry(t *testing.T) {
	dir, a := newSigned(t)
	run, token := openSignedRoot(t, a, "alice")
	open := readBytes(t, recordPath(dir, run.ID))
	closeSigned(t, a, run.ID, opened.Add(time.Minute))
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	requireUnjudged(t, p, token, at)
	writeFile(t, recordPath(dir, run.ID), open)
	j.silent = false
	t.Cleanup(runs.FailFileSyncOf(run.ID+".closed", func() error { return errDisk }))
	if _, err := p.Resolve(t.Context(), token, alice, at); causeOf(t, err) != runs.CauseClosed || !errors.Is(err, runs.ErrReplayed) || !errors.Is(err, errDisk) {
		t.Errorf("the open record put back = %v, want closed, ErrReplayed and the failed sync", err)
	}
}

// TestAStopNamesTheRunsItForgets: the plane meets forged closes while nothing
// can judge them, one run's in two spellings, and stops with a share of them
// judged as of a signer the roster does not name. The stop names each run in
// doubt once, and the first 64 of the others with how many more there are.
func TestAStopNamesTheRunsItForgets(t *testing.T) {
	for _, c := range []struct {
		unowned int
		more    string
	}{{0, ""}, {64, ""}, {65, " and 1 more"}} {
		t.Run(fmt.Sprintf("%d of unknown signers", c.unowned), func(t *testing.T) {
			dir, a := newSigned(t)
			j := &alicesRoster{}
			p := signedPlane(t, dir, j)
			at := opened.Add(2 * time.Minute)
			unowned := make([]string, 0, c.unowned)
			for range c.unowned {
				u := closeUnowned(t, dir, a)
				j.silent = true
				requireUnjudged(t, p, u.token, at)
				j.silent = false
				_, _ = p.Resolve(t.Context(), u.token, alice, at)
				unowned = append(unowned, strconv.Quote(u.id))
			}
			doubted := []unownedClose{closeUnowned(t, dir, a), closeUnowned(t, dir, a)}
			j.silent = true
			requireUnjudged(t, p, doubted[0].token, at)
			requireUnjudged(t, p, doubted[1].token, at)
			writeFile(t, recordPath(dir, doubted[1].id), append(doubted[1].closed, '\n'))
			requireUnjudged(t, p, doubted[1].token, at)
			err := p.Close()
			if !errors.Is(err, runs.ErrDoubtsForgotten) {
				t.Fatalf("Close = %v, want ErrDoubtsForgotten", err)
			}
			inDoubt := []string{strconv.Quote(doubted[0].id), strconv.Quote(doubted[1].id)}
			slices.Sort(inDoubt)
			slices.Sort(unowned)
			want := "3 that nothing could judge: " + strings.Join(inDoubt, ", ") + "; and " + strconv.Itoa(c.unowned) + " whose signer the roster does not name"
			if c.unowned > 0 {
				want += ": " + strings.Join(unowned[:min(64, c.unowned)], ", ") + c.more
			}
			if !strings.HasSuffix(err.Error(), want) {
				t.Errorf("Close = %v\nwant it to end %q", err, want)
			}
		})
	}
}

// TestAChildsRefusalNamesTheCloseItsCallFailedToCarry: a child's call has the
// close of its parent judged and state/ takes no write. The refusal carries
// that failure beside the parent's close.
func TestAChildsRefusalNamesTheCloseItsCallFailedToCarry(t *testing.T) {
	dir, a := newSigned(t)
	run, token := openSignedRoot(t, a, "alice")
	_, child := openSignedChild(t, a, run.ID, opened)
	open := readBytes(t, recordPath(dir, run.ID))
	closeSigned(t, a, run.ID, opened.Add(time.Minute))
	j := &silentJudge{silent: true}
	p := signedPlane(t, dir, j)
	at := opened.Add(2 * time.Minute)
	requireUnjudged(t, p, token, at)
	writeFile(t, recordPath(dir, run.ID), open)
	j.silent = false
	t.Cleanup(runs.FailFileSyncOf(run.ID+".closed", func() error { return errDisk }))
	if _, err := p.Resolve(t.Context(), child, alice, at); causeOf(t, err) != runs.CauseClosed || !errors.Is(err, runs.ErrParentClosed) || !errors.Is(err, errDisk) {
		t.Errorf("the child of the closed run = %v, want closed, ErrParentClosed and the failed sync", err)
	}
}
