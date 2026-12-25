package mcp

import (
	"maps"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ReplaceUpstream makes cs a's session with the upstream called name and
// returns the one it had, so a test can hand the adapter an answer the
// library would not decode from the wire.
func ReplaceUpstream(a *Adapter, name string, cs *mcp.ClientSession) *mcp.ClientSession {
	a.mu.Lock()
	defer a.mu.Unlock()
	was := a.upstreams[name]
	a.upstreams = maps.Clone(a.upstreams)
	a.upstreams[name] = cs
	return was
}

// ForceNoScan takes a's secret set away past New's checks, so a test can
// show what an answer no scan ran over becomes.
func ForceNoScan(a *Adapter) { a.cfg.Secrets = nil }
