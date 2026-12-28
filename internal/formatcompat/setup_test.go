package formatcompat

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

func setupFormats() map[string]format {
	unnamed := map[string]string{"key": "a refusal says what is wrong with a member and quotes nothing of the document, which holds other programs' text"}
	return map[string]format{
		"MCP setup inventory": {
			read:     bytesOf(func(b []byte) error { _, err := inventory.Read(b); return err }),
			nameless: unnamed,
		},
		"MCP setup plan": {
			read:     bytesOf(func(b []byte) error { _, err := change.Read(b); return err }),
			nameless: unnamed,
		},
		"MCP setup backup": {
			read:     bytesOf(func(b []byte) error { _, err := change.ReadBackup(b); return err }),
			nameless: unnamed,
		},
		"MCP setup report": {
			read:     bytesOf(func(b []byte) error { _, err := verify.Read(b); return err }),
			nameless: unnamed,
		},
		"Agent client MCP configuration, imported": {read: bytesOf(readClientFile)},
	}
}

// readClientFile reads a project's file as the setup commands do. A file with
// no server is refused here: nothing of it would have been read.
func readClientFile(b []byte) error {
	table, found := clients.Find(clients.ProjectMCPJSON)
	if !found {
		return errors.New("the table has no project file")
	}
	doc, err := mcpsetup.ParseDocument(b, table.MaxBytes)
	if err != nil {
		return err
	}
	servers, err := doc.Servers(table.Servers)
	if err == nil && len(servers) == 0 {
		err = errors.New("the file holds no server")
	}
	return err
}

// What the fixtures are made from: two projects under setupRoot, the first
// with the imported file's fixture, and the configuration of one plane.
const (
	setupRoot  = "/srv"
	clientFile = `{
  "inputs": [],
  "mcpServers": {
    "files": {
      "command": "/usr/local/bin/files-server",
      "args": ["--root", "/srv/files"],
      "env": {"FILES_LOG_LEVEL": "info"}
    },
    "tickets": {
      "type": "http",
      "url": "https://tickets.example/mcp",
      "headers": {"X-Team": "orders"}
    }
  }
}
`
	otherClientFile = `{"mcpServers": {
  "search": {"type": "sse", "url": "https://search.example:8443/events"},
  "wiki": {"type": "http", "url": "wiki, on the second floor"},
  "job": {"command": "run it now", "env": {"not a name": "1"}, "timeout": 30},
  "broken": []
}}
`
	commentedFile = "{\n  // no servers yet\n  \"mcpServers\": {}\n}\n"
	planeFile     = `mode: ENFORCE
project_id: orders
tenant_id: acme
environment: dev

listener:
  kind: stateless_http
  address: 127.0.0.1:8080
  principal:
    id: me
  authenticator:
    kind: token_file
    token_file: tokens
  agent:
    id: my-client

policy:
  bundle_id: fixture
  bundle_file: policy.bundle
  key_id: k1
  public_key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
  statement_file: policy.statement
  state_dir: floors
  freshness_key_id: f1
  freshness_public_key: BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=
  poll_interval: 5s

approvals:
  authority: memory

evidence:
  dir: spool

export:
  endpoint: https://127.0.0.1:4318/v1/logs

upstreams:
  - name: files
    environment: prod
    command: /usr/local/bin/files-server
    args:
      - --root
      - /srv/shared
`
)

var setupTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// setupInventory is what Discover finds in the two projects, laid in a
// temporary directory and read back as if it were setupRoot.
func setupInventory(t *testing.T) inventory.Inventory {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	orders, billing := filepath.Join(base, "orders"), filepath.Join(base, "billing")
	for _, f := range []struct {
		root string
		kind clients.Kind
		body string
	}{
		{orders, clients.ProjectMCPJSON, clientFile},
		{billing, clients.ProjectMCPJSON, otherClientFile},
		{billing, clients.ProjectDirMCPJSON, commentedFile},
	} {
		path := filepath.Join(f.root, filepath.FromSlash(projectFile(t, f.kind)))
		rewrite(t, filepath.Dir(path), map[string]string{filepath.Base(path): f.body})
	}
	rewrite(t, orders, map[string]string{".tmp-" + strings.Repeat("A", 26): clientFile})
	inv, err := inventory.Discover(inventory.Options{Projects: []string{orders, billing}, System: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := inventory.Encode(inv)
	if err != nil {
		t.Fatal(err)
	}
	inv, err = inventory.Read([]byte(strings.ReplaceAll(string(raw), base, setupRoot)))
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

func projectFile(t *testing.T, kind clients.Kind) string {
	t.Helper()
	table, found := clients.Find(kind)
	rel, known := table.Path("linux")
	if !found || !known {
		t.Fatalf("no path for %s", kind)
	}
	return rel
}

// setupPlan is the plan Build makes of the first project's entry. With no home
// directory in its inventory it is not applicable.
func setupPlan(t *testing.T, inv inventory.Inventory) change.Plan {
	t.Helper()
	dir := t.TempDir()
	rewrite(t, dir, map[string]string{"plane.yaml": planeFile})
	plane, err := change.ReadPlane(filepath.Join(dir, "plane.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	p, err := change.Build(change.Options{
		File: []byte(clientFile), Inventory: inv, Project: inv.Projects[0], Given: setupRoot + "/links/orders",
		WritableBy: change.WritableByOthers, Server: "files", Plane: plane, TokenVariable: "PLANE_ACCESS",
		AnotherServer: true, Managed: change.ManagedAbsent,
	})
	if err != nil {
		t.Fatal(err)
	}
	p.Plane.Config = setupRoot + "/plane/plane.yaml"
	return p
}

// setupBackup is the backup of the first project's file under the plan whose
// document has the digest.
func setupBackup(p change.Plan, plan string) change.Backup {
	return change.Backup{
		Kind: change.BackupKind, PlanSHA256: plan, Path: p.Path, Before: p.Before, After: p.After,
		Mode: "0600", CreatedAt: setupTime, File: []byte(clientFile),
	}
}

// setupReport is a report on that plan that shows nothing, with a call of each
// kind a report has.
func setupReport(p change.Plan, plan string) verify.Report {
	return verify.Report{
		Kind: verify.Kind, PlanSHA256: plan, Export: verify.Export{SHA256: hexSum("an evidence export"), Events: 21},
		Path: p.Path, Server: p.Server, AppliedAt: setupTime,
		CountedFrom: setupTime.Add(time.Minute), CountedFromTimeOf: verify.TimeOfPlane,
		Plane: verify.Plane{
			Config: p.Plane.Config, SHA256: hexSum("a changed configuration"), PlannedSHA256: p.Plane.SHA256,
			Tenant: "acme", Project: "orders", Upstream: "files",
		},
		File: verify.FileAsApplied, Shadow: p.Shadow, Result: verify.NotShown,
		Because: []verify.Missing{verify.MissingShadowUnknown, verify.MissingPlaneChanged},
		Caller:  verify.Caller, Chains: setupChains(), NotListed: 1,
		PassedOver: verify.PassedOver{BeforeApplied: 1, OtherPlane: 2, NoProposal: 3},
		Gaps:       []verify.Gap{{Code: verify.GapExportNotVerified}, {Code: verify.GapExportNotWhole, Detail: "the export has no trailer"}},
	}
}

func setupChains() []verify.Chain {
	at := func(minutes int) time.Time { return setupTime.Add(time.Duration(minutes) * time.Minute) }
	policy := &verify.Policy{Digest: "sha256:" + hexSum("a bundle"), Version: "7"}
	return []verify.Chain{
		{
			RequestID: "req-1", ProposedAt: at(2), State: verify.StateRan, Shows: verify.ShowsAllowed,
			Tool: "read_file", Effect: "READ", Mode: "ENFORCE",
			Events:   verify.Events{Count: 4, Proposed: "evt-1", Decided: "evt-2", Started: "evt-3", Ended: "evt-4"},
			Decision: &verify.Decision{ID: "dec-1", Verdict: "ALLOW", Codes: []string{"RULE_ALLOW"}, RuleIDs: []string{"reads"}},
			Policy:   policy, Status: "SUCCESS",
		},
		{
			RequestID: "req-2", ProposedAt: at(3), State: verify.StateRefused, Shows: verify.ShowsStopped,
			Tool: "write_file", Effect: "WRITE", Mode: "LOCKDOWN",
			Events:   verify.Events{Count: 3, Proposed: "evt-5", Decided: "evt-6", Ended: "evt-7"},
			Decision: &verify.Decision{ID: "dec-2", Verdict: "ALLOW", Codes: []string{"RULE_ALLOW"}, RuleIDs: []string{"writes"}},
			Block:    &verify.Decision{ID: "dec-3", Verdict: "DENY", Codes: []string{"MODE_LOCKDOWN"}},
			Policy:   policy, Next: verify.NextRules,
		},
		{
			RequestID: "req-3", ProposedAt: at(4), State: verify.StateWaiting, Shows: verify.ShowsStopped,
			Tool: "write_file", Effect: "WRITE", Mode: "APPROVE",
			Events:   verify.Events{Count: 3, Proposed: "evt-8", Decided: "evt-9", Held: "evt-10"},
			Decision: &verify.Decision{ID: "dec-4", Verdict: "ALLOW"}, Policy: policy, Next: verify.NextApprovals,
		},
		{
			RequestID: "req-4", ProposedAt: at(5), State: verify.StateUncertain, Because: verify.ReasonUncertain,
			ToolWithheld: true, Effect: "WRITE", Mode: "ENFORCE",
			Events:   verify.Events{Count: 3, Proposed: "evt-11", Decided: "evt-12", Started: "evt-13"},
			Decision: &verify.Decision{ID: "dec-5", Verdict: "ALLOW"}, Policy: policy, Next: verify.NextServer,
		},
		{
			RequestID: "req-5", State: verify.StateBroken, Because: verify.ReasonBroken,
			ToolWithheld: true, Effect: "UNSPECIFIED", Mode: "ENFORCE", Events: verify.Events{Count: 1, Proposed: "evt-14"},
		},
	}
}

func hexSum(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// setupWritten is each kind's document as its own writer writes it, by the
// kind's fixture directory, and the value it was written from.
func setupWritten(t *testing.T) (documents map[string]string, values map[string]any) {
	t.Helper()
	documents, values = map[string]string{}, map[string]any{}
	add := func(slug string, value any, raw []byte, err error) string {
		if err != nil {
			t.Fatalf("%s: %v", slug, err)
		}
		documents[slug], values[slug] = string(raw), value
		return string(raw)
	}
	inv := setupInventory(t)
	raw, err := inventory.Encode(inv)
	add("mcp-setup-inventory", inv, raw, err)
	plan := setupPlan(t, inv)
	raw, err = change.Encode(plan)
	digest := hexSum(add("mcp-setup-plan", plan, raw, err))
	backup := setupBackup(plan, digest)
	raw, err = change.EncodeBackup(backup)
	add("mcp-setup-backup", backup, raw, err)
	report := setupReport(plan, digest)
	raw, err = verify.Encode(report)
	add("mcp-setup-report", report, raw, err)
	return documents, values
}

// The member each kind's refuse- fixture gives twice.
var setupTwice = map[string]string{
	"mcp-setup-inventory": "system", "mcp-setup-plan": "server", "mcp-setup-backup": "mode", "mcp-setup-report": "server",
}

const importedSlug = "agent-client-mcp-configuration-imported"

// setupFixtures is every fixture of the five formats: each document as it is
// written, and the same with one thing wrong.
func setupFixtures(t *testing.T) map[string]map[string]string {
	t.Helper()
	documents, _ := setupWritten(t)
	out := map[string]map[string]string{importedSlug: {
		"read.json":                 clientFile,
		"refuse-form-comment.json":  replaced(t, clientFile, "  \"mcpServers\"", "  // the servers of this project\n  \"mcpServers\""),
		"refuse-form-document.json": clientFile + "{}\n",
	}}
	for slug, doc := range documents {
		member := setupTwice[slug]
		_, rest, found := strings.Cut(doc, "\n  \""+member+"\": ")
		value, _, ended := strings.Cut(rest, "\n")
		if !found || !ended {
			t.Fatalf("%s has no line for %q", slug, member)
		}
		line := "\n  \"" + member + "\": " + value
		out[slug] = map[string]string{
			"read-v1alpha1.json":             doc,
			"refuse-kind-v1alpha2.json":      replaced(t, doc, "/v1alpha1", "/v1alpha2"),
			"refuse-key-nickname.json":       replaced(t, doc, "\n  \"kind\"", "\n  \"nickname\": \"first\",\n  \"kind\""),
			"refuse-key-" + member + ".json": replaced(t, doc, line, line+line),
		}
	}
	return out
}

func replaced(t *testing.T, s, old, with string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("no %q to replace", old)
	}
	return strings.Replace(s, old, with, 1)
}

// The setup commands' fixtures are the bytes their writers write, so a member
// changed under its kind fails here. go test ./internal/formatcompat
// -run TheSetupWrites -update makes them again.
func TestTheSetupFixturesAreWhatTheSetupWrites(t *testing.T) {
	for slug, want := range setupFixtures(t) {
		dir := filepath.Join(repoRoot(t), fixturesDir, slug)
		if *update {
			rewrite(t, dir, want)
		}
		got, err := filesOf(dir)
		if err != nil || !slices.Equal(slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want))) {
			t.Errorf("%s holds %q, %v; the writers make %q", slug, slices.Sorted(maps.Keys(got)), err, slices.Sorted(maps.Keys(want)))
			continue
		}
		for name, doc := range want {
			if got[name] != doc {
				t.Errorf("%s/%s is\n%s\nand its writer makes\n%s", slug, name, got[name], doc)
			}
		}
	}
}

// Each refusal is the one its fixture is for. The harness alone would take a
// member given twice that was refused as an unknown one.
func TestTheSetupReadersRefuseEachFixtureForItsOwnReason(t *testing.T) {
	type refusals struct{ kind, malformed error }
	own := map[string]refusals{
		"mcp-setup-inventory": {inventory.ErrKind, inventory.ErrMalformed},
		"mcp-setup-plan":      {change.ErrKind, change.ErrMalformed},
		"mcp-setup-backup":    {change.ErrBackupKind, change.ErrBackupMalformed},
		"mcp-setup-report":    {verify.ErrKind, verify.ErrMalformed},
	}
	read := map[string]func(string) error{}
	for name, f := range setupFormats() {
		read[slug(name)] = f.read
	}
	for dir, r := range own {
		for name, want := range map[string]struct {
			is    error
			twice bool
		}{
			"refuse-kind-v1alpha2.json":               {r.kind, false},
			"refuse-key-nickname.json":                {r.malformed, false},
			"refuse-key-" + setupTwice[dir] + ".json": {r.malformed, true},
		} {
			err := read[dir](filepath.Join(repoRoot(t), fixturesDir, dir, name))
			if !errors.Is(err, want.is) || errors.Is(err, mcpsetup.ErrRepeated) != want.twice {
				t.Errorf("%s/%s: %v, want %v, a member given twice %t", dir, name, err, want.is, want.twice)
			}
		}
	}
	for name, want := range map[string]error{
		"refuse-form-comment.json": mcpsetup.ErrComment, "refuse-form-document.json": mcpsetup.ErrTrailing,
	} {
		if err := read[importedSlug](filepath.Join(repoRoot(t), fixturesDir, importedSlug, name)); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
	}
}

// setupHomeOnly is the optional members only an inventory of a home directory
// has. No fixture holds one: the path of a file there spells a client's name,
// which stands in the clients' table alone.
var setupHomeOnly = []string{
	"File.other_projects", "File.other_spellings", "File.unjudged_projects",
	"Gap.file_kind", "Inventory.home", "Server.project",
}

// A member a writer may leave out stands in the kind's read- fixture, or no
// reader is seen to take it.
func TestTheSetupFixturesHoldEachOptionalMember(t *testing.T) {
	_, values := setupWritten(t)
	missing := map[string][]string{
		"mcp-setup-inventory": setupHomeOnly, "mcp-setup-plan": setupHomeOnly, "mcp-setup-backup": nil, "mcp-setup-report": nil,
	}
	for slug, want := range missing {
		held := map[string]bool{}
		optional(reflect.ValueOf(values[slug]), held)
		var got []string
		for _, member := range slices.Sorted(maps.Keys(held)) {
			if !held[member] {
				got = append(got, member)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s holds no %q, want none of %q alone", slug, got, want)
		}
	}
}

// optional notes, for each member of v that is left out when empty, whether it
// is anywhere in v.
func optional(v reflect.Value, held map[string]bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			optional(v.Elem(), held)
		}
	case reflect.Slice:
		for i := range v.Len() {
			optional(v.Index(i), held)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() {
				continue
			}
			name, options, _ := strings.Cut(f.Tag.Get("json"), ",")
			if strings.HasPrefix(options, "omit") {
				at := v.Type().Name() + "." + name
				held[at] = held[at] || !v.Field(i).IsZero()
			}
			optional(v.Field(i), held)
		}
	}
}
