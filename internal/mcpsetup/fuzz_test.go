package mcpsetup_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/mcpsetup"
)

const fuzzMaxBytes = 1 << 16

// seeds are files of the shapes the parser takes and the ones it refuses.
var seeds = []string{
	`{"mcpServers":{"files":{"command":"npx","args":["-y","server"],"env":{"KEY":"v"}},"web":{"type":"http","url":"https://h/mcp"}}}`,
	"{\r\n\t\"n\" : 1e2 , \"mcp\\u0053ervers\" : { \"\\u0061\" : 1.0 , \"b\\/\\ud83d\\ude00\" : [ { } ] } }\r\n",
	`{"mcpServers":{"a":{},"a":{}}}`,
	`{"mcpServers":[]}`,
	`{"a":"\ud800"}`,
	"\xef\xbb\xbf{}",
	`{} // x`,
	`{"a":[1,]}`,
	`{"mcpServers":{"a":{}}}{}`,
	strings.Repeat(`{"a":`, 65) + `1` + strings.Repeat(`}`, 65),
}

// refusals is every refusal the parser may give.
var refusals = []error{
	mcpsetup.ErrTooLarge, mcpsetup.ErrByteOrderMark, mcpsetup.ErrNotUTF8, mcpsetup.ErrComment, mcpsetup.ErrSyntax, mcpsetup.ErrTrailing,
	mcpsetup.ErrTooDeep, mcpsetup.ErrSurrogate, mcpsetup.ErrRepeated, mcpsetup.ErrNotObject,
}

// depth is how many objects and arrays of v stand inside one another.
func depth(v any) int {
	deepest := 0
	switch v := v.(type) {
	case map[string]any:
		for _, m := range v {
			deepest = max(deepest, depth(m))
		}
	case []any:
		for _, m := range v {
			deepest = max(deepest, depth(m))
		}
	default:
		return 0
	}
	return deepest + 1
}

// FuzzParseDocument: a refusal is one of the parser's own with nothing read;
// what parses is plain JSON within the bounds, reads as the standard library
// reads it, and redacts to one printable line.
func FuzzParseDocument(f *testing.F) {
	for _, raw := range formatseeds.Files(f, "agent-client-mcp-configuration-imported") {
		f.Add(raw)
	}
	for _, s := range seeds {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		doc, err := mcpsetup.ParseDocument(raw, fuzzMaxBytes)
		if err != nil {
			if !reflect.DeepEqual(doc, mcpsetup.Document{}) || !isOneOf(err, refusals) {
				t.Fatalf("refused with %v and %v", err, doc)
			}
			return
		}
		checkPlain(t, raw)
		checkServers(t, raw, doc)
	})
}

func checkPlain(t *testing.T, raw []byte) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var plain map[string]any
	err := dec.Decode(&plain)
	if err != nil || !json.Valid(raw) || !utf8.Valid(raw) || len(raw) > fuzzMaxBytes || depth(plain) > 64 {
		t.Fatalf("accepted %q: %v, depth %d", raw, err, depth(plain))
	}
}

func checkServers(t *testing.T, raw []byte, doc mcpsetup.Document) {
	list, err := doc.Servers(servers)
	if err != nil {
		if list != nil || !isOneOf(err, []error{mcpsetup.ErrNotServers, mcpsetup.ErrTooManyServers, mcpsetup.ErrServerName}) {
			t.Fatalf("refused with %v and %v", err, list)
		}
		return
	}
	want, err := independent(raw, servers.Member)
	if err != nil || len(want) != len(list) || len(list) > 256 {
		t.Fatalf("%d servers, the standard library reads %d with %v", len(list), len(want), err)
	}
	for _, s := range list {
		if len(s.Name) > 128 || !bytes.Equal(want[s.Name], s.Value) {
			t.Fatalf("server %q is %q, the standard library reads %q", s.Name, s.Value, want[s.Name])
		}
		checkRedacted(t, s)
	}
}

func checkRedacted(t *testing.T, s mcpsetup.Server) {
	r, err := mcpsetup.Redact(s)
	if err != nil {
		if !errors.Is(err, mcpsetup.ErrEntry) {
			t.Fatalf("refused with %v", err)
		}
		return
	}
	for _, c := range r.String() {
		if c < 0x20 || c > 0x7e {
			t.Fatalf("%q holds %U", r, c)
		}
	}
}

func isOneOf(err error, list []error) bool {
	for _, e := range list {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// FuzzReplaceServer: a change is the input with one value cut out and the
// entry in its place, and the standard library reads back the entry under the
// name and every other server as it was.
func FuzzReplaceServer(f *testing.F) {
	for _, s := range seeds {
		f.Add([]byte(s), []byte(`{"type":"http","url":"http://127.0.0.1:8080/mcp"}`), uint(0))
		f.Add([]byte(s), []byte(`{},"b":{}`), uint(1))
	}
	f.Fuzz(func(t *testing.T, raw, entry []byte, pick uint) {
		doc, err := mcpsetup.ParseDocument(raw, fuzzMaxBytes)
		if err != nil {
			return
		}
		list, err := doc.Servers(servers)
		if err != nil || len(list) == 0 {
			return
		}
		target := list[pick%uint(len(list))]
		out, err := doc.Replace(servers, target.Name, entry)
		if err != nil {
			if out != nil || !isOneOf(err, []error{mcpsetup.ErrEntry, mcpsetup.ErrTooDeep, mcpsetup.ErrTooLarge}) {
				t.Fatalf("refused with %v and %q", err, out)
			}
			return
		}
		if !cutAndPut(raw, target.Value, entry, out) {
			t.Fatalf("%q with %q in place of %q became %q", raw, entry, target.Value, out)
		}
		before, err := independent(raw, servers.Member)
		if err != nil {
			t.Fatal(err)
		}
		after, err := independent(out, servers.Member)
		if err != nil {
			t.Fatal(err)
		}
		before[target.Name] = entry
		if !reflect.DeepEqual(before, after) {
			t.Fatalf("the standard library reads %q, want %q", after, before)
		}
	})
}

// cutAndPut reports whether out is raw with one copy of old replaced by put.
func cutAndPut(raw, old, put, out []byte) bool {
	for i := 0; i+len(old) <= len(raw); i++ {
		if bytes.HasPrefix(raw[i:], old) && bytes.HasPrefix(out, raw[:i]) &&
			bytes.HasPrefix(out[i:], put) && bytes.Equal(out[i+len(put):], raw[i+len(old):]) {
			return true
		}
	}
	return false
}
