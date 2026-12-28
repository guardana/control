package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/gateway"
)

// refresh replaces upstream's entries with what one read of its list finds.
func (m *manifest) refresh(ctx context.Context, upstream string, cs *mcp.ClientSession) error {
	return m.install(ctx, upstream, cs, m.read(ctx, upstream, cs))
}

// headerTool is a tool named read whose path travels in Mcp-Param-name.
func headerTool(name string) *mcp.Tool {
	return &mcp.Tool{Name: "read", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","x-mcp-header":"` + name + `"}}}`)}
}

// unkeptTool is a definition the library drops, for a header binding on an
// object.
func unkeptTool() *mcp.Tool {
	return &mcp.Tool{Name: "read", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"object","x-mcp-header":"Path"}}}`)}
}

// pathHeaders is an upstream that keeps the Mcp-Param-Path of each tools/call
// it receives, and answers none of them.
type pathHeaders struct {
	mu  sync.Mutex
	got []string
}

func (p *pathHeaders) seen() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

func (p *pathHeaders) connect(t *testing.T, server *mcp.Server, sending ...mcp.Middleware) *mcp.ClientSession {
	t.Helper()
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == methodCallTool {
			p.mu.Lock()
			p.got = append(p.got, r.Header.Get("Mcp-Param-Path"))
			p.mu.Unlock()
			http.Error(w, "refused", http.StatusBadRequest)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "plane", Version: "0"}, nil)
	client.AddSendingMiddleware(slices.Concat(sending, []mcp.Middleware{upstreamSending, libraryTools})...)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// TestALentDefinitionStaysUntilTheCallIsComposed: once a call has been lent its
// definition, a read that begins, one that ends and a change the upstream
// announces each wait, and the call goes out with its header. All three go on
// once it has.
func TestALentDefinitionStaysUntilTheCallIsComposed(t *testing.T) {
	server := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, listsTools)
	upstream := &pathHeaders{}
	cs := upstream.connect(t, server)
	m := newManifest(nil, emptySecrets(t))
	w := newWatcher(m.library("up"), time.Hour, steadyPace)
	for name, disturb := range map[string]func() error{
		"a read": func() error { return m.refresh(t.Context(), "up", cs) },
		"the end of a read": func() error {
			return m.install(t.Context(), "up", cs, reading{number: m.begin(), tools: []*mcp.Tool{headerTool("Other")}})
		},
		"a change announced": func() error {
			_, err := w.receiving(func(context.Context, string, mcp.Request) (mcp.Result, error) {
				_, err := handLibrary(t.Context(), cs, nil)
				return nil, err
			})(t.Context(), methodToolChange, nil)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			before := len(upstream.seen())
			release, err := m.lend(t.Context(), "up", cs, &Entry{Upstream: "up", Tool: headerTool("Path")}, false)
			if err != nil {
				t.Fatal(err)
			}
			defer release()
			done := make(chan error, 1)
			go func() { done <- disturb() }()
			select {
			case err := <-done:
				t.Errorf("it went on over a definition still lent: %v", err)
				done <- err
			case <-time.After(100 * time.Millisecond):
			}
			ctx, send := withSend(t.Context())
			send.composed = release
			_, _ = cs.CallTool(ctx, &mcp.CallToolParams{Name: "read", Arguments: map[string]any{"path": "/x"}})
			if got := upstream.seen()[before:]; !slices.Equal(got, []string{"/x"}) {
				t.Errorf("the upstream saw the header %q, want one call with /x", got)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("it failed once the call was sent: %v", err)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("it never went on after the call was sent")
			}
		})
	}
}

// closing is a pipeline that takes the end of a call and nothing else, and
// keeps why each was aborted.
type closing struct {
	Pipeline
	causes []gateway.AbortCause
}

func (p *closing) Abort(_ context.Context, _ gateway.Disposition, cause gateway.AbortCause) error {
	p.causes = append(p.causes, cause)
	return nil
}

func (*closing) Close(context.Context, gateway.Disposition, []byte, *controlv1.ActionResult) error {
	return nil
}

// lendingAdapter is an adapter holding tool, classified, for the upstream up.
func lendingAdapter(t *testing.T, tool *mcp.Tool) (*Adapter, *Entry) {
	t.Helper()
	a := &Adapter{cfg: Config{Clock: time.Now, Secrets: emptySecrets(t)}, manifest: newManifest(nil, emptySecrets(t))}
	e := &Entry{Upstream: "up", Tool: tool, Fingerprint: "sha256:0", Classified: true}
	a.manifest.replace("up", a.manifest.begin(), []*Entry{e})
	return a, e
}

// allowed is an execution of a call with one path, authorized as it came.
func allowed(t *testing.T) gateway.Disposition {
	t.Helper()
	args := []byte(`{"path":"/x"}`)
	digest, err := canon.ArgumentsHashV1(args)
	if err != nil {
		t.Fatal(err)
	}
	return gateway.Disposition{Decision: &controlv1.Decision{}, AuthorizedArgs: args, AuthorizedDigest: digest}
}

// failsToTake is a library whose tool list cannot be handed to it.
func failsToTake(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method == methodListTools {
			return nil, errors.New("not taken")
		}
		return next(ctx, method, req)
	}
}

// TestACallTheLibraryCannotComposeIsNotSent: a call is aborted, and the
// upstream receives nothing, when the library drops the definition the call
// was judged by or fails to take it. The lock is free afterwards. A definition
// it keeps is the control.
func TestACallTheLibraryCannotComposeIsNotSent(t *testing.T) {
	for name, tc := range map[string]struct {
		tool    *mcp.Tool
		sending []mcp.Middleware
		sent    int
	}{
		"dropped":   {unkeptTool(), nil, 0},
		"not taken": {headerTool("Path"), []mcp.Middleware{failsToTake}, 0},
		"kept":      {headerTool("Path"), nil, 1},
	} {
		t.Run(name, func(t *testing.T) {
			upstream, pipe := &pathHeaders{}, &closing{}
			cs := upstream.connect(t, mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil), tc.sending...)
			a, e := lendingAdapter(t, tc.tool)
			out := a.dispatch(t.Context(), pipe, cs, allowed(t), &call{tool: true, entry: e, upstream: "up"}, toolSender("read"))
			if got := len(upstream.seen()); got != tc.sent {
				t.Errorf("the upstream received %d calls, want %d", got, tc.sent)
			}
			if aborted := slices.Equal(pipe.causes, []gateway.AbortCause{gateway.AbortUnroutable}); aborted == (tc.sent > 0) || out.blocked != aborted {
				t.Errorf("aborted for %v, blocked %v; want a block exactly when nothing is sent", pipe.causes, out.blocked)
			}
			if mu := a.manifest.library("up"); !mu.TryLock() {
				t.Error("the lock on the library's definitions is still held")
			}
		})
	}
}

// TestAToolNothingListsIsSentUnderNoDefinition: a call judged as one no
// upstream lists carries no header of a definition that a read found since.
func TestAToolNothingListsIsSentUnderNoDefinition(t *testing.T) {
	upstream := &pathHeaders{}
	cs := upstream.connect(t, mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil))
	a, _ := lendingAdapter(t, headerTool("Path"))
	if _, err := handLibrary(t.Context(), cs, []*mcp.Tool{headerTool("Path")}); err != nil {
		t.Fatal(err)
	}
	d := allowed(t)
	d.RunsUnclassified = true
	a.dispatch(t.Context(), &closing{}, cs, d, &call{tool: true, upstream: "up"}, toolSender("read"))
	if got := upstream.seen(); !slices.Equal(got, []string{""}) {
		t.Errorf("the upstream saw the header %q, want one call without it", got)
	}
}

// TestADefinitionTheLibraryDropsIsNotInstalled: a read installs what the
// library keeps of a list longer than it is handed at once, in order, and
// drops the ones it does not, at the edges of a hand as inside one.
func TestADefinitionTheLibraryDropsIsNotInstalled(t *testing.T) {
	const listed = 2*handedAtOnce + 1
	dropped := map[int]bool{0: true, handedAtOnce - 1: true, handedAtOnce: true, listed - 1: true}
	cs := overPipe(t.Context(), t, mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil))
	m := newManifest(nil, emptySecrets(t))
	var tools, want []*mcp.Tool
	for i := range listed {
		tool := headerTool("Path")
		if dropped[i] {
			tool = unkeptTool()
		} else {
			want = append(want, tool)
		}
		tools = append(tools, tool, nil)
	}
	if err := m.install(t.Context(), "up", cs, reading{number: m.begin(), tools: tools}); err != nil {
		t.Fatal(err)
	}
	var got []*mcp.Tool
	entries, _ := m.snapshot([]string{"up"})
	for _, e := range entries {
		got = append(got, e.Tool)
	}
	if !slices.Equal(got, want) {
		t.Errorf("%d definitions installed, want the %d the library keeps in the order listed", len(got), len(want))
	}
}

// TestAListTheLibraryDoesNotTakeIsNotInstalled: a list the library fails to
// take drops what was held, as a list that could not be read does.
func TestAListTheLibraryDoesNotTakeIsNotInstalled(t *testing.T) {
	near, far := mcp.NewInMemoryTransports()
	if _, err := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil).Connect(t.Context(), far, nil); err != nil {
		t.Fatal(err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "plane", Version: "0"}, nil)
	client.AddSendingMiddleware(failsToTake, libraryTools)
	cs, err := client.Connect(t.Context(), near, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	a, _ := lendingAdapter(t, headerTool("Path"))
	if err := a.manifest.install(t.Context(), "up", cs, reading{number: a.manifest.begin(), tools: []*mcp.Tool{headerTool("Path")}}); err == nil {
		t.Error("the read ended well over a library that took nothing")
	}
	if entries, _ := a.manifest.snapshot([]string{"up"}); len(entries) != 0 {
		t.Errorf("%d definitions are held, want none", len(entries))
	}
}

// TestAReadHoldsTheLibraryUntilItsRequestLeaves: the library drops the page it
// holds as it begins a request for the first one, so no call may be lent a
// definition between the two.
func TestAReadHoldsTheLibraryUntilItsRequestLeaves(t *testing.T) {
	m := newManifest(nil, emptySecrets(t))
	mu, asked := m.library("up"), 0
	leaving := func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if p, ok := ctx.Value(privateKey{}).(*privatePage); ok && p != nil {
				asked++
				if mu.TryLock() {
					mu.Unlock()
					t.Error("the library was free while a request was being made")
				}
			}
			return next(ctx, method, req)
		}
	}
	upstream := &pathHeaders{}
	cs := upstream.connect(t, mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, listsTools), leaving)
	if err := m.refresh(t.Context(), "up", cs); err != nil || asked != 1 {
		t.Errorf("the read = %v after %d requests, want one that ends well", err, asked)
	}
}

// noJSON is the size of a tool that has none.
const noJSON = -1

// sized is a tool whose JSON is n bytes.
func sized(t *testing.T, n int) *mcp.Tool {
	t.Helper()
	if n == noJSON {
		return &mcp.Tool{Name: "read", InputSchema: map[string]any{"type": "object", "default": make(chan int)}}
	}
	tool := headerTool("Path")
	tool.Description = "d"
	raw, err := json.Marshal(tool)
	if err != nil {
		t.Fatal(err)
	}
	tool.Description = strings.Repeat("d", n-len(raw)+1)
	return tool
}

// TestARefreshHandsTheLibraryLittleAtATime: a call to the upstream waits while
// the library takes a hand, so a refresh gives it 256 definitions or 256 KiB
// of them at once, whichever is less, and one that is longer, or whose size is
// not known, alone.
func TestARefreshHandsTheLibraryLittleAtATime(t *testing.T) {
	const kib = 1024
	many := func(n, size int) (out []int) {
		for range n {
			out = append(out, size)
		}
		return out
	}
	for name, tc := range map[string]struct {
		sizes, hands []int
	}{
		"a hand's bytes exactly":     {many(4, 64*kib), []int{4}},
		"a byte over them":           {append(many(3, 64*kib), 64*kib+1), []int{3, 1}},
		"every hand's bytes exactly": {many(8, 64*kib), []int{4, 4}},
		"one longer than a hand":     {[]int{kib, 300 * kib, kib, kib}, []int{1, 1, 2}},
		"one of no known size":       {[]int{kib, noJSON, kib, kib}, []int{1, 1, 2}},
		"a hand's number exactly":    {many(256, 200), []int{256}},
		"one over it":                {many(257, 200), []int{256, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			var hands []int
			counting := func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
					if page, ok := ctx.Value(handedKey{}).(*mcp.ListToolsResult); ok {
						hands = append(hands, len(page.Tools))
					}
					return next(ctx, method, req)
				}
			}
			cs := (&pathHeaders{}).connect(t, mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil), counting)
			m := newManifest(nil, emptySecrets(t))
			r := reading{number: m.begin()}
			for _, n := range tc.sizes {
				r.tools = append(r.tools, sized(t, n))
			}
			if err := m.install(t.Context(), "up", cs, r); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(hands, tc.hands) {
				t.Errorf("handed %v at once, want %v", hands, tc.hands)
			}
			if held, _ := m.snapshot([]string{"up"}); len(held) != len(tc.sizes) {
				t.Errorf("%d definitions held of %d", len(held), len(tc.sizes))
			}
		})
	}
}
