package enforceclient

import "time"

// maxToolErrors bounds how many errors one tool's error is read through.
const maxToolErrors = 1024

// notSent reports whether err, read within the client's timeout, says that the
// bytes never left. The error's methods are the tool's: they run on a goroutine
// of their own, so one that panics, ends its goroutine or does not return only
// leaves the client unable to tell, which is false.
func (c *Client) notSent(err error) bool {
	if err == nil {
		return false
	}
	said := make(chan bool, 1)
	go func() {
		unsent := false
		defer func() {
			_ = recover()
			said <- unsent
		}()
		unsent = saysNotSent(err)
	}()
	select {
	case unsent := <-said:
		return unsent
	case <-time.After(c.timeout):
		return false
	}
}

// ranError is the error of a tool that ran, as Call hands it back. A tool may
// make a Call of its own and return what that gave it, and the error held here
// may by then unwrap to something else than it did.
type ranError struct{ tool error }

func (e *ranError) Error() string { return e.tool.Error() }

func (e *ranError) Unwrap() error { return e.tool }

// saysNotSent reports whether err is ErrNotSent, or wraps or joins it and
// nothing else, in at most maxToolErrors errors. It asks no error whether it is
// ErrNotSent: an Is or As of the tool's could say so of anything. A ranError
// says that a tool ran and is not looked through.
func saysNotSent(err error) bool {
	pending, met := []error{err}, 1
	for len(pending) > 0 {
		last := len(pending) - 1
		e := pending[last]
		pending = pending[:last]
		if e == ErrNotSent { //nolint:errorlint // errors.Is would ask the tool's own Is
			continue
		}
		var below []error
		switch e := e.(type) { //nolint:errorlint // errors.As would ask the tool's own As
		case *ranError:
			return false
		case interface{ Unwrap() error }:
			below = []error{e.Unwrap()}
		case interface{ Unwrap() []error }:
			below = e.Unwrap()
		}
		met += len(below)
		if len(below) == 0 || met > maxToolErrors {
			return false
		}
		pending = append(pending, below...)
	}
	return true
}
