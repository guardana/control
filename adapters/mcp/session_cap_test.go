package mcp_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// TestLiveSessionsAreCapped: with the cap live, a request that would open
// one more session is refused with a status and a body that say nothing of
// the plane, while a live session goes on being served; once one closes, a
// session opens again.
func TestLiveSessionsAreCapped(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 2})
	first := r.connect(t, "agent-a")
	second := r.connect(t, "agent-b")
	resp := openSession(t, r.url)
	if resp.status != http.StatusServiceUnavailable || resp.body != "Service Unavailable\n" || resp.session != "" {
		t.Fatalf("a third session with two live: %d %q session %q, want 503 and nothing more", resp.status, resp.body, resp.session)
	}
	if s := r.adapter.Stats(); s.SessionsRefused != 1 || s.SessionsLive != 2 {
		t.Errorf("stats after one refused open: %d refused, %d live; want 1 and 2", s.SessionsRefused, s.SessionsLive)
	}
	if _, err := callTool(t, second, "read_file", map[string]any{"path": "/x"}); err != nil {
		t.Fatalf("a live session at the cap: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a session to open once one closed", func() bool {
		return openSession(t, r.url).status == http.StatusOK
	})
}

// TestABodyStillArrivingTakesNoPlace: requests whose bodies are still
// arriving hold no place under the cap, so they cannot keep an agent that
// sends a whole initialize out.
func TestABodyStillArrivingTakesNoPlace(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 2})
	trickle(t, r.url)
	trickle(t, r.url)
	time.Sleep(200 * time.Millisecond)
	if got := openSession(t, r.url); got.status != http.StatusOK {
		t.Errorf("an initialize beside two bodies still arriving, under a cap of 2: %d %q", got.status, got.body)
	}
}

// sessionlessBodies are POST bodies that open no session the client can use:
// the library still gives each a session of its own while it serves it.
func sessionlessBodies() []sessionlessBody {
	ping := `{"jsonrpc":"2.0","id":7,"method":"ping"}`
	discover := `{"jsonrpc":"2.0","id":1,"method":"server/discover","params":{"_meta":{` +
		`"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}`
	return []sessionlessBody{
		{"a ping", ping, nil},
		{"a ping after a space", " \n" + ping, nil},
		{"a notification", `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil},
		{"a tools/call", `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"/x"}}}`, nil},
		{"an initialize renamed", strings.Replace(initializeBody, `"initialize"`, `"Initialize"`, 1), nil},
		{"a server/discover", discover, http.Header{"Mcp-Protocol-Version": {v20260728}, "Mcp-Method": {"server/discover"}}},
		{"a batch of pings", "[" + ping + "]", nil},
		{"a body that is not JSON", `{"method":"initialize"`, nil},
		{"a response", `{"jsonrpc":"2.0","id":7,"result":{}}`, nil},
	}
}

type sessionlessBody struct {
	name, body string
	headers    http.Header
}

// TestEverySessionlessRequestIsCounted: at the cap, a POST without a session
// is refused whatever its body says, and one that names the live session is
// served.
func TestEverySessionlessRequestIsCounted(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 1})
	live := openSession(t, r.url)
	if live.status != http.StatusOK || live.session == "" {
		t.Fatalf("the one session: %+v", live)
	}
	bodies := append(sessionlessBodies(),
		sessionlessBody{"an initialize", initializeBody, nil},
		sessionlessBody{"a batch holding an initialize", "[" + initializeBody + "]", nil})
	for i, c := range bodies {
		if got := postWith(t, r.url, c.body, c.headers); got.status != http.StatusServiceUnavailable || got.body != "Service Unavailable\n" {
			t.Errorf("%s at the cap: %d %q, want 503 and nothing more", c.name, got.status, got.body)
		}
		if n := r.adapter.Stats().SessionsRefused; n != int64(i+1) {
			t.Errorf("%s: %d refusals counted, want %d", c.name, n, i+1)
		}
	}
	if got := postWith(t, r.url, `{"jsonrpc":"2.0","id":7,"method":"ping"}`, http.Header{sessionHeader: {live.session}}); got.status != http.StatusOK {
		t.Errorf("a ping on the live session at the cap: %d %q", got.status, got.body)
	}
}

// TestASessionlessRequestLeavesNoSessionBehind: below the cap, a request
// that initializes nothing gives its place back once it is answered.
func TestASessionlessRequestLeavesNoSessionBehind(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 1})
	for _, c := range sessionlessBodies() {
		waitFor(t, c.name+" to find the one place free", func() bool {
			return postWith(t, r.url, c.body, c.headers).status != http.StatusServiceUnavailable
		})
	}
	waitFor(t, "an initialize to find the one place free", func() bool { return openSession(t, r.url).status == http.StatusOK })
}

// TestSessionlessRequestsInFlightFillTheCap: requests the library has given
// a session and not answered yet hold one place each, so exactly the cap is
// served at once and one more is refused; once they are answered every place
// opens a session again.
func TestSessionlessRequestsInFlightFillTheCap(t *testing.T) {
	for _, limit := range []int{1, 3} {
		t.Run(strconv.Itoa(limit), func(t *testing.T) {
			r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: limit})
			h := holdMethod(t, r, "ping")
			ping := `{"jsonrpc":"2.0","id":7,"method":"ping"}`
			for i := range limit {
				h.send(t, r.url, ping, nil)
				h.waitEntered(t, i+1)
			}
			if n := r.adapter.Stats().SessionsLive; n != int64(limit) {
				t.Fatalf("%d sessions live under %d held pings: the pings are not held where the library lists them", n, limit)
			}
			if got := post(t, r.url, ping); got.status != http.StatusServiceUnavailable {
				t.Errorf("a ping past %d in flight: %d %q, want 503", limit, got.status, got.body)
			}
			if n := r.adapter.Stats().SessionsRefused; n != 1 {
				t.Errorf("%d refusals counted, want 1", n)
			}
			h.releaseAll(t)
			for range limit {
				waitFor(t, "an initialize once the pings were answered", func() bool { return openSession(t, r.url).status == http.StatusOK })
			}
			if got := openSession(t, r.url); got.status != http.StatusServiceUnavailable {
				t.Errorf("an initialize past %d live: %d, want 503", limit, got.status)
			}
		})
	}
}

// TestAnInitializeInFlightIsCountedOnce: an initialize the library is still
// answering is one place, not one listed and one opening.
func TestAnInitializeInFlightIsCountedOnce(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 2})
	h := holdMethod(t, r, "initialize")
	h.send(t, r.url, initializeBody, nil)
	h.waitEntered(t, 1)
	h.send(t, r.url, initializeBody, nil)
	h.waitEntered(t, 2)
	if got := openSession(t, r.url); got.status != http.StatusServiceUnavailable {
		t.Errorf("a third initialize under a cap of 2: %d, want 503", got.status)
	}
	h.releaseAll(t)
	if got := openSession(t, r.url); got.status != http.StatusServiceUnavailable {
		t.Errorf("a third initialize with two live: %d, want 503", got.status)
	}
}

// TestARequestOnASessionTakesNoPlace: a request in flight on a live session
// is that session's, so another session still opens beside it.
func TestARequestOnASessionTakesNoPlace(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 2})
	live := openSession(t, r.url)
	h := holdMethod(t, r, "ping")
	h.send(t, r.url, `{"jsonrpc":"2.0","id":7,"method":"ping"}`, http.Header{sessionHeader: {live.session}})
	h.waitEntered(t, 1)
	if got := openSession(t, r.url); got.status != http.StatusOK {
		t.Errorf("a second session of two beside a request on the first: %d %q", got.status, got.body)
	}
	h.releaseAll(t)
}

// held keeps every request for one method inside the library's own session,
// before it is answered.
type held struct {
	entered atomic.Int64
	release chan struct{}
	once    sync.Once
	sent    int
	answers chan error
}

func holdMethod(t *testing.T, r *rig, method string) *held {
	t.Helper()
	h := &held{release: make(chan struct{}), answers: make(chan error, 16)}
	t.Cleanup(h.open)
	mcp.Intercept(r.adapter, func(next sdk.MethodHandler) sdk.MethodHandler {
		return func(ctx context.Context, m string, req sdk.Request) (sdk.Result, error) {
			if m == method {
				h.entered.Add(1)
				<-h.release
			}
			return next(ctx, m, req)
		}
	})
	return h
}

func (h *held) open() { h.once.Do(func() { close(h.release) }) }

// send posts body and leaves its answer to releaseAll.
func (h *held) send(t *testing.T, url, body string, headers http.Header) {
	t.Helper()
	h.sent++
	ctx := ctxT(t)
	go func() {
		got, err := tryPost(ctx, url, body, headers)
		if err == nil && got.status != http.StatusOK {
			err = fmt.Errorf("status %d: %s", got.status, got.body)
		}
		h.answers <- err
	}()
}

func (h *held) waitEntered(t *testing.T, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("request %d to be held in flight", n), func() bool { return h.entered.Load() == int64(n) })
}

// releaseAll lets every held request go and fails unless each was answered.
func (h *held) releaseAll(t *testing.T) {
	t.Helper()
	h.open()
	for range h.sent {
		if err := <-h.answers; err != nil {
			t.Errorf("a request held in flight: %v", err)
		}
	}
}

// TestAStatelessListenerIsNotCapped: a stateless listener keeps no session,
// so a cap forced onto it changes nothing: while a slow call holds the
// request's own session, another call and an initialize are both answered.
func TestAStatelessListenerIsNotCapped(t *testing.T) {
	r := newRig(t, mcp.KindStatelessHTTP, rigOptions{forceSessionCap: 1})
	agent := r.connect(t, "agent-a")
	slow := make(chan error, 1)
	go func() {
		_, err := agent.CallTool(ctxT(t), &sdk.CallToolParams{Name: "slow", Arguments: map[string]any{"path": "/x"}})
		slow <- err
	}()
	waitFor(t, "the slow call to reach the upstream", func() bool { return r.victim.count("slow") == 1 })
	if _, err := callTool(t, agent, "read_file", map[string]any{"path": "/x"}); err != nil {
		t.Errorf("a call beside a slow one: %v", err)
	}
	if got := openSession(t, r.url); got.status == http.StatusServiceUnavailable {
		t.Errorf("an initialize beside a slow call was refused at a cap: %q", got.body)
	}
	if err := <-slow; err != nil {
		t.Errorf("the slow call: %v", err)
	}
}

// TestAnIdledOutSessionFreesItsPlace: a session the listener ends for its
// idleness leaves the cap as one closed by its client does.
func TestAnIdledOutSessionFreesItsPlace(t *testing.T) {
	r := newRig(t, mcp.KindStatefulHTTP, rigOptions{maxSessions: 1, sessionIdle: 300 * time.Millisecond})
	if got := openSession(t, r.url).status; got != http.StatusOK {
		t.Fatalf("the one session: %d", got)
	}
	if got := openSession(t, r.url).status; got != http.StatusServiceUnavailable {
		t.Fatalf("a second session at a cap of one: %d", got)
	}
	waitFor(t, "a session to open once the first idled out", func() bool {
		return openSession(t, r.url).status == http.StatusOK
	})
}

type initialized struct {
	status        int
	body, session string
}

// initializeBody opens a session at the revision a stateful listener serves.
const initializeBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"` + v20251125 +
	`","capabilities":{},"clientInfo":{"name":"raw-agent","version":"0"}}}`

// openSession sends one initialize without a session, as a client opening one
// does.
func openSession(t *testing.T, url string) initialized {
	t.Helper()
	return post(t, url, initializeBody)
}

// post sends body without a session.
func post(t *testing.T, url, body string) initialized {
	t.Helper()
	return postWith(t, url, body, nil)
}

// postWith sends body without a session, with headers beside the ones every
// POST carries.
func postWith(t *testing.T, url, body string, headers http.Header) initialized {
	t.Helper()
	got, err := tryPost(ctxT(t), url, body, headers)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func tryPost(ctx context.Context, url, body string, headers http.Header) (initialized, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		return initialized{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	for k, vs := range headers {
		req.Header[k] = vs
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return initialized{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return initialized{}, err
	}
	return initialized{status: resp.StatusCode, body: string(raw), session: resp.Header.Get(sessionHeader)}, nil
}

// sessionHeader is the header the library names a session in.
const sessionHeader = "Mcp-Session-Id"
