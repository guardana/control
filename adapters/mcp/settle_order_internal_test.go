package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// handGate stops the first page handed to the library until release is closed,
// and records the first tool of each page in the order it lets them by.
type handGate struct {
	reached, release chan struct{}

	mu   sync.Mutex
	seen int
	past []string
}

func (g *handGate) sending(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		page, ok := ctx.Value(handedKey{}).(*mcp.ListToolsResult)
		if !ok {
			return next(ctx, method, req)
		}
		g.mu.Lock()
		g.seen++
		first := g.seen == 1
		g.mu.Unlock()
		if first {
			close(g.reached)
			<-g.release
		}
		g.mu.Lock()
		g.past = append(g.past, page.Tools[0].Name)
		g.mu.Unlock()
		return next(ctx, method, req)
	}
}

// TestTheLibraryIsHandedTheLastListInstalled: a read ends while an earlier
// one is still handing the library its page. The page handed last is the list
// the manifest holds.
func TestTheLibraryIsHandedTheLastListInstalled(t *testing.T) {
	ctx := context.Background()
	near, far := mcp.NewInMemoryTransports()
	server := mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil)
	if _, err := server.Connect(ctx, far, nil); err != nil {
		t.Fatal(err)
	}
	gate := &handGate{reached: make(chan struct{}), release: make(chan struct{})}
	release := sync.OnceFunc(func() { close(gate.release) })
	defer release()
	client := mcp.NewClient(&mcp.Implementation{Name: "plane", Version: "0"}, nil)
	client.AddSendingMiddleware(gate.sending, libraryTools)
	cs, err := client.Connect(ctx, near, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	m := newManifest(nil, emptySecrets(t))
	settle := func(name string) <-chan error {
		read, done := m.begin(), make(chan error, 1)
		go func() {
			done <- m.settle(ctx, "up", read, []*Entry{{Upstream: "up", Tool: &mcp.Tool{Name: name}}}, cs, nil)
		}()
		return done
	}
	older := settle("old")
	select {
	case <-gate.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the older read handed the library nothing")
	}
	newer := settle("new")
	ended := false
	select {
	case err = <-newer:
		ended = true
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if oldErr := <-older; oldErr != nil {
		t.Fatalf("the older read: %v", oldErr)
	}
	if !ended {
		err = <-newer
	}
	if err != nil {
		t.Fatalf("the newer read: %v", err)
	}
	if n := len(gate.past); n != 2 || gate.past[n-1] != "new" {
		t.Errorf("the library was handed %v, want new last", gate.past)
	}
}

// overtaken is an upstream whose one tool is listed by two reads, the first of
// which it holds at its second page until release is closed. It lists that read
// an empty page, the tool's older definition, and an error in place of the page
// after it; every other tools/list is answered the newer definition whole.
type overtaken struct {
	server           *mcp.Server
	older, newer     *mcp.Tool
	asked            atomic.Int64
	reached, release chan struct{}
}

func newOvertaken() *overtaken {
	tool := func(path string) *mcp.Tool {
		return &mcp.Tool{Name: "read", InputSchema: json.RawMessage(`{"type":"object","properties":{"path":` + path + `}}`)}
	}
	u := &overtaken{
		server: mcp.NewServer(&mcp.Implementation{Name: "upstream", Version: "0"}, nil),
		older:  tool(`{"type":"string"}`), newer: tool(`{"type":"string","x-mcp-header":"Path"}`),
		reached: make(chan struct{}), release: make(chan struct{}),
	}
	u.server.AddTool(u.newer, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{}, nil
	})
	u.server.AddReceivingMiddleware(u.receiving)
	return u
}

func (u *overtaken) receiving(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != methodListTools {
			return next(ctx, method, req)
		}
		switch u.asked.Add(1) {
		case 1:
			return &mcp.ListToolsResult{NextCursor: "older"}, nil
		case 2:
			close(u.reached)
			<-u.release
			return &mcp.ListToolsResult{Tools: []*mcp.Tool{u.older}, NextCursor: "refused"}, nil
		case 4:
			return nil, errors.New("refused")
		}
		return &mcp.ListToolsResult{Tools: []*mcp.Tool{u.newer}}, nil
	}
}

// overHTTP is a session with server over stateless HTTP, as the plane opens one.
func overHTTP(ctx context.Context, t *testing.T, server *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ts := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true}))
	t.Cleanup(ts.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "plane", Version: "0"}, nil)
	client.AddSendingMiddleware(libraryTools)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: ts.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

// TestAFailedReadLeavesTheLibraryNoPage: an older read takes a page of an
// earlier definition under a cursor of its own once a newer read has
// ended, and is refused the page after it. The library then holds the newer
// read's definition alone: every call carries the header the upstream asks
// for, and none has the library list the tools again.
func TestAFailedReadLeavesTheLibraryNoPage(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	u := newOvertaken()
	release := sync.OnceFunc(func() { close(u.release) })
	defer release()
	cs := overHTTP(ctx, t, u.server)

	m := newManifest(nil, emptySecrets(t))
	failed := make(chan error, 1)
	go func() { failed <- m.refresh(ctx, "up", cs) }()
	select {
	case <-u.reached:
	case <-ctx.Done():
		t.Fatal("the older read never asked for its second page")
	}
	err := m.refresh(ctx, "up", cs)
	release()
	if err != nil {
		t.Fatalf("the newer read: %v", err)
	}
	if err := <-failed; err == nil {
		t.Fatal("the older read succeeded over a page it was refused")
	}
	for i := range 20 {
		if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "read", Arguments: map[string]any{"path": "/x"}}); err != nil {
			t.Fatalf("call %d: %v", i+1, err)
		}
	}
	if n := u.asked.Load(); n != 4 {
		t.Errorf("the upstream was asked for %d pages, want the older read's three and the newer one's", n)
	}
}
