package enforceclient

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	"github.com/guardana/control/pkg/contract"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// Carry is what a caller can send in place of the bytes it proposed.
type Carry int

const (
	// CarryExactOnly can send only the proposed bytes: an EXECUTE whose
	// authorized bytes differ from them is owed an abort with
	// ABORT_CAUSE_ARGUMENTS_DIFFER. Any value but CarryAuthorized reads as
	// this one.
	CarryExactOnly Carry = iota
	// CarryAuthorized sends whatever bytes the EXECUTE authorized.
	CarryAuthorized
)

// Admission is an execution the receiver opened. Authorized is set only
// when Admit returned no error; with ErrAbortOwed only Handle and ExpiresAt
// are.
type Admission struct {
	Handle     string
	Authorized []byte
	// ExpiresAt is the first instant the receiver no longer knows Handle at:
	// the tool starts before it or not at all.
	ExpiresAt time.Time
	// readAt is the clock's reading as the answer was read.
	readAt time.Time
}

// expired reports whether the receiver has given a up. It compares as the
// receiver does, so the expiry itself is already too late.
func (a Admission) expired(now time.Time) bool { return !now.Before(a.ExpiresAt) }

// mayStart reports whether a tool may start under a at now. A clock that went
// back since the answer was read no longer says how much of the execution's
// lifetime has passed, so it gives no leave to start.
func (a Admission) mayStart(now time.Time) bool {
	return sendable(now) && !now.Before(a.readAt) && !a.expired(now)
}

// sendable reports whether t is a time a request can carry. The zero time is
// what a clock with no reading returns.
func sendable(t time.Time) bool { return !t.IsZero() && timestamppb.New(t).IsValid() }

// Admit sends one admit for tool with args, and key as its request key when
// key is not empty. It never sends a complete or an abort.
//
// The error is nil only when the caller may run the tool with exactly
// adm.Authorized and must then report the run with one Complete on
// adm.Handle. Admit held adm.ExpiresAt to the clock as it read the answer; a
// caller that starts the tool later holds it again. An error wrapping
// ErrAbortOwed comes with the cause the caller must send in one Abort on
// adm.Handle; with any other error the client acts on no execution, the
// receiver's sweep closes one it opened, and the cause is UNSPECIFIED.
func (c *Client) Admit(ctx context.Context, tool string, args []byte, key string, carry Carry) (Answer, Admission, enforcev1.AbortCause, error) {
	const none = enforcev1.AbortCause_ABORT_CAUSE_UNSPECIFIED
	ans := Answer{Outcome: enforcev1.Outcome_OUTCOME_BLOCK}
	if err := ctx.Err(); err != nil {
		return ans, Admission{}, none, err
	}
	resp := &enforcev1.AdmitResponse{}
	if err := c.post(ctx, PathAdmit, &enforcev1.AdmitRequest{Tool: tool, Arguments: args, RequestKey: key}, resp); err != nil {
		return ans, Admission{}, none, err
	}
	ans.Decision = resp.GetDecision()
	switch resp.GetOutcome() {
	case enforcev1.Outcome_OUTCOME_EXECUTE:
	case enforcev1.Outcome_OUTCOME_PENDING:
		ans.Outcome, ans.Pending = enforcev1.Outcome_OUTCOME_PENDING, resp.GetPending()
		return ans, Admission{}, none, ErrPending
	default:
		return ans, Admission{}, none, ErrBlocked
	}
	if ans.Decision == nil {
		return ans, Admission{}, none, fmt.Errorf("%w: an EXECUTE answer with no decision", ErrMalformedAnswer)
	}
	ex := resp.GetExecution()
	if ex.GetHandle() == "" {
		return ans, Admission{}, none, fmt.Errorf("%w: an EXECUTE answer with no handle", ErrMalformedAnswer)
	}
	if !ex.GetExpiresAt().IsValid() {
		return ans, Admission{}, none, fmt.Errorf("%w: an EXECUTE answer with no expiry", ErrMalformedAnswer)
	}
	ans.Outcome = enforcev1.Outcome_OUTCOME_EXECUTE
	adm := Admission{Handle: ex.GetHandle(), ExpiresAt: ex.GetExpiresAt().AsTime()}
	adm.readAt = c.now()
	if cause := owed(ctx, ex, args, carry, adm.mayStart(adm.readAt)); cause != none {
		return ans, adm, cause, fmt.Errorf("%w: %s", ErrAbortOwed, cause)
	}
	adm.Authorized = ex.GetAuthorizedArguments()
	return ans, adm, none, nil
}

// owed is the cause of the abort an execution needs instead of a run, or
// UNSPECIFIED when the tool may run.
func owed(ctx context.Context, ex *enforcev1.Execution, args []byte, carry Carry, mayStart bool) enforcev1.AbortCause {
	authorized := ex.GetAuthorizedArguments()
	switch {
	case len(ex.GetObligations()) > 0:
		return enforcev1.AbortCause_ABORT_CAUSE_OBLIGATION
	case len(authorized) == 0,
		carry != CarryAuthorized && !bytes.Equal(authorized, args):
		return enforcev1.AbortCause_ABORT_CAUSE_ARGUMENTS_DIFFER
	case ctx.Err() != nil, !mayStart:
		return enforcev1.AbortCause_ABORT_CAUSE_NOT_SENT
	}
	return enforcev1.AbortCause_ABORT_CAUSE_UNSPECIFIED
}

// Complete sends one complete for handle, reporting sent as the bytes that
// left and r's status as completionStatus reads it with toolErr. A zero
// StartedAt or EndedAt is taken from the client's clock, and left out when
// that reads none. An r that cannot be reported, as Result says, is completed
// UNKNOWN with neither the hash nor the confirmation, and the error includes
// ErrBadResult.
//
// The error is nil only when r could be reported and the receiver answered
// ENDING_RECORDED; it never includes toolErr.
func (c *Client) Complete(ctx context.Context, handle string, sent []byte, r Result, toolErr error) (enforcev1.Ending, error) {
	var now time.Time
	if !sendable(r.StartedAt) || !sendable(r.EndedAt) {
		now = c.now()
	}
	_, ending, err := c.report(ctx, handle, sent, r, now, now, toolErr)
	return ending, err
}

// report sends the complete, with started and ended in place of a time r does
// not give or no request can carry, and returns r with the times it sent.
func (c *Client) report(ctx context.Context, handle string, sent []byte, r Result, started, ended time.Time, toolErr error) (Result, enforcev1.Ending, error) {
	req := &enforcev1.CompleteRequest{Handle: handle, SentArguments: sent, Status: enforcev1.CompletionStatus_COMPLETION_STATUS_UNKNOWN}
	var bad error = ErrBadResult
	if reportable(r) {
		bad = nil
		req.Status = completionStatus(r.Status, toolErr)
		req.ResultHash, req.SideEffectConfirmation = r.ResultHash, r.SideEffectConfirmation
	}
	if !sendable(r.StartedAt) {
		r.StartedAt = started
	}
	if !sendable(r.EndedAt) {
		r.EndedAt = ended
	}
	req.StartedAt, req.EndedAt = timestamp(r.StartedAt), timestamp(r.EndedAt)
	resp := &enforcev1.CompleteResponse{}
	if err := c.post(ctx, PathComplete, req, resp); err != nil {
		return r, refusedEnding(err), errors.Join(bad, err)
	}
	if resp.GetEnding() != enforcev1.Ending_ENDING_RECORDED {
		return r, resp.GetEnding(), errors.Join(bad, fmt.Errorf("%w: %s", ErrNotRecorded, resp.GetEnding()))
	}
	return r, resp.GetEnding(), bad
}

// timestamp is t as a request carries it, or nothing when none can.
func timestamp(t time.Time) *timestamppb.Timestamp {
	if !sendable(t) {
		return nil
	}
	return timestamppb.New(t)
}

// reportable reports whether a complete can carry what r says and the receiver
// takes it.
func reportable(r Result) bool {
	return resultHash(r.ResultHash) &&
		len(r.SideEffectConfirmation) <= contract.MaxStringBytes && utf8.ValidString(r.SideEffectConfirmation) &&
		(r.StartedAt.IsZero() || sendable(r.StartedAt)) && (r.EndedAt.IsZero() || sendable(r.EndedAt))
}

// resultHash reports whether h is no hash, or "sha256:" and 64 lower-case
// hex digits: the one form the receiver takes.
func resultHash(h string) bool {
	if h == "" {
		return true
	}
	digits, ok := strings.CutPrefix(h, "sha256:")
	if !ok || len(digits) != sha256.Size*2 {
		return false
	}
	for i := range len(digits) {
		if c := digits[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// Abort sends one abort for handle with cause, and returns the ending the
// receiver answered or its refusal carried.
func (c *Client) Abort(ctx context.Context, handle string, cause enforcev1.AbortCause) (enforcev1.Ending, error) {
	resp := &enforcev1.AbortResponse{}
	if err := c.post(ctx, PathAbort, &enforcev1.AbortRequest{Handle: handle, Cause: cause}, resp); err != nil {
		return refusedEnding(err), err
	}
	return resp.GetEnding(), nil
}

func refusedEnding(err error) enforcev1.Ending {
	if r, ok := refusal(err); ok {
		return r.Ending
	}
	return enforcev1.Ending_ENDING_UNSPECIFIED
}

// completionStatus is what a complete reports. An exec that returned an
// error could not tell whether the effect happened, so only TIMEOUT or
// UNKNOWN goes with one; a status this contract does not declare is UNKNOWN.
func completionStatus(s enforcev1.CompletionStatus, err error) enforcev1.CompletionStatus {
	if err != nil {
		if s == enforcev1.CompletionStatus_COMPLETION_STATUS_TIMEOUT {
			return s
		}
		return enforcev1.CompletionStatus_COMPLETION_STATUS_UNKNOWN
	}
	switch s {
	case enforcev1.CompletionStatus_COMPLETION_STATUS_SUCCESS,
		enforcev1.CompletionStatus_COMPLETION_STATUS_FAILURE,
		enforcev1.CompletionStatus_COMPLETION_STATUS_TIMEOUT,
		enforcev1.CompletionStatus_COMPLETION_STATUS_CANCELLED,
		enforcev1.CompletionStatus_COMPLETION_STATUS_UNKNOWN:
		return s
	}
	return enforcev1.CompletionStatus_COMPLETION_STATUS_UNKNOWN
}
