package change_test

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// TestAPlaneNoEntryCanReachIsRefused changes one thing of a plane that is
// read, which the first row is.
func TestAPlaneNoEntryCanReachIsRefused(t *testing.T) {
	second := httpUpstream + "  - name: second\n    endpoint: https://s.example/mcp\n"
	for name, c := range map[string]struct {
		pairs []string
		want  error
	}{
		"as it is":                  {nil, nil},
		"one that keeps sessions":   {[]string{"stateless_http", "stateful_http"}, nil},
		"over a pipe":               {[]string{"stateless_http", "stdio", "  address: 127.0.0.1:8080\n", ""}, change.ErrListener},
		"every address":             {[]string{"127.0.0.1:8080", "0.0.0.0:8080"}, change.ErrNotLoopback},
		"every address, unsaid":     {[]string{"127.0.0.1:8080", `":8080"`}, change.ErrNotLoopback},
		"every IPv6 address":        {[]string{"127.0.0.1:8080", `"[::]:8080"`}, change.ErrNotLoopback},
		"an address of the network": {[]string{"127.0.0.1:8080", "192.0.2.1:8080"}, change.ErrNotLoopback},
		"a name":                    {[]string{"127.0.0.1:8080", "localhost:8080"}, change.ErrNotLoopback},
		"a name with a credential":  {[]string{"127.0.0.1:8080", "MARKER@127.0.0.1:8080"}, change.ErrNotLoopback},
		"no port":                   {[]string{"127.0.0.1:8080", "127.0.0.1"}, change.ErrNotLoopback},
		"a port past the last":      {[]string{"127.0.0.1:8080", "127.0.0.1:65536"}, change.ErrNotLoopback},
		"the last port":             {[]string{"127.0.0.1:8080", "127.0.0.1:65535"}, nil},
		"the first port":            {[]string{"127.0.0.1:8080", "127.0.0.1:1"}, nil},
		"port 0":                    {[]string{"127.0.0.1:8080", "127.0.0.1:0"}, change.ErrNoPort},
		"runs of its own":           {[]string{"approvals:\n", "flow:\n  max_runs: 2\n\napprovals:\n"}, nil},
		"runs an operator opens":    {[]string{"approvals:\n", runsDir + "approvals:\n"}, change.ErrRunToken},
		"one that keeps sessions, with such runs": {[]string{"stateless_http", "stateful_http", "approvals:\n", runsDir + "approvals:\n"}, change.ErrRunToken},
		"a bearer token beside such runs":         {[]string{"  agent:\n", tokenFile + "  agent:\n", "approvals:\n", runsDir + "approvals:\n"}, change.ErrRunToken},
		"two upstreams":                           {[]string{stdioUpstream, second}, change.ErrUpstreams},
		"a mode that does not run":                {[]string{"mode: OBSERVE", "mode: SHADOW"}, change.ErrMode},
		"another":                                 {[]string{"mode: OBSERVE", "mode: WARN"}, change.ErrMode},
		"a mode there is not":                     {[]string{"mode: OBSERVE", "mode: AUDIT"}, change.ErrPlane},
		"no upstream":                             {[]string{"upstreams:\n  - name: files\n    environment: prod\n" + stdioUpstream, ""}, change.ErrPlane},
		"no mode":                                 {[]string{"mode: OBSERVE\n", ""}, change.ErrPlane},
	} {
		p, _, err := planeAt(t, swap(t, planeYAML, c.pairs...))
		if !errors.Is(err, c.want) || err != nil && c.want == nil {
			t.Errorf("%s: %v, want %v", name, err, c.want)
			continue
		}
		if err != nil {
			refuseMarker(t, err.Error())
			if !reflect.DeepEqual(p, change.Plane{}) {
				t.Errorf("%s: a plane beside the refusal", name)
			}
		}
	}
}

// TestAnEnforcementAPIIsNoMCPListener: it serves on a socket and has no
// upstream of its own.
func TestAnEnforcementAPIIsNoMCPListener(t *testing.T) {
	yaml := swap(t, planeYAML,
		"  kind: stateless_http\n  address: 127.0.0.1:8080\n", "  kind: enforce_api\n  socket: /run/agents.sock\n  execution_lifetime: 1m\n",
		"approvals:\n", "runs:\n  dir: runs\n\napprovals:\n",
		"upstreams:\n  - name: files\n    environment: prod\n"+stdioUpstream,
		"tools:\n  - name: refund\n    effect: TRANSACT\n    provider: payments\n    resource_type: order\n    resource_from: /order_id\n")
	if _, _, err := planeAt(t, yaml); !errors.Is(err, change.ErrListener) {
		t.Errorf("%v, want ErrListener", err)
	}
}

// TestAPrincipalThatIsKeyTextIsRefused: a key given for a name is in no plan.
func TestAPrincipalThatIsKeyTextIsRefused(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(keytext.PKCS8Prefix + strings.Repeat("s", 32)))
	for _, name := range []string{"    id: me\n", "    id: my-client\n"} {
		_, _, err := planeAt(t, swap(t, planeYAML, name, "    id: "+key+"\n"))
		if !errors.Is(err, change.ErrPlane) || strings.Contains(err.Error(), key) {
			t.Errorf("%q as key text: %v, want ErrPlane", name, err)
		}
	}
}

// TestAnAddressIsSpelledOneWay: two spellings of one address are one entry.
func TestAnAddressIsSpelledOneWay(t *testing.T) {
	for given, want := range map[string]string{
		"127.0.0.1:8080":            "127.0.0.1:8080",
		"127.0.0.2:8080":            "127.0.0.2:8080",
		`"[0:0:0:0:0:0:0:1]:8080"`:  "[::1]:8080",
		`"[::ffff:127.0.0.1]:8080"`: "127.0.0.1:8080",
	} {
		if got := plane(t, "127.0.0.1:8080", given).Facts().Address; got != want {
			t.Errorf("%s read as %s, want %s", given, got, want)
		}
	}
}

// TestTheUpstreamIsRedacted: what a configuration may hold of a credential is
// in no fact, and a loader's refusal of the file repeats none of it.
func TestTheUpstreamIsRedacted(t *testing.T) {
	for name, c := range map[string]struct {
		upstream string
		want     inventory.Entry
	}{
		"an argument": {"    command: /opt/MARKER/npx\n    args:\n      - --token=MARKER\n    env:\n      - API_KEY\n",
			inventory.Entry{Name: "files", Transport: "stdio", Command: "npx", Arguments: 1, Variables: []string{"API_KEY"}}},
		"a command line": {"    command: sh MARKER\n",
			inventory.Entry{Name: "files", Transport: "stdio", CommandWithheld: true}},
		"a URL": {"    endpoint: https://MARKER:MARKER@h.example:8443/MARKER?k=MARKER\n",
			inventory.Entry{Name: "files", Transport: "http", Endpoint: "https://h.example:8443"}},
	} {
		facts := plane(t, stdioUpstream, c.upstream).Facts()
		if !reflect.DeepEqual(facts.Upstream, c.want) {
			t.Errorf("%s: %+v, want %+v", name, facts.Upstream, c.want)
		}
		s := newSetup(t, `{"mcpServers":{"files":{"command":"other"}}}`)
		o := s.options(t, plane(t, stdioUpstream, c.upstream))
		_, err := change.Build(o)
		if !errors.Is(err, change.ErrAnotherServer) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		refuseMarker(t, err.Error())
		o.AnotherServer = true
		refuseMarker(t, readsBack(t, build(t, o)))
	}
	for name, upstream := range map[string]string{
		"a URL beside a command":      stdioUpstream + "    endpoint: https://MARKER@h.example/MARKER?k=MARKER\n",
		"a URL of another scheme":     "    endpoint: ftp://MARKER@h.example/MARKER\n",
		"an argument with no command": httpUpstream + "    args:\n      - MARKER\n",
		"a variable with its value":   "    command: npx\n    env:\n      - API_KEY=MARKER\n",
		"an argument cut off":         "    command: npx\n    args:\n      - \"--token=MARKER\n",
	} {
		_, _, err := planeAt(t, swap(t, planeYAML, stdioUpstream, upstream))
		if !errors.Is(err, change.ErrPlane) {
			t.Errorf("%s: %v, want ErrPlane", name, err)
			continue
		}
		refuseMarker(t, err.Error())
	}
}

// TestAPlaneIsReadWithoutTheEnvironment: a variable of this process is not the
// plane's.
func TestAPlaneIsReadWithoutTheEnvironment(t *testing.T) {
	t.Setenv(brand.EnvPrefix+"MODE", "ENFORCE")
	t.Setenv(brand.EnvPrefix+"LISTENER_ADDRESS", "127.0.0.1:1")
	if f := plane(t).Facts(); f.Mode != "OBSERVE" || f.Address != "127.0.0.1:8080" {
		t.Errorf("read as %+v", f)
	}
}

func TestAPlaneThatIsNotThereIsRefused(t *testing.T) {
	dir := t.TempDir()
	big := filepath.Join(dir, "big.yaml")
	write(t, big, planeYAML+strings.Repeat("#", 1<<20))
	open := filepath.Join(dir, "open.yaml")
	write(t, open, planeYAML)
	if err := os.Chmod(open, 0o666); err != nil { //nolint:gosec // G302: the mode is the one under test
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "absent.yaml"), dir, big, open, ""} {
		if p, err := change.ReadPlane(path); !errors.Is(err, change.ErrPlane) || !reflect.DeepEqual(p, change.Plane{}) {
			t.Errorf("%s: %v, want ErrPlane", path, err)
		}
	}
	s := newSetup(t, file)
	if _, err := change.Build(s.options(t, change.Plane{})); !errors.Is(err, change.ErrPlane) {
		t.Errorf("a plan from no plane: %v", err)
	}
}

// TestAPlaneThatChangesWhileItIsReadIsRefused: the facts of one version would
// stand beside the digest of another.
func TestAPlaneThatChangesWhileItIsReadIsRefused(t *testing.T) {
	_, path, err := planeAt(t, planeYAML)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(change.SetAfterDigest(func() { write(t, path, planeYAML+"\n") }))
	if p, err := change.ReadPlane(path); !errors.Is(err, change.ErrPlaneChanged) || !reflect.DeepEqual(p, change.Plane{}) {
		t.Errorf("read %+v with %v, want ErrPlaneChanged", p.Facts(), err)
	}
}
