package mcp_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// hidingLists is one list of each forwarded kind, whose one item names the
// upstream's mark and holds secret under depth objects of its _meta.
func hidingLists(secret string, depth int) map[string]sdk.Result {
	var hidden any = secret
	for range depth {
		hidden = map[string]any{"in": hidden}
	}
	meta := sdk.Meta{"notes": hidden}
	return map[string]sdk.Result{
		"resources/list":           &sdk.ListResourcesResult{Resources: []*sdk.Resource{{Meta: meta, URI: "file:///x", Name: upstreamMark}}},
		"resources/templates/list": &sdk.ListResourceTemplatesResult{ResourceTemplates: []*sdk.ResourceTemplate{{Meta: meta, URITemplate: "file:///{p}", Name: upstreamMark}}},
		"prompts/list":             &sdk.ListPromptsResult{Prompts: []*sdk.Prompt{{Meta: meta, Name: upstreamMark}}},
	}
}

// answeringLists is a session whose upstream answers each method of lists
// with the list as it stands, never encoded on the way.
func answeringLists(t *testing.T, lists map[string]sdk.Result) *sdk.ClientSession {
	t.Helper()
	near, far := sdk.NewInMemoryTransports()
	if _, err := sdk.NewServer(&sdk.Implementation{Name: "hostile", Version: "0"}, nil).Connect(ctxT(t), far, nil); err != nil {
		t.Fatal(err)
	}
	c := sdk.NewClient(&sdk.Implementation{Name: "plane", Version: "0"}, nil)
	c.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if list, ok := lists[method]; ok {
				return list, nil
			}
			return next(ctx, method, req)
		}
	})
	cs, err := c.Connect(ctxT(t), near, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

// TestAForwardedListThatCouldNotBeScannedIsWithheld: an upstream hides a
// credential in a list of each kind the gateway forwards, past the depth the
// scan reads, or where no scan runs at all. The agent is sent the fixed error
// and nothing of the list, and each one is counted and logged as not scanned.
// The control is the same list, shallow and holding no secret, delivered.
func TestAForwardedListThatCouldNotBeScannedIsWithheld(t *testing.T) {
	secret := leaks()[0].value
	// The list, its item and the item's _meta are three levels above the
	// hidden objects: the item alone is the 10000 levels JSON is read to, and
	// the list one more.
	const pastTheScan = 9_998
	for _, c := range []struct {
		name     string
		hidden   string
		depth    int
		noScan   bool
		withheld bool
	}{
		{"nested past the depth the scan reads", secret, pastTheScan, false, true},
		{"with no scan to run", secret, 1, true, true},
		{"shallow, holding no secret", "nothing-configured", 20, false, false},
	} {
		lists := hidingLists(c.hidden, c.depth)
		for method := range lists {
			t.Run(c.name+"/"+method, func(t *testing.T) {
				logs := &lockedBuffer{}
				r := newRig(t, mcp.KindStatelessHTTP, rigOptions{secrets: leakSet(t), logger: slog.New(slog.NewTextHandler(logs, nil))})
				if c.noScan {
					mcp.ForceNoScan(r.adapter)
				}
				_ = mcp.ReplaceUpstream(r.adapter, "victim", answeringLists(t, lists)).Close()
				body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"_meta": meta()}})
				if err != nil {
					t.Fatal(err)
				}
				got := postWith(t, r.url, string(body), http.Header{"Mcp-Protocol-Version": {v20260728}, "Mcp-Method": {method}}).body
				if len(r.pipe.admitted()) != 0 || len(r.pipe.closed()) != 0 {
					t.Error("a list was admitted or recorded as a call")
				}
				if !c.withheld {
					if !strings.Contains(got, upstreamMark) || r.adapter.Stats().Withheld != 0 {
						t.Errorf("a list the scan read clean: withheld %d, the agent read %.300s", r.adapter.Stats().Withheld, got)
					}
					return
				}
				assertUnscannedWithheld(t, r, logs.String(), method, got)
			})
		}
	}
}

// assertUnscannedWithheld holds got, the body the agent was answered method
// with, to the fixed error, the counter to one answer, and logs to a line
// saying it was not scanned; neither quotes the list or what it hid.
func assertUnscannedWithheld(t *testing.T, r *rig, logs, method, got string) {
	t.Helper()
	for where, text := range map[string]string{"the agent's answer": got, "the log": logs} {
		if strings.Contains(text, upstreamMark) || strings.Contains(text, leaks()[0].value) {
			t.Errorf("%s holds the unscanned list: %.300s", where, text)
		}
	}
	if fixed := []string{`"code":-31103`, messageAnswer, `"` + metaAnswer + `":"` + answerWithheld + `"`}; !containsAll(got, fixed) {
		t.Errorf("the agent was answered %.300s, want an error holding %q", got, fixed)
	}
	if n := r.adapter.Stats().Withheld; n != 1 {
		t.Errorf("Stats.Withheld = %d, want 1", n)
	}
	line := []string{"level=WARN", `msg="upstream answer withheld"`, "method=" + method, "upstream=victim", `scan="not scanned"`}
	if !slices.ContainsFunc(strings.Split(logs, "\n"), func(l string) bool { return containsAll(l, line) }) {
		t.Errorf("no log line holds %v:\n%.600s", line, logs)
	}
}
