package main

import (
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/detector"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/trust"
)

// foreignScan is the detector of the tree home, under the same id and key,
// admitted to another tenant or project: its descriptor, at a serial above
// home's, its own detector floor, its own findings log, not made yet, and
// batch 2, which its own import takes and home's floor and log would count
// as the next.
type foreignScan struct {
	importTree
	tenant, project string
	batchPath       string
}

// newForeignScan makes the foreign scan beside home, its descriptor signed
// by signer, the words detector sign takes for a key and its trust.
func newForeignScan(t *testing.T, home importTree, tenant, project string, signer ...string) foreignScan {
	t.Helper()
	at := func(name string) string { return filepath.Join(home.dir, "foreign-"+name) }
	f := foreignScan{importTree: home, tenant: tenant, project: project}
	f.doc, f.descriptor, f.state, f.findings = at("descriptor.json"), at("descriptor.signed"), at("state"), at("findings")
	if code, _, stderr := invoke(t, "policy", "state", "init", "--kind", "detector", "--detector-id", "acme-scan",
		"--tenant", tenant, "--project", project, f.state); code != exitOK {
		t.Fatalf("policy state init: %d %q", code, stderr)
	}
	f.writeDoc(t, map[string]any{"tenant_id": tenant, "project_id": project, "serial": 4})
	args := append(append([]string{"detector", "sign"}, signer...), "--out", f.descriptor, f.doc)
	if code, _, stderr := invoke(t, args...); code != exitOK {
		t.Fatalf("detector sign for %s/%s: %d %q", tenant, project, code, stderr)
	}
	f.descriptorDigest = digestOfDescriptor(t, f.descriptor)
	f.batchPath = f.batchFile(t, "foreign-batch", signedBatch(t, f.batchBody(t, 2, []*findingv1.FindingRecord{f.finding("R2")},
		map[string]any{"tenant_id": tenant, "project_id": project}), detectorKey()))
	return f
}

// finding is a finding of the scan's own tenant and project, under the id of
// its members.
func (f foreignScan) finding(rule string) *findingv1.FindingRecord {
	r := f.heuristic(rule)
	r.TenantId, r.ProjectId = f.tenant, f.project
	r.Finding.FindingId = detector.ID("acme-scan", f.tenant, f.project, importRun, rule, "1", r.GetAnchor())
	return r
}

// withInputs is args with the value of each flag in changes replaced.
func withInputs(t *testing.T, args []string, changes map[string]string) []string {
	t.Helper()
	out, changed := append([]string(nil), args...), 0
	for i := 0; i+1 < len(out); i++ {
		if v, ok := changes[out[i]]; ok {
			out[i+1] = v
			changed++
		}
	}
	if changed != len(changes) {
		t.Fatalf("%d of the flags %v are among %q", changed, changes, args)
	}
	return out
}

// requireForeignRefused imports f's batch into home's log, args naming
// home's inputs: under the foreign descriptor, under home's, and with home's
// names on the batch over f's finding. Each is refused, and every file of
// both logs and both floors holds the bytes it held.
func requireForeignRefused(t *testing.T, home importTree, f foreignScan, args []string) {
	t.Helper()
	relabelled := home.batchFile(t, "relabelled", signedBatch(t, home.batchBody(t, 2, []*findingv1.FindingRecord{f.finding("R2")}, nil), detectorKey()))
	foreignFloor := f.snapshot(t)
	for name, c := range map[string]struct {
		changes map[string]string
		want    string
	}{
		"under its own descriptor": {map[string]string{"--batch": f.batchPath, "--descriptor": f.descriptor}, "descriptor wrong_scope"},
		"under home's descriptor":  {map[string]string{"--batch": f.batchPath}, "batch wrong_scope"},
		"in a batch naming home":   {map[string]string{"--batch": relabelled}, "batch finding_refused.wrong_scope"},
	} {
		refusedImport(t, home, name, withInputs(t, args, c.changes), c.want)
	}
	if after := f.snapshot(t); !maps.Equal(after, foreignFloor) {
		t.Error("the refused imports changed the foreign floor or log")
	}
}

// requireForeignFloorRefused imports f's batch under its own descriptor and
// its own floor into the log home already made, which no floor of home's
// judges: the log itself refuses it.
func requireForeignFloorRefused(t *testing.T, home importTree, f foreignScan, args []string) {
	t.Helper()
	beforeHome, beforeForeign := home.snapshot(t), f.snapshot(t)
	code, stdout, stderr := invoke(t, withInputs(t, args, map[string]string{"--batch": f.batchPath, "--descriptor": f.descriptor, "--state": f.state})...)
	if code != exitFail || stdout != "" || !strings.Contains(stderr, `it is bound to tenant "acme" and project "orders"`) {
		t.Errorf("under its own floor: exit %d %q %q, want 1 naming the tenant and project home's log is bound to", code, stdout, stderr)
	}
	if !maps.Equal(home.snapshot(t), beforeHome) || !maps.Equal(f.snapshot(t), beforeForeign) {
		t.Error("the import refused by the log changed a log or a floor")
	}
}

// requireSequence fails unless home's log ends in the report of batch seq
// and its floor counts that batch.
func requireSequence(t *testing.T, tr importTree, seq int64) {
	t.Helper()
	c, err := findinglog.ReadDetectorLog(tr.findings)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Records[len(c.Records)-1].GetImportReport().GetBatchSequence(); got != seq {
		t.Errorf("the log's last batch is %d, want %d", got, seq)
	}
	if got := tr.floorOf(t).Sequence; got != seq {
		t.Errorf("the floor counts batch %d, want %d", got, seq)
	}
}

// TestAForeignDetectorsBatchIsNotImported: a detector admitted for another
// project, or another tenant, under the id and key home admits, and by the
// same route key, gets no batch into home's log, before home's first import
// nor after it. The controls are the same foreign batch into its own log and
// home's own next batch into home's, each imported after every refusal.
func TestAForeignDetectorsBatchIsNotImported(t *testing.T) {
	for _, scope := range []struct{ tenant, project string }{{"acme", "billing"}, {"globex", "orders"}} {
		t.Run(scope.tenant+"/"+scope.project, func(t *testing.T) {
			home := newImportTree(t, nil)
			f := newForeignScan(t, home, scope.tenant, scope.project, "--key", home.routeKey)
			requireForeignRefused(t, home, f, home.importArgs("unused"))
			if _, err := os.Lstat(home.findings); !os.IsNotExist(err) {
				t.Errorf("a refused import made home's findings directory: %v", err)
			}
			if code, _, stderr := home.importBatch(t, home.batch(t, 1, home.heuristic("R1"))); code != exitOK {
				t.Fatalf("home's first batch: %d %q", code, stderr)
			}
			requireForeignRefused(t, home, f, home.importArgs("unused"))
			requireForeignFloorRefused(t, home, f, home.importArgs("unused"))
			requireSequence(t, home, 1)

			if code, _, stderr := f.importBatch(t, f.batchPath); code != exitOK {
				t.Errorf("the foreign batch into its own log, the control: %d %q", code, stderr)
			}
			requireSequence(t, f.importTree, 2)
			if code, _, stderr := home.importBatch(t, home.batch(t, 2, home.heuristic("R2"))); code != exitOK {
				t.Errorf("home's own batch 2, the control: %d %q", code, stderr)
			}
			requireSequence(t, home, 2)
		})
	}
}

// grantBoth replaces the roster by one in which dave administers acme/orders
// and acme/billing.
func (tr signedImport) grantBoth(t *testing.T) {
	t.Helper()
	pub := publicHalf(signedKey("dave"))
	source, err := canon.Canonicalize(map[string]any{"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": 2, "keys": []any{
		map[string]any{"keyId": policykey.KeyID(pub), "alg": "ed25519", "role": "operator", "subject": "dave", "publicKey": policykey.FormatPublic(pub),
			"grants": []any{map[string]any{"tenant": "acme", "project": "billing", "level": "admin"},
				map[string]any{"tenant": "acme", "project": "orders", "level": "admin"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	env, _, err := trust.SignDocument(source, time.Now().UTC().Truncate(time.Second), time.Hour, seeded(0x7e))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := trust.MarshalFile(env)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, tr.roster, string(raw))
}

// TestAForeignDetectorsBatchIsNotImportedUnderTheRoster: the same where one
// operator administers both projects and signed both descriptors, so the
// roster vouches for the foreign one in full and only its project refuses
// it.
func TestAForeignDetectorsBatchIsNotImportedUnderTheRoster(t *testing.T) {
	home := newSignedImport(t)
	home.grantBoth(t)
	f := newForeignScan(t, home.importTree, "acme", "billing", "--key", home.keys["dave"], "--roster", home.roster, "--root-key", home.rootKey)
	if code, _, stderr := invoke(t, home.importArgs(home.batch(t, 1, home.heuristic("R1")))...); code != exitOK {
		t.Fatalf("home's first batch: %d %q", code, stderr)
	}
	requireForeignRefused(t, home.importTree, f, home.importArgs("unused"))
	requireForeignFloorRefused(t, home.importTree, f, home.importArgs("unused"))

	foreign := home
	foreign.importTree = f.importTree
	if code, _, stderr := invoke(t, foreign.importArgs(f.batchPath)...); code != exitOK {
		t.Errorf("the foreign batch into its own log, the control: %d %q", code, stderr)
	}
	requireSequence(t, f.importTree, 2)
	if code, _, stderr := invoke(t, home.importArgs(home.batch(t, 2, home.heuristic("R2")))...); code != exitOK {
		t.Errorf("home's own batch 2, the control: %d %q", code, stderr)
	}
	requireSequence(t, home.importTree, 2)
}
