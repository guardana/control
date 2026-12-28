//go:build unix

// Writes the health answers the upgrade test reads, with this release's own
// planes and handlers. Run inside an export of v0.24.0, as ../README.md says.
package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
)

func TestWriteUpgradeHealthAnswers(t *testing.T) {
	out := os.Getenv("UPGRADE_HEALTH")
	if out == "" {
		t.Skip("UPGRADE_HEALTH names the directory the answers are written in")
	}
	// GET /healthz answers counted and health.socket whole.
	keep := func(name string, p *plane) {
		for shape, answer := range map[string]http.HandlerFunc{"counted": p.serveHealth, "whole": p.serveWholeHealth} {
			rec := httptest.NewRecorder()
			answer(rec, httptest.NewRequest(http.MethodGet, "/healthz", nil))
			if err := os.WriteFile(filepath.Join(out, name+"-"+shape+".json"), rec.Body.Bytes(), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	built := func(p *plane, err error) *plane {
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	stopped, _, _ := stoppedRuns(t, "", "")
	keep("stopped", stopped)
	keep("signed-stops", built(buildOneAccount(t, signedStopsTree(t))))
	keep("signed-pause", built(buildOneAccount(t, signedPauseTree(t))))

	// A close judged while the plane's roster is below its floor is in doubt.
	tr, admin := signedRunsTree(t)
	rec, token := openSignedRun(t, tr, admin, "alice")
	runs := built(buildOneAccount(t, tr))
	if _, _, err := admin.CloseSigned(t.Context(), rec.ID, time.Now(), runSigner("alice"), takesAny{}); err != nil {
		t.Fatal(err)
	}
	raiseFloorAbove(t, tr)
	if err := resolveOn(t, runs, token); err == nil {
		t.Fatal("a run whose close is in doubt was resolved")
	}
	keep("signed-runs", runs)

	// One execution left open and one call denied.
	api := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	enforcer := servedEnforcer(t, api)
	run := api.openRun(t)
	executedHandle(t, enforcer, run, enforceRead, `{"id":"1"}`)
	if status, body := operate(t, enforcer, run, enforce.PathAdmit, admitBody(enforceRefund, `{"id":"1"}`, 0)); status != http.StatusOK {
		t.Fatalf("the refund was answered %d %s", status, body)
	}
	keep("enforce", enforcer)

	// A read closed with other bytes than were authorized halts the plane,
	// and a closed spool cannot report on itself.
	halted := newTree(t).plane(t)
	d := halted.pipeline.Admit(t.Context(), gateway.Admission{Envelope: readEnvelope(), Arguments: []byte(`{"id":"ord-1"}`)})
	if d.Action != core.Execute {
		t.Fatalf("the read was not allowed: %v", d.Decision)
	}
	if err := halted.pipeline.Close(t.Context(), d, []byte(`{"id":"ord-2"}`),
		&controlv1.ActionResult{Status: controlv1.ResultStatus_RESULT_STATUS_SUCCESS}); err == nil {
		t.Fatal("Close took bytes that were not authorized")
	}
	if err := halted.spool.Close(); err != nil {
		t.Fatal(err)
	}
	keep("halted", halted)
}
