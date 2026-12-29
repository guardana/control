package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The messages an upstream's changes are announced by: the request that opens
// the stream, the answer that says it is open, and the notification.
const (
	methodListen     = "subscriptions/listen"
	methodListenOpen = "notifications/subscriptions/acknowledged"
	methodToolChange = "notifications/tools/list_changed"
)

// readTries is how many times one read of a tool list is tried before it
// counts as failed, so that an answer lost on the way takes no upstream's tools
// away. On 2025-11-25 it can all the same: a body cut short or still arriving
// at the list timeout, or a plain 404, has the library end the whole session,
// so the other tries fail too and the tools stay dropped.
const readTries = 3

// pace is how long a watcher waits before it opens a change stream, or reads a
// list it could not read, again: first, then twice as long each time up to
// most.
type pace struct {
	first, most time.Duration
	// settled is how long a stream lives before its end starts the wait from
	// first again, so one that keeps ending is not reopened without pause.
	settled time.Duration
	// opening is when a stream its upstream has not acknowledged is taken for
	// open: the request answers only when the stream ends.
	opening time.Duration
}

var steadyPace = pace{first: time.Second, most: time.Minute, settled: time.Minute, opening: 10 * time.Second}

func (p pace) longer(wait time.Duration) time.Duration { return min(2*wait, p.most) }

// watcher reads one upstream's tool list again when the upstream says it
// changed, when the stream it would say so on was down, and on a period,
// since an upstream may offer no stream and a dead one can look alive.
type watcher struct {
	period time.Duration
	pace   pace
	// library is the lock on what the upstream's library client holds, which
	// the library empties as a change arrives.
	library *sync.Mutex
	changed chan struct{}
	// opened is called when the upstream says the stream being opened is open.
	opened atomic.Pointer[func()]
	cancel context.CancelFunc
	done   chan struct{}
}

func newWatcher(library *sync.Mutex, period time.Duration, p pace) *watcher {
	return &watcher{period: period, pace: p, library: library, changed: make(chan struct{}, 1), done: make(chan struct{})}
}

// signal asks for a read. One asked for already covers this one too, since it
// has not begun.
func (w *watcher) signal() {
	select {
	case w.changed <- struct{}{}:
	default:
	}
}

// start runs read whenever one is due, one at a time, until stop.
func (w *watcher) start(read func(context.Context) error) {
	ctx, cancel := context.WithCancel(context.Background())
	w.cancel = cancel
	go func() {
		defer close(w.done)
		w.run(ctx, read)
	}()
}

// stop ends the read under way, if any, and returns once none runs.
func (w *watcher) stop() {
	w.cancel()
	<-w.done
}

// stopped reports whether no read runs and none will.
func (w *watcher) stopped() bool {
	select {
	case <-w.done:
		return true
	default:
		return false
	}
}

func (w *watcher) run(ctx context.Context, read func(context.Context) error) {
	wait := w.pace.first
	timer := time.NewTimer(w.period)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-w.changed:
		case <-timer.C:
		}
		err := read(ctx)
		if err == nil || unfit(err) {
			wait = w.pace.first
			timer.Reset(w.period)
			continue
		}
		timer.Reset(min(wait, w.period))
		wait = w.pace.longer(wait)
	}
}

// listening is the sending middleware that keeps the upstream's change stream
// open: the library opens it once and discards its end. The list is read once
// each stream is open, the first one too, so that a change made while none was
// is seen and any later one announced, and also at once when the stream after
// one that ended cannot be opened.
func (w *watcher) listening(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != methodListen {
			return next(ctx, method, req)
		}
		wait, ended := w.pace.first, false
		for {
			began := time.Now()
			opened, res, err := w.listen(ctx, func(ctx context.Context) (mcp.Result, error) { return next(ctx, method, req) })
			if ctx.Err() != nil {
				return res, err
			}
			if ended && !opened {
				w.signal()
			}
			ended = opened
			if time.Since(began) >= w.pace.settled {
				wait = w.pace.first
			}
			select {
			case <-ctx.Done():
				return res, err
			case <-time.After(wait):
			}
			wait = w.pace.longer(wait)
		}
	}
}

// listen holds one stream until it ends, asks for a read when it is known to be
// open, and reports whether it ever was. A stream its upstream acknowledges
// only after it was taken for open asks again, since a change made in between
// was announced to nobody. The context it is sent under ends with it: the
// library reads a stream's body on past the answer that ends the request.
func (w *watcher) listen(ctx context.Context, send func(context.Context) (mcp.Result, error)) (bool, mcp.Result, error) {
	ctx, end := context.WithCancel(ctx)
	defer end()
	var open atomic.Bool
	opened := func() {
		open.Store(true)
		w.signal()
	}
	timer := time.AfterFunc(w.pace.opening, opened)
	defer timer.Stop()
	acknowledged := func() {
		timer.Stop()
		opened()
	}
	w.opened.Store(&acknowledged)
	res, err := send(ctx)
	return open.Load(), res, err
}

// receiving is the receiving middleware that takes the lock on the library's
// definitions while a change empties them, so a call composed at that moment
// keeps its own.
func (w *watcher) receiving(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch method {
		case methodListenOpen:
			if opened := w.opened.Load(); opened != nil {
				(*opened)()
			}
		case methodToolChange:
			w.library.Lock()
			defer w.library.Unlock()
		}
		return next(ctx, method, req)
	}
}

// lost reports whether a read failed without the upstream's word on its list:
// it did not answer in time, the connection broke, or its server was
// unavailable. An answer that is no JSON-RPC message cannot be told from a
// broken connection and counts as one.
func lost(err error) bool {
	if err == nil || unfit(err) {
		return false
	}
	var werr *jsonrpc.Error
	return !errors.As(err, &werr) || werr.Code == codeRejectedByTransport
}

// unfit reports whether the upstream answered a read with a list the adapter
// cannot hold, which asking again would only bring again.
func unfit(err error) bool {
	var typed *json.UnmarshalTypeError
	var syntax *json.SyntaxError
	return errors.Is(err, ErrListBound) || errors.As(err, &typed) || errors.As(err, &syntax)
}

const (
	// closeBound is how long Close waits for an upstream to let go of what was
	// asked of it before it ends the connection under that. It is far over what
	// a cancelled request takes, and with the five seconds the library then
	// gives a child to exit it is under the ten a container is commonly given
	// to stop.
	closeBound = 3 * time.Second
	// endBound is how long Close then waits for the connection to end. It is
	// over the fifteen seconds the library takes at most to end a child that
	// ignores the end of its input and SIGTERM, and the five it gives the
	// request that ends an HTTP session.
	endBound = 16 * time.Second
)

// errLeft is what Close says of an upstream whose connection did not end.
const errLeft Error = "mcp: the connection did not end and was left"

// kept is a transport that keeps the connection it made, the one thing that can
// be ended while the library waits on it.
type kept struct {
	mcp.Transport
	conn mcp.Connection
}

func (k *kept) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := k.Transport.Connect(ctx)
	k.conn = conn
	return conn, err
}

// connected is an upstream the adapter reached: its session, the connection
// under it, the watcher over its tool list and how many of the agents' requests
// it has not answered.
type connected struct {
	name    string
	session *mcp.ClientSession
	conn    mcp.Connection
	watcher *watcher
	asked   *atomic.Int64
}

// counting is the sending middleware that keeps asked at how many of the
// agents' requests run. A tool list and a change stream are the adapter's own.
func counting(asked *atomic.Int64) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method != methodListTools && method != methodListen {
				asked.Add(1)
				defer asked.Add(-1)
			}
			return next(ctx, method, req)
		}
	}
}

// cut is what Close says of a connection it ends now, nil when neither an
// agent's request nor a read of the tool list runs over it.
func (c connected) cut() error {
	var under []string
	if c.asked.Load() > 0 {
		under = append(under, "a call or a list an agent asked for")
	}
	if !c.watcher.stopped() {
		under = append(under, "a read of the tool list")
	}
	if under == nil {
		return nil
	}
	return Error("mcp: the connection was ended under " + strings.Join(under, " and "))
}

// end stops the watcher and closes the session. The library closes a session
// only once nothing is asked over it, and a write to a child that does not read
// ends for no context, so past closeBound the connection is ended under both,
// and past endBound they are left.
func (c connected) end() error {
	closed := make(chan error, 1)
	go func() {
		c.watcher.stop()
		closed <- c.session.Close()
	}()
	select {
	case err := <-closed:
		return err
	case <-time.After(closeBound):
	}
	cut := c.cut()
	go func() { _ = c.conn.Close() }() // the session's own close returns the same error
	select {
	case err := <-closed:
		if cut != nil {
			return cut
		}
		return err
	case <-time.After(endBound):
		return errLeft
	}
}

// endAll ends every upstream at once, so that none waits for another, and
// names each that did not end well.
func endAll(upstreams []connected) error {
	errs := make([]error, len(upstreams))
	var wg sync.WaitGroup
	for i, up := range upstreams {
		wg.Go(func() {
			if err := up.end(); err != nil {
				errs[i] = fmt.Errorf("mcp: close %s: %s", up.name, logText(err))
			}
		})
	}
	wg.Wait()
	return errors.Join(errs...)
}
