package mcp

import (
	"context"
	"strconv"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// benchSessions is the most sessions a configuration may allow.
const benchSessions = 16384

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
