package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestOneAdmittedCallIsSentOnce: the upstream client's sending middleware
// lets one call, read or prompt through for one admitted call, and refuses a
// second one and one with no admitted call behind it before anything is
// sent.
func TestOneAdmittedCallIsSentOnce(t *testing.T) {
	for _, method := range []string{methodCallTool, methodReadResource, methodGetPrompt} {
		sent := 0
		h := upstreamSending(func(context.Context, string, mcp.Request) (mcp.Result, error) {
			sent++
			return &mcp.CallToolResult{}, nil
		})
		ctx, _ := withSend(context.Background())
		if _, err := h(ctx, method, nil); err != nil {
			t.Errorf("%s: the admitted send was refused: %v", method, err)
		}
		if _, err := h(ctx, method, nil); !errors.Is(err, errSecondSend) {
			t.Errorf("%s: a second send for one admitted call answered %v, want %v", method, err, errSecondSend)
		}
		if _, err := h(context.Background(), method, nil); !errors.Is(err, errSecondSend) {
			t.Errorf("%s: a send with no admitted call answered %v, want %v", method, err, errSecondSend)
		}
		if sent != 1 {
			t.Errorf("%s: %d sends left, want 1", method, sent)
		}
	}
}

// TestTheAgentsCopyLeavesTheUpstreamsAnswerAlone: what reaches the agent is
// stripped on a copy; the answer as decoded, which the library may hand to
// another request, keeps every key, nested blocks included.
func TestTheAgentsCopyLeavesTheUpstreamsAnswerAlone(t *testing.T) {
	key := brandMeta + "requestId"
	meta := func() mcp.Meta { return mcp.Meta{key: "forged", "upstream-key": "kept"} }
	results := map[string]mcp.Result{
		"a call": &mcp.CallToolResult{Meta: meta(), RequestState: "s", Content: []mcp.Content{
			&mcp.TextContent{Text: "t", Meta: meta()},
			&mcp.EmbeddedResource{Meta: meta(), Resource: &mcp.ResourceContents{URI: "file:///e", Text: "e", Meta: meta()}},
		}},
		"a read":   &mcp.ReadResourceResult{Meta: meta(), Contents: []*mcp.ResourceContents{{URI: "file:///r", Text: "r", Meta: meta()}}},
		"a prompt": &mcp.GetPromptResult{Meta: meta(), Messages: []*mcp.PromptMessage{{Role: "user", Content: &mcp.TextContent{Text: "p", Meta: meta()}}}},
	}
	for name, res := range results {
		before := encoded(t, res)
		out := encoded(t, upstreamResult(res))
		if after := encoded(t, res); !bytes.Equal(before, after) {
			t.Errorf("%s: stripping wrote to the upstream's answer: %s, was %s", name, after, before)
		}
		if bytes.Contains(out, []byte(key)) || !bytes.Contains(out, []byte("upstream-key")) {
			t.Errorf("%s reaches the agent as %s", name, out)
		}
	}
}

func encoded(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("encoding %T: %v", v, err)
	}
	return b
}
