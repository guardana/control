//go:build unix

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"slices"
	"testing"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reaction"
)

// codeStopStateUnavailable is the plane's code for a call it blocked because
// the stop state was unknown.
const codeStopStateUnavailable = "STOP_STATE_UNAVAILABLE"

// writeRetiredRoute writes in dir a v1alpha1 route of the listener's tenant
// under the fixture's rule, signed by the route key as route sign once
// signed one.
func writeRetiredRoute(t *testing.T, dir string) {
	t.Helper()
	doc, err := canon.Canonicalize(map[string]any{
		"kind": reaction.RetiredRouteKind, "route_id": fixtureRouteID, "serial": 1, "tenant_id": runsTenant, "scope": "run",
		"lift_public_key": base64.StdEncoding.EncodeToString(liftSigningKey().Public().(ed25519.PublicKey)),
		"rules": []any{map[string]any{"procedure_id": "refund", "version": "3", "digest": fixtureProcedure,
			"rule_id": fixtureRule, "rule_version": "1", "expires_seconds": 3600}},
	})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := bundle.SignBytesAs(reaction.RoutePayloadType, doc, routeSigningKey())
	if err != nil {
		t.Fatal(err)
	}
	writeEnvelope(t, dir, reaction.Envelope{PayloadType: reaction.RoutePayloadType, Payload: doc,
		Signatures: []reaction.Signature{{KeyID: policykey.KeyID(routeSigningKey().Public().(ed25519.PublicKey)), Signature: sig}}})
}

// TestAPlaneOverARetiredRouteBlocksEveryCall runs the built plane over a
// v1alpha1 route its route key signed: it starts, its stop state is unknown
// for another format version, and a run's call is refused
// STOP_STATE_UNAVAILABLE before it reaches the upstream. The same plane over
// the v1alpha4 route runs the call.
func TestAPlaneOverARetiredRouteBlocksEveryCall(t *testing.T) {
	t.Run("the control", func(t *testing.T) {
		rp := newRunsPlane(t, "stateless_http")
		rp.withRoute()
		sp := rp.start()
		agent := agentUnder(t, sp.listen, rp.open().token)
		expectRan(t, "a call over the v1alpha4 route", callTool(t, agent, toolReadTicket))
	})
	rp := newRunsPlane(t, "stateless_http")
	rp.withRoute()
	writeRetiredRoute(t, rp.dir)
	sp := rp.start()
	if s := stopsHealth(t, sp.health); s.State != "unknown" || s.Cause != string(reaction.CauseVersion) {
		t.Errorf("/healthz stops = %s, %q; want unknown, %q", s.State, s.Cause, reaction.CauseVersion)
	}
	agent := agentUnder(t, sp.listen, rp.open().token)
	res := callTool(t, agent, toolReadTicket)
	codes, _ := planeFields(res.Meta)["reason_codes"].([]any)
	if !res.IsError || !slices.Contains(codes, any(codeStopStateUnavailable)) {
		t.Fatalf("a call over a v1alpha1 route: isError %v, codes %v", res.IsError, codes)
	}
	if n := rp.up.count(toolReadTicket); n != 0 {
		t.Errorf("the blocked call reached the upstream %d times", n)
	}
}
