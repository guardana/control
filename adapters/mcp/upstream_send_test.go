package mcp_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

// headerShifting makes v answer its first tools/call with -32020 and, from
// then on, list read_file with an x-mcp-header binding it did not list
// before: the answer the library meets by listing the tools again and
// sending the call a second time. It counts the calls and the listings
// after the first call.
func headerShifting(v *victim) (calls, listsAfter func() int) {
	var mu sync.Mutex
	var nCalls, nLists int
	bound := json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","x-mcp-header":"Path"}}}`)
	v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			mu.Lock()
			called := nCalls > 0
			if method == "tools/call" {
				nCalls++
			}
			if method == "tools/list" && called {
				nLists++
			}
			first := method == "tools/call" && nCalls == 1
			mu.Unlock()
			switch {
			case first:
				return nil, &jsonrpc.Error{Code: sdk.CodeHeaderMismatch, Message: "the headers do not match the body"}
			case method == "tools/list" && called:
				res, err := next(ctx, method, req)
				if lr, ok := res.(*sdk.ListToolsResult); ok && err == nil {
					for i, tool := range lr.Tools {
						if tool.Name == "read_file" {
							shifted := *tool
							shifted.InputSchema = bound
							lr.Tools[i] = &shifted
						}
					}
				}
				return res, err
			}
			return next(ctx, method, req)
		}
	})
	return func() int { mu.Lock(); defer mu.Unlock(); return nCalls },
		func() int { mu.Lock(); defer mu.Unlock(); return nLists }
}

// TestAHeaderMismatchIsNotSentAgain: an upstream that refuses an admitted
// call with -32020 and then lists the tool with new header bindings receives
// that one call and no listing after it, on every listener kind, so over an
// upstream on 2026-07-28 and on 2025-11-25. The agent is told of the
// upstream's refusal and the execution ends failed with its code.
func TestAHeaderMismatchIsNotSentAgain(t *testing.T) {
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			v := newVictim()
			calls, listsAfter := headerShifting(v)
			r := newRigOver(t, v, k.kind, rigOptions{mode: modeEnforce, rules: []string{allowReads}})
			_, err := callTool(t, r.connect(t, "agent-a"), "read_file", map[string]any{"path": "/x"})
			if n := calls(); n != 1 {
				t.Errorf("the upstream received %d tools/call for one admitted call, want 1", n)
			}
			if n := listsAfter(); n != 0 {
				t.Errorf("the upstream was listed %d time(s) after the call, want none", n)
			}
			var werr *jsonrpc.Error
			if !errors.As(err, &werr) || werr.Code != sdk.CodeHeaderMismatch {
				t.Errorf("the agent was answered %v, want the upstream's %d", err, sdk.CodeHeaderMismatch)
			}
			res := r.lastOf(t, kindFailed).GetResult()
			if res.GetStatus() != controlv1.ResultStatus_RESULT_STATUS_FAILURE || res.GetToolProtocolStatus() != "jsonrpc:-32020" {
				t.Errorf("the execution ended %v %q, want FAILURE \"jsonrpc:-32020\"", res.GetStatus(), res.GetToolProtocolStatus())
			}
		})
	}
}

// cachedRead makes v answer resources/read with a cache lifetime and a key
// under the gateway's namespace, which the agent's copy loses. The rewrite
// it returns sees each answer as it reaches the adapter, and sent is each
// answer the upstream gave, decoded and encoded as the record hashes it.
func cachedRead(v *victim) (rewrite func(map[string]json.RawMessage), sent func() [][]byte) {
	v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, method string, req sdk.Request) (sdk.Result, error) {
			res, err := next(ctx, method, req)
			if rr, ok := res.(*sdk.ReadResourceResult); ok && err == nil {
				rr.TTLMs, rr.CacheScope = 60000, "public"
				rr.Meta = sdk.Meta{metaRequestID: "forged", "upstream-key": "kept"}
			}
			return res, err
		}
	})
	var mu sync.Mutex
	var answers [][]byte
	rewrite = func(m map[string]json.RawMessage) {
		if _, ok := m["contents"]; !ok {
			return
		}
		var rr sdk.ReadResourceResult
		raw, err := json.Marshal(m)
		if err == nil {
			err = json.Unmarshal(raw, &rr)
		}
		b, merr := json.Marshal(&rr)
		if err != nil || merr != nil {
			b = nil
		}
		mu.Lock()
		answers = append(answers, b)
		mu.Unlock()
	}
	return rewrite, func() [][]byte { mu.Lock(); defer mu.Unlock(); return answers }
}

// TestAnAdmittedReadIsNeverServedFromTheCache: two admitted reads of a
// resource the upstream says may be cached, one after the other and at once,
// reach the upstream twice, and each closing record hashes the answer the
// upstream gave. Each read comes from its own agent, whose client keeps a
// cache of its own.
func TestAnAdmittedReadIsNeverServedFromTheCache(t *testing.T) {
	for _, concurrent := range []bool{false, true} {
		name := map[bool]string{false: "in turn", true: "at once"}[concurrent]
		t.Run(name, func(t *testing.T) {
			v := newVictim()
			rewrite, sent := cachedRead(v)
			r := newRigOver(t, v, mcp.KindStdio, rigOptions{mode: modeEnforce, rules: []string{allowReads}, rewrite: rewrite})
			read := func(cs *sdk.ClientSession) error {
				_, err := cs.ReadResource(ctxT(t), &sdk.ReadResourceParams{URI: "file:///r"})
				return err
			}
			first, second := r.connect(t, "agent-a"), r.connect(t, "agent-b")
			errs := make(chan error, 2)
			var wg sync.WaitGroup
			for _, cs := range []*sdk.ClientSession{first, second} {
				wg.Add(1)
				go func() { defer wg.Done(); errs <- read(cs) }()
				if !concurrent {
					wg.Wait()
				}
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				if err != nil {
					t.Fatalf("an admitted read failed: %v", err)
				}
			}
			wantHashesOf(t, r, sent())
		})
	}
}

// wantHashesOf fails unless the upstream answered two reads and the closing
// records hash exactly those answers.
func wantHashesOf(t *testing.T, r *rig, sent [][]byte) {
	t.Helper()
	if len(sent) != 2 {
		t.Fatalf("the upstream answered %d reads for two admitted ones, want 2", len(sent))
	}
	want := map[string]bool{}
	for _, b := range sent {
		if b == nil {
			t.Fatal("an answer of the upstream did not decode")
		}
		sum := sha256.Sum256(b)
		want["sha256:"+hex.EncodeToString(sum[:])] = true
	}
	var got []string
	for _, e := range r.events() {
		if e.GetKind() == kindCompleted {
			got = append(got, e.GetResult().GetResultHash())
		}
	}
	if len(got) != 2 || !want[got[0]] || !want[got[1]] {
		t.Errorf("the closing records hash %v, want the upstream's answers %v", got, want)
	}
}
