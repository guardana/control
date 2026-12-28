package mcp_test

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
)

// legacyBehind serves v to clients of 2025-11-25 behind wrap, and offers no
// stream.
func legacyBehind(t *testing.T, v *victim, wrap func(http.Handler) http.Handler) *sdk.StreamableClientTransport {
	t.Helper()
	h := wrap(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return v.server }, nil))
	return &sdk.StreamableClientTransport{Endpoint: serveHTTP(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			http.Error(w, "no stream here", http.StatusMethodNotAllowed)
			return
		}
		h.ServeHTTP(w, r)
	}))}
}

// TestALostReadCanEndAnOlderSession: on 2025-11-25 the library ends the whole
// session over an answer it cannot read to its end, or a 404 that is no
// JSON-RPC answer. One such answer to a read drops the upstream's tools, which
// stay dropped though it answers again, and a call to one is refused as
// unclassified. A server that is unavailable once ends no session.
func TestALostReadCanEndAnOlderSession(t *testing.T) {
	const listTimeout = 3 * time.Second
	cut := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"jsonrpc":"2.0","id":`)
	}
	for name, tc := range map[string]struct {
		lose func(http.ResponseWriter)
		ends bool
	}{
		"the body is cut": {cut, true},
		"the body is still arriving at the list timeout": {func(w http.ResponseWriter) {
			cut(w)
			_ = http.NewResponseController(w).Flush()
			time.Sleep(listTimeout + time.Second)
		}, true},
		"a plain 404":               {func(w http.ResponseWriter) { http.Error(w, "nothing here", http.StatusNotFound) }, true},
		"the server is unavailable": {func(w http.ResponseWriter) { http.Error(w, "busy", http.StatusServiceUnavailable) }, false},
	} {
		t.Run(name, func(t *testing.T) {
			v, lists := newVictim(), &listRequests{}
			r := rigOverUpstream(t, v, mcp.KindStatelessHTTP, v20260728, legacyBehind(t, v, lists.wrap),
				rigOptions{mode: modeEnforce, rules: []string{allowReads}, quickWatch: true, listRefresh: 50 * time.Millisecond, listTimeout: listTimeout})
			lists.set(func(n int64, _ json.RawMessage, w http.ResponseWriter) bool {
				if n == 1 {
					tc.lose(w)
				}
				return n == 1
			})
			if !tc.ends {
				waitFor(t, "two reads after the one lost", func() bool { return lists.asked.Load() >= 4 })
				if n := r.adapter.Stats().RefreshFailures; n != 0 || entryOf(r.adapter, "read_file") == nil {
					t.Errorf("%d failures counted, read_file held %v; want none and held", n, entryOf(r.adapter, "read_file") != nil)
				}
				return
			}
			failed := func(n int64) {
				waitFor(t, "a read to fail", func() bool { return r.adapter.Stats().RefreshFailures >= n })
			}
			failed(1)
			// The session can end while the second try of that read is on its way,
			// so a request more than the one lost may have arrived by now.
			before := lists.asked.Load()
			failed(4)
			if n, more := len(r.adapter.Entries()), lists.asked.Load()-before; n != 0 || more != 0 {
				t.Errorf("%d tools held and %d requests made since the read failed, want none of either", n, more)
			}
			r.expectOldCallRefused(t)
		})
	}
}
