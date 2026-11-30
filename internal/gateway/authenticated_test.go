package gateway_test

import (
	"errors"
	"testing"

	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/reaction"
)

// authenticating is a plane whose listener authenticates each caller, as an
// MCP listener with a token file does.
func authenticating(c *gateway.Config) {
	caps := c.Adapter.Capabilities()
	caps.Authenticates, caps.BindEndUser = true, true
	c.Adapter = fakeAdapter{name: c.Adapter.Name(), caps: caps}
	c.ListenerPrincipal = gateway.SourceAuthenticated
}

// configuredAs is a plane whose listener's configured principal is id.
func configuredAs(id string) func(*gateway.Config) {
	return func(c *gateway.Config) { c.Listener.PrincipalID = id }
}

// callOf is a read requestID whose envelope names principal, under an opened
// run of principal named run, which the listener authenticated as
// authenticated; an empty authenticated is a call nobody authenticated.
func callOf(h *harness, requestID, principal, run, authenticated string) gateway.Disposition {
	r := opened(run, "root-1")
	r.Who.PrincipalID = principal
	a := under(admission(tool(readOf(requestID, principal)), []byte(`{}`)), r)
	a.Authenticated = authenticated
	return h.admitA(a)
}

// TestAPrincipalStopOfOneAuthenticatedUserLeavesAnotherRunning: on a plane
// that authenticates, a stop of alice blocks alice's call and leaves bob's
// running. On a plane whose configured principal is alice, the same stop
// blocks bob's call too, since every call there is the configured
// principal's.
func TestAPrincipalStopOfOneAuthenticatedUserLeavesAnotherRunning(t *testing.T) {
	l := newWideList(t, "tenant-1")
	l.stop(reaction.ScopePrincipal, "alice")
	h := widePlaneOver(t, l, authenticating)
	expectPlaneBlock(t, h, callOf(h, "alice-1", "alice", "run-a", "alice"), verdictDeny, codeSubjectStopped)
	expectExecuted(t, "bob's call", callOf(h, "bob-1", "bob", "run-b", "bob"))

	configured := widePlaneOver(t, l, configuredAs("alice"))
	expectPlaneBlock(t, configured, callOf(configured, "bob-2", "bob", "run-b", ""), verdictDeny, codeSubjectStopped)
	other := widePlaneOver(t, l, configuredAs("carol"))
	expectExecuted(t, "a call on a plane configured as carol", callOf(other, "bob-3", "bob", "run-b", ""))
}

// TestAnUnauthenticatedCallReadsAnActivePrincipalStopAsUnknown: on a plane
// that authenticates, a call nobody authenticated, as every enforcement API
// call is, is INDETERMINATE STOP_STATE_UNAVAILABLE while a principal stop
// is active, though its envelope names the stopped principal or another;
// with the stop lifted, or with only an agent stop of another agent, it
// runs.
func TestAnUnauthenticatedCallReadsAnActivePrincipalStopAsUnknown(t *testing.T) {
	l := newWideList(t, "tenant-1")
	line := l.stop(reaction.ScopePrincipal, "alice")
	h := widePlaneOver(t, l, authenticating)
	for _, named := range []string{"alice", "bob"} {
		expectPlaneBlock(t, h, callOf(h, "unauthenticated-"+named, named, "run-a", ""), verdictIndeterminate, codeStopStateUnavailable)
	}
	l.lift(reaction.ScopePrincipal, "alice", line)
	h = widePlaneOver(t, l, authenticating)
	expectExecuted(t, "an unauthenticated call after the lift", callOf(h, "after-lift", "alice", "run-a", ""))

	agents := newWideList(t, "tenant-1")
	agents.stop(reaction.ScopeAgent, "agent-9")
	h = widePlaneOver(t, agents, authenticating)
	expectExecuted(t, "an unauthenticated call under another agent's stop", callOf(h, "agent-stop", "alice", "run-a", ""))
}

// TestAnAuthenticatedPrincipalIsWhatAPrincipalPauseMatches: on a plane that
// authenticates, a pause of alice pauses alice's call and not bob's, and a
// call nobody authenticated, whatever its envelope names; on a configured
// plane the envelope's principal, which its listener sets, is matched as
// before.
func TestAnAuthenticatedPrincipalIsWhatAPrincipalPauseMatches(t *testing.T) {
	h := build(t, modeEnforce, snapshot(t, allowReads), withRuns(newRuns("root-1")), authenticating)
	h.pause.set(paused(t, `{"kind":"principal","id":"alice"}`))
	expectPlaneBlock(t, h, callOf(h, "alice-1", "alice", "run-a", "alice"), verdictDeny, codePaused)
	expectExecuted(t, "bob's call", callOf(h, "bob-1", "bob", "run-b", "bob"))
	expectPlaneBlock(t, h, callOf(h, "nobody-1", "bob", "run-b", ""), verdictDeny, codePaused)

	configured := build(t, modeEnforce, snapshot(t, allowReads), withRuns(newRuns("root-1")))
	configured.pause.set(paused(t, `{"kind":"principal","id":"alice"}`))
	expectPlaneBlock(t, configured, callOf(configured, "alice-2", "alice", "run-a", ""), verdictDeny, codePaused)
	expectExecuted(t, "bob's call on a configured plane", callOf(configured, "bob-2", "bob", "run-b", ""))
}

// TestThePrincipalSourceIsRefusedUnlessItIsTheAdapters: the zero source and
// one this build lacks refuse the pipeline, and so does a source the
// adapter's listener contradicts; each source over its own adapter builds.
func TestThePrincipalSourceIsRefusedUnlessItIsTheAdapters(t *testing.T) {
	for name, c := range map[string]struct {
		source gateway.PrincipalSource
		authn  bool
		want   error
	}{
		"unset":                                                   {gateway.SourceUnset, false, gateway.ErrPrincipalSource},
		"unset over an authenticating listener":                   {gateway.SourceUnset, true, gateway.ErrPrincipalSource},
		"a source this build lacks":                               {gateway.SourceAuthenticated + 1, true, gateway.ErrPrincipalSource},
		"configured over an authenticating listener":              {gateway.SourceConfigured, true, gateway.ErrPrincipalSource},
		"authenticated over a listener that authenticates nobody": {gateway.SourceAuthenticated, false, gateway.ErrPrincipalSource},
		"configured":                                              {gateway.SourceConfigured, false, nil},
		"authenticated":                                           {gateway.SourceAuthenticated, true, nil},
	} {
		cfg := validConfig(t)
		cfg.ListenerPrincipal = c.source
		if c.authn {
			caps := cfg.Adapter.Capabilities()
			caps.Authenticates, caps.BindEndUser = true, true
			cfg.Adapter = fakeAdapter{name: cfg.Adapter.Name(), caps: caps}
		}
		if _, err := gateway.New(cfg); !errors.Is(err, c.want) || (c.want == nil) != (err == nil) {
			t.Errorf("%s: New = %v, want %v", name, err, c.want)
		}
	}
}
