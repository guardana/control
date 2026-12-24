package mcp

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/internal/gatewayconfig"
)

// benchSessions is the most sessions a configuration may allow.
const benchSessions = 16384

// statefulPlane is a complete configuration of a stateful listener, but for
// the limit appended to it.
const statefulPlane = `mode: OBSERVE
project_id: orders
tenant_id: acme
environment: dev
policy:
  bundle_id: fixture
  bundle_file: policy.bundle
  key_id: k1
  public_key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
  statement_file: policy.statement
  state_dir: floors
  freshness_key_id: f1
  freshness_public_key: BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=
  poll_interval: 5s
approvals:
  authority: memory
evidence:
  dir: spool
export:
  endpoint: https://127.0.0.1:4318/v1/logs
upstreams:
  - name: orders
    endpoint: http://127.0.0.1:1/mcp
    environment: prod
listener:
  kind: stateful_http
  address: 127.0.0.1:8080
  principal:
    id: agent-runner
  agent:
    id: orders-assistant
  max_sessions: `

// TestBenchSessionsIsTheLargestLimit: the configuration takes a limit of
// benchSessions and refuses the next one up.
func TestBenchSessionsIsTheLargestLimit(t *testing.T) {
	load := func(limit int) error {
		config := filepath.Join(t.TempDir(), "plane.yaml")
		if err := os.WriteFile(config, []byte(statefulPlane+strconv.Itoa(limit)+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := gatewayconfig.Load(config, nil)
		return err
	}
	if err := load(benchSessions); err != nil {
		t.Errorf("a limit of %d was refused: %v", benchSessions, err)
	}
	if err := load(benchSessions + 1); err == nil || !strings.Contains(err.Error(), "listener.max_sessions") {
		t.Errorf("a limit of %d: %v, want a refusal naming the key", benchSessions+1, err)
	}
}

// BenchmarkAdmit is one sessionless POST at the largest cap, over sessions a
// server really holds: refused with every place taken, or admitted and
// settled with one left.
func BenchmarkAdmit(b *testing.B) {
	a := &Adapter{server: mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, nil)}
	opened := make(map[string]struct{}, benchSessions)
	for i := range benchSessions {
		id := "session-" + strconv.Itoa(i)
		s, err := a.server.Connect(context.Background(), &mcp.StreamableServerTransport{SessionID: id}, nil)
		if err != nil {
			b.Fatal(err)
		}
		b.Cleanup(func() { _ = s.Close() })
		opened[id] = struct{}{}
	}
	for name, limit := range map[string]int{"refused": benchSessions, "admitted": benchSessions + 1} {
		b.Run(name, func(b *testing.B) {
			c := &sessionCap{limit: limit, live: a.sessionIDs, opened: opened}
			for b.Loop() {
				if got := c.admit(); got != (name == "admitted") {
					b.Fatalf("admitted %v", got)
				} else if got {
					c.settle("")
				}
			}
			if n := len(c.opened); n != benchSessions {
				b.Fatalf("%d sessions counted, want %d", n, benchSessions)
			}
		})
	}
}
