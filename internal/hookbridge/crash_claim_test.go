package hookbridge_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/enforceclient"
	"github.com/guardana/control/internal/hookbridge"
)

// diesBeforeComplete is a client whose caller ends where its complete would
// be sent: nothing of the caller after that point runs, as after a kill.
type diesBeforeComplete struct{ hookbridge.Client }

func (diesBeforeComplete) Complete(context.Context, string, []byte, enforceclient.Result, error) (enforcev1.Ending, error) {
	runtime.Goexit()
	return enforcev1.Ending_ENDING_UNSPECIFIED, nil
}

// crashAfterClaim posts raw and ends the bridge between its claim and its
// complete, leaving the claimed entry on disk and nothing sent.
func crashAfterClaim(t *testing.T, e *env, raw string) {
	t.Helper()
	ev, err := e.read(raw)
	if err != nil {
		t.Fatal(err)
	}
	returned, done := false, make(chan struct{})
	go func() {
		defer close(done)
		hookbridge.Post(context.Background(), e.p, ev, diesBeforeComplete{e.c}, e.s, e.token)
		returned = true
	}()
	<-done
	left := names(t, e.dir)
	if returned || len(left) != 1 || !strings.Contains(left[0], ".claimed-") {
		t.Fatalf("the completion returned %v and left %v, want it cut with one claimed entry", returned, left)
	}
	if _, completes, _ := e.c.sent(); completes != 0 {
		t.Fatalf("%d completes sent before the crash", completes)
	}
}

// putBack returns the directory's names to the one entry it held before a
// completion took it, as a power loss does that undid the renames and
// removals no directory sync followed.
func putBack(t *testing.T, dir, name string, body []byte) {
	t.Helper()
	for _, n := range names(t, dir) {
		if err := os.Remove(filepath.Join(dir, n)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, name), body, 0o600); err != nil {
		t.Fatal(err)
	}
}

// oneEntry is the name and bytes of the one entry in dir.
func oneEntry(t *testing.T, dir string) (string, []byte) {
	t.Helper()
	held := names(t, dir)
	if len(held) != 1 {
		t.Fatalf("the store holds %v, want one entry", held)
	}
	body, err := os.ReadFile(filepath.Join(dir, held[0])) //nolint:gosec // G304: the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	return held[0], body
}

// requireRefused fails unless out is a complete that was sent and that the
// receiver refused with code, ending saying how the execution had ended.
func requireRefused(t *testing.T, out hookbridge.PostOutcome, code enforcev1.ErrorCode, ending enforcev1.Ending) {
	t.Helper()
	var refusal *enforceclient.RefusalError
	if out.Result != hookbridge.PostNotRecorded || !errors.As(out.Err, &refusal) {
		t.Fatalf("outcome %+v, want a complete the receiver refused", out)
	}
	if refusal.Code != code || refusal.Ending != ending || out.Ending != ending {
		t.Errorf("refused %s ending %s, outcome ending %s; want %s ending %s", refusal.Code, refusal.Ending, out.Ending, code, ending)
	}
}

// admittedEnv is a bridge before a real plane with call c-1 admitted.
func admittedEnv(t *testing.T) *env {
	t.Helper()
	e := setup(t, reference(), planeOptions{rules: []string{allowRefunds}})
	if miss := admitted(e); miss != nil {
		t.Fatal(miss)
	}
	return e
}

func requireTrail(t *testing.T, e *env, want ...controlv1.EventKind) {
	t.Helper()
	if got := e.pl.kinds(); !slices.Equal(got, want) {
		t.Errorf("trail %v, want %v", got, want)
	}
}

// requireOpenUntilExpiry moves the clock to the last instant before the open
// handle expires and fails if either sweep takes anything there.
func requireOpenUntilExpiry(t *testing.T, e *env) {
	t.Helper()
	e.pl.clock.advance(executionLifetime - time.Nanosecond)
	if n := e.pl.a.Sweep(t.Context(), e.pl.clock.read()); n != 0 {
		t.Fatalf("a sweep before the expiry abandoned %d", n)
	}
	if n, err := e.s.Sweep(e.pl.clock.read()); n != 0 || err != nil {
		t.Fatalf("the store's sweep before the expiry removed %d, %v", n, err)
	}
	requireTrail(t, e, kindProposed, kindDecided, kindStarted)
}

// requireAbandonedOnce sweeps the receiver twice and fails unless the first
// sweep alone abandons the one execution, which closes as unknown.
func requireAbandonedOnce(t *testing.T, e *env) {
	t.Helper()
	for _, want := range []int{1, 0} {
		if n := e.pl.a.Sweep(t.Context(), e.pl.clock.read()); n != want {
			t.Fatalf("a sweep at the expiry abandoned %d, want %d", n, want)
		}
	}
	for _, m := range e.wantClosing(kindFailed, statusUnknown, "EXECUTION_ABANDONED") {
		t.Error(m)
	}
	requireTrail(t, e, kindProposed, kindDecided, kindStarted, kindFailed)
	if s := e.pl.a.Stats(); s.Open != 0 || s.Executed != 1 || s.Abandoned != 1 || s.Completed != 0 {
		t.Errorf("the receiver counts %+v, want one execution, abandoned", s)
	}
}

// TestACrashBetweenClaimAndCompleteIsAbandonedAtExpiry: the claimed entry is
// no other completion's to take and the open handle refuses a second admit
// of the call, so nothing is sent or started again; the receiver keeps the
// execution open until its expiry and then abandons it once, its outcome
// unknown, and the store's sweep takes the claimed entry at that time.
func TestACrashBetweenClaimAndCompleteIsAbandonedAtExpiry(t *testing.T) {
	e := admittedEnv(t)
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	unmatched := hookbridge.PostOutcome{Result: hookbridge.PostUnmatched}
	crashAfterClaim(t, e, completion)

	if out := mustPost(t, e, completion); out != unmatched {
		t.Errorf("a second completion after the crash: %+v, want unmatched", out)
	}
	if out, err := e.pre(admitEvent("c-1", refundInput)); err != nil || out.Allow {
		t.Errorf("a second admit while the handle is open: %+v, %v; want a deny", out, err)
	}
	requireOpenUntilExpiry(t, e)

	e.pl.clock.advance(time.Nanosecond)
	requireAbandonedOnce(t, e)
	if out := mustPost(t, e, completion); out != unmatched {
		t.Errorf("a completion after the expiry: %+v, want unmatched", out)
	}
	if n, err := e.s.Sweep(e.pl.clock.read()); n != 1 || err != nil || e.entries() != 0 {
		t.Errorf("the store's sweep at the expiry removed %d, %v and left %d", n, err, e.entries())
	}
	if _, completes, aborts := e.c.sent(); completes != 0 || len(aborts) != 0 {
		t.Errorf("%d completes and aborts %v were sent", completes, aborts)
	}
}

// TestACompletedCallIsNotAbandoned is the control of the crash: the same
// call completed without one is recorded and its expiry closes nothing.
func TestACompletedCallIsNotAbandoned(t *testing.T) {
	e := admittedEnv(t)
	requireRecorded(t, e.pl, mustPost(t, e, postEvent("AfterTool", "c-1", refundInput, "")), "run-a")
	e.pl.clock.advance(executionLifetime)
	if n := e.pl.a.Sweep(t.Context(), e.pl.clock.read()); n != 0 {
		t.Errorf("a sweep abandoned %d completed executions", n)
	}
	requireTrail(t, e, kindProposed, kindDecided, kindStarted, kindDone)
}

// TestAnEntryBackAfterItsCompletionIsRefusedAsSpent: an entry a power loss
// brought back after its call was completed is claimed again, and whatever
// the second completion reports, the receiver answers that the handle is
// spent and how it ended, and the trail keeps its one closing record.
func TestAnEntryBackAfterItsCompletionIsRefusedAsSpent(t *testing.T) {
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	for name, second := range map[string]string{
		"the same completion": completion,
		"another input":       postEvent("AfterTool", "c-1", `{"account":"acct-1","amount":5000}`, ""),
		"a failure":           postEvent("AfterToolFailed", "c-1", refundInput, `,"interrupted":false`),
	} {
		t.Run(name, func(t *testing.T) {
			e := admittedEnv(t)
			entry, body := oneEntry(t, e.dir)
			requireRecorded(t, e.pl, mustPost(t, e, completion), "run-a")
			putBack(t, e.dir, entry, body)

			requireRefused(t, mustPost(t, e, second), enforcev1.ErrorCode_ERROR_CODE_HANDLE_SPENT, enforcev1.Ending_ENDING_RECORDED)
			requireTrail(t, e, kindProposed, kindDecided, kindStarted, kindDone)
			for _, m := range e.wantClosing(kindDone, statusSuccess, "") {
				t.Error(m)
			}
			if s := e.pl.a.Stats(); s.Completed != 1 || s.Open != 0 || s.Refused[enforcev1.ErrorCode_ERROR_CODE_HANDLE_SPENT] != 1 {
				t.Errorf("the receiver counts %+v, want one completed and one refused as spent", s)
			}
			if _, completes, aborts := e.c.sent(); completes != 2 || len(aborts) != 0 || e.entries() != 0 {
				t.Errorf("%d completes, aborts %v, %d entries; want 2, none and none", completes, aborts, e.entries())
			}
		})
	}
}

// TestAnEntryBackBeforeItsCompletionWasSentCompletesTheCall is the control
// of an entry that comes back: where the crash came before the complete was
// sent, the entry the power loss returned closes the call, once.
func TestAnEntryBackBeforeItsCompletionWasSentCompletesTheCall(t *testing.T) {
	e := admittedEnv(t)
	entry, body := oneEntry(t, e.dir)
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	crashAfterClaim(t, e, completion)
	putBack(t, e.dir, entry, body)
	requireRecorded(t, e.pl, mustPost(t, e, completion), "run-a")
	requireTrail(t, e, kindProposed, kindDecided, kindStarted, kindDone)
}

// TestAnEntryBackAfterItsHandleWasAbandonedReopensNothing: once the receiver
// abandoned the crashed call, an entry that comes back names a handle it no
// longer knows, and the closing record stays the abandoned one.
func TestAnEntryBackAfterItsHandleWasAbandonedReopensNothing(t *testing.T) {
	e := admittedEnv(t)
	entry, body := oneEntry(t, e.dir)
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	crashAfterClaim(t, e, completion)
	e.pl.clock.advance(executionLifetime)
	if n := e.pl.a.Sweep(t.Context(), e.pl.clock.read()); n != 1 {
		t.Fatalf("the sweep abandoned %d, want 1", n)
	}
	putBack(t, e.dir, entry, body)
	requireRefused(t, mustPost(t, e, completion), enforcev1.ErrorCode_ERROR_CODE_HANDLE_UNKNOWN, enforcev1.Ending_ENDING_UNSPECIFIED)
	requireTrail(t, e, kindProposed, kindDecided, kindStarted, kindFailed)
	for _, m := range e.wantClosing(kindFailed, statusUnknown, "EXECUTION_ABANDONED") {
		t.Error(m)
	}
}
