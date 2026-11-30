package main

import (
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/reaction"
)

// The three planes a principal stop or pause is judged on: an MCP listener
// that authenticates nobody, one that authenticates from a token file, and
// the enforcement API.
const (
	reachNone           = "an MCP listener without an authenticator"
	reachAuthenticating = "an MCP listener that authenticates each caller"
	reachEnforce        = "the enforcement API"
)

// reachConfig is a plane of tenant acme whose listener is the configured
// principal agent-runner and agent orders-assistant, on the plane named.
func reachConfig(plane string) *gatewayconfig.Config {
	cfg := &gatewayconfig.Config{TenantID: "acme", ProjectID: "orders"}
	cfg.Listener.Kind, cfg.Listener.AuthenticatorKind = gatewayconfig.ListenerStatelessHTTP, "none"
	cfg.Listener.PrincipalID, cfg.Listener.AgentID = "agent-runner", "orders-assistant"
	switch plane {
	case reachAuthenticating:
		cfg.Listener.AuthenticatorKind = "token_file"
	case reachEnforce:
		cfg.Listener.Kind = gatewayconfig.ListenerEnforceAPI
	}
	return cfg
}

// TestAPrincipalStopIsUnheldOnlyWhereNoCallCarriesItsPrincipal: without an
// authenticator only a stop of the configured principal is held; with a
// token file a stop of an authenticated principal is held and one of the
// configured principal, which no authenticated call carries, is not; on the
// enforcement API every call carries no principal, so every principal stop
// of the plane's tenant is held. Another tenant's stop is unheld on each,
// and an agent stop is judged by the configured agent on each.
func TestAPrincipalStopIsUnheldOnlyWhereNoCallCarriesItsPrincipal(t *testing.T) {
	stop := func(id, tenant, scope, subject string) reaction.Entry {
		return reaction.Entry{Line: 2, Stop: reaction.Stop{EntryID: id, TenantID: tenant, ProjectID: "orders", Scope: scope,
			Subject: subject, RunID: "run-1", ExpiresAt: time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC)}}
	}
	entries := []reaction.Entry{
		stop("e-alice", "acme", reaction.ScopePrincipal, "alice"),
		stop("e-runner", "acme", reaction.ScopePrincipal, "agent-runner"),
		stop("e-elsewhere", "other", reaction.ScopePrincipal, "alice"),
		stop("e-agent", "acme", reaction.ScopeAgent, "orders-assistant"),
		stop("e-other-agent", "acme", reaction.ScopeAgent, "billing-assistant"),
	}
	for plane, want := range map[string][]string{
		reachNone:           {"e-alice", "e-elsewhere", "e-other-agent"},
		reachAuthenticating: {"e-runner", "e-elsewhere", "e-other-agent"},
		reachEnforce:        {"e-elsewhere", "e-other-agent"},
	} {
		unheld, unread := unheldStops(nil, reachConfig(plane), entries)
		var got []string
		for _, e := range unheld {
			got = append(got, e.EntryID)
		}
		if !slices.Equal(got, want) || len(unread) != 0 {
			t.Errorf("%s: unheld %v, unread %d; want %v and none", plane, got, len(unread), want)
		}
	}
}

// TestAPrincipalPauseCoversTheCallsThatCarryItsPrincipal: without an
// authenticator a pause of the configured principal covers every call and
// one of another covers none; with a token file a pause of an authenticated
// principal covers some calls and one of the configured principal none, with
// the reason; on the enforcement API a principal pause of anyone covers every
// call, with the reason. An agent pause is judged by the configured agent on
// each.
func TestAPrincipalPauseCoversTheCallsThatCarryItsPrincipal(t *testing.T) {
	entries := []pause.Entry{
		{ID: "p-alice", Scope: pause.Scope{Kind: pause.ScopePrincipal, ID: "alice"}},
		{ID: "p-runner", Scope: pause.Scope{Kind: pause.ScopePrincipal, ID: "agent-runner"}},
		{ID: "p-agent", Scope: pause.Scope{Kind: pause.ScopeAgent, ID: "orders-assistant"}},
	}
	for plane, want := range map[string]map[string]cover{
		reachNone: {"p-alice": {share: coverNone}, "p-runner": {share: coverAll}, "p-agent": {share: coverAll}},
		reachAuthenticating: {"p-alice": {share: coverSome}, "p-runner": {coverNone, "listener.principal.id, which no authenticated call carries"},
			"p-agent": {share: coverAll}},
		reachEnforce: {"p-alice": {coverAll, "the enforcement API authenticates no caller, so no call carries a principal"},
			"p-runner": {coverAll, "the enforcement API authenticates no caller, so no call carries a principal"}, "p-agent": {share: coverAll}},
	} {
		got := coverage(entries, reachConfig(plane), nil, nil, time.Now())
		for id, w := range want {
			if got[id] != w {
				t.Errorf("%s: %s covers %+v, want %+v", plane, id, got[id], w)
			}
		}
	}
}
