package operators

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sync"
	"time"
)

// Error is a refusal by this package, matched with errors.Is. The values are
// constants.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

const (
	// ErrUnknownKind is a kind this build does not have.
	ErrUnknownKind Error = "operators: not a kind this build has"
	// ErrConfig is a configuration a port cannot start from.
	ErrConfig Error = "operators: the configuration is refused"
	// ErrNotAuthenticated is a signature checked under an answer that is
	// not authenticated.
	ErrNotAuthenticated Error = "operators: the answer is not authenticated"
)

// The bounds every call to another port is held to.
const (
	// DefaultTimeout is how long a call to another port may take when the
	// configuration names no time.
	DefaultTimeout = 2 * time.Second
	// MaxTimeout bounds the time a configuration may name.
	MaxTimeout = 30 * time.Second
	// DefaultInFlight is how many calls to another port may run at once when
	// the configuration names no number.
	DefaultInFlight = 16
	// MaxInFlight bounds the number a configuration may name.
	MaxInFlight = 256
)

// Bounds is the time and concurrency a port's calls to another port are
// held to. A zero member takes its default.
type Bounds struct {
	Timeout  time.Duration
	InFlight int
}

func (b Bounds) checked() (Bounds, error) {
	if b.Timeout == 0 {
		b.Timeout = DefaultTimeout
	}
	if b.InFlight == 0 {
		b.InFlight = DefaultInFlight
	}
	switch {
	case b.Timeout < 0 || b.Timeout > MaxTimeout:
		return Bounds{}, fmt.Errorf("%w: a timeout of %s, at most %s", ErrConfig, b.Timeout, MaxTimeout)
	case b.InFlight < 0 || b.InFlight > MaxInFlight:
		return Bounds{}, fmt.Errorf("%w: %d calls at once, at most %d", ErrConfig, b.InFlight, MaxInFlight)
	}
	return b, nil
}

// caller runs calls to another port within its bounds and counts each cause
// it answers.
type caller struct {
	timeout time.Duration
	slots   chan struct{}
	// waiting holds the calls under WaitForSlot that wait for a slot or have
	// one. A freed slot goes to a call that waits first, so without this share
	// a queue of them would shut out every call that does not wait.
	waiting chan struct{}

	mu     sync.Mutex
	counts map[Cause]uint64
}

func newCaller(b Bounds) (*caller, error) {
	b, err := b.checked()
	if err != nil {
		return nil, err
	}
	return &caller{
		timeout: b.Timeout,
		slots:   make(chan struct{}, b.InFlight),
		waiting: make(chan struct{}, max(1, b.InFlight/2)),
		counts:  map[Cause]uint64{},
	}, nil
}

// errCallTimeout is the cause a call's context ends with when the call's own
// timeout fires, telling it apart from a deadline the caller set.
const errCallTimeout Error = "operators: the call's own timeout passed"

// slotWait marks a context whose calls wait for a slot.
type slotWait struct{}

// WaitForSlot returns ctx for a question whose answer must not hang on how
// many callers there are: a port call under it that finds no slot free waits
// for one, and the one timeout bounds the wait and the answer together. Such
// calls hold at most half of a port's slots, or its only one.
func WaitForSlot(ctx context.Context) context.Context {
	return context.WithValue(ctx, slotWait{}, true)
}

// take takes a slot for a call under ctx, which ends with parent or at the
// timeout, and returns how to give it back, or why there was none.
func (c *caller) take(parent, ctx context.Context) (giveBack func(), cause Cause) {
	if ctx.Value(slotWait{}) == nil {
		select {
		case c.slots <- struct{}{}:
			return func() { <-c.slots }, CauseNone
		default:
			return nil, CauseBusy
		}
	}
	select {
	case c.waiting <- struct{}{}:
	case <-ctx.Done():
		return nil, noSlot(parent)
	}
	select {
	case c.slots <- struct{}{}:
		// The place goes last, or the next caller that waits could hold a slot
		// over the share.
		return func() { <-c.slots; <-c.waiting }, CauseNone
	case <-ctx.Done():
		<-c.waiting
		return nil, noSlot(parent)
	}
}

// noSlot is why a wait that ended got no slot: its caller left, or the
// timeout passed.
func noSlot(parent context.Context) Cause {
	if parent.Err() != nil {
		return CauseCanceled
	}
	return CauseBusy
}

// call runs fn under the timeout and returns what it answered, or the cause
// that kept it from answering in time: CauseBusy when every slot is taken,
// under WaitForSlot until the timeout, CauseLate only when the call's own
// timeout fired while the caller's context was alive, and CauseCanceled when
// the caller's context ended for any reason, its own deadline included, even
// one shorter than the timeout. A call that outlives its timeout keeps its
// slot until it returns, so a port that never answers holds at most InFlight
// goroutines.
func call[T any](parent context.Context, c *caller, fn func(context.Context) T) (T, Cause) {
	var zero T
	if parent.Err() != nil {
		return zero, CauseCanceled
	}
	ctx, cancel := context.WithTimeoutCause(parent, c.timeout, errCallTimeout)
	defer cancel()
	giveBack, cause := c.take(parent, ctx)
	if cause != CauseNone {
		return zero, cause
	}
	done := make(chan T, 1)
	go func() {
		defer giveBack()
		done <- fn(ctx)
	}()
	select {
	case v := <-done:
		if ctx.Err() == nil {
			return v, CauseNone
		}
	case <-ctx.Done():
	}
	if parent.Err() != nil {
		return zero, CauseCanceled
	}
	if errors.Is(context.Cause(ctx), errCallTimeout) {
		return zero, CauseLate
	}
	return zero, CauseCanceled
}

func (c *caller) count(cause Cause) {
	if cause == CauseNone {
		return
	}
	c.mu.Lock()
	c.counts[cause]++
	c.mu.Unlock()
}

func (c *caller) snapshot() map[Cause]uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return maps.Clone(c.counts)
}

// Status is what doctor and the health page show of a port: its kind and
// how often each cause was answered.
type Status struct {
	Kind   string
	Counts map[Cause]uint64
}
