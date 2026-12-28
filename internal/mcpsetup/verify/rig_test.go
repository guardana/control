package verify_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// marker stands for a credential, an argument or a path wherever a file or a
// record may hold one.
const marker = "MARKER"

const planeYAML = `mode: ENFORCE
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
    command: /usr/local/bin/npx
    args:
      - files-server
`

const file = `{"mcpServers":{"files":{"command":"/usr/local/bin/npx","args":["files-server"],"env":{"API_KEY":"` + marker + `"}}}}`

// applied is when the plan of every rig was applied.
var applied = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

// rig is a plan that was applied, all of it under one directory.
type rig struct {
	verify.Request
	base, project, home, client, config string
	env                                 map[string]string
	plan                                change.Plan
}

func newRig(t testing.TB) *rig {
	t.Helper()
	if change.ManagedFile() != change.ManagedAbsent {
		t.Skip("an administrator's file rules the client here, or this system has no known path for one, so no plan applies")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	must(t, err)
	r := &rig{
		base: base, project: filepath.Join(base, "work"), home: filepath.Join(base, "home"),
		config: filepath.Join(base, "plane", "plane.yaml"), env: map[string]string{},
	}
	r.client = at(t, r.project, clients.ProjectMCPJSON)
	r.PlanFile, r.State = filepath.Join(base, "plan.json"), filepath.Join(base, "state")
	r.LookupEnv = func(name string) (string, bool) { v, set := r.env[name]; return v, set }
	must(t, os.MkdirAll(r.home, 0o700))
	must(t, os.MkdirAll(r.State, 0o700))
	write(t, r.client, file)
	write(t, r.config, planeYAML)
	pl, err := change.ReadPlane(r.config)
	must(t, err)
	inv, err := inventory.Discover(inventory.Options{Projects: []string{r.project}, Home: r.home, LookupEnv: r.LookupEnv})
	must(t, err)
	r.plan, err = change.Build(change.Options{
		File: []byte(file), Inventory: inv, Project: r.project, Server: "files", Plane: pl, Managed: change.ManagedAbsent,
	})
	must(t, err)
	raw, err := change.Encode(r.plan)
	must(t, err)
	write(t, r.PlanFile, string(raw))
	_, err = change.Apply(context.Background(), change.Request{PlanFile: r.PlanFile, State: r.State, Now: applied, LookupEnv: r.LookupEnv})
	must(t, err)
	return r
}

// report is what Build makes of the export, held to what every report is.
func (r *rig) report(t testing.TB, export []byte) verify.Report {
	t.Helper()
	r.Export = export
	before := tree(t, r.base)
	got, err := verify.Build(r.Request)
	must(t, err)
	if after := tree(t, r.base); after != before {
		t.Errorf("Build changed a file: %s\nwas %s", after, before)
	}
	doc := encoded(t, got)
	if text := fmt.Sprintf("%s %+v", doc, got); strings.Contains(strings.ToUpper(text), marker) {
		t.Errorf("the report holds the marker: %s", text)
	}
	return got
}

// encoded is the report's document, which has to read as the report.
func encoded(t testing.TB, r verify.Report) string {
	t.Helper()
	raw, err := verify.Encode(r)
	must(t, err)
	back, err := verify.Read(raw)
	must(t, err)
	again, err := verify.Encode(back)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatalf("read back as %s with %v, want %s", again, err, raw)
	}
	return string(raw)
}

// is fails unless the report is shown, or not shown for exactly these.
func is(t testing.TB, r verify.Report, because ...verify.Missing) {
	t.Helper()
	want := verify.Result("shown")
	if len(because) > 0 {
		want = "not-shown"
	}
	if r.Result != want || !slices.Equal(r.Because, because) {
		t.Errorf("%s because %v, want %s because %v", r.Result, r.Because, want, because)
	}
}

func at(t testing.TB, root string, kind clients.Kind) string {
	t.Helper()
	f, found := clients.Find(kind)
	rel, known := f.Path(runtime.GOOS)
	if !found || !known {
		t.Fatalf("no path for %s", kind)
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func must(t testing.TB, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func write(t testing.TB, path, body string) {
	t.Helper()
	must(t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(t, os.WriteFile(path, []byte(body), 0o600))
}

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// tree is every entry under root as it stands.
func tree(t testing.TB, root string) string {
	t.Helper()
	var all strings.Builder
	must(t, filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintln(&all, path, info.Mode(), info.Size(), info.ModTime())
		return nil
	}))
	return all.String()
}
