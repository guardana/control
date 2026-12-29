package gatewayconfig

import (
	"os"
	"slices"
	"strings"
	"testing"
)

// exportLine is the document's collector endpoint, an https URL.
const exportLine = "  endpoint: https://127.0.0.1:4318/v1/logs\n"

// TestAnHTTPSCollectorLoads: the document's https endpoint loads with no
// plaintext setting, and so does an explicit false.
func TestAnHTTPSCollectorLoads(t *testing.T) {
	if !strings.Contains(document, exportLine) || strings.Contains(document, "allow_plaintext") {
		t.Fatal("the document no longer exports to an https collector alone")
	}
	if got := load(t, write(t, "")).Export.Endpoint; got != "https://127.0.0.1:4318/v1/logs" {
		t.Errorf("export.endpoint = %q", got)
	}
	path := write(t, "")
	setEnv(t, "export.endpoint", "https://collector.example/v1/logs")
	setEnv(t, "export.allow_plaintext", "false")
	if cfg := load(t, path); cfg.Export.AllowPlaintext {
		t.Error("export.allow_plaintext: false reads as true")
	}
}

// TestPlaintextExportIsRefusedNamingTheRelease: an http endpoint, on the
// loopback or not, and export.allow_plaintext set true beside any endpoint
// are refused at load, each naming the release that removed plaintext export
// and the two ways that remain, and never printing the endpoint's userinfo.
func TestPlaintextExportIsRefusedNamingTheRelease(t *testing.T) {
	for name, tc := range map[string]struct {
		endpoint, plaintext, uid, key string
	}{
		"http on the loopback":            {"http://127.0.0.1:4318/v1/logs", "false", "", "export.endpoint: "},
		"http under the old setting":      {"http://127.0.0.1:4318/v1/logs", "true", "", "export.allow_plaintext: "},
		"http to another host":            {"http://collector.example:4318/v1/logs", "false", "", "export.endpoint: "},
		"http carrying a credential":      {"http://user:hunter2@127.0.0.1:4318/v1/logs", "false", "", "export.endpoint: "},
		"an upper-case scheme":            {"HTTP://127.0.0.1:4318/v1/logs", "false", "", "export.endpoint: "},
		"the old setting beside https":    {"https://collector.example/v1/logs", "true", "", "export.allow_plaintext: "},
		"the old setting beside a socket": {"unix:///run/c.sock", "true", "7", "export.allow_plaintext: "},
	} {
		t.Run(name, func(t *testing.T) {
			path := write(t, "")
			setEnv(t, "export.endpoint", tc.endpoint)
			setEnv(t, "export.allow_plaintext", tc.plaintext)
			if tc.uid != "" {
				setEnv(t, "export.collector_uid", tc.uid)
			}
			_, err := Load(path, os.Environ())
			if err == nil {
				t.Fatal("Load accepted it")
			}
			msg := err.Error()
			for _, want := range []string{tc.key, "removed in 0.17", "unix:///path with export.collector_uid", "https://"} {
				if !strings.Contains(msg, want) {
					t.Errorf("the refusal %q does not say %q", msg, want)
				}
			}
			if strings.Contains(msg, "hunter2") {
				t.Errorf("the refusal %q prints the endpoint's credential", msg)
			}
		})
	}
}

// TestACollectorEndpointThatIsNoneOfTheTwoIsRefused: a scheme that is
// neither unix nor https, and an https URL with no host, are refused naming
// the two forms, without the value's credential.
func TestACollectorEndpointThatIsNoneOfTheTwoIsRefused(t *testing.T) {
	for _, endpoint := range []string{"ftp://collector.example/v1/logs", "https:///v1/logs", "collector:4318",
		"grpc://user:hunter2@collector:4317"} {
		path := write(t, "")
		setEnv(t, "export.endpoint", endpoint)
		_, err := Load(path, os.Environ())
		if err == nil || !strings.Contains(err.Error(), "export.endpoint: ") ||
			!strings.Contains(err.Error(), "is not unix:///path or an https URL") || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: Load = %v", endpoint, err)
		}
	}
}

// offLoopbackDocument is the document without its loopback origin, which only
// a listener on loopback admits.
func offLoopbackDocument(t *testing.T) string {
	t.Helper()
	return without(t, "  origins:\n    - http://localhost:5173")
}

// TestAListenerIsOnLoopbackByItsAddress: a loopback literal in any spelling and
// localhost are loopback. Every interface, however it is written, another
// address and any other name are not, and neither is a name that would resolve
// to loopback, since nothing here resolves it.
func TestAListenerIsOnLoopbackByItsAddress(t *testing.T) {
	doc := offLoopbackDocument(t)
	for address, off := range map[string]bool{
		"127.0.0.1:8080": false, "127.0.0.2:0": false, "[::1]:8080": false, "[0:0:0:0:0:0:0:1]:8080": false,
		"[::ffff:127.0.0.1]:8080": false, "localhost:8080": false,
		"0.0.0.0:8080": true, ":8080": true, "[::]:8080": true, "[::ffff:0.0.0.0]:8080": true,
		"192.0.2.1:8080": true, "[2001:db8::1]:8080": true, "gateway.example:8080": true,
		"localhost.example:8080": true, "127.0.0.1.example:8080": true, "127.1:8080": true,
	} {
		for _, kind := range []string{ListenerStatelessHTTP, ListenerStatefulHTTP} {
			path := writeDocument(t, doc)
			setEnv(t, "listener.address", address)
			setEnv(t, "listener.kind", kind)
			cfg, err := Load(path, os.Environ())
			if err != nil {
				t.Fatalf("%s at %s: %v", kind, address, err)
			}
			if got := cfg.ListenerOffLoopback(); got != off {
				t.Errorf("%s at %s is off loopback %t, want %t", kind, address, got, off)
			}
		}
	}
}

// TestAListenerThatBindsNoAddressIsNotOffLoopback: the enforcement API's socket
// and a stdio pipe leave the machine by no address, whatever the key holds.
func TestAListenerThatBindsNoAddressIsNotOffLoopback(t *testing.T) {
	for _, kind := range []string{ListenerStdio, ListenerEnforceAPI} {
		cfg := &Config{Listener: ListenerConfig{Kind: kind, Address: "0.0.0.0:8080"}}
		if cfg.ListenerOffLoopback() {
			t.Errorf("a %s listener is off loopback", kind)
		}
	}
}

// TestAPlaintextUpstreamIsNamedByItsHost: an http endpoint is named by its key
// unless its host is loopback, as a listener's address is judged; an https one
// and a command never are.
func TestAPlaintextUpstreamIsNamedByItsHost(t *testing.T) {
	for endpoint, named := range map[string]bool{
		"http://127.0.0.1:1/mcp": false, "http://[::1]:1/mcp": false, "http://[::ffff:127.0.0.1]:1/mcp": false,
		"http://localhost:1/mcp": false, "https://orders.example/mcp": false,
		"http://orders.example/mcp": true, "HTTP://orders.example/mcp": true, "http://192.0.2.1/mcp": true,
		"http://0.0.0.0:1/mcp": true, "http://127.0.0.1@orders.example/mcp": true, "http://localhost.example/mcp": true,
	} {
		doc := document + "  - name: local\n    command: server\n  - name: billing\n    endpoint: \"" + endpoint + "\"\n"
		want := []string(nil)
		if named {
			want = []string{"upstreams.2.endpoint"}
		}
		if got := load(t, writeDocument(t, doc)).PlaintextUpstreams(); !slices.Equal(got, want) {
			t.Errorf("%s: named %q, want %q", endpoint, got, want)
		}
	}
}
