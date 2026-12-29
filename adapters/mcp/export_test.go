package mcp

import (
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ForceSessionCap sets a's cap on sessions past New's checks, so a test can
// show the cap is not applied where New refuses one.
func ForceSessionCap(a *Adapter, n int) { a.cfg.Listener.MaxSessions = n }

// Intercept puts m around a's own middleware, so a test can hold a request
// the library has already given a session.
func Intercept(a *Adapter, m mcp.Middleware) { a.server.AddReceivingMiddleware(m) }

// QuickWatch has a wait milliseconds where it would wait seconds before it
// opens a change stream, or reads a list, again.
func QuickWatch(a *Adapter) {
	a.pace.first, a.pace.most = 20*time.Millisecond, 20*time.Millisecond
}

// ReadTimes reports whether at least n reads of the upstreams' tool lists have
// begun and the last to begin has ended, with the lists shaped before it
// dropped. It says nothing of an earlier read, which another upstream may still
// be answering.
func ReadTimes(a *Adapter, n uint64) bool {
	a.manifest.mu.RLock()
	begun, generation, last := a.manifest.begun, a.manifest.generation, uint64(0)
	for _, number := range a.manifest.installed {
		last = max(last, number)
	}
	a.manifest.mu.RUnlock()
	a.lists.mu.Lock()
	defer a.lists.mu.Unlock()
	return begun >= n && last == begun && a.lists.generation == generation
}
