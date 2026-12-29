package mcp_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// TestACallBesideASlowOneIsNotHeld: a call to an upstream is sent while an
// earlier one, from another agent, is still running there.
func TestACallBesideASlowOneIsNotHeld(t *testing.T) {
	forEachKind(t, rigOptions{}, func(t *testing.T, r *rig) {
		running, finish := newGate(), newGate()
		defer finish.open()
		r.victim.mu.Lock()
		r.victim.replaced["slow"] = func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			running.open()
			<-finish.opened
			return &sdk.CallToolResult{}, nil
		}
		r.victim.mu.Unlock()
		slow, other := r.connect(t, "agent-a"), r.connect(t, "agent-b")
		call := func(cs *sdk.ClientSession, name string) <-chan error {
			ctx, done := ctxT(t), make(chan error, 1)
			go func() {
				_, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: map[string]any{"path": "/x"}})
				done <- err
			}()
			return done
		}
		first := call(slow, "slow")
		<-running.opened
		second := call(other, "read_file")
		_, sent := reached(func() bool { return r.victim.count("read_file") == 1 })
		if !sent {
			t.Error("a call waited for a slow one to the same upstream to end")
		}
		finish.open()
		for _, done := range []<-chan error{first, second} {
			if err := <-done; err != nil {
				t.Errorf("a call: %v", err)
			}
		}
	})
}

// announcedAsACallIsSent has v announce a change of its tools at the first
// reading of the clock after armed is set, and holds that reading until the
// notice has been written to the plane and the plane has had time to take it.
func announcedAsACallIsSent(v *victim, armed *atomic.Bool) func() time.Time {
	written := newGate()
	v.server.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			res, err := next(ctx, m, req)
			if m == "notifications/tools/list_changed" && armed.Load() {
				written.open()
			}
			return res, err
		}
	})
	var once atomic.Bool
	return func() time.Time {
		if armed.Load() && !once.Swap(true) {
			v.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, v.handler("late"))
			<-written.opened
			time.Sleep(200 * time.Millisecond)
		}
		return time.Now()
	}
}

// TestAChangeAnnouncedAsACallIsSentWaitsForIt: a change arrives once a call
// has been lent its definition and before the library composes the call. The
// library would drop the definition, and the call would leave without its
// headers; it leaves with them, and the change is read after it.
func TestAChangeAnnouncedAsACallIsSentWaitsForIt(t *testing.T) {
	v, seen, armed := newVictim(), &callHeaders{}, new(atomic.Bool)
	v.server.AddTool(boundTool(), v.handler("read_file"))
	listening := v.listenedTo()
	r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, seen.wrap),
		rigOptions{overrides: boundOverride(t), clock: announcedAsACallIsSent(v, armed)})
	<-listening.opened
	// Nothing reads the clock from here to the moment the call is about to be
	// sent, under the lock.
	r.pipe.onAdmit = func(context.Context) { armed.Store(true) }
	agent := connectHTTP(t, r.url, "agent-a", r.version, nil)
	if res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError {
		t.Errorf("the call = %+v, %v", res, err)
	}
	seen.expectPath(t, 1)
	waitFor(t, "the change to be read", func() bool { return entryOf(r.adapter, "late") != nil })
}
