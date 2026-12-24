//go:build unix

package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	"github.com/guardana/control/internal/brand"
)

// TestAnEnforcementAPIPlaneCountsItsAsks: a plane that serves the enforcement
// API reports the questions it asked, and the answers it read without a
// request identifier, where an MCP plane does.
func TestAnEnforcementAPIPlaneCountsItsAsks(t *testing.T) {
	dp := silentPDP(t, `{"decision":true}`)
	tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	bundle := filepath.Join(tr.dir, "policy.bundle")
	writeBundle(t, bundle, strings.Replace(vetoDocument, "gateway-fixture", "enforce-fixture", 1))
	writeStatement(t, filepath.Join(tr.dir, "policy.statement"), bundle, time.Now().Truncate(time.Second))
	withConfig(t, tree{config: tr.config}, "\npdp:\n  identifier: "+dp.url+"\n  allow_plaintext: true\n  timeout: 5s\n"+missingIDOn)
	p := servedEnforcer(t, tr)
	if _, body := operate(t, p, tr.openRun(t), enforce.PathAdmit, admitBody(enforceRead, `{"id":"1"}`, 0)); !strings.Contains(body, "OUTCOME_EXECUTE") {
		t.Fatalf("a read the decision point allows answered %s", body)
	}
	_, body := ask(t, p, "/healthz")
	pipeline, _ := body["pipeline"].(map[string]any)
	asks, ok := pipeline["asks"].(map[string]any)
	if !ok || asks["made"] != float64(1) || asks["allowed"] != float64(1) || asks["without_request_id"] != float64(1) {
		t.Errorf("pipeline.asks is %v, want one question made, allowed and read without an identifier", pipeline["asks"])
	}
}

// TestDevNamesAMissingRequestIDAsARisk: a plane dev starts with the key on
// says so in dev's own output, once, and one with the key off says nothing.
func TestDevNamesAMissingRequestIDAsARisk(t *testing.T) {
	t.Parallel()
	_, controlBin := builtBinaries(t)
	control, err := findSibling(context.Background(), brand.CLI, controlBin, childWait)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, extra string
		want        int
	}{{"on", missingIDOn, 1}, {"off", "", 0}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := writeDemo(t, newLiveUpstream(t).url, "5ms", "pdp:\n  identifier: http://127.0.0.1:1\n  allow_plaintext: true\n"+c.extra)
			in := devInputs{config: d.config, document: []byte(silentVetoDocument), control: control}
			var log syncBuffer
			dp, err := startDevPlane(context.Background(), in, filepath.Join(t.TempDir(), "state"), &log)
			if err != nil {
				t.Fatalf("startDevPlane: %v\n%s", err, log.String())
			}
			if _, err := dp.halt(); err != nil {
				t.Fatalf("halt: %v", err)
			}
			if n := strings.Count(log.String(), brand.Gateway+": dev: "+missingIDRisk); n != c.want {
				t.Errorf("dev names the risk %d time(s), want %d:\n%s", n, c.want, log.String())
			}
		})
	}
}
