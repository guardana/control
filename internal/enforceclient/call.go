package enforceclient

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

// Result is what the tool reports of one run. A Status that is UNSPECIFIED,
// or a number the contract does not declare, is completed as UNKNOWN; a
// zero StartedAt or EndedAt is taken from the client's clock. ResultHash is
// empty or "sha256:" and 64 lower-case hex digits, SideEffectConfirmation at
// most 1024 bytes of valid UTF-8, and a time in years 1 to 9999. Any other
// value cannot be reported, so the run is completed UNKNOWN without the hash
// or the confirmation, at the client's time in place of one out of range,
// and ErrBadResult is returned.
type Result struct {
	Status                 enforcev1.CompletionStatus
	StartedAt              time.Time
	EndedAt                time.Time
	ResultHash             string
	SideEffectConfirmation string
}

// Exec runs the tool with exactly the authorized bytes. It returns
// ErrNotSent, possibly wrapped, only when it knows the bytes never left; any
// other error, alone or joined with ErrNotSent, means it cannot tell. The
// client looks for ErrNotSent through Unwrap alone, in at most 1024 errors and
// for at most Config.Timeout; an error whose Unwrap panics or outlasts that
// cannot tell either. An Unwrap that never returns keeps one goroutine.
type Exec func(ctx context.Context, authorized []byte) (Result, error)

// Answer is what one Call learned.
type Answer struct {
	// Outcome is the admit outcome as this client read it: anything but
	// EXECUTE or PENDING reads as BLOCK.
	Outcome  enforcev1.Outcome
	Decision *controlv1.Decision
	// Pending is set with OUTCOME_PENDING.
	Pending *enforcev1.Pending
	// Ran says the tool was run, so an effect may have happened.
	Ran bool
	// Result is what exec returned, with the times the complete reported.
	Result Result
	// Ending is how the receiver said the execution ended, from a complete
	// or abort answer or from a HANDLE_SPENT refusal.
	Ending enforcev1.Ending
}

// Call admits tool with args and, only on an EXECUTE answer it can read in
// full, runs exec with exactly the authorized bytes and reports the run with
// one complete. It aborts instead when the execution carries an obligation,
// carries no authorized bytes, has expired, or ctx ended before the answer
// was read. The expiry is read again directly before exec. Call never sends
// an admit, a complete or an abort twice. When exec panics or ends its
// goroutine, Call completes the run as UNKNOWN on the way out.
//
// The error is nil only when exec ran, returned no error and a Result that
// could be reported, and the receiver answered ENDING_RECORDED. Answer.Ran
// says whether an effect may have happened whatever the error: errors.Is and
// errors.As find the error exec returned in the one handed back, and its own
// methods can claim anything. An exec that returns what a Call of its own gave
// it, wrapped or not, never has its execution aborted for that call's error.
func (c *Client) Call(ctx context.Context, tool string, args []byte, exec Exec) (Answer, error) {
	ans, adm, cause, err := c.Admit(ctx, tool, args, "", CarryAuthorized)
	if cause != enforcev1.AbortCause_ABORT_CAUSE_UNSPECIFIED {
		return c.abort(ctx, ans, adm, cause)
	}
	if err != nil {
		return ans, err
	}
	return c.run(ctx, ans, adm, exec)
}

// run hands exec its own copy of the authorized bytes, so nothing exec does
// to them changes what complete reports as sent.
func (c *Client) run(ctx context.Context, ans Answer, adm Admission, exec Exec) (Answer, error) {
	authorized := slices.Clone(adm.Authorized)
	started := c.now()
	if !adm.mayStart(started) {
		return c.abort(ctx, ans, adm, enforcev1.AbortCause_ABORT_CAUSE_NOT_SENT)
	}
	returned := false
	defer func() {
		if !returned {
			c.completeUnreturned(ctx, adm, started)
		}
	}()
	res, err := exec(ctx, authorized)
	ended := c.endOf(started)
	returned = true
	if c.notSent(err) {
		return c.abort(ctx, ans, adm, enforcev1.AbortCause_ABORT_CAUSE_NOT_SENT)
	}
	res, ending, cerr := c.report(ctx, adm.Handle, adm.Authorized, res, started, ended, err)
	ans.Ran, ans.Result, ans.Ending = true, res, ending
	if err != nil {
		err = &ranError{tool: err}
	}
	if cerr != nil {
		return ans, errors.Join(err, cerr)
	}
	return ans, err
}

// completeUnreturned sends the one complete of a tool that was entered and is
// leaving by a panic or runtime.Goexit, which goes on after it. The nested
// defer sends it even when the clock panics.
func (c *Client) completeUnreturned(ctx context.Context, adm Admission, started time.Time) {
	ended := started
	defer func() {
		// No return is left to carry an error; the receiver's sweep closes an
		// execution whose complete did not land.
		_, _, _ = c.report(ctx, adm.Handle, adm.Authorized, Result{}, started, ended, nil)
	}()
	ended = c.endOf(started)
}

// endOf is the clock's time, or started when the clock reads none.
func (c *Client) endOf(started time.Time) time.Time {
	if now := c.now(); sendable(now) {
		return now
	}
	return started
}

// abort sends the one abort. The receiver forgets an execution at its expiry
// and records it abandoned, so an unknown handle is then how it ended and no
// refusal of the abort.
func (c *Client) abort(ctx context.Context, ans Answer, adm Admission, cause enforcev1.AbortCause) (Answer, error) {
	ending, err := c.Abort(ctx, adm.Handle, cause)
	ans.Ending = ending
	aborted := fmt.Errorf("%w: %s", ErrAborted, cause)
	r, refused := refusal(err)
	switch {
	case err == nil:
		return ans, aborted
	case refused && r.Code == enforcev1.ErrorCode_ERROR_CODE_HANDLE_UNKNOWN && adm.expired(c.now()):
		return ans, fmt.Errorf("%w: the execution had expired", aborted)
	}
	return ans, errors.Join(aborted, err)
}
