package mcp_test

import (
	"testing"
	"time"

	"github.com/guardana/control/adapters/mcp"
)

// TestAnIdleStatefulSessionEnds: a session left idle past the listener's bound
// is gone, so sessions a client opens and abandons do not pile up; one in use
// within the bound goes on.
func TestAnIdleStatefulSessionEnds(t *testing.T) {
	const idle = 5 * time.Second
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{sessionIdle: idle})
	agent := r.connect(t, "agent-a")
	if _, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil {
		t.Fatalf("a call in a fresh session: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if _, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil {
		t.Fatalf("a call within the idle bound: %v", err)
	}
	last := time.Now()
	waitFor(t, "the idle session to end", func() bool { return r.adapter.Stats().SessionsLive == 0 })
	if waited := time.Since(last); waited >= 3*idle {
		t.Fatalf("the idle session ended %v after its last call, want under %v", waited, 3*idle)
	}
	if _, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err == nil {
		t.Fatal("a session idle past its bound still answered")
	}
}
