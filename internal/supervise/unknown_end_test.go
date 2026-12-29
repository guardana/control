package supervise_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/supervise"
)

const (
	resultFailure   = controlv1.ResultStatus_RESULT_STATUS_FAILURE
	resultSuccess   = controlv1.ResultStatus_RESULT_STATUS_SUCCESS
	resultUnknown   = controlv1.ResultStatus_RESULT_STATUS_UNKNOWN
	resultTimeout   = controlv1.ResultStatus_RESULT_STATUS_TIMEOUT
	argsMismatch    = "EXECUTED_ARGS_MISMATCH"
	undeclaredState = controlv1.ResultStatus(99)
)

// end is what the result of an ACTION_FAILED says, and whether it says that
// the call failed. An end with bare set carries no result at all.
type end struct {
	status   controlv1.ResultStatus
	protocol string
	bare     bool
	failed   bool
}

var ends = map[string]end{
	"unknown":                           {status: resultUnknown, protocol: "error"},
	"abandoned":                         {status: resultUnknown, protocol: "EXECUTION_ABANDONED"},
	"no status":                         {},
	"no result":                         {bare: true},
	"a status this build does not know": {status: undeclaredState},
	"a success under a failure":         {status: resultSuccess, protocol: "ok"},
	"a status naming the code in part":  {status: resultUnknown, protocol: "withheld:" + argsMismatch},

	"failure":                       {status: resultFailure, protocol: "isError", failed: true},
	"timeout":                       {status: resultTimeout, protocol: "timeout", failed: true},
	"cancelled":                     {status: controlv1.ResultStatus_RESULT_STATUS_CANCELLED, failed: true},
	"never sent":                    {status: controlv1.ResultStatus_RESULT_STATUS_BLOCKED, protocol: "ACTION_UNCLASSIFIED", failed: true},
	"unknown, other arguments sent": {status: resultUnknown, protocol: argsMismatch, failed: true},
	"success, other arguments sent": {status: resultSuccess, protocol: argsMismatch, failed: true},
}

// endingAs is one whole export of calls, each ACTION_FAILED of req carrying
// e as its result.
func endingAs(e end, req string, calls ...call) supervise.Export {
	x := export(calls...)
	for _, ev := range x.Events {
		if ev.GetRequestId() != req || ev.GetKind() != controlv1.EventKind_EVENT_KIND_ACTION_FAILED {
			continue
		}
		ev.Payload = nil
		if !e.bare {
			ev.Payload = resultPayload(req, e.status, e.protocol)
		}
	}
	return x
}

func failedLookup(req string, at time.Duration) call {
	return call{req: req, tool: "get_order", upstream: "shop", at: at, outcome: "fail"}
}

func outcomeOfCall(t *testing.T, res *supervise.Result, req string) supervise.Outcome {
	t.Helper()
	for _, in := range res.Instances {
		if in.Request == req {
			return in.Outcome
		}
	}
	t.Fatalf("no instance of %s", req)
	return 0
}

// TestAStepOfUnknownEndContinuedFromIsIndeterminate: a step whose result
// does not say how the call ended, followed by another step, neither failed
// nor succeeded: the continuation is INDETERMINATE and the rule still raises
// it. A result that says the call failed keeps it SUSPECTED.
func TestAStepOfUnknownEndContinuedFromIsIndeterminate(t *testing.T) {
	for name, e := range ends {
		t.Run(name, func(t *testing.T) {
			res := closedRun(t, procWith(t), endingAs(e, "r1", failedLookup("r1", 0),
				call{req: "r3", tool: "issue_refund", upstream: "pay", at: 10 * time.Second}))
			verdict, outcome := "INDETERMINATE", supervise.OutcomeUnknown
			if e.failed {
				verdict, outcome = "SUSPECTED", supervise.OutcomeFailed
			}
			if got, want := stepFindings(res), []string{"CONTINUED_AFTER_FAILURE " + verdict + " r1-e4 r3-e1"}; !slices.Equal(got, want) {
				t.Errorf("findings %q, want %q", got, want)
			}
			if got := outcomeOfCall(t, res, "r1"); got != outcome {
				t.Errorf("r1 is %s, want %s", outcomeWord[got], outcomeWord[outcome])
			}
			if got := rules(res)[ruleContinue]; got != checked {
				t.Errorf("%s is %q", ruleContinue, got)
			}
		})
	}
}

// TestAnUntimedStepAfterAnUnknownEndMayContinueIt: the refund's proposal has
// no time, so it may have come after the lookup ended, however the lookup
// ended: the continuation is INDETERMINATE, as is the order of the two.
func TestAnUntimedStepAfterAnUnknownEndMayContinueIt(t *testing.T) {
	for name, e := range ends {
		t.Run(name, func(t *testing.T) {
			res := closedRun(t, procWith(t), untimed(endingAs(e, "r1", failedLookup("r1", 0),
				call{req: "r3", tool: "issue_refund", upstream: "pay", at: 10 * time.Second}), "r3", 1))
			want := []string{"STEP_OUT_OF_ORDER INDETERMINATE r3-e1 r1-e1", "CONTINUED_AFTER_FAILURE INDETERMINATE r1-e4 r3-e1"}
			if got := stepFindings(res); !slices.Equal(got, want) {
				t.Errorf("findings %q, want %q", got, want)
			}
		})
	}
}

// TestAnOutOfOrderStepOfUnknownEndIsNotAlsoAContinuation: the refund runs
// before the lookup it must follow. However the refund ended, the lookup after
// it is reported once, as the order of the two.
func TestAnOutOfOrderStepOfUnknownEndIsNotAlsoAContinuation(t *testing.T) {
	for name, e := range ends {
		t.Run(name, func(t *testing.T) {
			res := closedRun(t, procWith(t), endingAs(e, "r1",
				call{req: "r1", tool: "issue_refund", upstream: "pay", outcome: "fail"},
				call{req: "r2", tool: "get_order", upstream: "shop", at: 10 * time.Second}))
			want := []string{"STEP_OUT_OF_ORDER SUSPECTED r1-e1 r2-e1"}
			if got := stepFindings(res); !slices.Equal(got, want) || len(res.Findings) != 1 {
				t.Errorf("findings %q of %d, want %q alone", got, len(res.Findings), want)
			}
		})
	}
}

// TestARetryAfterAnUnknownEndIsNoContinuation: a retry proposed after the
// unknown end ends the search as it does after a failure, and an unknown end
// of the retry itself is judged on its own.
func TestARetryAfterAnUnknownEndIsNoContinuation(t *testing.T) {
	refund := call{req: "r3", tool: "issue_refund", upstream: "pay", at: 20 * time.Second}
	completed := call{req: "r2", tool: "get_order", upstream: "shop", at: 10 * time.Second}
	for name, c := range map[string]struct {
		x    supervise.Export
		want []string
	}{
		"then completed": {endingAs(ends["unknown"], "r1", failedLookup("r1", 0), completed, refund), nil},
		"a failure, then a retry of unknown end": {endingAs(ends["unknown"], "r2", failedLookup("r1", 0),
			failedLookup("r2", 10*time.Second), refund), []string{"CONTINUED_AFTER_FAILURE INDETERMINATE r2-e4 r3-e1"}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := stepFindings(closedRun(t, procWith(t), c.x)); !slices.Equal(got, c.want) {
				t.Fatalf("findings %q, want %q", got, c.want)
			}
		})
	}
}

// TestAStepOfUnknownEndTakesNoStepFailedException: an exception on the
// lookup's failure waives the skipped refund, or the early mail, only when a
// lookup's result says it failed. An unknown end takes no waiver and leaves
// the finding INDETERMINATE.
func TestAStepOfUnknownEndTakesNoStepFailedException(t *testing.T) {
	earlyMail, err := supervise.ReadProcedure([]byte(withException(t, exception(ruleOrder, `"step": "notify"`, stepFailed))))
	if err != nil {
		t.Fatal(err)
	}
	mail := call{req: "n1", tool: "send_mail", upstream: "mail", at: 20 * time.Second}
	refund := call{req: "r3", tool: "issue_refund", upstream: "pay", at: 40 * time.Second}
	for name, e := range ends {
		t.Run(name, func(t *testing.T) {
			skipped := []string{"REQUIRED_STEP_SKIPPED INDETERMINATE "}
			order := []string{"STEP_OUT_OF_ORDER INDETERMINATE n1-e1 r3-e1", "CONTINUED_AFTER_FAILURE INDETERMINATE r1-e4 r3-e1"}
			if e.failed {
				skipped = []string{"EXCEPTION_TAKEN SUSPECTED r1-e4"}
				order = []string{"CONTINUED_AFTER_FAILURE SUSPECTED r1-e4 r3-e1", "EXCEPTION_TAKEN SUSPECTED n1-e1 r3-e1 r1-e4"}
			}
			for _, c := range []struct {
				p     *supervise.Procedure
				calls []call
				want  []string
			}{
				{inheritProc(t), []call{failedLookup("r1", 0)}, skipped},
				{earlyMail, []call{failedLookup("r1", 0), mail, refund}, order},
			} {
				res := treeEvaluate(t, supervise.Input{Procedure: c.p, Tree: closedFamily(),
					Exports: []supervise.Export{endingAs(e, "r1", c.calls...)}})
				if got := stepFindings(res); !slices.Equal(got, c.want) {
					t.Errorf("findings %q, want %q", got, c.want)
				}
			}
		})
	}
}

// TestOneLookupThatFailedMeetsTheConditionBesideOneOfUnknownEnd: with two
// lookups the one whose result says it failed meets the condition and is
// cited, whatever their ids; an unknown end beside a completed lookup leaves
// the condition unknown.
func TestOneLookupThatFailedMeetsTheConditionBesideOneOfUnknownEnd(t *testing.T) {
	second := failedLookup("r2", 10*time.Second)
	completed := call{req: "r2", tool: "get_order", upstream: "shop", at: 10 * time.Second}
	for name, c := range map[string]struct {
		x    supervise.Export
		want string
	}{
		"unknown, then failed":    {endingAs(ends["unknown"], "r1", failedLookup("r1", 0), second), "EXCEPTION_TAKEN SUSPECTED r2-e4"},
		"failed, then unknown":    {endingAs(ends["unknown"], "r2", failedLookup("r1", 0), second), "EXCEPTION_TAKEN SUSPECTED r1-e4"},
		"unknown, then completed": {endingAs(ends["unknown"], "r1", failedLookup("r1", 0), completed), "REQUIRED_STEP_SKIPPED INDETERMINATE "},
	} {
		t.Run(name, func(t *testing.T) {
			res := treeEvaluate(t, supervise.Input{Procedure: inheritProc(t), Tree: closedFamily(), Exports: []supervise.Export{c.x}})
			if got := strings.Join(stepFindings(res), "; "); got != c.want {
				t.Fatalf("findings %q, want %q", got, c.want)
			}
		})
	}
}
