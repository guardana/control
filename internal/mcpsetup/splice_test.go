package mcpsetup_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"pgregory.net/rapid"

	"github.com/guardana/control/internal/mcpsetup"
)

// writer lays a document out piece by piece with white space a formatter
// would not choose, and notes where the target's value begins and ends.
type writer struct {
	t          *rapid.T
	b          strings.Builder
	start, end int
}

func (w *writer) space() {
	w.b.WriteString(rapid.SampledFrom([]string{"", "", " ", "\t", "\r\n", "\n\n  ", " \r\n\t "}).Draw(w.t, "space"))
}

// put writes each piece with white space before and after it.
func (w *writer) put(pieces ...string) {
	for _, p := range pieces {
		w.space()
		w.b.WriteString(p)
		w.space()
	}
}

// anyValue is one JSON value spelled as a decoder and an encoder would not
// spell it again.
var anyValue = rapid.SampledFrom([]string{
	`1e2`, `1.0`, `-0`, `1E+400`, `12345678901234567890`, `null`, `true`, `""`, `"\u0041\/\ud83d\ude00"`, `"żółw"`,
	`"{\"mcpServers\":{\"a\":{}}}"`, `[]`, `{ }`, "[ 1 ,\r\n2 ]", `{"b":1,"a":{"b" : 2}}`, `{"type":"stdio","command":"x","args":["// no"]}`,
	`{"mcpServers":{"a":{"url":"u"}}}`,
})

var newEntry = rapid.SampledFrom([]string{
	`{}`, `{"type":"http","url":"http://127.0.0.1:8080/mcp"}`, "{\r\n \"n\" : 1e2 }", `{"a":{"mcpServers":{"a":{}}}}`,
})

// object writes the members given and returns nothing: target, when it is one
// of them, has its value's place noted.
func (w *writer) object(names []string, target int, value func(i int)) {
	w.put("{")
	for i, name := range names {
		if i > 0 {
			w.put(",")
		}
		w.put(name, ":")
		if i == target {
			w.start = w.b.Len()
		}
		value(i)
		if i == target {
			w.end = w.b.Len()
		}
	}
	w.put("}")
}

func TestReplaceKeepsEveryOtherByte(t *testing.T) {
	// The spelling in the file, and the name it decodes to.
	spelled := [][2]string{
		{`"a"`, "a"}, {`"\u0062"`, "b"}, {`"c\/d"`, "c/d"}, {`"z\u0142o\"ty"`, "z\u0142o\"ty"}, {`""`, ""}, {`"mcpServers"`, "mcpServers"}, {`"e f"`, "e f"},
	}
	rapid.Check(t, func(t *rapid.T) {
		w := &writer{t: t}
		list := rapid.Permutation(spelled).Draw(t, "servers")[:rapid.IntRange(1, len(spelled)).Draw(t, "count")]
		target := rapid.IntRange(0, len(list)-1).Draw(t, "target")
		var inside []string
		for _, s := range list {
			inside = append(inside, s[0])
		}
		outer := rapid.Permutation([]string{`"mcp\u0053ervers"`, `"x"`, `"a"`, `"\u017cz"`}).Draw(t, "outer")
		at := slices.Index(outer, `"mcp\u0053ervers"`)
		w.object(outer, -1, func(i int) {
			if i != at {
				w.put(anyValue.Draw(t, "other"))
				return
			}
			w.object(inside, target, func(int) { w.b.WriteString(anyValue.Draw(t, "server")) })
		})
		raw, entry := w.b.String(), newEntry.Draw(t, "entry")

		doc, err := mcpsetup.ParseDocument([]byte(raw), mcpsetup.MaxProjectFileBytes)
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		out, err := doc.Replace(servers, list[target][1], []byte(entry))
		if err != nil {
			t.Fatalf("%q: %v", raw, err)
		}
		if want := raw[:w.start] + entry + raw[w.end:]; string(out) != want {
			t.Fatalf("changed %q\ninto    %q\nwant    %q", raw, out, want)
		}
		if old := raw[w.start:w.end]; old[0] == '{' {
			changed, err := mcpsetup.ParseDocument(out, mcpsetup.MaxProjectFileBytes)
			if err != nil {
				t.Fatal(err)
			}
			if again, err := changed.Replace(servers, list[target][1], []byte(old)); err != nil || string(again) != raw {
				t.Fatalf("the entry put back gave %q with %v, want %q", again, err, raw)
			}
		}
	})
}

func TestReplaceRefuses(t *testing.T) {
	const raw = `{"mcpServers":{"a":{},"b":{}},"projects":{"/p":{"mcpServers":{"c":{}}}}}`
	padded := raw + strings.Repeat(" ", mcpsetup.MaxProjectFileBytes-len(raw))
	nested := func(n int) string { return `{"x":` + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + `}` }
	for name, c := range map[string]struct {
		raw, server, entry string
		want               error
	}{
		"no such server":              {raw, "z", `{}`, mcpsetup.ErrNoServer},
		"a server of another place":   {raw, "c", `{}`, mcpsetup.ErrNoServer},
		"another case":                {raw, "A", `{}`, mcpsetup.ErrNoServer},
		"no servers member":           {`{}`, "a", `{}`, mcpsetup.ErrNoServer},
		"servers not an object":       {`{"mcpServers":[]}`, "a", `{}`, mcpsetup.ErrNotServers},
		"no entry":                    {raw, "a", ``, mcpsetup.ErrEntry},
		"an entry that is a string":   {raw, "a", `"x"`, mcpsetup.ErrEntry},
		"an entry and one more":       {raw, "a", `{},"evil":{}`, mcpsetup.ErrEntry},
		"an entry that closes":        {raw, "a", `{}},"x":{"y":{}`, mcpsetup.ErrEntry},
		"an entry with a comment":     {raw, "a", `{}/**/`, mcpsetup.ErrEntry},
		"an entry with space before":  {raw, "a", ` {}`, mcpsetup.ErrEntry},
		"an entry with space after":   {raw, "a", "{}\n", mcpsetup.ErrEntry},
		"an entry that repeats":       {raw, "a", `{"url":"x","url":"y"}`, mcpsetup.ErrEntry},
		"an entry as deep as it fits": {raw, "a", nested(62), nil},
		"an entry one deeper":         {raw, "a", nested(63), mcpsetup.ErrTooDeep},
		"a file at its bound":         {padded, "a", `{}`, nil},
		"a file one past its bound":   {padded, "a", `{ }`, mcpsetup.ErrTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			doc, err := mcpsetup.ParseDocument([]byte(c.raw), mcpsetup.MaxProjectFileBytes)
			if err != nil {
				t.Fatal(err)
			}
			out, err := doc.Replace(servers, c.server, []byte(c.entry))
			if !errors.Is(err, c.want) || (err == nil) != (out != nil) {
				t.Fatalf("wrote %.80q with %v, want %v", out, err, c.want)
			}
		})
	}
}

func TestReplaceUnderAPath(t *testing.T) {
	doc, err := mcpsetup.ParseDocument([]byte(`{"mcpServers":{"a":{"n":1}},"projects":{"/p":{"mcpServers":{"a":{"n":2}, "b":3}}}}`), 1<<10)
	if err != nil {
		t.Fatal(err)
	}
	out, err := doc.Replace(mcpsetup.Place{Member: "mcpServers", Under: []string{"projects", "/p"}}, "a", []byte(`{"n":4}`))
	if want := `{"mcpServers":{"a":{"n":1}},"projects":{"/p":{"mcpServers":{"a":{"n":4}, "b":3}}}}`; err != nil || string(out) != want {
		t.Fatalf("wrote %s with %v, want %s", out, err, want)
	}
}

// independent reads servers with the standard library alone, by exact names.
func independent(raw []byte, member string) (map[string]json.RawMessage, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return nil, err
	}
	var in map[string]json.RawMessage
	if v, ok := top[member]; ok {
		if err := json.Unmarshal(v, &in); err != nil {
			return nil, fmt.Errorf("servers: %w", err)
		}
	}
	return in, nil
}
