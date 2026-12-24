package mcp

import (
	"context"
	"sync"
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
	close(gate.release)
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
