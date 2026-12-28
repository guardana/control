package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// halfOver is a description of which one fits the 16 MiB an upstream's list
// may take, and two do not.
var halfOver = strings.Repeat("d", 9<<20)

// twoLargePages answers method on v with two pages that pass the byte budget
// only separately, once oversized is set.
func twoLargePages(v *victim, method string, oversized *atomic.Bool, page func(n int64, next string) sdk.Result) {
	v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if m != method || !oversized.Load() {
				return next(ctx, m, req)
			}
			if cursorOf(req) == "" {
				return page(1, "more"), nil
			}
			return page(2, ""), nil
		}
	})
}

// cursorOf is the page a request for a list of tools or resources asks for.
func cursorOf(req sdk.Request) string {
	switch p := req.GetParams().(type) {
	case *sdk.ListToolsParams:
		return p.Cursor
	case *sdk.ListResourcesParams:
		return p.Cursor
	}
	return ""
}

func largeTools(n int64, next string) sdk.Result {
	out := &sdk.ListToolsResult{Tools: []*sdk.Tool{{Name: "big" + strconv.FormatInt(n, 10), Description: halfOver, InputSchema: objectSchema(nil)}}}
	out.NextCursor = next
	return out
}

func largeResources(n int64, next string) sdk.Result {
	out := &sdk.ListResourcesResult{Resources: []*sdk.Resource{{URI: "file:///" + strconv.FormatInt(n, 10), Name: "r", Description: halfOver}}}
	out.NextCursor = next
	return out
}

// TestStartRefusesAListOverTheByteBudget: Start fails over an upstream whose
// tools/list passes the budget only page by page, and names the upstream.
func TestStartRefusesAListOverTheByteBudget(t *testing.T) {
	v := newVictim()
	var oversized atomic.Bool
	oversized.Store(true)
	twoLargePages(v, "tools/list", &oversized, largeTools)
	a := adapterOver(t, v, rigOptions{})
	err := a.Start(ctxT(t), &fakePipeline{decide: execute})
	if !errors.Is(err, mcp.ErrListBound) || !strings.Contains(err.Error(), "victim") {
		t.Fatalf("Start = %v, want ErrListBound naming the upstream", err)
	}
	if n := len(a.Entries()); n != 0 {
		t.Errorf("%d entries kept from a refused list, want none", n)
	}
}

// TestARefreshOverTheByteBudgetDropsThatUpstreamsTools: an upstream whose
// list grows past the budget loses every tool it had, and a call to one is
// refused; the other upstream's tools stay and are served.
func TestARefreshOverTheByteBudgetDropsThatUpstreamsTools(t *testing.T) {
	a, _, first, second, url := twoUpstreams(t, false)
	agent := connectHTTP(t, url, "agent-a", v20260728, nil)
	if entriesNamed(a, "other") != 1 || entriesNamed(a, "read_file") != 1 {
		t.Fatal("the two upstreams' tools are not in the manifest to begin with")
	}
	var oversized atomic.Bool
	twoLargePages(second, "tools/list", &oversized, largeTools)
	oversized.Store(true)
	second.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, second.handler("late"))
	waitFor(t, "the refresh over the budget to fail", func() bool { return a.Stats().RefreshFailures == 1 })
	for _, e := range a.Entries() {
		if e.Upstream == "second" {
			t.Errorf("the upstream over the budget kept %s", e.Tool.Name)
		}
	}
	if n := entriesNamed(a, "read_file"); n != 1 {
		t.Errorf("the other upstream has %d read_file entries, want 1", n)
	}
	if res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError || first.count("read_file") != 1 {
		t.Errorf("a call to the other upstream's tool: %v %+v", err, res)
	}
}

// TestAForwardedListIsBoundedPerUpstream: two upstreams' resources that pass
// the budget only separately are merged, since each has its own, and one
// upstream over it fails the list and is named as the bound.
func TestAForwardedListIsBoundedPerUpstream(t *testing.T) {
	_, _, first, second, url := twoUpstreams(t, false)
	agent := connectHTTP(t, url, "agent-a", v20260728, nil)
	for _, v := range []*victim{first, second} {
		v.server.AddResource(&sdk.Resource{URI: "file:///large", Name: "large", Description: halfOver}, nil)
	}
	// The library's client reads no message this large, so the answer is read
	// as it came.
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "resources/list", "params": map[string]any{"_meta": meta()}})
	if err != nil {
		t.Fatal(err)
	}
	got := postWith(t, url, string(body), http.Header{"Mcp-Protocol-Version": {v20260728}, "Mcp-Method": {"resources/list"}})
	if n := strings.Count(got.body, halfOver); got.status != http.StatusOK || n != 2 {
		t.Errorf("two upstreams, each within its budget: status %d, %d large resources merged, want one from each", got.status, n)
	}
	var oversized atomic.Bool
	oversized.Store(true)
	twoLargePages(second, "resources/list", &oversized, largeResources)
	if _, err := agent.ListResources(ctxT(t), nil); err == nil || !strings.Contains(err.Error(), mcp.ErrListBound.Error()) || !strings.Contains(err.Error(), "second") {
		t.Errorf("one upstream over its budget: %v, want the bound, naming it", err)
	}
}
