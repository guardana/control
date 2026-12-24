package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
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
	return answeringWith(t, func(method string) (func() (sdk.Result, error), bool) {
		list, ok := lists[method]
		return func() (sdk.Result, error) { return list, nil }, ok
	})
}

// answeringWith is a session whose upstream answers each method answers knows
// with what it gives, never encoded on the way.
func answeringWith(t *testing.T, answers func(method string) (func() (sdk.Result, error), bool)) *sdk.ClientSession {
	t.Helper()
	near, far := sdk.NewInMemoryTransports()
	if _, err := sdk.NewServer(&sdk.Implementation{Name: "hostile", Version: "0"}, nil).Connect(ctxT(t), far, nil); err != nil {
		t.Fatal(err)
	}
	c := sdk.NewClient(&sdk.Implementation{Name: "plane", Version: "0"}, nil)
	c.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			if answer, ok := answers(method); ok {
				return answer()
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
				r, got, logs := askedForList(t, answeringLists(t, lists), method, c.noScan)
				if !c.withheld {
					if !strings.Contains(got, upstreamMark) || r.adapter.Stats().Withheld != 0 {
						t.Errorf("a list the scan read clean: withheld %d, the agent read %.300s", r.adapter.Stats().Withheld, got)
					}
					return
				}
				assertUnscannedWithheld(t, r, logs, method, got, mcp.CodeWithheld, messageAnswer)
			})
		}
	}
}

// TestAForwardedListsErrorThatCouldNotBeScannedIsWithheld: an upstream answers
// a list of each kind the gateway forwards with an error, a credential hidden
// in its data past the depth the scan reads, or with no scan to run. The agent
// is sent the upstream's code and the fixed message, and nothing else of the
// error, which is counted and logged as not scanned. The control is the same
// error, shallow and holding no secret, delivered.
func TestAForwardedListsErrorThatCouldNotBeScannedIsWithheld(t *testing.T) {
	secret := leaks()[0].value
	for _, c := range []struct {
		name     string
		hidden   string
		depth    int
		noScan   bool
		withheld bool
	}{
		{"nested past the depth the scan reads", secret, 10_001, false, true},
		{"with no scan to run", secret, 1, true, true},
		{"shallow, holding no secret", "nothing-configured", 20, false, false},
	} {
		// Spelled rather than encoded: the encoder refuses the depth the scan does.
		data := strings.Repeat(`{"in":`, c.depth) + `"` + c.hidden + `"` + strings.Repeat("}", c.depth)
		refusal := &jsonrpc.Error{Code: upstreamCode, Message: upstreamMark + " refused", Data: json.RawMessage(data)}
		for _, method := range []string{"resources/list", "resources/templates/list", "prompts/list"} {
			t.Run(c.name+"/"+method, func(t *testing.T) {
				cs := answeringWith(t, func(asked string) (func() (sdk.Result, error), bool) {
					return func() (sdk.Result, error) { return nil, refusal }, asked == method
				})
				r, got, logs := askedForList(t, cs, method, c.noScan)
				if !c.withheld {
					if !containsAll(got, []string{fmt.Sprintf(`"code":%d`, upstreamCode), upstreamMark, c.hidden}) || r.adapter.Stats().Withheld != 0 {
						t.Errorf("an error the scan read clean: withheld %d, the agent read %.300s", r.adapter.Stats().Withheld, got)
					}
					return
				}
				assertUnscannedWithheld(t, r, logs, method, got, upstreamCode, messageError)
			})
		}
	}
}

// askedForList is a gateway whose one upstream is cs, asked for the list method
// names once by an agent: the body it answered, and what it logged.
func askedForList(t *testing.T, cs *sdk.ClientSession, method string, noScan bool) (r *rig, got, logged string) {
	t.Helper()
	logs := &lockedBuffer{}
	r = newRig(t, mcp.KindStatelessHTTP, rigOptions{secrets: leakSet(t), logger: slog.New(slog.NewTextHandler(logs, nil))})
	if noScan {
		mcp.ForceNoScan(r.adapter)
	}
	_ = mcp.ReplaceUpstream(r.adapter, "victim", cs).Close()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": map[string]any{"_meta": meta()}})
	if err != nil {
		t.Fatal(err)
	}
	got = postWith(t, r.url, string(body), http.Header{"Mcp-Protocol-Version": {v20260728}, "Mcp-Method": {method}}).body
	if len(r.pipe.admitted()) != 0 || len(r.pipe.closed()) != 0 {
		t.Error("a list was admitted or recorded as a call")
	}
	return r, got, logs.String()
}

// assertUnscannedWithheld holds got, the body the agent was answered method
// with, to the fixed error of code and message, the counter to one answer, and
// logs to a line saying it was not scanned; neither quotes what the upstream
// answered or what it hid.
func assertUnscannedWithheld(t *testing.T, r *rig, logs, method, got string, code int64, message string) {
	t.Helper()
	for where, text := range map[string]string{"the agent's answer": got, "the log": logs} {
		if strings.Contains(text, upstreamMark) || strings.Contains(text, leaks()[0].value) {
			t.Errorf("%s holds the unscanned answer: %.300s", where, text)
		}
	}
	if fixed := []string{fmt.Sprintf(`"code":%d`, code), message, `"` + metaAnswer + `":"` + answerWithheld + `"`}; !containsAll(got, fixed) {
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
