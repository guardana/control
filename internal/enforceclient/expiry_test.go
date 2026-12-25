package enforceclient_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	"github.com/guardana/control/internal/enforceclient"
)

const (
	notSentCause  = enforcev1.AbortCause_ABORT_CAUSE_NOT_SENT
	unknownHandle = `{"code":"ERROR_CODE_HANDLE_UNKNOWN","message":"no open execution of this run has this handle"}`
)

// executionExpiry is the expiry execute carries.
func executionExpiry() time.Time { return time.Date(2026, time.October, 11, 12, 5, 0, 0, time.UTC) }

// readings is a clock that reads each of ts in turn, and the last from then on.
func readings(ts ...time.Time) func() time.Time {
	var mu sync.Mutex
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		now := ts[0]
		if len(ts) > 1 {
			ts = ts[1:]
		}
		return now
	}
}

func clockedClient(t *testing.T, now func() time.Time, answers ...scripted) (*enforceclient.Client, *receiver) {
	t.Helper()
	r := &receiver{answers: answers, cancel: func() {}}
	c, err := enforceclient.New(enforceclient.Config{Socket: serve(t, r), Token: "tok", Timeout: 5 * time.Second, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return c, r
}

func sentPaths(r *receiver) []string {
	var out []string
	for _, g := range r.requests() {
		out = append(out, g.path)
	}
	return out
}

// oneUnsentAbort fails t unless the admit was followed by one abort of h-1 as
// not sent, and by nothing else.
func oneUnsentAbort(t *testing.T, r *receiver) {
	t.Helper()
	if got := sentPaths(r); !slices.Equal(got, []string{enforceclient.PathAdmit, enforceclient.PathAbort}) {
		t.Fatalf("requests to %v, want the admit and one abort", got)
	}
	var req enforcev1.AbortRequest
	decodeRequest(t, r.requests()[1].body, &req)
	if req.GetHandle() != "h-1" || req.GetCause() != notSentCause {
		t.Fatalf("abort %v, want h-1 not sent", &req)
	}
}

// The receiver expires a handle at the instant itself, so the last moment a
// tool may start is the one before it. Expiry is read twice: with the answer,
// and again with nothing but the start of the tool after it.
func TestTheToolStartsOnlyBeforeTheExpiry(t *testing.T) {
	expiry := executionExpiry()
	before := expiry.Add(-time.Nanosecond)
	for _, tc := range []struct {
		name string
		now  func() time.Time
		runs bool
	}{
		{"the last instant before the expiry", readings(before), true},
		{"the expiry itself", readings(expiry), false},
		{"past the expiry", readings(expiry.Add(time.Hour)), false},
		{"the expiry passes after the answer is read", readings(before, expiry), false},
		{"the clock reads the zero time before the tool", readings(before, time.Time{}, expiry), false},
		{"the clock goes back before the tool", readings(before, before.Add(-time.Nanosecond), expiry), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := answer(enforceclient.PathAbort, 404, unknownHandle)
			if tc.runs {
				second = answer(enforceclient.PathComplete, 200, recorded)
			}
			c, r := clockedClient(t, tc.now, answer(enforceclient.PathAdmit, 200, execute), second)
			ran := 0
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
				ran++
				return enforceclient.Result{Status: enforcev1.CompletionStatus_COMPLETION_STATUS_SUCCESS}, nil
			})
			if tc.runs {
				if err != nil || ran != 1 || !a.Ran {
					t.Fatalf("ran %d times, Answer.Ran %v, %v; want one recorded run", ran, a.Ran, err)
				}
				return
			}
			if ran != 0 || a.Ran || !errors.Is(err, enforceclient.ErrAborted) || errors.Is(err, enforceclient.ErrRefused) {
				t.Fatalf("ran %d times, Answer.Ran %v, %v; want no run and an abort alone", ran, a.Ran, err)
			}
			oneUnsentAbort(t, r)
		})
	}
}

// A reading before year 1 is before every expiry, and no request can carry it.
func TestNoToolStartsAtAReadingNoRequestCanCarry(t *testing.T) {
	yearZero := time.Date(0, time.December, 31, 23, 59, 59, 0, time.UTC)
	c, r := clockedClient(t, readings(yearZero), answer(enforceclient.PathAdmit, 200, execute), answer(enforceclient.PathAbort, 200, recorded))
	a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), untouched(t))
	if a.Ran || !errors.Is(err, enforceclient.ErrAborted) {
		t.Fatalf("Call = %+v, %v; want an abort", a, err)
	}
	oneUnsentAbort(t, r)
}

// A caller that starts the tool in another process has only Admit's reading.
func TestAdmitOwesAnAbortForAnExpiredExecution(t *testing.T) {
	expiry := executionExpiry()
	const obligated = `{"outcome":"OUTCOME_EXECUTE","decision":{"schemaVersion":"1.0","verdict":"VERDICT_ALLOW"},"execution":{"handle":"h-1","expiresAt":"2026-10-11T12:05:00Z","authorizedArguments":"eyJhIjoxfQ==","obligations":[{"type":"x"}]}}`
	for _, tc := range []struct {
		name     string
		now      time.Time
		body     string
		proposed string
		want     error
		cause    enforcev1.AbortCause
	}{
		{"the last instant before the expiry", expiry.Add(-time.Nanosecond), execute, `{"a":1}`, nil, noCause},
		{"the expiry itself", expiry, execute, `{"a":1}`, enforceclient.ErrAbortOwed, notSentCause},
		{"the zero time", time.Time{}, execute, `{"a":1}`, enforceclient.ErrAbortOwed, notSentCause},
		{"a time before year 1", time.Time{}.Add(-time.Nanosecond), execute, `{"a":1}`, enforceclient.ErrAbortOwed, notSentCause},
		{"expired with an obligation", expiry, obligated, `{"a":1}`, enforceclient.ErrAbortOwed, enforcev1.AbortCause_ABORT_CAUSE_OBLIGATION},
		{"expired with other bytes", expiry, execute, `{"a":2}`, enforceclient.ErrAbortOwed, argumentsDiffer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := clockedClient(t, readings(tc.now), answer(enforceclient.PathAdmit, 200, tc.body))
			_, adm, cause, err := c.Admit(context.Background(), "t", []byte(tc.proposed), "", enforceclient.CarryExactOnly)
			if !isOnly(err, tc.want) || cause != tc.cause {
				t.Fatalf("Admit = %v, cause %s; want %v, %s", err, cause, tc.want, tc.cause)
			}
			if adm.Handle != "h-1" || !adm.ExpiresAt.Equal(expiry) || (adm.Authorized == nil) != (tc.want != nil) {
				t.Fatalf("admission %+v", adm)
			}
			if got := sentPaths(r); !slices.Equal(got, []string{enforceclient.PathAdmit}) {
				t.Fatalf("requests to %v, want the admit alone", got)
			}
		})
	}
}

// An unknown handle is how an expired execution ends, and only that: a
// receiver that says anything else, or says it before the expiry, refused.
func TestOnlyAnExpiredExecutionEndsAtAnUnknownHandle(t *testing.T) {
	expiry := executionExpiry()
	before := expiry.Add(-time.Nanosecond)
	unsent := func(context.Context, []byte) (enforceclient.Result, error) {
		return enforceclient.Result{}, enforceclient.ErrNotSent
	}
	for _, tc := range []struct {
		name    string
		now     func() time.Time
		reply   scripted
		refused bool
		ending  enforcev1.Ending
	}{
		{"unknown past the expiry", readings(expiry), answer(enforceclient.PathAbort, 404, unknownHandle), false, 0},
		{"unknown once the tool was not reached", readings(before, before, expiry), answer(enforceclient.PathAbort, 404, unknownHandle), false, 0},
		{"unknown before the expiry", readings(before), answer(enforceclient.PathAbort, 404, unknownHandle), true, 0},
		{"unknown at the zero time", readings(time.Time{}), answer(enforceclient.PathAbort, 404, unknownHandle), true, 0},
		{"spent past the expiry", readings(expiry), answer(enforceclient.PathAbort, 409, `{"code":"ERROR_CODE_HANDLE_SPENT","ending":"ENDING_ABANDONED"}`), true, enforcev1.Ending_ENDING_ABANDONED},
		{"unavailable past the expiry", readings(expiry), answer(enforceclient.PathAbort, 503, `{"code":"ERROR_CODE_UNAVAILABLE"}`), true, 0},
		{"recorded past the expiry", readings(expiry), answer(enforceclient.PathAbort, 200, recorded), false, enforcev1.Ending_ENDING_RECORDED},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := clockedClient(t, tc.now, answer(enforceclient.PathAdmit, 200, execute), tc.reply, answer(enforceclient.PathAbort, 200, recorded))
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), unsent)
			if !errors.Is(err, enforceclient.ErrAborted) || errors.Is(err, enforceclient.ErrRefused) != tc.refused || a.Ran || a.Ending != tc.ending {
				t.Fatalf("Call = %+v, %v; want an abort, refused %v, ending %s", a, err, tc.refused, tc.ending)
			}
			oneUnsentAbort(t, r)
		})
	}
}
