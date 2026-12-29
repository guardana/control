//go:build unix

package main

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/trailfile"
)

// setupMarker stands for a credential, an argument or a path of a URL
// wherever a file or a record may hold one.
const setupMarker = "MARKER"

// setupPlaneYAML is a plane that enforces and starts one server with one
// argument.
const setupPlaneYAML = `mode: ENFORCE
project_id: orders
tenant_id: acme
environment: dev

listener:
  kind: stateless_http
  address: 127.0.0.1:8080
  principal:
    id: me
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
` + setupStdioUpstream

const (
	setupStdioUpstream = "    command: /usr/local/bin/npx\n    args:\n      - --token=" + setupMarker + "\n"
	setupHTTPUpstream  = "    endpoint: https://h.example/mcp\n"
	setupTokenFile     = "  authenticator:\n    kind: token_file\n    token_file: tokens\n"
	setupRunsDir       = "runs:\n  dir: /srv/" + setupMarker + "\n\n"

	// setupFile is a project's file with the server a plan changes between
	// spacing and a server no change may touch.
	setupFile = "{\n  \"mcpServers\": {\n    \"files\" : " + setupEntry + ",\n" +
		"    \"other\": {\"type\":\"http\", \"url\":\"https://u:" + setupMarker + "@o.example/" + setupMarker + "?k=" + setupMarker + "\",\n" +
		"      \"headers\": {\"X-Key\": \"" + setupMarker + "\"}}\n  }\n}\n\n"
	setupEntry  = `{"command":"/usr/local/bin/npx", "args":["--token=` + setupMarker + `"], "env":{"API_KEY":"` + setupMarker + `"}}`
	setupRouted = `{"type":"http","url":"http://127.0.0.1:8080/mcp"}`
)

// setupRig is a project, a home directory, a plane's configuration and a
// directory for backups, all of it under one directory.
type setupRig struct {
	base, project, home, client, homeState, config, plan, state, export string
}

// newSetupRig lays the project's file and the plane's configuration out, in an
// environment that moves no client's file.
func newSetupRig(t *testing.T, file, plane string) setupRig {
	t.Helper()
	if change.ManagedFile() != change.ManagedAbsent {
		t.Skip("an administrator's file rules the client here, or this system has no known path for one, so no plan applies")
	}
	for _, f := range clients.Files() {
		if f.MovedBy != "" {
			t.Setenv(f.MovedBy, "")
			if err := os.Unsetenv(f.MovedBy); err != nil {
				t.Fatal(err)
			}
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := setupRig{
		base: base, project: filepath.Join(base, "work"), home: filepath.Join(base, "home"),
		config: filepath.Join(base, "plane", "plane.yaml"), plan: filepath.Join(base, "plan.json"),
		state: filepath.Join(base, "state"), export: filepath.Join(base, "export.jsonl"),
	}
	r.client = setupPath(t, r.project, clients.ProjectMCPJSON)
	r.homeState = setupPath(t, r.home, clients.HomeStateJSON)
	for _, dir := range []string{r.home, r.state} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	setupWrite(t, r.client, file)
	setupWrite(t, r.config, plane)
	return r
}

// setupPath is where the file of the kind stands under root.
func setupPath(t *testing.T, root string, kind clients.Kind) string {
	t.Helper()
	f, found := clients.Find(kind)
	rel, known := f.Path(runtime.GOOS)
	if !found || !known {
		t.Fatalf("no path for %s", kind)
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func setupWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func setupRead(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (r setupRig) discoverArgs(more ...string) []string {
	return append([]string{"setup", "discover", "--home", r.home, "--project", r.project}, more...)
}

func (r setupRig) planArgs(more ...string) []string {
	return append([]string{"setup", "plan", "--client", string(clients.ProjectMCPJSON), "--project", r.project,
		"--server", "files", "--plane", r.config, "--home", r.home}, more...)
}

func (r setupRig) applyArgs(more ...string) []string {
	return append([]string{"setup", "apply", "--plan", r.plan, "--state", r.state}, more...)
}

func (r setupRig) undoArgs(more ...string) []string {
	return append([]string{"setup", "undo", "--plan", r.plan, "--state", r.state}, more...)
}

func (r setupRig) verifyArgs(more ...string) []string {
	return append([]string{"setup", "verify", "--plan", r.plan, "--state", r.state, "--evidence", r.export}, more...)
}

// setupRun runs a command that has to exit so, and returns what it wrote to
// each stream, neither of which may hold the marker.
func setupRun(t *testing.T, exit int, args ...string) (stdout, stderr string) {
	t.Helper()
	code, stdout, stderr := invoke(t, args...)
	if code != exit {
		t.Fatalf("%q exited %d, want %d:\n%s%s", args, code, exit, stdout, stderr)
	}
	refuseSetupMarker(t, args, stdout, stderr)
	return stdout, stderr
}

// refuseSetupMarker fails when an output holds the marker, plain or as a
// backup spells a file that holds it.
func refuseSetupMarker(t *testing.T, args []string, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		if strings.Contains(strings.ToUpper(out), setupMarker) ||
			strings.Contains(out, base64.StdEncoding.EncodeToString([]byte(setupFile))[:24]) {
			t.Errorf("%q printed the marker or the backup's bytes:\n%s", args, out)
		}
	}
}

// planned writes the plan setup plan prints as its document.
func (r setupRig) planned(t *testing.T, more ...string) setupRig {
	t.Helper()
	document, _ := setupRun(t, exitOK, r.planArgs(append(more, "--format", "json")...)...)
	setupWrite(t, r.plan, document)
	return r
}

// applied is planned with the plan applied and an export of the two calls
// that show it.
func (r setupRig) applied(t *testing.T, more ...string) setupRig {
	t.Helper()
	r.planned(t, more...)
	setupRun(t, exitOK, r.applyArgs()...)
	r.calls(t, setupAllowed, setupRefused)
	return r
}

// setupCall is one call as the plane of a rig records it.
type setupCall struct {
	request string
	effect  controlv1.EffectClass
	verdict controlv1.Verdict
	held    bool
}

// The calls an export of a rig holds.
var (
	setupAllowed = setupCall{"r1", controlv1.EffectClass_EFFECT_CLASS_READ, controlv1.Verdict_VERDICT_ALLOW, false}
	setupRefused = setupCall{"r2", controlv1.EffectClass_EFFECT_CLASS_WRITE, controlv1.Verdict_VERDICT_DENY, false}
	setupHeld    = setupCall{"r3", controlv1.EffectClass_EFFECT_CLASS_WRITE, controlv1.Verdict_VERDICT_REQUIRE_APPROVAL, true}
)

// records is the call's chain from at on, made by the builder a plane makes its
// own with.
func (c setupCall) records(t *testing.T, at time.Time) []*controlv1.Event {
	t.Helper()
	n, now := 0, at
	b, err := evidence.NewBuilder(evidence.IDs{RequestID: c.request, ProjectID: "orders", TenantID: "acme"},
		controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE,
		func() time.Time { at := now; now = now.Add(time.Second); return at },
		func() string { n++; return fmt.Sprintf("%s-e%d", c.request, n) })
	if err != nil {
		t.Fatal(err)
	}
	decision := &controlv1.Decision{
		SchemaVersion: "1.0", DecisionId: c.request + "-d", RequestId: c.request, Verdict: c.verdict,
		PolicyBundleDigest: "sha256:" + strings.Repeat("ab", 32), PolicyRuleIds: []string{"rule-of-" + c.request},
	}
	out := []*controlv1.Event{b.Proposed(&controlv1.ActionEnvelope{
		SchemaVersion: "1.0", RequestId: c.request, ProjectId: "orders", TenantId: "acme",
		Principal: &controlv1.Principal{Id: setupMarker}, Agent: &controlv1.Agent{Id: setupMarker},
		Action:    &controlv1.Action{Kind: "tool", Name: "read_file", Effect: c.effect, Provider: "files"},
		Resource:  &controlv1.Resource{Type: "file", Id: "/srv/" + setupMarker},
		Arguments: &controlv1.Arguments{RedactedPreview: setupMarker, RedactionProfile: "p1"},
	}), b.Decided(decision)}
	switch {
	case c.held:
		return append(out, b.ApprovalRequested(&controlv1.Approval{
			SchemaVersion: "1.0", ApprovalId: c.request + "-a", RequestId: c.request, Reason: setupMarker}))
	case c.verdict == controlv1.Verdict_VERDICT_ALLOW:
		return append(out, b.Started(c.request+"-x"), b.Completed(&controlv1.ActionResult{
			SchemaVersion: "1.0", RequestId: c.request, ExecutionId: c.request + "-x",
			Status: controlv1.ResultStatus_RESULT_STATUS_SUCCESS, RedactedResultPreview: setupMarker}))
	}
	return append(out, b.Blocked(decision))
}

// calls writes the export of these calls, made a minute from now.
func (r setupRig) calls(t *testing.T, calls ...setupCall) {
	t.Helper()
	r.callsAt(t, time.Now().Add(time.Minute), calls...)
}

// callsAt writes the export of these calls as the plane's own exporter does.
func (r setupRig) callsAt(t *testing.T, at time.Time, calls ...setupCall) {
	t.Helper()
	var events []*controlv1.Event
	for _, c := range calls {
		events = slices.Concat(events, c.records(t, at))
	}
	var lines, out bytes.Buffer
	for _, l := range evidencetest.LinesOf(t, events) {
		lines.Write(l.Bytes())
		lines.WriteByte('\n')
	}
	if _, err := trailfile.Export(trailfile.Source{Name: "/srv/" + setupMarker, R: bytes.NewReader(lines.Bytes()), Size: int64(lines.Len())},
		trailfile.Query{Limit: trailfile.DefaultExportLimit}, &out); err != nil {
		t.Fatal(err)
	}
	setupWrite(t, r.export, out.String())
}

// backup is the one entry of the state directory.
func (r setupRig) backup(t *testing.T) string {
	t.Helper()
	entries, err := os.ReadDir(r.state)
	if err != nil || len(entries) != 1 {
		t.Fatalf("the state directory holds %v, %v; want one backup", entries, err)
	}
	return filepath.Join(r.state, entries[0].Name())
}

// tree is every name under the rig as the kernel describes it.
func (r setupRig) tree(t *testing.T) map[string]string {
	t.Helper()
	return treesState(t, []string{r.base})
}

// untouched fails for each name under the rig that is not as it was.
func (r setupRig) untouched(t *testing.T, before map[string]string, after string) {
	t.Helper()
	if moved := treeChanges(before, r.tree(t)); len(moved) > 0 {
		t.Errorf("%s wrote:\n  %s", after, strings.Join(moved, "\n  "))
	}
}

// says fails unless the output holds each of want.
func says(t *testing.T, out string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("the output does not hold %q:\n%s", w, out)
		}
	}
}

// setupSwap is s with old, which stands in it, replaced once.
func setupSwap(t *testing.T, s, old, by string) string {
	t.Helper()
	if !strings.Contains(s, old) {
		t.Fatalf("no %q to replace in %q", old, s)
	}
	return strings.Replace(s, old, by, 1)
}
