//go:build unix

package runs_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/guardana/control/internal/runs"
)

// maxCounted is the most closes a plane counts at once: held unwritten, in
// doubt and under judgement together.
const maxCounted = 64

// heldBackJudge answers for an open record at once, and for a closed one only
// after open, as answer says then.
type heldBackJudge struct {
	answer runs.Judge
	asked  atomic.Int64
	gate   chan struct{}
}

func holdBack(answer runs.Judge) *heldBackJudge {
	return &heldBackJudge{answer: answer, gate: make(chan struct{})}
}

func (j *heldBackJudge) Judge(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
	if r.Record.Closed() {
		j.asked.Add(1)
		<-j.gate
	}
	return j.answer.Judge(ctx, r)
}

// open lets every answer go, once.
func (j *heldBackJudge) open() {
	select {
	case <-j.gate:
	default:
		close(j.gate)
	}
}

// noAnswer is a judge whose operator ports answer nothing.
var noAnswer = judgeFunc(func(context.Context, runs.SignedRecord) (runs.SignedBy, error) {
	return runs.SignedBy{}, runs.ErrAuthority
})

// presentedAt is when the calls of these tests are made, after every close.
var presentedAt = opened.Add(2 * time.Minute)

// present resolves each token for alice from a goroutine of its own.
func present(p *runs.Plane, tokens ...string) []<-chan error {
	return presentAs(context.Background(), p, alice, tokens...)
}

func presentAs(ctx context.Context, p *runs.Plane, who runs.Identity, tokens ...string) []<-chan error {
	var out []<-chan error
	for _, token := range tokens {
		got := make(chan error, 1)
		go func() { _, err := p.Resolve(ctx, token, who, presentedAt); got <- err }()
		out = append(out, got)
	}
	return out
}

// requireOpen requires token to resolve.
func requireOpen(t *testing.T, what string, p *runs.Plane, token string) {
	t.Helper()
	if _, err := p.Resolve(t.Context(), token, alice, presentedAt); err != nil {
		t.Errorf("%s: Resolve = %v, want the run", what, err)
	}
}

// requireTold requires a refusal for cause that wraps target, or that wraps
// nothing where target is nil.
func requireTold(t *testing.T, what string, err error, cause runs.Cause, target error) {
	t.Helper()
	var r *runs.Refusal
	if !errors.As(err, &r) || r.Cause != cause || !errors.Is(err, target) && target != nil || target == nil && r.Err != nil {
		t.Errorf("%s: %v, want %s and %v", what, err, cause, target)
	}
}

func requireCounted(t *testing.T, what string, p *runs.Plane, held, doubts, judging int) {
	t.Helper()
	if h, d, j := p.CountedCloses(); h != held || d != doubts || j != judging {
		t.Errorf("%s: %d closes held, %d in doubt and %d under judgement, want %d, %d and %d", what, h, d, j, held, doubts, judging)
	}
}

// TestRecordsUnderJudgementLeaveOpenRunsAnswered: 64 different closed
// records are under judgement. An open root, a child admitted before and a
// child's first call resolve all the same. One closed record more is refused
// for want of room, its caller told, and nothing is kept of it: its run's open
// record put back resolves.
func TestRecordsUnderJudgementLeaveOpenRunsAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		root, rootToken := openSignedRoot(t, a, "alice")
		_, admitted := openSignedChild(t, a, root.ID, opened)
		_, first := openSignedChild(t, a, root.ID, opened)
		_, tokens := openClosed(t, a, maxCounted)
		more, moreToken := openSignedRoot(t, a, "alice")
		open := readBytes(t, recordPath(dir, more.ID))
		closeSigned(t, a, more.ID, opened.Add(time.Minute))
		j := holdBack(alicesJudge)
		defer j.open()
		p := signedPlane(t, dir, j)
		requireOpen(t, "the child's first call", p, admitted)

		judged := present(p, tokens...)
		synctest.Wait()
		requireCounted(t, "with 64 closed records presented", p, 0, 0, maxCounted)
		requireOpen(t, "an open root", p, rootToken)
		requireOpen(t, "a child admitted before", p, admitted)
		requireOpen(t, "a child's first call", p, first)

		refused := present(p, moreToken)[0]
		synctest.Wait()
		select {
		case err := <-refused:
			requireTold(t, "one closed record more", err, runs.CauseUnreadable, runs.ErrUncarried)
			if err != nil && !strings.Contains(err.Error(), "the closed record of "+more.ID+" was not judged: 0 closes held and 64 being judged") {
				t.Errorf("one closed record more is told %q, want its run and the counts", err)
			}
		default:
			t.Error("one closed record more is under judgement, want it refused")
		}
		if n := p.SignedCounts(); n["refused_unreadable"] != 1 || n["closes_in_doubt"] != 0 {
			t.Errorf("SignedCounts = %v, want one record refused as unreadable and none in doubt", n)
		}
		requireCounted(t, "after that refusal", p, 0, 0, maxCounted)
		writeFile(t, recordPath(dir, more.ID), open)
		requireOpen(t, "the open record of the run refused for want of room", p, moreToken)

		j.open()
		for _, got := range judged {
			requireTold(t, "a record that had room", <-got, runs.CauseClosed, nil)
		}
		requireCounted(t, "with every record judged", p, 0, 0, 0)
	})
}

// TestARecordToJudgeHasASettledDoubtsRoom: one close is in doubt and 63
// records are under judgement when the judge can answer for the doubt. The
// next closed record's call has it settled first, and so has room.
func TestARecordToJudgeHasASettledDoubtsRoom(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		closed, tokens := openClosed(t, a, maxCounted+1)
		held := holdBack(alicesJudge)
		defer held.open()
		silent := true
		p := signedPlane(t, dir, judgeFunc(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
			switch {
			case r.Record.ID != closed[0]:
				return held.Judge(ctx, r)
			case silent:
				return runs.SignedBy{}, runs.ErrAuthority
			}
			return alicesJudge.Judge(ctx, r)
		}))
		requireUnjudged(t, p, tokens[0], presentedAt)
		silent = false
		judged := present(p, tokens[1:maxCounted]...)
		synctest.Wait()
		requireCounted(t, "with 63 records presented", p, 0, 1, maxCounted-1)
		judged = append(judged, present(p, tokens[maxCounted])...)
		synctest.Wait()
		requireCounted(t, "with one more presented", p, 0, 0, maxCounted)
		held.open()
		for _, got := range judged {
			requireTold(t, "a record that had room", <-got, runs.CauseClosed, nil)
		}
	})
}

// TestAHundredClosesAtOnceKeepSixtyFour: 100 closed records are presented at
// once and the judge has no answer for any. 64 are in doubt and 36 callers are
// refused for want of room, and an open run is then refused too.
func TestAHundredClosesAtOnceKeepSixtyFour(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		dir, a := newSigned(t)
		_, openToken := openSignedRoot(t, a, "alice")
		_, tokens := openClosed(t, a, 100)
		j := holdBack(noAnswer)
		defer j.open()
		p := signedPlane(t, dir, j)
		all := present(p, tokens...)
		synctest.Wait()
		j.open()
		unjudged, full := 0, 0
		for _, got := range all {
			switch err := <-got; {
			case errors.Is(err, runs.ErrUncarried) && causeOf(t, err) == runs.CauseUnreadable:
				full++
			case errors.Is(err, runs.ErrAuthority) && causeOf(t, err) == runs.CauseUnreadable:
				unjudged++
			default:
				t.Errorf("a closed record with no answer = %v, want unreadable", err)
			}
		}
		if unjudged != 64 || full != 36 {
			t.Errorf("%d records with no answer and %d refused for want of room, want 64 and 36", unjudged, full)
		}
		requireCounted(t, "after 100 closes with no answer", p, 0, 64, 0)
		_, err := p.Resolve(t.Context(), openToken, alice, presentedAt)
		requireTold(t, "an open run with 64 closes in doubt", err, runs.CauseUnreadable, runs.ErrUncarried)
	})
}
