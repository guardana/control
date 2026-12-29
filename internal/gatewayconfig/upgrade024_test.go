package gatewayconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// key024 is one key 0.24.0 read: its path, the kind of value it took and, for
// a key of a closed set, each spelling.
type key024 struct {
	Path   string   `json:"path"`
	Kind   string   `json:"kind"`
	Values []string `json:"values"`
}

// samples024 is a value of each kind 0.24.0 took; a key of a closed set is
// tried with each of its own.
var samples024 = map[string]string{
	"string": "text", "integer": "7", "true or false": "true", "duration": "90s", "a numeric user id": "501",
	"bytes, plain or with KiB, MiB, GiB": "3MiB", "list": "text", "map": "text",
}

func keys024(t *testing.T) []key024 {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "upgrade-0.24", "keys.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var keys []key024
	for _, line := range bytes.Split(bytes.TrimSpace(raw), []byte("\n")) {
		var k key024
		if err := json.Unmarshal(line, &k); err != nil {
			t.Fatalf("%s: %v", line, err)
		}
		keys = append(keys, k)
	}
	return keys
}

// kinds is the kind of each key this build reads, by its path.
func kinds() map[string]string {
	out := map[string]string{}
	for _, f := range Fields() {
		out[f.Path] = f.Kind
	}
	for _, c := range Collections() {
		out[c.Path] = "list"
		if strings.HasSuffix(c.Path, NamePlaceholder) {
			out[c.Path] = "map"
		}
	}
	return out
}

// set024 sets the key at path, a name standing for each of its placeholders,
// to value as a file does.
func set024(path, value string) error {
	path = strings.NewReplacer("."+IndexPlaceholder, ".0", NamePlaceholder, "X-Team").Replace(path)
	b := &binder{cfg: &Config{source: map[string]string{}}, headers: map[string]string{}}
	for _, m := range mapFields {
		*m.get(b.cfg) = map[string]string{}
	}
	return b.set(path, value, "a file")
}

// replacement is the key this build reads that the refusal of path, a key it
// no longer reads, tells a reader to write: the one path's own retired entry
// names, in the refusal as it is given.
func replacement(path string) (string, error) {
	err := set024(path, "text")
	if err == nil {
		return "", fmt.Errorf("%s is read and listed nowhere", path)
	}
	entry, ok := retiredKeys[path]
	if !ok || !strings.Contains(err.Error(), entry) {
		return "", fmt.Errorf("%s is dropped, and its refusal is not a retired key's: %w", path, err)
	}
	_, by, _ := strings.Cut(entry, path+" is replaced by ")
	if end := strings.IndexFunc(by, func(r rune) bool { return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789_.N", r) }); end >= 0 {
		by = by[:end]
	}
	by = strings.TrimSuffix(by, ".")
	if _, ok := kinds()[by]; !ok {
		return "", fmt.Errorf("%s is dropped, and its retired entry names %q, which this build does not read", path, by)
	}
	return by, nil
}

// kept is nil when k is still taken with a value of the kind and of the set
// it took, or refused naming a replacement. What the value then does is not
// asked here.
func kept(k key024) error {
	kind, ok := kinds()[k.Path]
	if !ok {
		_, err := replacement(k.Path)
		return err
	}
	if kind != k.Kind {
		return fmt.Errorf("%s takes %q, and took %q", k.Path, kind, k.Kind)
	}
	values := k.Values
	if kind != enumKind {
		sample, ok := samples024[kind]
		if !ok {
			return fmt.Errorf("%s: no sample of the kind %q", k.Path, kind)
		}
		values = []string{sample}
	}
	if len(values) == 0 {
		return fmt.Errorf("%s takes one of a set and lists none", k.Path)
	}
	for _, v := range values {
		if err := set024(k.Path, v); err != nil {
			return fmt.Errorf("%s no longer takes %q: %w", k.Path, v, err)
		}
	}
	return nil
}

// TestEveryKeyOf024IsTakenOrNamesItsReplacement: each of the 124 distinct
// keys is taken with a value of the kind and set 0.24.0 took, or is refused
// naming the key that replaced it.
func TestEveryKeyOf024IsTakenOrNamesItsReplacement(t *testing.T) {
	distinct := map[string]bool{}
	for _, k := range keys024(t) {
		if distinct[k.Path] {
			t.Errorf("%s is on two lines", k.Path)
		}
		distinct[k.Path] = true
		if err := kept(k); err != nil {
			t.Error(err)
		}
	}
	if len(distinct) != 124 {
		t.Errorf("the set names %d distinct keys, and 0.24.0 read 124", len(distinct))
	}
}

// TestAWholeFileOf024IsLoaded: a whole configuration of 0.24.0 loads, and each
// key it sets holds the value the file gives it. The two beside the backups of
// 0.24.0 in internal/recovery go through Load too, in the restores there.
func TestAWholeFileOf024IsLoaded(t *testing.T) {
	c, err := Load(filepath.Join("testdata", "upgrade-0.24", "plane.yaml"), nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	set := map[string]string{}
	for _, s := range c.Settings() {
		if c.wasSet(s.Path) {
			set[s.Path] = s.Value
		}
	}
	want := map[string]string{
		"mode": "OBSERVE", "project_id": "orders", "tenant_id": "acme", "environment": "dev", "listener.kind": "stateless_http",
		"listener.address": "127.0.0.1:8080", "listener.principal.id": "agent-runner",
		"listener.agent.id": "orders-assistant", "listener.agent.framework": "example", "policy.bundle_id": "gateway-fixture",
		"policy.bundle_file": "policy.bundle", "policy.key_id": "k1", "policy.public_key": "6kpsY+KcUgq+9VB7Ey7F+ZVHdq6+vnuSQh7qaRRG0iw=",
		"policy.statement_file": "policy.statement", "policy.state_dir": "floors", "policy.freshness_key_id": "f1",
		"policy.freshness_public_key": "1UIH2hlJd9z0atv+wrwudbUtWopCGE/t/cAAJPDj6No=", "policy.poll_interval": "5s", "approvals.authority": "memory",
		"evidence.dir": "spool", "export.endpoint": "https://127.0.0.1:4318/v1/logs",
	}
	if !maps.Equal(set, want) {
		t.Errorf("the file sets\n%q\nwant\n%q", set, want)
	}
	if !slices.Equal(c.Listener.Origins, []string{"http://localhost:5173"}) || len(c.Upstreams) != 1 || c.Upstreams[0].Name != "orders" ||
		c.Upstreams[0].Endpoint != "http://127.0.0.1:1/mcp" {
		t.Errorf("the file lists the origins %q and the upstreams %+v", c.Listener.Origins, c.Upstreams)
	}
}

// TestAKeyIsKeptOnlyAsItWasOrReplaced: the rule takes a retired key whose own
// entry names a key this build reads, and none dropped without one, of
// another kind, or short of a value.
func TestAKeyIsKeptOnlyAsItWasOrReplaced(t *testing.T) {
	if by, err := replacement("approvals.provider"); err != nil || by != "approvals.authority" {
		t.Errorf("approvals.provider is replaced by %q, %v; want approvals.authority", by, err)
	}
	for path, entry := range map[string]string{
		"old.unread": "old.unread is replaced by approvals.nowhere, which nothing reads",
		"old.other":  "old.another is replaced by log.level",
	} {
		retiredKeys[path] = entry
		defer delete(retiredKeys, path)
	}
	for _, c := range []struct {
		key  key024
		want string
	}{
		{key024{"approvals.provider", enumKind, []string{"memory", "file"}}, ""},
		{key024{"log.level", enumKind, []string{"debug", "warn"}}, ""},
		{key024{"upstream.fetch_timeout", "duration", nil}, "upstream.fetch_timeout is dropped, and its refusal is not"},
		{key024{"upstreams.N.url", "string", nil}, "upstreams.N.url is dropped, and its refusal is not"},
		{key024{"old.unread", "string", nil}, `old.unread is dropped, and its retired entry names "approvals.nowhere"`},
		{key024{"old.other", "string", nil}, `old.other is dropped, and its retired entry names ""`},
		{key024{"export.in_flight", "duration", nil}, `export.in_flight takes "integer", and took "duration"`},
		{key024{"log.level", enumKind, []string{"debug", "trace"}}, `log.level no longer takes "trace"`},
	} {
		err := kept(c.key)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.key.Path, err, c.want)
		}
	}
}
