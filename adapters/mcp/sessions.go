package mcp

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sessionHeader names the stateful session a request belongs to; the library
// gives a POST without it a session of its own.
const sessionHeader = "Mcp-Session-Id"

// sessionCap refuses a sessionless POST while limit places are taken. The
// library gives every such POST a session before it reads the message, and
// closes it after the answer unless the message initialized it. live is the
// ids of the sessions the library lists; serving counts the POSTs admitted
// and not yet returned, whose sessions live may list already; opened is the
// listed sessions that hold a place of their own: those whose opening POST has
// returned, and those no POST accounts for. While every listed session is a
// POST's, a place is a POST being served or an opened session, never both.
//
// A session nobody opened is taken for a POST's while that many POSTs are
// being served and not yet listed, and then holds no place. So the sessions
// can pass the limit by at most the POSTs being served. Once those return,
// every listed session holds a place, and none is admitted until there is one.
type sessionCap struct {
	limit   int
	live    func() []string
	refused *atomic.Int64

	mu      sync.Mutex
	serving int
	opened  map[string]struct{}
}

// admit takes a place, or reports that none is left. A listed session not in
// opened is taken for that of a POST being served. When there are more of
// them than POSTs, some are nobody's; the list does not say which, so each
// takes a place beside the POSTs'.
func (c *sessionCap) admit() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	opened := make(map[string]struct{}, len(c.opened))
	var unclaimed []string
	for _, id := range c.live() {
		if _, ok := c.opened[id]; ok {
			opened[id] = struct{}{}
		} else {
			unclaimed = append(unclaimed, id)
		}
	}
	if len(unclaimed) > c.serving {
		for _, id := range unclaimed {
			opened[id] = struct{}{}
		}
	}
	c.opened = opened
	if len(opened)+c.serving >= c.limit {
		return false
	}
	c.serving++
	return true
}

// settle ends a POST's own place; the session its answer named, if the library
// kept it, holds the place from then on.
func (c *sessionCap) settle(session string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.serving--
	if session != "" {
		c.opened[session] = struct{}{}
	}
}

// handler reads a sessionless POST's body before it counts the request, so a
// body still arriving holds no place, and the library, which opens a session
// before it reads a body, sees none until the body is whole. What the body
// says decides nothing. A refusal says only its status, nothing of the cap or
// of how many sessions are live.
func (c *sessionCap) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get(sessionHeader) != "" {
			next.ServeHTTP(w, r)
			return
		}
		body, status := readBody(w, r)
		if status != 0 {
			http.Error(w, http.StatusText(status), status)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		if !c.admit() {
			c.refused.Add(1)
			http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
			return
		}
		defer func() { c.settle(w.Header().Get(sessionHeader)) }()
		next.ServeHTTP(w, r)
	})
}

// readBody reads a body under the library's own bound on its size, and
// returns the status to refuse it with when it cannot.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, mcp.DefaultMaxRequestBodyBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		return nil, http.StatusRequestEntityTooLarge
	case err != nil:
		return nil, http.StatusBadRequest
	}
	return body, 0
}

// capSessions bounds the live sessions of a stateful listener.
func (a *Adapter) capSessions(next http.Handler) http.Handler {
	c := &sessionCap{limit: a.sessionLimit(), live: a.sessionIDs, refused: &a.sessionsRefused}
	return c.handler(next)
}

// sessionIDs names the sessions the server holds.
func (a *Adapter) sessionIDs() []string {
	var ids []string
	for s := range a.server.Sessions() {
		ids = append(ids, s.ID())
	}
	return ids
}

// liveSessions counts the sessions the server holds.
func (a *Adapter) liveSessions() int { return len(a.sessionIDs()) }

// sessionLimit is the configured cap on live sessions, or the default.
func (a *Adapter) sessionLimit() int {
	if a.cfg.Listener.MaxSessions > 0 {
		return a.cfg.Listener.MaxSessions
	}
	return DefaultMaxSessions
}
