//go:build unix

// Writes the health answers the upgrade test reads, with this release's own
// planes and handlers. Run inside an export of v0.24.0, as ../README.md says.
package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/evidence/checkpoint"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction/stoplist"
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

	// The same plane once neither file can be read.
	for _, path := range []string{stopped.cfg.Resolve(stopped.cfg.Pause.File), filepath.Join(stopped.cfg.Resolve(stopped.cfg.Reaction.Stops), stoplist.FileName)} {
		if err := os.WriteFile(path, []byte("neither a pause file nor a stop list\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	stopped.poller.Poll()
	stopped.stops.poller.Poll()
	keep("unread", stopped)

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

	keep("checkpoints", checkpointsKept(t))

	// A read closed with other bytes than were authorized halts the plane,
	// and a closed spool cannot report on itself and stops the exporter.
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
	halted.export(t.Context())
	keep("halted", halted)
}

// checkpointsKept is a plane whose floor stood at checkpoint 7: it shipped a
// chain of three lines and two checkpoints, kept a third it could raise no
// floor to, and then failed four times to keep one.
func checkpointsKept(t *testing.T) *plane {
	t.Helper()
	tr := newTree(t)
	signCheckpoints(t, tr, testCheckpointKey)
	floor := filepath.Join(tr.dir, "cpfloor")
	if _, err := policystate.RaiseCheckpoint(t.Context(), floor, treeScope, 7, checkpoint.Digest([]byte("the seventh"))); err != nil {
		t.Fatal(err)
	}
	c := collectFor(t, filepath.Join(shortTempDir(t), "trail"))
	exportTo(t, c.url)
	setEnv(t, "export.headers.Authorization", "Bearer "+collectToken)
	p, err := buildOneAccount(t, tr)
	if err != nil {
		t.Fatal(err)
	}
	requireSigning(t, p.checkpoints)
	for _, line := range proposalChain(t, "req-1", 3) {
		if err := p.evidenceSink().Append(t.Context(), line); err != nil {
			t.Fatal(err)
		}
	}
	p.checkpoints.stop()
	p.checkpoints.stop()
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() { p.export(ctx) })
	wg.Go(func() { _ = p.checkpoints.export.Run(ctx) })
	for deadline := time.Now().Add(30 * time.Second); p.checkpoints.export.Stats().Accepted < 2 || p.exporter.Stats().Acknowledged < 3; {
		if time.Now().After(deadline) {
			t.Fatalf("shipped %+v and %+v", p.checkpoints.export.Stats(), p.exporter.Stats())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	wg.Wait()
	c.stop(t)
	if err := os.RemoveAll(floor); err != nil {
		t.Fatal(err)
	}
	p.checkpoints.stop()
	if err := p.checkpoints.log.Close(); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		p.checkpoints.stop()
	}
	return p
}
