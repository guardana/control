package gatewayconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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

// kept is nil when a file that sets k is still understood: k is read with
// the kind of value it took and every value of it, or refused saying which
// key of this build replaces it.
func kept(k key024) error {
	path := strings.NewReplacer("."+IndexPlaceholder, ".0", NamePlaceholder, "X-Team").Replace(k.Path)
	set := func(value string) error {
		b := &binder{cfg: &Config{source: map[string]string{}}, headers: map[string]string{}}
		for _, m := range mapFields {
			*m.get(b.cfg) = map[string]string{}
		}
		return b.set(path, value, "a file")
	}
	read := kinds()
	kind, ok := read[k.Path]
	if !ok {
		err := set("text")
		if err == nil {
			return fmt.Errorf("%s is read and listed nowhere", k.Path)
		}
		_, by, _ := strings.Cut(err.Error(), k.Path+" is replaced by ")
		end := strings.IndexFunc(by, func(r rune) bool { return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyz0123456789_.N", r) })
		if end >= 0 {
			by = by[:end]
		}
		if _, ok := read[strings.TrimSuffix(by, ".")]; !ok {
			return fmt.Errorf("%s is dropped, and its refusal names no key that replaces it: %w", k.Path, err)
		}
		return nil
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
		if err := set(v); err != nil {
			return fmt.Errorf("%s no longer takes %q: %w", k.Path, v, err)
		}
	}
	return nil
}

// TestEveryKeyOf024IsReadOrNamesItsReplacement holds a file written for
// 0.24.0 to the rule its unversioned format has: a key keeps its meaning, and
// one removed is refused naming what replaced it.
func TestEveryKeyOf024IsReadOrNamesItsReplacement(t *testing.T) {
	keys := keys024(t)
	if len(keys) != 124 {
		t.Fatalf("the set holds %d keys, and 0.24.0 read 124", len(keys))
	}
	for _, k := range keys {
		if err := kept(k); err != nil {
			t.Error(err)
		}
	}
}

// TestAKeyIsKeptOnlyAsItWasOrReplaced: the rule takes a retired key whose
// refusal names its replacement, and none dropped without one, of another
// kind, or short of a value.
func TestAKeyIsKeptOnlyAsItWasOrReplaced(t *testing.T) {
	for _, c := range []struct {
		key  key024
		want string
	}{
		{key024{"approvals.provider", enumKind, []string{"memory", "file"}}, ""},
		{key024{"log.level", enumKind, []string{"debug", "warn"}}, ""},
		{key024{"upstream.fetch_timeout", "duration", nil}, "upstream.fetch_timeout is dropped"},
		{key024{"upstreams.N.url", "string", nil}, "upstreams.N.url is dropped"},
		{key024{"export.in_flight", "duration", nil}, `export.in_flight takes "integer", and took "duration"`},
		{key024{"log.level", enumKind, []string{"debug", "trace"}}, `log.level no longer takes "trace"`},
	} {
		err := kept(c.key)
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.HasPrefix(err.Error(), c.want)) {
			t.Errorf("%s: %v, want %q", c.key.Path, err, c.want)
		}
	}
}
