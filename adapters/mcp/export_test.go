package mcp

import "github.com/modelcontextprotocol/go-sdk/mcp"

// ForceSessionCap sets a's cap on sessions past New's checks, so a test can
// show the cap is not applied where New refuses one.
func ForceSessionCap(a *Adapter, n int) { a.cfg.Listener.MaxSessions = n }

// Intercept puts m around a's own middleware, so a test can hold a request
// the library has already given a session.
func Intercept(a *Adapter, m mcp.Middleware) { a.server.AddReceivingMiddleware(m) }
