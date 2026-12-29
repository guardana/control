package change_test

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// marker stands for a credential wherever a file may hold one.
const marker = "MARKER"

// planeYAML is a plane that observes, authenticates nobody and starts one
// server. Each test changes the lines it is about.
const planeYAML = `mode: OBSERVE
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
      - -y
      - files-server
    env:
      - HOME_DIR
`

const (
	stdioUpstream = "    command: /usr/local/bin/npx\n    args:\n      - -y\n      - files-server\n    env:\n      - HOME_DIR\n"
	httpUpstream  = "    endpoint: https://h.example/mcp\n"
	tokenFile     = "  authenticator:\n    kind: token_file\n    token_file: tokens\n"
	runsDir       = "runs:\n  dir: /srv/" + marker + "\n\n"
)

// swap is s with each old part replaced by the one after it, all of which
// stand in s.
func swap(t testing.TB, s string, pairs ...string) string {
	t.Helper()
	for pair := range slices.Chunk(pairs, 2) {
		if !strings.Contains(s, pair[0]) {
			t.Fatalf("no %q to replace", pair[0])
		}
		s = strings.Replace(s, pair[0], pair[len(pair)-1], 1)
	}
	return s
}

// planeAt writes the configuration and reads it.
func planeAt(t testing.TB, yaml string) (change.Plane, string, error) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "plane.yaml")
	write(t, path, yaml)
	p, err := change.ReadPlane(path)
	return p, path, err
}

func plane(t testing.TB, pairs ...string) change.Plane {
	t.Helper()
	p, _, err := planeAt(t, swap(t, planeYAML, pairs...))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func write(t testing.TB, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// takesForOne reports whether the file system takes two spellings for one
// name. It asks with a file of its own, so a path a test lays wrongly is not
// taken for what the file system does.
func takesForOne(t *testing.T, name, other string) bool {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, name), "")
	_, err := os.Lstat(filepath.Join(dir, other))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// setup is one project with its file, and a home directory.
type setup struct {
	project, home string
	file          string
	env           map[string]string
}

func newSetup(t testing.TB, file string) *setup {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &setup{project: filepath.Join(base, "work"), home: filepath.Join(base, "home"), file: file, env: map[string]string{}}
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, s.path(t, s.project, clients.ProjectMCPJSON), file)
	return s
}

// path is where the file of the kind stands under root.
func (s *setup) path(t testing.TB, root string, kind clients.Kind) string {
	t.Helper()
	f, found := clients.Find(kind)
	rel, known := f.Path("linux")
	if !found || !known {
		t.Fatalf("no path for %s", kind)
	}
	return filepath.Join(root, filepath.FromSlash(rel))
}

func (s *setup) inventory(t testing.TB, more ...string) inventory.Inventory {
	t.Helper()
	inv, err := inventory.Discover(inventory.Options{
		Projects: append([]string{s.project}, more...), Home: s.home, System: "linux",
		LookupEnv: func(name string) (string, bool) { v, set := s.env[name]; return v, set },
	})
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// options is everything a plan of the entry "files" is made from.
func (s *setup) options(t testing.TB, p change.Plane) change.Options {
	t.Helper()
	return change.Options{
		File: []byte(s.file), Inventory: s.inventory(t), Project: s.project, Server: "files",
		Plane: p, Managed: change.ManagedAbsent, WritableBy: change.ProjectWritable(s.project),
	}
}

func build(t testing.TB, o change.Options) change.Plan {
	t.Helper()
	p, err := change.Build(o)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func sum(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

// refuseMarker fails when any of the texts holds the marker, in any case.
func refuseMarker(t *testing.T, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if strings.Contains(strings.ToLower(s), strings.ToLower(marker)) {
			t.Errorf("printed the marker: %s", s)
		}
	}
}
