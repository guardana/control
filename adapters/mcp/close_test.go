package mcp_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// deafUpstream, set in its environment, has this test binary be an upstream
// over its standard input and output instead of running tests.
const deafUpstream = "MCP_TEST_DEAF_UPSTREAM"

func TestMain(m *testing.M) {
	if os.Getenv(deafUpstream) != "" {
		if err := serveThenGoDeaf(os.Stdin, os.Stdout); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	os.Exit(m.Run())
}

// longCursor is longer than any pipe holds, so a request that carries it is
// not written until the upstream reads.
var longCursor = strings.Repeat("c", 1<<20)

// serveThenGoDeaf answers a client of 2025-11-25 and its first tools/list. It
// answers the second with longCursor, and reads nothing more.
func serveThenGoDeaf(in io.Reader, out io.Writer) error {
	lists := 0
	for sc := bufio.NewScanner(in); sc.Scan(); {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.Unmarshal(sc.Bytes(), &msg); err != nil {
			return err
		}
		if msg.ID == nil {
			continue
		}
		answer := `"error":{"code":-32601,"message":"not served"}`
		switch msg.Method {
		case "initialize":
			answer = `"result":{"protocolVersion":"2025-11-25","capabilities":{"tools":{}},"serverInfo":{"name":"deaf","version":"0"}}`
		case "tools/list":
			answer = `"result":{"tools":[]}`
			if lists++; lists == 2 {
				answer = `"result":{"tools":[],"nextCursor":"` + longCursor + `"}`
			}
		}
		if _, err := fmt.Fprintf(out, `{"jsonrpc":"2.0","id":%s,%s}`+"\n", msg.ID, answer); err != nil {
			return err
		}
		if lists == 2 {
			time.Sleep(time.Hour)
		}
	}
	return nil
}

// longWrites is a transport that opens begun as a request with longCursor
// begins to be written.
type longWrites struct {
	sdk.Transport
	begun *gate
}

func (l longWrites) Connect(ctx context.Context) (sdk.Connection, error) {
	conn, err := l.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return longWritesConn{Connection: conn, begun: l.begun}, nil
}

type longWritesConn struct {
	sdk.Connection
	begun *gate
}

func (c longWritesConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	if req, ok := msg.(*jsonrpc.Request); ok && len(req.Params) > len(longCursor) {
		c.begun.open()
		// The library refuses a write whose context has ended, and begun is open
		// before the write starts: a Close could end the context in between.
		ctx = context.WithoutCancel(ctx)
	}
	return c.Connection.Write(ctx, msg)
}

// TestCloseEndsAnUpstreamThatStopsReading: a child answers Start and then
// reads no more, so a request for its list is never written whole. Close ends
// the child all the same, within its bound, says what it was ended under, and
// closes the upstream beside it.
func TestCloseEndsAnUpstreamThatStopsReading(t *testing.T) {
	v := newVictim()
	child := exec.Command(os.Args[0]) //nolint:gosec // G204: this test binary's own path
	child.Env = append(os.Environ(), deafUpstream+"=1")
	child.Stderr = os.Stderr
	deaf := longWrites{Transport: &sdk.CommandTransport{Command: child, TerminateDuration: 100 * time.Millisecond}, begun: newGate()}
	near, far := sdk.NewInMemoryTransports()
	beside, err := v.server.Connect(ctxT(t), far, nil)
	if err != nil {
		t.Fatal(err)
	}
	cfg := newConfig(t, v, mcp.KindStatelessHTTP, deaf, rigOptions{listRefresh: 20 * time.Millisecond})
	cfg.Upstreams = append(cfg.Upstreams, mcp.Upstream{Name: "beside", Transport: near, TenantID: "t1", Environment: "prod"})
	a, err := mcp.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Start(ctxT(t), &fakePipeline{decide: execute}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	<-deaf.begun.opened
	err = closeWithin(t, a, 19*time.Second, child)
	if want := "mcp: close victim: mcp: the connection was ended under a read of the tool list"; err == nil || err.Error() != want {
		t.Errorf("Close = %v, want %q alone", err, want)
	}
	if child.ProcessState == nil {
		t.Error("Close returned and the child was not waited for")
	}
	ended := make(chan error, 1)
	go func() { ended <- beside.Wait() }()
	select {
	case <-ended:
	case <-time.After(waitBound):
		t.Error("the upstream beside it is still connected")
	}
}

// closeWithin is what a's Close returns. One that has not returned after bound
// fails the test, once child is killed and lets it return.
func closeWithin(t *testing.T, a *mcp.Adapter, bound time.Duration, child *exec.Cmd) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- a.Close() }()
	select {
	case err := <-done:
		return err
	case <-time.After(bound):
		_ = child.Process.Kill()
		t.Fatalf("Close had not returned after %v; once the child was killed it returned %v", bound, <-done)
		return nil
	}
}
