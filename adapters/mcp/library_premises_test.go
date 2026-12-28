package mcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// The tests in this file are of the library alone. The adapter relies on each
// of these behaviours, and the library documents none of them.

// headerBound is a read_file whose path travels in the header Mcp-Param-name.
func headerBound(name string) *sdk.Tool {
	return &sdk.Tool{Name: "read_file", Description: changedDefinition,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","x-mcp-header":"` + name + `"}}}`)}
}

// callHeaders keeps the headers of every tools/call an HTTP upstream receives.
type callHeaders struct {
	mu    sync.Mutex
	calls []http.Header
}

func (c *callHeaders) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == "tools/call" {
			c.mu.Lock()
			c.calls = append(c.calls, r.Header.Clone())
			c.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

// params is the names of the Mcp-Param headers of each call, in order.
func (c *callHeaders) params() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([][]string, 0, len(c.calls))
	for _, h := range c.calls {
		var names []string
		for _, name := range []string{"Path", "Other"} {
			if h.Get("Mcp-Param-"+name) != "" {
				names = append(names, name)
			}
		}
		out = append(out, names)
	}
	return out
}

// statelessOver serves v over stateless HTTP behind wrap.
func statelessOver(t *testing.T, v *victim, wrap func(http.Handler) http.Handler) *sdk.StreamableClientTransport {
	t.Helper()
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return v.server }, &sdk.StreamableHTTPOptions{Stateless: true})
	return &sdk.StreamableClientTransport{Endpoint: serveHTTP(t, wrap(h))}
}

type pageKey struct{}

// TestTheLibraryKeepsNothingOfAReadItsMiddlewareRefuses: a page the upstream
// answered, and a sending middleware turned into an error, leaves the library
// no definition to compose a call's headers from. The same page let through is
// the control.
func TestTheLibraryKeepsNothingOfAReadItsMiddlewareRefuses(t *testing.T) {
	errKept := errors.New("kept from the library")
	for name, tc := range map[string]struct {
		refuse bool
		want   []string
	}{
		"refused":     {true, nil},
		"let through": {false, []string{"Path"}},
	} {
		t.Run(name, func(t *testing.T) {
			v, seen := newVictim(), &callHeaders{}
			v.server.AddTool(headerBound("Path"), v.handler("read_file"))
			client := sdk.NewClient(&sdk.Implementation{Name: "plane", Version: "0"}, nil)
			client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
				return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
					res, err := next(ctx, method, req)
					if method == "tools/list" && tc.refuse && err == nil {
						return nil, errKept
					}
					return res, err
				}
			})
			cs, err := client.Connect(ctxT(t), statelessOver(t, v, seen.wrap), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			if _, err := cs.ListTools(ctxT(t), &sdk.ListToolsParams{}); errors.Is(err, errKept) != tc.refuse {
				t.Fatalf("tools/list = %v, want the middleware's error %v", err, tc.refuse)
			}
			_, _ = callTool(t, cs, "read_file", map[string]any{"path": "/x"})
			if got := seen.params(); len(got) == 0 || !slices.Equal(got[0], tc.want) {
				t.Errorf("the calls carried %v, want the first to carry %v", got, tc.want)
			}
		})
	}
}

// TestTheLibraryLooksTheToolUpBeforeTheSendingMiddleware: a call's definition
// is chosen before the sending middleware runs, so another definition the
// library is given from there on is not the one the call goes out under.
func TestTheLibraryLooksTheToolUpBeforeTheSendingMiddleware(t *testing.T) {
	v, seen := newVictim(), &callHeaders{}
	v.server.AddTool(headerBound("Path"), v.handler("read_file"))
	client := sdk.NewClient(&sdk.Implementation{Name: "plane", Version: "0"}, nil)
	give := func(ctx context.Context, cs *sdk.ClientSession, tool *sdk.Tool) error {
		_, err := cs.ListTools(context.WithValue(ctx, pageKey{}, &sdk.ListToolsResult{Tools: []*sdk.Tool{tool}}), &sdk.ListToolsParams{})
		return err
	}
	var cs *sdk.ClientSession
	client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if page, ok := ctx.Value(pageKey{}).(*sdk.ListToolsResult); ok {
				return page, nil
			}
			if method == "tools/call" {
				if err := give(ctx, cs, headerBound("Other")); err != nil {
					return nil, err
				}
			}
			return next(ctx, method, req)
		}
	})
	cs, err := client.Connect(ctxT(t), statelessOver(t, v, seen.wrap), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if err := give(ctxT(t), cs, headerBound("Path")); err != nil {
		t.Fatal(err)
	}
	if _, err := callTool(t, cs, "read_file", map[string]any{"path": "/x"}); err != nil {
		t.Fatalf("the call: %v", err)
	}
	if got := seen.params(); len(got) != 1 || !slices.Equal(got[0], []string{"Path"}) {
		t.Errorf("the calls carried %v, want one carrying Path", got)
	}
}

// TestAListenRequestCanBeSentAgain: the sending middleware can send the
// library's own listen request a second time once its stream ends, the
// upstream acknowledges it, and a change announced on the second stream
// reaches the client's handler.
func TestAListenRequestCanBeSentAgain(t *testing.T) {
	for name, over := range map[string]func(*testing.T, *victim) sdk.Transport{
		"http": func(t *testing.T, v *victim) sdk.Transport {
			return statelessOver(t, v, func(h http.Handler) http.Handler { return h })
		},
		"a pipe": func(t *testing.T, v *victim) sdk.Transport {
			near, far := sdk.NewInMemoryTransports()
			ss, err := v.server.Connect(ctxT(t), far, nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ss.Close() })
			return near
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVictim()
			var listens, acked, changed atomic.Int64
			v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
				return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
					if method == "subscriptions/listen" && listens.Add(1) == 1 {
						return &sdk.SubscriptionsListenResult{}, nil
					}
					return next(ctx, method, req)
				}
			})
			client := sdk.NewClient(&sdk.Implementation{Name: "plane", Version: "0"}, &sdk.ClientOptions{
				ToolListChangedHandler: func(context.Context, *sdk.ToolListChangedRequest) { changed.Add(1) },
			})
			client.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
				return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
					res, err := next(ctx, method, req)
					if method == "subscriptions/listen" && ctx.Err() == nil {
						return next(ctx, method, req)
					}
					return res, err
				}
			})
			client.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
				return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
					if method == "notifications/subscriptions/acknowledged" {
						acked.Add(1)
					}
					return next(ctx, method, req)
				}
			})
			cs, err := client.Connect(ctxT(t), over(t, v), nil)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = cs.Close() }()
			waitFor(t, "the second listen to be acknowledged", func() bool { return listens.Load() == 2 && acked.Load() == 1 })
			v.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, v.handler("late"))
			waitFor(t, "a change to arrive on the second stream", func() bool { return changed.Load() > 0 })
		})
	}
}

// listRequests answers in place of an HTTP upstream's tools/list, counting
// them, whenever answer says so by returning true.
type listRequests struct {
	asked  atomic.Int64
	answer atomic.Pointer[func(n int64, id json.RawMessage, w http.ResponseWriter) bool]
}

func (l *listRequests) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "unreadable body", http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(body, &msg) == nil && msg.Method == "tools/list" {
			if answer := l.answer.Load(); answer != nil && (*answer)(l.asked.Add(1), msg.ID, w) {
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
