package mcp

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/gateway"
)

// stuck is an upstream's transport and its one connection. Once deaf is set a
// write waits, whatever its context, until written is closed, and Close does
// until ended is.
type stuck struct {
	mcp.Transport
	mcp.Connection
	deaf atomic.Bool
	// only, when set, is the one method whose requests wait.
	only           string
	written, ended chan struct{}
	// frees has Close let go the writes that wait, as closing a pipe does.
	frees  bool
	closed atomic.Bool
}

func (s *stuck) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := s.Transport.Connect(ctx)
	s.Connection = conn
	return s, err
}

func (s *stuck) Write(ctx context.Context, msg jsonrpc.Message) error {
	req, _ := msg.(*jsonrpc.Request)
	if s.deaf.Load() && (s.only == "" || req != nil && req.Method == s.only) {
		<-s.written
		return errors.New("closed under a write")
	}
	return s.Connection.Write(ctx, msg)
}

func (s *stuck) Close() error {
	if s.frees && !s.closed.Swap(true) {
		close(s.written)
	}
	if s.deaf.Load() {
		<-s.ended
	}
	return s.Connection.Close()
}

// watching is an unstarted adapter that reads each upstream's list once a
// second and logs to handler.
func watching(t *testing.T, handler slog.Handler, upstreams ...Upstream) *Adapter {
	t.Helper()
	a := &Adapter{
		cfg:      Config{Clock: time.Now, Secrets: emptySecrets(t), ListRefresh: time.Second, Upstreams: upstreams},
		manifest: newManifest(nil, emptySecrets(t)), lists: newListCache(0), logger: slog.New(handler), pace: steadyPace,
	}
	return a
}

// served is an upstream named name that lists no tool, and its own session.
func served(t *testing.T, name string, serving ...mcp.Middleware) (Upstream, *mcp.ServerSession) {
	t.Helper()
	near, far := mcp.NewInMemoryTransports()
	server := mcp.NewServer(&mcp.Implementation{Name: name, Version: "0"}, listsTools)
	server.AddReceivingMiddleware(serving...)
	ss, err := server.Connect(t.Context(), far, nil)
	if err != nil {
		t.Fatal(err)
	}
	return Upstream{Name: name, Transport: near}, ss
}

// TestHowLongCloseWaits: an upstream that lets go of what it was asked is
// closed at once. One that takes no request has its connection ended under
// the read after three seconds, and is left sixteen seconds later when the
// connection does not end either; each is named. The upstream beside it is
// closed without waiting.
func TestHowLongCloseWaits(t *testing.T) {
	for name, tc := range map[string]struct {
		deaf, frees, ends bool
		took              time.Duration
		want              string
	}{
		"it lets go":                         {false, false, true, 0, ""},
		"it takes no request":                {true, true, true, 3 * time.Second, "mcp: close up: mcp: the connection was ended under a read of the tool list"},
		"its connection does not end either": {true, false, false, 19 * time.Second, "mcp: close up: mcp: the connection did not end and was left"},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				up, _ := served(t, "up")
				s := &stuck{Transport: up.Transport, written: make(chan struct{}), ended: make(chan struct{}), frees: tc.frees}
				up.Transport = s
				if tc.ends {
					close(s.ended)
				}
				beside, session := served(t, "beside")
				a := watching(t, slog.DiscardHandler, up, beside)
				if err := a.Start(t.Context(), &closing{}); err != nil {
					t.Fatal(err)
				}
				s.deaf.Store(tc.deaf)
				time.Sleep(10 * time.Second)
				began := time.Now()
				var besideTook time.Duration
				besideDone := make(chan struct{})
				go func() {
					defer close(besideDone)
					_ = session.Wait()
					besideTook = time.Since(began)
				}()
				err := a.Close()
				if took := time.Since(began); took != tc.took {
					t.Errorf("Close took %v, want %v", took, tc.took)
				}
				if got := errText(err); got != tc.want {
					t.Errorf("Close = %q, want %q", got, tc.want)
				}
				<-besideDone
				if besideTook != 0 {
					t.Errorf("the upstream beside it was closed after %v, want at once", besideTook)
				}
				if !tc.ends {
					close(s.ended)
					close(s.written)
				}
			})
		})
	}
}

// recording is a pipeline that keeps the result each call was closed with.
type recording struct {
	closing
	results []*controlv1.ActionResult
}

func (r *recording) Close(_ context.Context, _ gateway.Disposition, _ []byte, result *controlv1.ActionResult) error {
	r.results = append(r.results, result)
	return nil
}

// throughPipe is a transport to server over an in-memory pipe, and throughHTTP one over
// a stateless HTTP listener.
func throughPipe(t *testing.T, server *mcp.Server) mcp.Transport {
	t.Helper()
	near, far := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), far, nil); err != nil {
		t.Fatal(err)
	}
	return near
}

func throughHTTP(t *testing.T, server *mcp.Server) mcp.Transport {
	t.Helper()
	ts := httptest.NewTestServer(t, mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	return &mcp.StreamableClientTransport{Endpoint: "http://upstream.test", HTTPClient: ts.Client()}
}

// TestCloseSaysACallWasCut: a call runs in the upstream as the adapter closes.
// One answered within three seconds is waited for, and Close is clean. One that
// is not has its connection ended under it: Close says so, and the call ends
// with an error of its own, over a pipe at once and over HTTP at its own
// timeout, and is recorded as unknown, or as the timeout it met.
func TestCloseSaysACallWasCut(t *testing.T) {
	const (
		cut      = "mcp: close up: mcp: the connection was ended under a call or a list an agent asked for"
		success  = controlv1.ResultStatus_RESULT_STATUS_SUCCESS
		unknown  = controlv1.ResultStatus_RESULT_STATUS_UNKNOWN
		timedOut = controlv1.ResultStatus_RESULT_STATUS_TIMEOUT
	)
	for name, tc := range map[string]struct {
		connect             func(*testing.T, *mcp.Server) mcp.Transport
		answers, took, ends time.Duration
		want                string
		recorded            []controlv1.ResultStatus
	}{
		"over a pipe":            {throughPipe, time.Hour, 3 * time.Second, 3 * time.Second, cut, []controlv1.ResultStatus{unknown}},
		"over HTTP":              {throughHTTP, time.Hour, 3 * time.Second, 10 * time.Second, cut, []controlv1.ResultStatus{unknown, timedOut}},
		"answered in time, pipe": {throughPipe, 3*time.Second - 1, 3*time.Second - 1, 3*time.Second - 1, "", []controlv1.ResultStatus{success}},
		"answered in time, HTTP": {throughHTTP, 3*time.Second - 1, 3*time.Second - 1, 3*time.Second - 1, "", []controlv1.ResultStatus{success}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := mcp.NewServer(&mcp.Implementation{Name: "up", Version: "0"}, listsTools)
				server.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
					return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
						if method != methodCallTool {
							return next(ctx, method, req)
						}
						time.Sleep(tc.answers)
						return &mcp.CallToolResult{}, nil
					}
				})
				a, pipe := watching(t, slog.DiscardHandler, Upstream{Name: "up", Transport: tc.connect(t, server)}), &recording{}
				a.cfg.CallTimeout = 10 * time.Second
				if err := a.Start(t.Context(), pipe); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				began := time.Now()
				var out outcome
				var ended time.Duration
				called := make(chan struct{})
				cs := a.upstreams["up"]
				go func() {
					defer close(called)
					out = a.dispatch(t.Context(), pipe, cs, allowed(t), &call{tool: true, upstream: "up"}, toolSender("read"))
					ended = time.Since(began)
				}()
				synctest.Wait()
				err := a.Close()
				if took := time.Since(began); took != tc.took {
					t.Errorf("Close took %v, want %v", took, tc.took)
				}
				if got := errText(err); got != tc.want {
					t.Errorf("Close = %q, want %q", got, tc.want)
				}
				<-called
				if ended != tc.ends || (out.err != nil) != (tc.want != "") {
					t.Errorf("the call ended after %v with %v, want it to after %v, with an error exactly when it was cut", ended, out.err, tc.ends)
				}
				if len(pipe.results) != 1 || !slices.Contains(tc.recorded, pipe.results[0].GetStatus()) {
					t.Errorf("recorded %v, want one result of %v", pipe.results, tc.recorded)
				}
				time.Sleep(tc.answers) // the bubble takes no goroutine that outlives it
			})
		})
	}
}

// TestCloseNamesEachThingItCut: what Close says was running as it ended the
// connection. A change stream it could not ask for, and a connection that is
// slow to end with nothing asked over it, are not a cut.
func TestCloseNamesEachThingItCut(t *testing.T) {
	const cut = "mcp: close up: mcp: the connection was ended under "
	listing := func(ctx context.Context, cs *mcp.ClientSession) error {
		_, err := cs.ListResources(ctx, &mcp.ListResourcesParams{})
		return err
	}
	for name, tc := range map[string]struct {
		only string
		ask  func(context.Context, *mcp.ClientSession) error
		ends time.Duration
		took time.Duration
		want string
	}{
		"a list an agent asked for":           {methodListResources, listing, 0, 3 * time.Second, cut + "a call or a list an agent asked for"},
		"a read of the tool list":             {methodListTools, nil, 0, 3 * time.Second, cut + "a read of the tool list"},
		"both":                                {"", listing, 0, 3 * time.Second, cut + "a call or a list an agent asked for and a read of the tool list"},
		"the change stream":                   {methodListen, nil, 0, 3 * time.Second, ""},
		"a connection that takes long to end": {"none", nil, 5 * time.Second, 5 * time.Second, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				server := mcp.NewServer(&mcp.Implementation{Name: "up", Version: "0"}, &mcp.ServerOptions{
					Capabilities: &mcp.ServerCapabilities{Tools: &mcp.ToolCapabilities{ListChanged: true}},
				})
				s := &stuck{Transport: throughPipe(t, server), written: make(chan struct{}), ended: make(chan struct{}), frees: true, only: tc.only}
				if tc.only == methodListen {
					s.deaf.Store(true)
				}
				a := watching(t, slog.DiscardHandler, Upstream{Name: "up", Transport: s})
				if err := a.Start(t.Context(), &closing{}); err != nil {
					t.Fatal(err)
				}
				synctest.Wait()
				s.deaf.Store(true)
				asked := make(chan error, 1)
				if tc.ask == nil {
					asked <- errors.New("nothing was asked")
				} else {
					cs := a.upstreams["up"]
					go func() { asked <- tc.ask(t.Context(), cs) }()
				}
				time.Sleep(time.Second)
				synctest.Wait()
				time.AfterFunc(tc.ends, func() { close(s.ended) })
				began := time.Now()
				err := a.Close()
				if took := time.Since(began); took != tc.took {
					t.Errorf("Close took %v, want %v", took, tc.took)
				}
				if got := errText(err); got != tc.want {
					t.Errorf("Close = %q, want %q", got, tc.want)
				}
				if err := <-asked; err == nil {
					t.Error("what the agent asked for ended well over a connection ended under it")
				}
			})
		})
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// lastWord is a log handler that fails its test for whatever is logged, and
// ends the goroutine that logged it.
type lastWord struct {
	slog.Handler
	t *testing.T
}

func (l lastWord) Handle(_ context.Context, r slog.Record) error {
	l.t.Errorf("logged after Start failed: %s", r.Message)
	runtime.Goexit()
	return nil
}

func (lastWord) Enabled(context.Context, slog.Level) bool { return true }

// TestAFailedStartLeavesNoReader: Start fails at its second upstream, whose
// list is refused or which cannot be connected. The first one's list is not
// read again, and its session is closed.
func TestAFailedStartLeavesNoReader(t *testing.T) {
	refusing := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == methodListTools {
				return nil, errors.New("refused")
			}
			return next(ctx, method, req)
		}
	}
	for name, tc := range map[string]struct {
		second func(t *testing.T) Upstream
		want   string
	}{
		"the list is refused": {func(t *testing.T) Upstream { up, _ := served(t, "second", refusing); return up }, "mcp: tools/list from second: "},
		"it does not connect": {func(*testing.T) Upstream { return Upstream{Name: "second", Transport: unreachable{}} }, "mcp: connect second: "},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var asked atomic.Int64
				first, session := served(t, "first", func(next mcp.MethodHandler) mcp.MethodHandler {
					return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
						if method == methodListTools {
							asked.Add(1)
						}
						return next(ctx, method, req)
					}
				})
				a := watching(t, lastWord{slog.DiscardHandler, t}, first, tc.second(t))
				if err := a.Start(t.Context(), &closing{}); !strings.HasPrefix(errText(err), tc.want) {
					t.Fatalf("Start = %v, want an error that begins %q", err, tc.want)
				}
				before := asked.Load()
				time.Sleep(time.Hour)
				if n := asked.Load() - before; n != 0 {
					t.Errorf("the first upstream's list was read %d time(s) after Start failed", n)
				}
				closed := make(chan struct{})
				go func() { defer close(closed); _ = session.Wait() }()
				synctest.Wait()
				select {
				case <-closed:
				default:
					t.Error("the first upstream is still connected")
					_ = session.Close()
				}
			})
		})
	}
}

// unreachable is a transport that connects to nothing.
type unreachable struct{}

func (unreachable) Connect(context.Context) (mcp.Connection, error) {
	return nil, errors.New("nothing is there")
}
