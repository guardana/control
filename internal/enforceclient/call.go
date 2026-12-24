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
// empty or "sha256:" and 64 lower-case hex digits; any other value cannot be
// reported, so the run is completed UNKNOWN without the hash or the
// confirmation, and ErrBadResult is returned.
type Result struct {
	Status                 enforcev1.CompletionStatus
	StartedAt              time.Time
	EndedAt                time.Time
	ResultHash             string
	SideEffectConfirmation string
}

// Exec runs the tool with exactly the authorized bytes. It returns
// ErrNotSent, possibly wrapped, only when it knows the bytes never left; any
// other error means it cannot tell.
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
	Ran    bool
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
// an admit, a complete or an abort twice.
//
// The error is nil only when exec ran, returned no error and a Result that
// could be reported, and the receiver answered ENDING_RECORDED. Answer.Ran says whether an effect may have
// happened whatever the error.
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
	res, err := exec(ctx, authorized)
	ended := c.now()
	if errors.Is(err, ErrNotSent) {
		return c.abort(ctx, ans, adm, enforcev1.AbortCause_ABORT_CAUSE_NOT_SENT)
	}
	if res.StartedAt.IsZero() {
		res.StartedAt = started
	}
	if res.EndedAt.IsZero() {
		res.EndedAt = ended
	}
	ans.Ran, ans.Result = true, res
	ending, cerr := c.Complete(ctx, adm.Handle, adm.Authorized, res, err)
	ans.Ending = ending
	if cerr != nil {
		return ans, errors.Join(err, cerr)
	}
	return ans, err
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
