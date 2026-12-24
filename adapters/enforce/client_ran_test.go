package enforce_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/enforceclient"
)

// ranOnce fails t unless the one execution was closed by the client's own
// complete, and returns what the trail says of it.
func (r *rig) ranOnce(t *testing.T) *controlv1.ActionResult {
	t.Helper()
	if n := r.runs.asked.Load(); n != 2 {
		t.Fatalf("%d requests, want the admit and one complete", n)
	}
	if s := r.a.Stats(); s.Completed != 1 || s.Aborted != 0 || s.Open != 0 {
		t.Fatalf("stats %+v, want one completed execution", s)
	}
	return r.closing(t).GetResult()
}

// The client sends what the receiver takes and nothing it refuses: a refused
// complete would leave a tool that ran to the sweep, as abandoned.
func TestTheReceiverRecordsEveryResultTheClientReports(t *testing.T) {
	atBound := strings.Repeat("\u017c", 512)
	for _, tc := range []struct {
		name string
		res  enforceclient.Result
		bad  bool
	}{
		{"a confirmation of 1024 bytes", enforceclient.Result{SideEffectConfirmation: atBound}, false},
		{"a confirmation of 1025 bytes", enforceclient.Result{SideEffectConfirmation: atBound + "x"}, true},
		{"a confirmation that is not UTF-8", enforceclient.Result{SideEffectConfirmation: "\xff"}, true},
		{"an end in year 10000", enforceclient.Result{EndedAt: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, defaults())
			tc.res.Status = enforcev1.CompletionStatus_COMPLETION_STATUS_SUCCESS
			ans, err := r.client(t, runA).Call(t.Context(), "refund", []byte(refund), func(context.Context, []byte) (enforceclient.Result, error) { return tc.res, nil })
			if !ans.Ran || ans.Ending != recorded || errors.Is(err, enforceclient.ErrBadResult) != tc.bad || !tc.bad && err != nil {
				t.Fatalf("ran %v, ending %s, %v; want a recorded run, a bad result %v", ans.Ran, ans.Ending, err, tc.bad)
			}
			status, confirmation := controlv1.ResultStatus_RESULT_STATUS_SUCCESS, tc.res.SideEffectConfirmation
			if tc.bad {
				status, confirmation = controlv1.ResultStatus_RESULT_STATUS_UNKNOWN, ""
			}
			if res := r.ranOnce(t); res.GetStatus() != status || res.GetSideEffectConfirmation() != confirmation {
				t.Fatalf("recorded %v", res)
			}
		})
	}
}

func TestTheReceiverRecordsAToolThatPanicked(t *testing.T) {
	r := newRig(t, defaults())
	c := r.client(t, runB)
	lost := errors.New("lost")
	var panicked any
	func() {
		defer func() { panicked = recover() }()
		_, _ = c.Call(t.Context(), "refund", []byte(refund), func(context.Context, []byte) (enforceclient.Result, error) {
			panic(lost) //nolint:forbidigo // the tool under test panics
		})
	}()
	if err, _ := panicked.(error); !errors.Is(err, lost) {
		t.Fatalf("recovered %v, want the tool's own panic", panicked)
	}
	if res := r.ranOnce(t); res.GetStatus() != controlv1.ResultStatus_RESULT_STATUS_UNKNOWN {
		t.Fatalf("recorded %v, want an unknown result", res)
	}
}
