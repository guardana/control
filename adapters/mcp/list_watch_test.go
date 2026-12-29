package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// cutStream ends an upstream's first change stream when cut is opened, and
// holds the next one unanswered until resume is.
type cutStream struct {
	listens     atomic.Int64
	cut, resume *gate
	// abandoned ends the first stream without an answer to its request.
	abandoned bool
}

func (c *cutStream) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") != "subscriptions/listen" {
			next.ServeHTTP(w, r)
			return
		}
		switch c.listens.Add(1) {
		case 1:
			ctx, cancel := context.WithCancel(r.Context())
			defer cancel()
			served := make(chan struct{})
			go func() { defer close(served); next.ServeHTTP(w, r.WithContext(ctx)) }()
			select {
			case <-c.cut.opened:
			case <-r.Context().Done():
			}
			cancel()
			<-served
			if c.abandoned {
				breakConnection(w)
			}
		case 2:
			select {
			case <-c.resume.opened:
			case <-r.Context().Done():
			}
			next.ServeHTTP(w, r)
		default:
			next.ServeHTTP(w, r)
		}
	})
}

// breakConnection closes the connection w answers on, with no word on it.
func breakConnection(w http.ResponseWriter) {
	conn, _, err := http.NewResponseController(w).Hijack()
	if err != nil {
		http.Error(w, "the connection could not be taken: "+err.Error(), http.StatusTeapot)
		return
	}
	_ = conn.Close()
}

// listing answers v's tools/list with a read_file that is v's own until
// changed is set, and changedDefinition from then on. Nothing is announced.
func listing(v *victim) (asked *atomic.Int64, changed *atomic.Bool) {
	changed = new(atomic.Bool)
	asked = answerLists(v, func(_ int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
		if !changed.Load() {
			return own()
		}
		return &sdk.ListToolsResult{Tools: []*sdk.Tool{{Name: "read_file", Description: changedDefinition, InputSchema: objectSchema(nil)}}}, nil
	})
	return asked, changed
}

// expectOldCallRefused fails unless a call admitted under the definition first
// pinned is refused now, before it reaches the victim.
func (r *rig) expectOldCallRefused(t *testing.T) {
	t.Helper()
	before := r.victim.count("read_file")
	res, err := callTool(t, connectHTTP(t, r.url, "agent-b", r.version, nil), "read_file", map[string]any{"path": "/x"})
	if err != nil || !res.IsError || codesOf(t, res)[0] != "ACTION_UNCLASSIFIED" {
		t.Errorf("a call to a definition nobody classified: %+v, %v, want ACTION_UNCLASSIFIED", res, err)
	}
	if n := r.victim.count("read_file") - before; n != 0 {
		t.Errorf("the victim ran the changed tool %d time(s)", n)
	}
}

// TestAListChangedWhileTheStreamWasDownIsReadAgain: an upstream's change
// stream ends, and a definition changes while nobody listens. The stream is
// opened again, the list is read once after it is, and a call to the old
// definition is refused; a change announced on the new stream is read too.
func TestAListChangedWhileTheStreamWasDownIsReadAgain(t *testing.T) {
	for name, abandoned := range map[string]bool{"the upstream ends the stream": false, "the connection breaks": true} {
		t.Run(name, func(t *testing.T) {
			v := newVictim()
			stream := &cutStream{cut: newGate(), resume: newGate(), abandoned: abandoned}
			defer stream.cut.open()
			defer stream.resume.open()
			asked, changed := listing(v)
			r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, stream.wrap),
				rigOptions{mode: modeEnforce, rules: []string{allowReads}, quickWatch: true})
			agent := connectHTTP(t, r.url, "agent-a", r.version, nil)
			if res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError {
				t.Fatalf("a call before the change: %+v, %v", res, err)
			}
			waitFor(t, "the list to be read as the first stream opened", func() bool { return asked.Load() == 2 })
			stream.cut.open()
			waitFor(t, "the stream to be opened again", func() bool { return stream.listens.Load() == 2 })
			changed.Store(true)
			if n := asked.Load(); n != 2 {
				t.Errorf("the list was read %d times before the new stream opened, want Start's one and the first stream's", n)
			}
			stream.resume.open()
			waitFor(t, "the changed definition to be held", func() bool {
				e := entryOf(r.adapter, "read_file")
				return e != nil && e.Tool.Description == changedDefinition
			})
			r.expectOldCallRefused(t)
			if n := asked.Load(); n != 3 {
				t.Errorf("the list was read %d times, want Start's one and one after each stream opened", n)
			}
			changed.Store(false)
			v.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, v.handler("late"))
			waitFor(t, "a change announced on the new stream to be read", func() bool { return entryOf(r.adapter, "late") != nil })
		})
	}
}

// legacyUpstream serves v to clients of 2025-11-25 and answers the GET that
// would open a stream with 405.
func legacyUpstream(t *testing.T, v *victim) *sdk.StreamableClientTransport {
	t.Helper()
	h := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return v.server }, &sdk.StreamableHTTPOptions{Stateless: false})
	return &sdk.StreamableClientTransport{Endpoint: serveHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "no stream here", http.StatusMethodNotAllowed)
			return
		}
		h.ServeHTTP(w, r)
	}))}
}

// TestAnUpstreamWithoutAStreamIsReadOnThePeriod: a definition changed by an
// upstream that offers no stream to announce it on is read within the period,
// and a call to the old one is refused.
func TestAnUpstreamWithoutAStreamIsReadOnThePeriod(t *testing.T) {
	v := newVictim()
	asked, changed := listing(v)
	r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, legacyUpstream(t, v),
		rigOptions{mode: modeEnforce, rules: []string{allowReads}, listRefresh: 50 * time.Millisecond})
	agent := connectHTTP(t, r.url, "agent-a", r.version, nil)
	if res, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError {
		t.Fatalf("a call before the change: %+v, %v", res, err)
	}
	changed.Store(true)
	waitFor(t, "the changed definition to be held", func() bool {
		e := entryOf(r.adapter, "read_file")
		return e != nil && e.Tool.Description == changedDefinition
	})
	r.expectOldCallRefused(t)
	if err := r.adapter.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	n := asked.Load()
	time.Sleep(300 * time.Millisecond)
	if after, failed := asked.Load(), r.adapter.Stats().RefreshFailures; after != n || failed != 0 {
		t.Errorf("the list was read %d time(s) after Close, and %d reads failed, want none of either", after-n, failed)
	}
}

// lossyRig is a rig over an upstream whose tools/list answer can be replaced,
// with the plane listening for changes.
func lossyRig(t *testing.T, o rigOptions) (*rig, *listRequests) {
	t.Helper()
	v, lists := newVictim(), &listRequests{}
	listenedTo := v.listenedTo()
	r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, lists.wrap), o)
	<-listenedTo.opened
	return r, lists
}

func (l *listRequests) set(answer func(n int64, id json.RawMessage, w http.ResponseWriter) bool) {
	l.answer.Store(&answer)
}

func (r *rig) announce() {
	r.victim.server.AddTool(&sdk.Tool{Name: "late", InputSchema: objectSchema(nil)}, r.victim.handler("late"))
}

// TestALostReadIsTriedAgainAtOnce: a read lost on the way is made three times
// in all before it counts as failed. Two losses drop nothing; a third drops the
// upstream's tools, and they are back long before the next period.
func TestALostReadIsTriedAgainAtOnce(t *testing.T) {
	for name, lose := range map[string]func(http.ResponseWriter){
		"the server is unavailable": func(w http.ResponseWriter) { http.Error(w, "busy", http.StatusServiceUnavailable) },
		"the connection breaks":     breakConnection,
		"the answer is cut short": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Run("twice", func(t *testing.T) {
				r, lists := lossyRig(t, rigOptions{quickWatch: true})
				var dropped atomic.Bool
				lists.set(func(n int64, _ json.RawMessage, w http.ResponseWriter) bool {
					if entryOf(r.adapter, "read_file") == nil {
						dropped.Store(true)
					}
					if n <= 2 {
						lose(w)
					}
					return n <= 2
				})
				r.announce()
				waitFor(t, "the third try to be installed", func() bool { return entryOf(r.adapter, "late") != nil })
				if dropped.Load() || r.adapter.Stats().RefreshFailures != 0 || lists.asked.Load() != 3 {
					t.Errorf("tools dropped %v, %d failures, %d requests; want none, none and three",
						dropped.Load(), r.adapter.Stats().RefreshFailures, lists.asked.Load())
				}
			})
			t.Run("three times", func(t *testing.T) {
				r, lists := lossyRig(t, rigOptions{quickWatch: true})
				var droppedAtFourth atomic.Bool
				lists.set(func(n int64, _ json.RawMessage, w http.ResponseWriter) bool {
					if n == 4 {
						droppedAtFourth.Store(len(r.adapter.Entries()) == 0)
					}
					if n <= 3 {
						lose(w)
					}
					return n <= 3
				})
				r.announce()
				waitFor(t, "a later read to be installed", func() bool { return entryOf(r.adapter, "late") != nil })
				if !droppedAtFourth.Load() || r.adapter.Stats().RefreshFailures != 1 {
					t.Errorf("tools dropped after the third loss: %v, %d failures counted; want them dropped and one",
						droppedAtFourth.Load(), r.adapter.Stats().RefreshFailures)
				}
			})
		})
	}
}

// TestAReadThatIsNotLostIsNotTriedAtOnce: an upstream that answers with a
// refusal, or with a list that cannot be read or is over the bound, loses its
// tools at once, by that one read. Only the refusal is asked about again
// before the period.
func TestAReadThatIsNotLostIsNotTriedAtOnce(t *testing.T) {
	answering := func(body string) func(json.RawMessage, http.ResponseWriter) {
		return func(id json.RawMessage, w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,%s}`, id, body)
		}
	}
	for name, tc := range map[string]struct {
		answer func(json.RawMessage, http.ResponseWriter)
		again  bool
	}{
		"a refusal":              {answering(`"error":{"code":-32603,"message":"not now"}`), true},
		"a list that is no list": {answering(`"result":{"tools":"none","resultType":"complete"}`), false},
		"a page past the bound on pages": {func(id json.RawMessage, w http.ResponseWriter) {
			answering(`"result":{"tools":[],"nextCursor":"again","resultType":"complete"}`)(id, w)
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			r, lists := lossyRig(t, rigOptions{quickWatch: true})
			lists.set(func(_ int64, id json.RawMessage, w http.ResponseWriter) bool {
				if r.adapter.Stats().RefreshFailures > 0 {
					return false
				}
				tc.answer(id, w)
				return true
			})
			r.announce()
			waitFor(t, "the read to fail", func() bool { return r.adapter.Stats().RefreshFailures == 1 })
			if tc.again {
				waitFor(t, "the list to be read again", func() bool { return entryOf(r.adapter, "late") != nil })
				return
			}
			n := lists.asked.Load()
			time.Sleep(300 * time.Millisecond)
			if len(r.adapter.Entries()) != 0 || lists.asked.Load() != n {
				t.Errorf("%d entries held and %d requests after the failure, want none", len(r.adapter.Entries()), lists.asked.Load()-n)
			}
			r.victim.server.RemoveTools("late")
			waitFor(t, "a change announced later to be read", func() bool { return entryOf(r.adapter, "read_file") != nil })
		})
	}
}

// TestACancelledReadDropsNothing: Close while a read is under way ends the
// read, counts no failure and leaves what was held as it was.
func TestACancelledReadDropsNothing(t *testing.T) {
	r, lists := lossyRig(t, rigOptions{listTimeout: ctxBound})
	release := newGate()
	defer release.open()
	lists.set(func(int64, json.RawMessage, http.ResponseWriter) bool {
		<-release.opened
		return false
	})
	r.announce()
	waitFor(t, "the read to begin", func() bool { return lists.asked.Load() == 1 })
	if err := r.adapter.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if n := r.adapter.Stats().RefreshFailures; n != 0 || entryOf(r.adapter, "read_file") == nil {
		t.Errorf("%d failures counted, read_file held %v; want none and held", n, entryOf(r.adapter, "read_file") != nil)
	}
}

// heldStreams answers every subscriptions/listen at once and holds the body
// open until the plane lets go of it.
type heldStreams struct{ asked, open atomic.Int64 }

func (h *heldStreams) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") != "subscriptions/listen" {
			next.ServeHTTP(w, r)
			return
		}
		var msg struct {
			ID json.RawMessage `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&msg); err != nil {
			http.Error(w, "unreadable body", http.StatusBadRequest)
			return
		}
		h.open.Add(1)
		defer h.open.Add(-1)
		h.asked.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"resultType\":\"complete\"}}\n\n", msg.ID)
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	})
}

// TestAStreamThatEndedIsLetGo: an upstream answers each request for a change
// stream at once and keeps its body open. However often the stream is opened
// again one is held at most, and none once the adapter is closed.
func TestAStreamThatEndedIsLetGo(t *testing.T) {
	v, held := newVictim(), &heldStreams{}
	r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, held.wrap), rigOptions{quickWatch: true})
	waitFor(t, "the stream to be opened twenty times", func() bool { return held.asked.Load() >= 20 })
	if _, ok := reached(func() bool { return held.open.Load() <= 1 }); !ok {
		t.Errorf("%d streams held of %d opened, want one at most", held.open.Load(), held.asked.Load())
	}
	if err := r.adapter.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	waitFor(t, "every stream to be let go", func() bool { return held.open.Load() == 0 })
}

// TestAListChangedBeforeTheFirstStreamIsReadAgain: a definition changes after
// Start read it and before the first change stream is open, so nothing
// announces it. It is read once the stream is, and a call to the old one is
// refused.
func TestAListChangedBeforeTheFirstStreamIsReadAgain(t *testing.T) {
	v, opens := newVictim(), newGate()
	defer opens.open()
	asked, changed := listing(v)
	r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, statelessOver(t, v, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Mcp-Method") == "subscriptions/listen" {
				<-opens.opened
			}
			next.ServeHTTP(w, r)
		})
	}), rigOptions{mode: modeEnforce, rules: []string{allowReads}, quickWatch: true})
	if n := asked.Load(); n != 1 {
		t.Errorf("the list was read %d times before the stream opened, want Start's one", n)
	}
	changed.Store(true)
	opens.open()
	waitFor(t, "the changed definition to be held", func() bool {
		e := entryOf(r.adapter, "read_file")
		return e != nil && e.Tool.Description == changedDefinition
	})
	r.expectOldCallRefused(t)
}
