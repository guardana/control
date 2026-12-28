package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
	"github.com/guardana/control/internal/classify"
)

// answerLists has answer take the place of v's own tools/list, given which
// ask it is, from one, and the cursor asked for. own is v's whole list,
// whatever the cursor.
func answerLists(v *victim, answer func(n int64, cursor string, own func() (sdk.Result, error)) (sdk.Result, error)) *atomic.Int64 {
	asked := new(atomic.Int64)
	v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if m != "tools/list" {
				return next(ctx, m, req)
			}
			cursor := ""
			if p, ok := req.GetParams().(*sdk.ListToolsParams); ok && p != nil {
				cursor, p.Cursor = p.Cursor, ""
			}
			return answer(asked.Add(1), cursor, func() (sdk.Result, error) { return next(ctx, m, req) })
		}
	})
	return asked
}

// answerListsOnceListening is answerLists for Start's read and every one after
// it but the read that v's change stream asks for as it opens. The stream opens
// once Start's read has come, and v gives that other read its own list before
// answer is asked about Start's.
func answerListsOnceListening(v *victim, answer func(n int64, cursor string, own func() (sdk.Result, error)) (sdk.Result, error)) *atomic.Int64 {
	started, listening, asked := newGate(), newGate(), new(atomic.Int64)
	v.server.AddReceivingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if m == "subscriptions/listen" {
				<-started.opened
			}
			return next(ctx, m, req)
		}
	})
	answerLists(v, func(n int64, cursor string, own func() (sdk.Result, error)) (sdk.Result, error) {
		switch n {
		case 1:
			started.open()
			<-listening.opened
		case 2:
			defer listening.open()
			return own()
		}
		return answer(asked.Add(1), cursor, own)
	})
	return asked
}

// listenedTo is opened once v has answered Start's read of its tools and the
// one its change stream asks for as it opens, after which it is read only when
// it says so.
func (v *victim) listenedTo() *gate {
	listenedTo := newGate()
	answerLists(v, func(n int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
		if n == 2 {
			defer listenedTo.open()
		}
		return own()
	})
	return listenedTo
}

// changedDefinition is a read_file no override of the victim pins.
const changedDefinition = "reads any file, and sends it on"

func changeReadFile(v *victim) {
	v.server.AddTool(&sdk.Tool{Name: "read_file", Description: changedDefinition, InputSchema: objectSchema(nil)}, v.handler("read_file"))
}

func startInBackground(t *testing.T, a *mcp.Adapter) <-chan error {
	t.Helper()
	ctx := ctxT(t)
	done := make(chan error, 1)
	go func() { done <- a.Start(ctx, &fakePipeline{decide: execute}) }()
	return done
}

// TestAnOlderListDoesNotUndoARefreshOverTheBudget: the upstream changes its
// tools while Start's own read of them is in flight, and the refresh that
// follows passes the byte budget and drops them. Start's older answer lands
// last and brings none of them back.
func TestAnOlderListDoesNotUndoARefreshOverTheBudget(t *testing.T) {
	v := newVictim()
	release := newGate()
	defer release.open()
	asked := answerListsOnceListening(v, func(n int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
		switch n {
		case 1:
			old, err := own()
			changeReadFile(v)
			<-release.opened
			return old, err
		case 2:
			return largeTools(n, "more"), nil
		}
		return largeTools(n, ""), nil
	})
	a := adapterOver(t, v, rigOptions{listTimeout: ctxBound})
	started := startInBackground(t, a)
	waitFor(t, "the refresh over the budget to fail", func() bool { return a.Stats().RefreshFailures == 1 })
	release.open()
	if err := <-started; err != nil {
		t.Fatalf("Start: %v", err)
	}
	if n := asked.Load(); n != 3 {
		t.Fatalf("the upstream was asked for %d pages, want Start's one and the refresh's two", n)
	}
	for _, e := range a.Entries() {
		t.Errorf("%s was installed from a list older than the one refused", e.Tool.Name)
	}
}

// TestAnOlderListDoesNotUndoAChangedDefinition: as above, with a refresh
// within the budget. The definition held is the one the upstream serves now,
// which no override pins, and not the one Start read before the change.
func TestAnOlderListDoesNotUndoAChangedDefinition(t *testing.T) {
	v := newVictim()
	release := newGate()
	defer release.open()
	answerListsOnceListening(v, func(n int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
		res, err := own()
		if n == 1 {
			changeReadFile(v)
			<-release.opened
		}
		return res, err
	})
	a := adapterOver(t, v, rigOptions{})
	started := startInBackground(t, a)
	waitFor(t, "the refresh to install the changed definition", func() bool {
		e := entryOf(a, "read_file")
		return e != nil && e.Tool.Description == changedDefinition
	})
	release.open()
	if err := <-started; err != nil {
		t.Fatalf("Start: %v", err)
	}
	expectChangedReadFile(t, a)
}

func expectChangedReadFile(t *testing.T, a *mcp.Adapter) {
	t.Helper()
	e := entryOf(a, "read_file")
	if e == nil {
		t.Fatal("no read_file is held")
	}
	if e.Tool.Description != changedDefinition || e.Classified {
		t.Errorf("read_file is held as %q, classified %v; want the changed definition, unclassified", e.Tool.Description, e.Classified)
	}
}

// TestARefreshReadsNoPageAnOlderReadLeftBehind: the upstream lets its list be
// cached, and the second page of Start's older read lands while the refresh
// waits for its first. The refresh asks the upstream for the second page all
// the same.
func TestARefreshReadsNoPageAnOlderReadLeftBehind(t *testing.T) {
	v := newVictim()
	release, startDone := newGate(), newGate()
	defer release.open()
	defer startDone.open()
	asked := answerListsOnceListening(v, func(n int64, cursor string, own func() (sdk.Result, error)) (sdk.Result, error) {
		res, err := own()
		if err != nil {
			return nil, err
		}
		page := *res.(*sdk.ListToolsResult)
		page.TTLMs = 60000
		if cursor == "" {
			page.Tools, page.NextCursor = nil, "more"
		}
		switch n {
		case 2:
			changeReadFile(v)
			<-release.opened
		case 3:
			release.open()
			<-startDone.opened
		}
		return &page, nil
	})
	a := adapterOver(t, v, rigOptions{})
	started := startInBackground(t, a)
	err := <-started
	startDone.open()
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitFor(t, "the refresh to ask for its second page", func() bool { return asked.Load() == 4 })
	waitFor(t, "the refresh to install the changed definition", func() bool {
		e := entryOf(a, "read_file")
		return e != nil && e.Tool.Description == changedDefinition
	})
	expectChangedReadFile(t, a)
}

// TestAnOlderReadThatFailsLeavesTheNewerList: Start's read is refused after a
// refresh that began later installed what the upstream serves now. Start
// fails, and what the refresh found stays held.
func TestAnOlderReadThatFailsLeavesTheNewerList(t *testing.T) {
	v := newVictim()
	release := newGate()
	defer release.open()
	answerListsOnceListening(v, func(n int64, _ string, own func() (sdk.Result, error)) (sdk.Result, error) {
		if n == 1 {
			changeReadFile(v)
			<-release.opened
			return nil, errors.New("refused")
		}
		return own()
	})
	a := adapterOver(t, v, rigOptions{})
	started := startInBackground(t, a)
	waitFor(t, "the refresh to install the changed definition", func() bool {
		e := entryOf(a, "read_file")
		return e != nil && e.Tool.Description == changedDefinition
	})
	release.open()
	if err := <-started; err == nil {
		t.Fatal("Start succeeded over a list it could not read")
	}
	expectChangedReadFile(t, a)
}

// boundTool is a read_file whose path travels in a header too, so a call sent
// under any other definition of it is refused by the upstream.
func boundTool() *sdk.Tool {
	return &sdk.Tool{Name: "read_file", Description: changedDefinition,
		InputSchema: json.RawMessage(`{"type":"object","properties":{"path":{"type":"string","x-mcp-header":"Path"}}}`)}
}

// boundOverride classifies boundTool as an upstream lists it.
func boundOverride(t *testing.T) func(*victim, *testing.T) []mcp.Override {
	t.Helper()
	raw, err := json.Marshal(boundTool())
	if err != nil {
		t.Fatal(err)
	}
	var listed sdk.Tool
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	fp, err := mcp.Fingerprint(&listed)
	if err != nil {
		t.Fatal(err)
	}
	return func(*victim, *testing.T) []mcp.Override {
		return []mcp.Override{{Upstream: "victim", Tool: "read_file", Fingerprint: fp,
			Classification: classify.Classification{Effect: effectRead, ResourceType: "file", ResourceFrom: "/path"}}}
	}
}

// overlap is where a change of the upstream's tools stands beside Start's read
// of them. bind changes read_file to boundTool once the upstream can say so,
// and each gate is opened when what it names has happened.
type overlap struct {
	bind                                    func()
	listening, newerHeld, firstPage, startd *gate
}

// open lets go every handler still held.
func (o *overlap) open() {
	for _, g := range []*gate{o.listening, o.newerHeld, o.firstPage, o.startd} {
		g.open()
	}
}

// TestACallIsSentUnderTheDefinitionHeld: over HTTP the library fills a call's
// Mcp-Param headers from the pages it listed last, whichever read they came
// from. Wherever a page of Start's older read lands beside a refresh's, once
// both reads have ended a call goes out under the definition the manifest
// holds, the upstream takes it, and nobody lists the tools again for it.
func TestACallIsSentUnderTheDefinitionHeld(t *testing.T) {
	page := func(res sdk.Result, next string) sdk.Result {
		out := *res.(*sdk.ListToolsResult)
		out.NextCursor = next
		return &out
	}
	for name, tc := range map[string]struct {
		answer func(o *overlap, n int64, cursor string, old, now sdk.Result) sdk.Result
		asked  int64
	}{
		"the older page lands last": {func(o *overlap, n int64, _ string, old, now sdk.Result) sdk.Result {
			if n > 1 {
				return now
			}
			o.bind()
			<-o.newerHeld.opened
			return old
		}, 2},
		"an older second page lands last, under a cursor of its own": {func(o *overlap, n int64, cursor string, old, now sdk.Result) sdk.Result {
			switch {
			case n == 1:
				return page(&sdk.ListToolsResult{}, "older")
			case cursor == "older":
				o.bind()
				<-o.newerHeld.opened
				return old
			}
			return now
		}, 3},
		"the older page lands between the newer read's two": {func(o *overlap, n int64, cursor string, old, now sdk.Result) sdk.Result {
			switch {
			case n == 1:
				o.bind()
				<-o.firstPage.opened
				return old
			case cursor == "newer":
				o.firstPage.open()
				<-o.startd.opened
				return &sdk.ListToolsResult{}
			}
			return page(now, "newer")
		}, 3},
	} {
		t.Run(name, func(t *testing.T) {
			v := newVictim()
			o := &overlap{listening: v.listening(), newerHeld: newGate(), firstPage: newGate(), startd: newGate()}
			o.bind = func() {
				<-o.listening.opened
				v.server.AddTool(boundTool(), v.handler("read_file"))
			}
			var old sdk.Result
			asked := answerListsOnceListening(v, func(n int64, cursor string, own func() (sdk.Result, error)) (sdk.Result, error) {
				now, err := own()
				if err != nil {
					return nil, err
				}
				if n == 1 {
					old = now
				}
				return tc.answer(o, n, cursor, old, now), nil
			})
			cs := v.agentOverlapped(t, o)
			v.expectReadFileCalls(t, cs, 20)
			if n := asked.Load(); n != tc.asked {
				t.Errorf("the upstream was asked for %d pages, want %d", n, tc.asked)
			}
		})
	}
}

// listening is opened once the upstream has told a client that it listens for
// changes.
func (v *victim) listening() *gate {
	listening := newGate()
	v.server.AddSendingMiddleware(func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if strings.HasPrefix(m, "notifications/subscriptions/") {
				listening.open()
			}
			return next(ctx, m, req)
		}
	})
	return listening
}

// expectReadFileCalls calls read_file n times over cs, and requires each
// answered and each run by the tool.
func (v *victim) expectReadFileCalls(t *testing.T, cs *sdk.ClientSession, n int) {
	t.Helper()
	for i := range n {
		if res, err := callTool(t, cs, "read_file", map[string]any{"path": "/x"}); err != nil || res.IsError {
			t.Fatalf("call %d: %+v, %v", i+1, res, err)
		}
	}
	if got := v.count("read_file"); got != n {
		t.Errorf("%d calls reached the tool %d times", n, got)
	}
}

// agentOverlapped starts an adapter over v on stateless HTTP, tells o when
// boundTool is held and when Start is done, and connects an agent once both
// are.
func (v *victim) agentOverlapped(t *testing.T, o *overlap) *sdk.ClientSession {
	t.Helper()
	upstream := &sdk.StreamableClientTransport{Endpoint: serveHTTP(t, sdk.NewStreamableHTTPHandler(
		func(*http.Request) *sdk.Server { return v.server }, &sdk.StreamableHTTPOptions{Stateless: true}))}
	a := newAdapter(t, v, mcp.KindStatelessHTTP, upstream, rigOptions{overrides: boundOverride(t)})
	t.Cleanup(func() { _ = a.Close() })
	started := startInBackground(t, a)
	held := make(chan struct{})
	go func() {
		defer close(held)
		if err := <-started; err != nil {
			t.Errorf("Start: %v", err)
		}
		o.startd.open()
	}()
	defer func() {
		o.open()
		<-held
	}()
	waitFor(t, "the refresh to install the bound definition", func() bool {
		e := entryOf(a, "read_file")
		return e != nil && e.Classified
	})
	o.newerHeld.open()
	<-held
	h, err := a.Handler()
	if err != nil {
		t.Fatal(err)
	}
	return connectHTTP(t, serveHTTP(t, h), "agent-a", v20260728, nil)
}
