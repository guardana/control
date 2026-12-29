package notifier

import (
	"errors"

	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/internal/noticepost"
)

// The exit statuses of a notifier program.
const (
	// ExitTaken: the service took the message.
	ExitTaken = 0
	// ExitNotKnownTaken: it was tried and is not known to be taken.
	ExitNotKnownTaken = 1
	// ExitNothingSent: a setting, a credential file or the notice was
	// refused before anything was sent.
	ExitNothingSent = 2
)

// Refusal is a reason nothing was sent. Refusals are constants, so no other
// code in the binary can reassign one and turn it into a pass.
type Refusal string

// Error returns the refusal's text.
func (r Refusal) Error() string { return string(r) }

// Failure is a reason a message that was tried is not known to be taken, a
// constant as a Refusal is.
type Failure string

// Error returns the failure's text.
func (f Failure) Error() string { return string(f) }

const (
	// ErrSource is a notice of a source this package has no words for.
	ErrSource Refusal = "the notice's source is not known"
	// ErrURL is a URL this package does not post to.
	ErrURL Refusal = "the URL is refused"
	// ErrNoDeadline is a post nothing would end.
	ErrNoDeadline Refusal = "the post has no time limit"

	// ErrTransport is a post that got no answer.
	ErrTransport Failure = "the post got no answer"
	// ErrRedirect is an answer that points elsewhere, which is not followed.
	ErrRedirect Failure = "the service answered with a redirect, which is not followed"
	// ErrRateLimited is a 429 that was not waited out, or a second one.
	ErrRateLimited Failure = "the service takes no message now"
	// ErrStatus is an answer that does not say the message was taken.
	ErrStatus Failure = "the service did not say it took the message"
)

// MayHaveBeenTaken ends the text of a failure met once the message could have
// reached the service whole.
const MayHaveBeenTaken = "the message may have been taken"

// ExitStatus is the status a program ends with over err. An error it does not
// know is ExitNotKnownTaken, which never claims that nothing was sent.
func ExitStatus(err error) int {
	var failure Failure
	var refusal Refusal
	switch {
	case err == nil:
		return ExitTaken
	case errors.As(err, &failure):
		return ExitNotKnownTaken
	case errors.As(err, &refusal), errors.Is(err, notice.ErrNotice), errors.Is(err, noticepost.ErrCredential):
		return ExitNothingSent
	}
	return ExitNotKnownTaken
}
