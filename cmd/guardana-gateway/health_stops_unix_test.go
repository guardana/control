//go:build unix

package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/runs"
)

// forgeRecord rewrites the signed record at path to name project, signed by
// mallory, whom no roster of these tests names.
func forgeRecord(t *testing.T, path, project string) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	var env struct {
		PayloadType string              `json:"payloadType"`
		Payload     []byte              `json:"payload"`
		Signatures  []map[string]string `json:"signatures"`
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(env.Payload, &body); err != nil {
		t.Fatal(err)
	}
	mallory := runSigner("mallory")
	body["project_id"], body["keyId"] = project, mallory.KeyID
	if env.Payload, err = canon.Canonicalize(body); err != nil {
		t.Fatal(err)
	}
	sig, err := mallory.Sign(env.PayloadType, env.Payload)
	if err != nil {
		t.Fatal(err)
	}
	env.Signatures = []map[string]string{{"keyid": mallory.KeyID, "sig": base64.StdEncoding.EncodeToString(sig)}}
	if raw, err = json.Marshal(env); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, raw)
}

// signedRunOf opens a run of project signed by alice, the rest of its identity
// the listener's, and returns it with the path of its record.
func signedRunOf(t *testing.T, tr tree, a *runs.Admin, project string) (runs.Record, string) {
	t.Helper()
	who := listenerRunIdentity(tr.load(t))
	rec, _, err := a.OpenSigned(t.Context(), runs.OpenRequest{Who: runs.Identity{
		ProjectID: project, TenantID: who.TenantID, PrincipalType: who.PrincipalType, PrincipalID: who.PrincipalID, AgentID: who.AgentID,
	}, TTL: time.Hour, Now: time.Now()}, runSigner("alice"), takesAny{})
	if err != nil {
		t.Fatal(err)
	}
	return rec, filepath.Join(tr.dir, "runs", runs.RecordsDir, rec.ID+".run.json")
}

// TestAStopOfAForgedRecordIsJudgedByTheScopeItNames: a stopped run's record
// is replaced by one mallory signs. Naming this plane's project it is unread.
// Naming another it is counted unheld, as a genuine record of that project
// is, though this plane's own run is stopped: a scope answer is not
// authenticated.
func TestAStopOfAForgedRecordIsJudgedByTheScopeItNames(t *testing.T) {
	forge := func(project string) func(*testing.T, string) {
		return func(t *testing.T, path string) { t.Helper(); forgeRecord(t, path, project) }
	}
	for name, c := range map[string]struct {
		project        string
		spoil          func(t *testing.T, path string)
		lookup         error
		unheld, unread int
	}{
		"genuine, of this project":    {project: "orders"},
		"genuine, of another project": {project: "elsewhere", lookup: runs.ErrOtherScope, unheld: 1},
		"forged for this project":     {project: "orders", spoil: forge("orders"), lookup: runs.ErrUnauthenticated, unread: 1},
		// A judge that authenticates a record before it answers for its scope
		// must flip this case to unread.
		"forged for another project": {project: "orders", spoil: forge("elsewhere"), lookup: runs.ErrOtherScope, unheld: 1},
		"no record": {project: "orders", spoil: func(t *testing.T, path string) {
			t.Helper()
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, lookup: runs.ErrNoRun, unheld: 1},
	} {
		t.Run(name, func(t *testing.T) {
			tr, a := signedRunsTree(t)
			if own := tr.load(t).ProjectID; own != "orders" {
				t.Fatalf("the plane's project is %q, want orders", own)
			}
			rec, path := signedRunOf(t, tr, a, c.project)
			p, err := buildOneAccount(t, tr)
			if err != nil {
				t.Fatal(err)
			}
			if c.spoil != nil {
				c.spoil(t, path)
			}
			if _, err := p.runsDir.Lookup(t.Context(), rec.ID); !errors.Is(err, c.lookup) {
				t.Fatalf("Lookup = %v, want %v", err, c.lookup)
			}
			stop := reaction.Entry{Line: 2, Stop: reaction.Stop{Scope: reaction.ScopeRun, Subject: rec.ID, RunID: rec.ID, TenantID: rec.Who.TenantID}}
			unheld, unread := unheldStops(p.runsDir, p.cfg, p.listenerAuth, []reaction.Entry{stop}, time.Now())
			if len(unheld) != c.unheld || len(unread) != c.unread {
				t.Errorf("%d unheld and %d unread, want %d and %d", len(unheld), len(unread), c.unheld, c.unread)
			}
		})
	}
}
