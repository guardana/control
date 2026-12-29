package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// benchTools is the longest list the adapter reads, each tool with a schema of
// four properties, one of them a header binding.
func benchTools(b *testing.B) []*mcp.Tool {
	b.Helper()
	property := func(name, more string) string {
		return `"` + name + `":{"type":"string","description":"` + strings.Repeat("d", 120) + `"` + more + `}`
	}
	schema := `{"type":"object","properties":{` + strings.Join([]string{
		property("path", `,"x-mcp-header":"Path"`), property("owner", ""), property("branch", ""), property("message", ""),
	}, ",") + `}}`
	out := make([]*mcp.Tool, 0, maxListEntries)
	for i := range maxListEntries {
		var decoded any
		if err := json.Unmarshal([]byte(schema), &decoded); err != nil {
			b.Fatal(err)
		}
		out = append(out, &mcp.Tool{Name: "tool-" + strconv.Itoa(i), InputSchema: decoded})
	}
	return out
}

// longTool is a tool whose schema takes about size bytes, all of it properties.
func longTool(size int) *mcp.Tool {
	properties := map[string]any{}
	for i := range size / 40 {
		properties[fmt.Sprintf("p%07d", i)] = map[string]any{"type": "string", "title": "dd"}
	}
	return &mcp.Tool{Name: "long", InputSchema: map[string]any{"type": "object", "properties": properties}}
}

// BenchmarkHand is what a call to an upstream may wait for while its library
// takes definitions: the longest list in one hand, the most a refresh hands at
// once by number and by bytes, the one definition a call hands, and the longest
// one a list can hold. Each checks every schema.
func BenchmarkHand(b *testing.B) {
	ctx := context.Background()
	cs := overPipe(ctx, b, mcp.NewServer(&mcp.Implementation{Name: "bench", Version: "0"}, nil))
	tools := benchTools(b)
	for _, tc := range []struct {
		name  string
		tools []*mcp.Tool
	}{
		{strconv.Itoa(maxListEntries), tools},
		{strconv.Itoa(handedAtOnce), tools[:handedAtOnce]},
		{"handed-bytes", slices.Repeat([]*mcp.Tool{longTool(handedBytes / 4)}, 4)},
		{"1", tools[:1]},
		{"1-longest", []*mcp.Tool{longTool(maxListBytes)}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var took []time.Duration
			for b.Loop() {
				began := time.Now()
				kept, err := handLibrary(ctx, cs, tc.tools)
				took = append(took, time.Since(began))
				if err != nil || len(kept) != len(tc.tools) {
					b.Fatalf("the library kept %d of %d: %v", len(kept), len(tc.tools), err)
				}
			}
			slices.Sort(took)
			b.ReportMetric(float64(took[len(took)/2].Nanoseconds()), "p50-ns")
			b.ReportMetric(float64(took[len(took)*99/100].Nanoseconds()), "p99-ns")
		})
	}
}
