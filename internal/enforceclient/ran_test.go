package enforceclient_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	"github.com/guardana/control/internal/enforceclient"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	success = enforcev1.CompletionStatus_COMPLETION_STATUS_SUCCESS
	unknown = enforcev1.CompletionStatus_COMPLETION_STATUS_UNKNOWN
)

// oneComplete fails t unless the admit was followed by one complete of h-1
// with status and the two times, no hash and no confirmation, and by nothing
// else. A zero time is one the complete must leave out.
func oneComplete(t *testing.T, r *receiver, status enforcev1.CompletionStatus, started, ended time.Time) {
	t.Helper()
	if got := sentPaths(r); !slices.Equal(got, []string{enforceclient.PathAdmit, enforceclient.PathComplete}) {
		t.Fatalf("requests to %v, want the admit and one complete", got)
	}
	var req enforcev1.CompleteRequest
	decodeRequest(t, r.requests()[1].body, &req)
	want := &enforcev1.CompleteRequest{Handle: "h-1", SentArguments: []byte(`{"a":1}`), Status: status}
	if !started.IsZero() {
		want.StartedAt = timestamppb.New(started)
	}
	if !ended.IsZero() {
		want.EndedAt = timestamppb.New(ended)
	}
	if !proto.Equal(&req, want) {
		t.Fatalf("complete %v, want %v", &req, want)
	}
}

// A result no request can carry, or the receiver would refuse, still gets the
// one complete, and Answer.Result holds the times that complete sent.
func TestAResultThatCannotBeReportedIsCompletedUnknown(t *testing.T) {
	started := executionExpiry().Add(-time.Minute)
	ended := started.Add(time.Second)
	own := started.Add(time.Millisecond)
	for _, tc := range []struct {
		name           string
		res            enforceclient.Result
		started, ended time.Time
	}{
		{"a confirmation of 1025 bytes", enforceclient.Result{SideEffectConfirmation: strings.Repeat("x", 1025)}, started, ended},
		{"a confirmation of 1025 bytes in 513 characters", enforceclient.Result{SideEffectConfirmation: strings.Repeat("\u017c", 512) + "x"}, started, ended},
		{"a confirmation that is not UTF-8", enforceclient.Result{SideEffectConfirmation: "r-\xff"}, started, ended},
		{"a start in year 10000", enforceclient.Result{StartedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), EndedAt: own}, started, own},
		{"an end in year 10000", enforceclient.Result{StartedAt: own, EndedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, own, ended},
		{"a start in year 0", enforceclient.Result{StartedAt: time.Time{}.Add(-time.Nanosecond)}, started, ended},
		{"an end past what a time compares by", enforceclient.Result{EndedAt: time.Unix(math.MaxInt64, 0)}, started, ended},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := clockedClient(t, readings(started, started, ended),
				answer(enforceclient.PathAdmit, 200, execute), answer(enforceclient.PathComplete, 200, recorded))
			tc.res.Status, tc.res.ResultHash = success, validHash
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) { return tc.res, nil })
			if !errors.Is(err, enforceclient.ErrBadResult) || !a.Ran || a.Ending != enforcev1.Ending_ENDING_RECORDED {
				t.Fatalf("Call = %+v, %v; want a recorded run and ErrBadResult", a, err)
			}
			oneComplete(t, r, unknown, tc.started, tc.ended)
			if !a.Result.StartedAt.Equal(tc.started) || !a.Result.EndedAt.Equal(tc.ended) {
				t.Fatalf("Answer says %s to %s, the complete %s to %s", a.Result.StartedAt, a.Result.EndedAt, tc.started, tc.ended)
			}
		})
	}
}

func TestTheEndOfARunIsItsStartWhenTheClockReadsNoTimeAfterTheTool(t *testing.T) {
	started := executionExpiry().Add(-time.Minute)
	for name, last := range map[string]time.Time{
		"the zero time": {},
		"year 10000":    time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			c, r := clockedClient(t, readings(started, started, last),
				answer(enforceclient.PathAdmit, 200, execute), answer(enforceclient.PathComplete, 200, recorded))
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), succeed)
			if err != nil || !a.Ran || !a.Result.EndedAt.Equal(started) {
				t.Fatalf("Call = %+v, %v; want a recorded run that ended at its start", a, err)
			}
			oneComplete(t, r, success, started, started)
		})
	}
}

func TestCompleteLeavesOutATimeNeitherTheResultNorTheClockGives(t *testing.T) {
	for name, last := range map[string]time.Time{
		"the zero time": {},
		"year 10000":    time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC),
	} {
		t.Run(name, func(t *testing.T) {
			c, r := clockedClient(t, readings(last), answer(enforceclient.PathComplete, 200, recorded))
			ending, err := c.Complete(context.Background(), "h-9", []byte(`{"b":2}`), enforceclient.Result{Status: success}, nil)
			if err != nil || ending != enforcev1.Ending_ENDING_RECORDED {
				t.Fatalf("Complete = %s, %v", ending, err)
			}
			var req enforcev1.CompleteRequest
			body := onlyRequest(t, r, enforceclient.PathComplete, &req)
			if !proto.Equal(&req, &enforcev1.CompleteRequest{Handle: "h-9", SentArguments: []byte(`{"b":2}`), Status: success}) {
				t.Fatalf("complete %s, want no time", body)
			}
		})
	}
}

// The clock stands in for a time out of range as it does for a missing one.
// Neither time is zero here, so only the range can ask for the clock.
func TestCompleteTakesTheClocksTimeForOneNoRequestCanCarry(t *testing.T) {
	clock := executionExpiry().Add(-time.Minute)
	own := clock.Add(-time.Second)
	late := time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name           string
		res            enforceclient.Result
		started, ended time.Time
	}{
		{"a start in year 10000", enforceclient.Result{StartedAt: late, EndedAt: own}, clock, own},
		{"an end in year 10000", enforceclient.Result{StartedAt: own, EndedAt: late}, own, clock},
		{"both in year 10000", enforceclient.Result{StartedAt: late, EndedAt: late}, clock, clock},
		{"a start in year 0", enforceclient.Result{StartedAt: time.Time{}.Add(-time.Nanosecond), EndedAt: own}, clock, own},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := clockedClient(t, readings(clock), answer(enforceclient.PathComplete, 200, recorded))
			tc.res.Status = success
			ending, err := c.Complete(context.Background(), "h-9", []byte(`{"b":2}`), tc.res, nil)
			if !errors.Is(err, enforceclient.ErrBadResult) || ending != enforcev1.Ending_ENDING_RECORDED {
				t.Fatalf("Complete = %s, %v; want a recorded run and ErrBadResult", ending, err)
			}
			var req enforcev1.CompleteRequest
			body := onlyRequest(t, r, enforceclient.PathComplete, &req)
			want := &enforcev1.CompleteRequest{
				Handle: "h-9", SentArguments: []byte(`{"b":2}`), Status: unknown,
				StartedAt: timestamppb.New(tc.started), EndedAt: timestamppb.New(tc.ended),
			}
			if !proto.Equal(&req, want) {
				t.Fatalf("complete %s, want %v", body, want)
			}
		})
	}
}

// Each of the three things that went wrong is the caller's to know: what the
// tool said, what was wrong with its result and what became of the complete.
func TestAFailedCompleteKeepsTheToolsErrorAndTheBadResult(t *testing.T) {
	lost := errors.New("lost")
	good, bad := enforceclient.Result{Status: success}, enforceclient.Result{Status: success, ResultHash: "tool output"}
	for _, reply := range []struct {
		name   string
		second scripted
		want   error
		ending enforcev1.Ending
	}{
		{"refused", answer(enforceclient.PathComplete, 503, `{"code":"ERROR_CODE_UNAVAILABLE"}`), enforceclient.ErrRefused, 0},
		{"spent", answer(enforceclient.PathComplete, 409, `{"code":"ERROR_CODE_HANDLE_SPENT","ending":"ENDING_ABANDONED"}`), enforceclient.ErrRefused, enforcev1.Ending_ENDING_ABANDONED},
		{"not recorded", answer(enforceclient.PathComplete, 200, `{"ending":"ENDING_RECORD_FAILED"}`), enforceclient.ErrNotRecorded, enforcev1.Ending_ENDING_RECORD_FAILED},
		{"malformed", answer(enforceclient.PathComplete, 200, `not json`), enforceclient.ErrMalformedAnswer, 0},
	} {
		for _, tool := range []struct {
			name string
			res  enforceclient.Result
			err  error
			bad  bool
		}{
			{"an error", good, lost, false},
			{"a bad result", bad, nil, true},
			{"a bad result and an error", bad, lost, true},
		} {
			t.Run(reply.name+" after "+tool.name, func(t *testing.T) {
				c, r := scriptedClient(t, answer(enforceclient.PathAdmit, 200, execute), reply.second)
				a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
					return tool.res, tool.err
				})
				if !a.Ran || a.Ending != reply.ending || !errors.Is(err, reply.want) {
					t.Fatalf("Call = %+v, %v; want a run, ending %s and %v", a, err, reply.ending, reply.want)
				}
				if got := errors.Is(err, enforceclient.ErrBadResult); got != tool.bad {
					t.Errorf("Call = %v; says a bad result %v, want %v", err, got, tool.bad)
				}
				if got := errors.Is(err, lost); got != (tool.err != nil) {
					t.Errorf("Call = %v; carries the tool's error %v, want %v", err, got, tool.err != nil)
				}
				oneComplete(t, r, unknown, harnessNow(), harnessNow())
			})
		}
	}
}

// breaking is an error that calls itself as it is unwrapped.
type breaking func()

func (breaking) Error() string { return "breaking" }

func (b breaking) Unwrap() error {
	b()
	return nil
}

// joining is an error that joins what it returns when it is asked.
type joining func() []error

func (joining) Error() string { return "joining" }

func (j joining) Unwrap() []error { return j() }

// claiming is an error whose own methods say it is ErrNotSent, though it wraps
// nothing that is.
type claiming struct{}

func (claiming) Error() string { return "claiming" }

func (claiming) Is(target error) bool { return target == enforceclient.ErrNotSent }

// presenting is an error whose As answers with a join of ErrNotSent.
type presenting struct{}

func (presenting) Error() string { return "presenting" }

func (presenting) As(target any) bool {
	joined, ok := target.(*interface{ Unwrap() []error })
	if ok {
		*joined = joining(func() []error { return []error{enforceclient.ErrNotSent} })
	}
	return ok
}

// looped is an error that unwraps to itself.
type looped struct{}

func (looped) Error() string { return "looped" }

func (l looped) Unwrap() error { return l }

// wrap is an error around one other.
type wrap struct{ held error }

func (wrap) Error() string { return "wrap" }

func (w wrap) Unwrap() error { return w.held }

// emptyJoin is an error that joins none.
type emptyJoin struct{}

func (emptyJoin) Error() string { return "nothing joined" }

func (emptyJoin) Unwrap() []error { return nil }

// leave runs f on a goroutine of its own and says how f left it: what it
// panicked with, and whether it returned.
func leave(f func()) (panicked any, returned bool) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { panicked = recover() }()
		f()
		returned = true
	}()
	<-done
	return panicked, returned
}

// A caller that recovers must not be left with an execution nobody reported.
func TestAToolThatNeverReturnsIsCompletedUnknownOnce(t *testing.T) {
	started := executionExpiry().Add(-time.Minute)
	ended := started.Add(time.Second)
	lost := errors.New("lost")
	raise := func() error { panic(lost) } //nolint:forbidigo // the tool and the clock under test panic
	broken := func() func() time.Time {
		reads := 0
		return func() time.Time {
			if reads++; reads > 2 {
				_ = raise()
			}
			return started
		}
	}
	for _, tc := range []struct {
		name  string
		now   func() time.Time
		does  func() error
		panic any
		ended time.Time
	}{
		{"it panics", readings(started, started, ended), raise, lost, ended},
		{"it ends its goroutine", readings(started, started, ended), func() error { runtime.Goexit(); return nil }, nil, ended},
		{"it panics and so does the clock", broken(), raise, lost, started},
		{"it returns and the clock panics", broken(), func() error { return nil }, lost, started},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, r := clockedClient(t, tc.now, answer(enforceclient.PathAdmit, 200, execute),
				answer(enforceclient.PathComplete, 200, recorded), answer(enforceclient.PathComplete, 200, recorded))
			panicked, returned := leave(func() {
				_, _ = c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
					return enforceclient.Result{Status: success}, tc.does()
				})
			})
			if returned || panicked != tc.panic {
				t.Fatalf("Call returned %v, panicked with %v; want %v to go on", returned, panicked, tc.panic)
			}
			oneComplete(t, r, unknown, started, tc.ended)
		})
	}
}

// The tool ran, so whatever its error's own methods do, the run is reported
// once, in bounded time, and the error reaches the caller in the client's own.
func TestAToolErrorCannotKeepTheCallFromItsOneComplete(t *testing.T) {
	never := make(chan struct{})
	t.Cleanup(func() { close(never) })
	raise := func() { panic("the error broke") } //nolint:forbidigo // the error under test panics
	var doubled *wrap
	doubled = &wrap{held: joining(func() []error { return []error{doubled, doubled} })}
	const stuck = "an Unwrap that never returns"
	for name, toolErr := range map[string]error{
		"an Unwrap that panics":                 breaking(raise),
		"a joined Unwrap that panics":           joining(func() []error { raise(); return nil }),
		"an Unwrap that ends its goroutine":     breaking(runtime.Goexit),
		stuck:                                   breaking(func() { <-never }),
		"an error that unwraps to itself":       looped{},
		"a join that holds itself twice":        doubled,
		"an Is that says the bytes never left":  claiming{},
		"an As that says the bytes never left":  presenting{},
		"a wrapped nil":                         wrap{},
		"a nil pointer that is an error":        (*wrap)(nil),
		"an Is that says so, beside a real one": errors.Join(enforceclient.ErrNotSent, claiming{}),
	} {
		t.Run(name, func(t *testing.T) {
			r := &receiver{answers: []scripted{answer(enforceclient.PathAdmit, 200, execute), answer(enforceclient.PathComplete, 200, recorded)}, cancel: func() {}}
			// Only an error that keeps the client waiting may use up the timeout.
			timeout := time.Minute
			if name == stuck {
				timeout = 200 * time.Millisecond
			}
			c := client(t, serve(t, r), timeout)
			var a enforceclient.Answer
			var err error
			var panicked any
			var returned bool
			runs := 0
			done := make(chan struct{})
			go func() {
				defer close(done)
				panicked, returned = leave(func() {
					a, err = c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
						runs++
						return enforceclient.Result{Status: success}, toolErr
					})
				})
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatalf("Call still asks the tool's error after 5 s of a timeout of %s", timeout)
			}
			if !returned {
				t.Fatalf("Call did not return: it panicked with %v or ended its goroutine", panicked)
			}
			// Told by its type: errors.Is would ask the error itself, and == cannot
			// compare the ones that are functions.
			if !a.Ran || runs != 1 || a.Ending != enforcev1.Ending_ENDING_RECORDED || fmt.Sprintf("%T", errors.Unwrap(err)) != fmt.Sprintf("%T", toolErr) {
				t.Fatalf("Call = %+v, %T after %d runs; want one recorded run and the tool's error", a, err, runs)
			}
			oneComplete(t, r, unknown, harnessNow(), harnessNow())
		})
	}
}

// turning is an error that wraps nothing the first time it is unwrapped, and
// ErrNotSent from then on.
type turning struct{ asked bool }

func (*turning) Error() string { return "turning" }

func (e *turning) Unwrap() error {
	if !e.asked {
		e.asked = true
		return nil
	}
	return enforceclient.ErrNotSent
}

// The inner tool ran, so neither execution is aborted, whatever its error says
// by the time the outer call reads it.
func TestAnErrorThatTurnsToNotSentLeavesAnOuterCallCompleted(t *testing.T) {
	recordedAnswers := func() []scripted {
		return []scripted{answer(enforceclient.PathAdmit, 200, execute), answer(enforceclient.PathComplete, 200, recorded)}
	}
	for name, handOn := range map[string]func(error) error{
		"as it is":             func(err error) error { return err },
		"wrapped":              func(err error) error { return fmt.Errorf("outer: %w", err) },
		"joined with not sent": func(err error) error { return errors.Join(enforceclient.ErrNotSent, err) },
	} {
		t.Run(name, func(t *testing.T) {
			inner, heardInner := scriptedClient(t, recordedAnswers()...)
			outer, heardOuter := scriptedClient(t, recordedAnswers()...)
			effects, lost := 0, &turning{}
			a, err := outer.Call(context.Background(), "outer", []byte(`{"a":1}`), func(ctx context.Context, b []byte) (enforceclient.Result, error) {
				ia, ierr := inner.Call(ctx, "inner", b, func(context.Context, []byte) (enforceclient.Result, error) {
					effects++
					return enforceclient.Result{Status: success}, lost
				})
				return ia.Result, handOn(ierr)
			})
			if effects != 1 || !a.Ran || errors.Is(err, enforceclient.ErrAborted) {
				t.Errorf("%d effects, Call = %+v, %v; want one effect of a call that ran", effects, a, err)
			}
			oneComplete(t, heardInner, unknown, harnessNow(), harnessNow())
			oneComplete(t, heardOuter, unknown, harnessNow(), harnessNow())
		})
	}
}

func TestTheCallerFindsTheToolsOwnErrorInTheOneItGets(t *testing.T) {
	lost, other := errors.New("lost"), errors.New("lost")
	at := &fs.PathError{Op: "write", Path: "ledger", Err: lost}
	for name, second := range map[string]scripted{
		"recorded":     answer(enforceclient.PathComplete, 200, recorded),
		"not recorded": answer(enforceclient.PathComplete, 200, `{"ending":"ENDING_RECORD_FAILED"}`),
	} {
		for _, toolErr := range []error{lost, at, fmt.Errorf("saving: %w", at), errors.Join(io.EOF, lost)} {
			t.Run(fmt.Sprintf("%s after a %T", name, toolErr), func(t *testing.T) {
				c, _ := scriptedClient(t, answer(enforceclient.PathAdmit, 200, execute), second)
				_, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
					return enforceclient.Result{Status: success}, toolErr
				})
				if !errors.Is(err, lost) || !errors.Is(err, toolErr) || errors.Is(err, other) {
					t.Errorf("Call = %v; want errors.Is to find the tool's error in it and no other", err)
				}
				var found, want *fs.PathError
				if errors.As(err, &found) != errors.As(toolErr, &want) || found != want {
					t.Errorf("errors.As found %v in what Call returned, %v in the tool's error", found, want)
				}
				if !strings.HasPrefix(err.Error(), toolErr.Error()) {
					t.Errorf("Call says %q, the tool said %q", err, toolErr)
				}
			})
		}
	}
}

// Past the bound the client cannot tell, so it does not say the tool never ran.
func TestNotSentIsLookedForInAtMost1024Errors(t *testing.T) {
	wrapped := func(n int) error {
		var err error = enforceclient.ErrNotSent
		for range n {
			err = wrap{err}
		}
		return err
	}
	joined := func(n int) error {
		return errors.Join(slices.Repeat([]error{enforceclient.ErrNotSent}, n)...)
	}
	for _, tc := range []struct {
		name   string
		err    error
		aborts bool
	}{
		{"1023 wraps", wrapped(1023), true},
		{"1024 wraps", wrapped(1024), false},
		{"1023 joined", joined(1023), true},
		{"1024 joined", joined(1024), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := answer(enforceclient.PathComplete, 200, recorded)
			if tc.aborts {
				second = answer(enforceclient.PathAbort, 200, recorded)
			}
			c, r := scriptedClient(t, answer(enforceclient.PathAdmit, 200, execute), second)
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
				return enforceclient.Result{Status: success}, tc.err
			})
			if errors.Is(err, enforceclient.ErrAborted) != tc.aborts || a.Ran == tc.aborts {
				t.Fatalf("Call = %+v, %v; want an abort %v", a, err, tc.aborts)
			}
			if tc.aborts {
				oneUnsentAbort(t, r)
				return
			}
			oneComplete(t, r, unknown, harnessNow(), harnessNow())
		})
	}
}

// An error that says the bytes never left, joined with one that says something
// else, says neither.
func TestOnlyAnErrorThatSaysNothingElseIsNotSent(t *testing.T) {
	lost := errors.New("lost")
	for _, tc := range []struct {
		name   string
		err    error
		aborts bool
	}{
		{"wrapped twice", fmt.Errorf("a: %w", fmt.Errorf("b: %w", enforceclient.ErrNotSent)), true},
		{"joined alone", errors.Join(nil, enforceclient.ErrNotSent), true},
		{"joined with its like", errors.Join(enforceclient.ErrNotSent, fmt.Errorf("again: %w", enforceclient.ErrNotSent)), true},
		{"said after a wait within the timeout", joining(func() []error {
			time.Sleep(100 * time.Millisecond)
			return []error{enforceclient.ErrNotSent}
		}), true},
		{"joined before another", errors.Join(enforceclient.ErrNotSent, lost), false},
		{"joined after another", errors.Join(lost, enforceclient.ErrNotSent), false},
		{"joined below a wrap", fmt.Errorf("both: %w", errors.Join(enforceclient.ErrNotSent, lost)), false},
		{"wrapped beside another", fmt.Errorf("%w: %w", enforceclient.ErrNotSent, lost), false},
		{"a join of none", emptyJoin{}, false},
		{"a join of none beside it", errors.Join(enforceclient.ErrNotSent, emptyJoin{}), false},
		{"a join within a join", errors.Join(enforceclient.ErrNotSent, errors.Join(enforceclient.ErrNotSent, lost)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			second := answer(enforceclient.PathComplete, 200, recorded)
			if tc.aborts {
				second = answer(enforceclient.PathAbort, 200, recorded)
			}
			c, r := scriptedClient(t, answer(enforceclient.PathAdmit, 200, execute), second)
			a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), func(context.Context, []byte) (enforceclient.Result, error) {
				return enforceclient.Result{Status: success}, tc.err
			})
			if errors.Is(err, enforceclient.ErrAborted) != tc.aborts || a.Ran == tc.aborts || !tc.aborts && !errors.Is(err, tc.err) {
				t.Fatalf("Call = %+v, %v; want an abort %v", a, err, tc.aborts)
			}
			if tc.aborts {
				oneUnsentAbort(t, r)
				return
			}
			oneComplete(t, r, unknown, harnessNow(), harnessNow())
		})
	}
}

// Go compares two readings that both carry a monotonic one by it alone, so a
// system clock set back between them would not show.
func TestTheClientsReadingsCarryNoMonotonicClock(t *testing.T) {
	far := strings.Replace(execute, "2026-10-11T12:05:00Z", "9999-12-31T23:59:59Z", 1)
	c, _ := clockedClient(t, nil, answer(enforceclient.PathAdmit, 200, far), answer(enforceclient.PathComplete, 200, recorded))
	a, err := c.Call(context.Background(), "t", []byte(`{"a":1}`), succeed)
	if err != nil || !a.Ran {
		t.Fatalf("Call = %+v, %v", a, err)
	}
	for _, at := range []time.Time{a.Result.StartedAt, a.Result.EndedAt} {
		if at.IsZero() || strings.Contains(at.String(), " m=") {
			t.Fatalf("a reading is %s, want wall time alone", at)
		}
	}
}
