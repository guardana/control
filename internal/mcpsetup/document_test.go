package mcpsetup_test

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup"
)

// servers is the place every document here keeps its servers at.
var servers = mcpsetup.Place{Member: "mcpServers"}

// read parses raw and reads its servers, as a caller does before it says
// anything about a file.
func read(raw string) ([]mcpsetup.Server, error) {
	doc, err := mcpsetup.ParseDocument([]byte(raw), mcpsetup.MaxProjectFileBytes)
	if err != nil {
		return nil, err
	}
	return doc.Servers(servers)
}

func TestAMalformedFileIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		raw  string
		want error
		at   string
	}{
		"empty":                     {"", mcpsetup.ErrSyntax, "line 1, column 1"},
		"white space alone":         {" \n ", mcpsetup.ErrSyntax, "line 2, column 2"},
		"truncated":                 {`{"mcpServers":{"a":{}`, mcpsetup.ErrSyntax, "line 1, column 22"},
		"truncated in a string":     {`{"mcpSer`, mcpsetup.ErrSyntax, "line 1, column 9"},
		"byte-order mark":           {"\xef\xbb\xbf{}", mcpsetup.ErrByteOrderMark, "line 1, column 1"},
		"line comment":              {"{\n  // note\n  \"mcpServers\":{}}", mcpsetup.ErrComment, "line 2, column 3"},
		"block comment":             {`{"mcpServers":/* note */{}}`, mcpsetup.ErrComment, "line 1, column 15"},
		"comment after":             {"{}\n// note", mcpsetup.ErrComment, "line 2, column 1"},
		"lone slash":                {`{"a":/}`, mcpsetup.ErrSyntax, "line 1, column 6"},
		"trailing comma":            {`{"mcpServers":{"a":{},}}`, mcpsetup.ErrSyntax, "line 1, column 23"},
		"trailing comma in a list":  {`{"a":[1,]}`, mcpsetup.ErrSyntax, "line 1, column 9"},
		"error before a comment":    {`{"a": 'b' // c`, mcpsetup.ErrSyntax, "line 1, column 7"},
		"second document":           {"{}\r\n {}", mcpsetup.ErrTrailing, "line 2, column 2"},
		"byte after the document":   {"{}\x00", mcpsetup.ErrTrailing, "line 1, column 3"},
		"comma after the document":  {"{} ,", mcpsetup.ErrTrailing, "line 1, column 4"},
		"replacement and not UTF-8": {"{\"a\":\"\ufffd\xc3\"}", mcpsetup.ErrNotUTF8, "line 1, column 8"},
		"not UTF-8 in a string":     {"{\"\u017c\":\"\xff\"}", mcpsetup.ErrNotUTF8, "line 1, column 7"},
		"UTF-16":                    {"\xff\xfe{\x00}\x00", mcpsetup.ErrNotUTF8, "line 1, column 1"},
		"high surrogate alone":      {`{"a":"\ud800"}`, mcpsetup.ErrSurrogate, "line 1, column 7"},
		"low surrogate alone":       {`{"a":"x\udc00"}`, mcpsetup.ErrSurrogate, "line 1, column 8"},
		"surrogates reversed":       {`{"a":"\udc00\ud800"}`, mcpsetup.ErrSurrogate, "line 1, column 7"},
		"two high surrogates":       {`{"a":"\ud83d\ud83d\ude00"}`, mcpsetup.ErrSurrogate, "line 1, column 7"},
		"surrogate in a name":       {`{"\uD800":1}`, mcpsetup.ErrSurrogate, "line 1, column 3"},
		"array document":            {`[{"mcpServers":{}}]`, mcpsetup.ErrNotObject, "line 1, column 1"},
		"null document":             {" null", mcpsetup.ErrNotObject, "line 1, column 2"},
		"servers an array":          {`{"mcpServers":[]}`, mcpsetup.ErrNotServers, "line 1, column 15"},
		"servers null":              {`{"mcpServers": null}`, mcpsetup.ErrNotServers, "line 1, column 16"},
		"servers twice":             {`{"mcpServers":{}, "mcpServers":{}}`, mcpsetup.ErrRepeated, "line 1, column 19"},
		"servers twice by escape":   {`{"mcpServers":{},"mcp\u0053ervers":{}}`, mcpsetup.ErrRepeated, "line 1, column 18"},
		"a server twice":            {`{"mcpServers":{"a":{},"a":{}}}`, mcpsetup.ErrRepeated, "line 1, column 23"},
		"twice inside a list":       {`{"a":[1,{"b":[],"b":2}]}`, mcpsetup.ErrRepeated, "line 1, column 17"},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := read(c.raw)
			if !errors.Is(err, c.want) || got != nil {
				t.Fatalf("read %v with %v, want %v", got, err, c.want)
			}
			if !strings.HasSuffix(err.Error(), "at "+c.at) {
				t.Fatalf("refusal %q, want it at %s", err, c.at)
			}
		})
	}
}

func TestAPlainFileIsRead(t *testing.T) {
	const raw = "\r\n{ \"big\": 1e999, \"mcpServers\" :\t{\"b\\u0041\" : {\"x\": \"// \\ud83d\\ude00 \\\\ud800\"} ,\r\n" +
		"\"\": 1.0 , \"c\":null}, \"other\": [{\"b\":1},{\"b\":1}],\n" +
		"\"projects\":{\"/home/a\":{\"mcpServers\":{\"local\":{}}},\"/home/b\":{},\"/home/c\":7}}\n"
	doc, err := mcpsetup.ParseDocument([]byte(raw), len(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		at   mcpsetup.Place
		want string
		err  error
	}{
		{at: servers, want: `bA={"x": "// \ud83d\ude00 \\ud800"}|=1.0|c=null|`},
		{at: mcpsetup.Place{Member: "mcpServers", Under: []string{"projects", "/home/a"}}, want: "local={}|"},
		{at: mcpsetup.Place{Member: "mcpServers", Under: []string{"projects", "/home/b"}}},
		{at: mcpsetup.Place{Member: "mcpServers", Under: []string{"projects", "/home/z"}}},
		{at: mcpsetup.Place{Member: "mcpServers", Under: []string{"projects", "/home/c"}}, err: mcpsetup.ErrNotServers},
		{at: mcpsetup.Place{Member: "MCPSERVERS"}},
	} {
		got, err := doc.Servers(c.at)
		if !errors.Is(err, c.err) {
			t.Fatalf("%v: %v, want %v", c.at, err, c.err)
		}
		var b strings.Builder
		for _, s := range got {
			fmt.Fprintf(&b, "%s=%s|", s.Name, s.Value)
		}
		if b.String() != c.want {
			t.Errorf("%v: %q, want %q", c.at, b.String(), c.want)
		}
	}
}

// A caller that writes to the bytes it handed over, or to a value it was
// handed, changes nothing the document says.
func TestADocumentKeepsItsOwnBytes(t *testing.T) {
	raw := []byte(`{"mcpServers":{"a":{"n":1}}}`)
	doc, err := mcpsetup.ParseDocument(raw, len(raw))
	if err != nil {
		t.Fatal(err)
	}
	clear(raw)
	for range 2 {
		got, err := doc.Servers(servers)
		if err != nil || len(got) != 1 || string(got[0].Value) != `{"n":1}` {
			t.Fatalf("read %s with %v", got, err)
		}
		clear(got[0].Value)
	}
}

func TestTheParserHoldsItsBounds(t *testing.T) {
	deep := func(n int) string {
		return `{"mcpServers":{},"a":` + strings.Repeat("[", n-1) + strings.Repeat("]", n-1) + `}`
	}
	many := func(n int) string {
		var names []string
		for i := range n {
			names = append(names, fmt.Sprintf(`"s%d":{}`, i))
		}
		return `{"mcpServers":{` + strings.Join(names, ",") + `}}`
	}
	named := func(name string) string { return `{"mcpServers":{"` + name + `":{}}}` }
	sized := func(n int) string { return `{"mcpServers":{}}` + strings.Repeat(" ", n-17) }

	for name, c := range map[string]struct {
		raw   string
		limit int
		want  error
	}{
		"depth 64":                 {raw: deep(64)},
		"depth 65":                 {raw: deep(65), want: mcpsetup.ErrTooDeep},
		"depth 65 of objects":      {raw: strings.Repeat(`{"a":`, 65) + "1" + strings.Repeat("}", 65), want: mcpsetup.ErrTooDeep},
		"depth in the brackets":    {raw: `{"a":"` + strings.Repeat("[", 100) + `"}`},
		"wide, not deep":           {raw: `{"a":[` + strings.Repeat("[],", 100) + `[]]}`},
		"256 servers":              {raw: many(256)},
		"257 servers":              {raw: many(257), want: mcpsetup.ErrTooManyServers},
		"name of 128 bytes":        {raw: named(strings.Repeat("a", 128))},
		"name of 129 bytes":        {raw: named(strings.Repeat("a", 129)), want: mcpsetup.ErrServerName},
		"name of 128 in 64 runes":  {raw: named(strings.Repeat("\u017c", 64))},
		"name of 129 in 65 runes":  {raw: named(strings.Repeat("\u017c", 64) + "a"), want: mcpsetup.ErrServerName},
		"name of 128 by escapes":   {raw: named(strings.Repeat(`\u0061`, 128))},
		"another member's name":    {raw: `{"` + strings.Repeat("a", 129) + `":{}}`},
		"project file at 1 MiB":    {raw: sized(1048576)},
		"project file past 1 MiB":  {raw: sized(1048577), want: mcpsetup.ErrTooLarge},
		"home file at 16 MiB":      {raw: sized(16777216), limit: mcpsetup.MaxHomeFileBytes},
		"home file past 16 MiB":    {raw: sized(16777217), limit: mcpsetup.MaxHomeFileBytes, want: mcpsetup.ErrTooLarge},
		"a limit past the largest": {raw: sized(16777217), limit: 1 << 30, want: mcpsetup.ErrTooLarge},
		"a negative limit":         {raw: "{}", limit: -1, want: mcpsetup.ErrTooLarge},
	} {
		t.Run(name, func(t *testing.T) {
			limit := c.limit
			if limit == 0 {
				limit = mcpsetup.MaxProjectFileBytes
			}
			doc, err := mcpsetup.ParseDocument([]byte(c.raw), limit)
			if err == nil {
				_, err = doc.Servers(servers)
			}
			if !errors.Is(err, c.want) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
		})
	}
}

// A document that was never parsed holds nothing and says so.
func TestAnUnreadDocumentIsNotAnEmptyOne(t *testing.T) {
	got, err := mcpsetup.Document{}.Servers(servers)
	if err == nil || got != nil {
		t.Fatalf("read %v with %v, want a refusal", got, err)
	}
	out, err := mcpsetup.Document{}.Replace(servers, "a", []byte("{}"))
	if err == nil || out != nil {
		t.Fatalf("wrote %q with %v, want a refusal", out, err)
	}
}

func TestNamesListsTheMembersOfAnObject(t *testing.T) {
	const raw = `{"projects":{"/b":{"x":1},"/\u0061":{},"":7},"n":1}`
	doc, err := mcpsetup.ParseDocument([]byte(raw), len(raw))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		under []string
		want  []string
		err   error
	}{
		{want: []string{"projects", "n"}},
		{under: []string{"projects"}, want: []string{"/b", "/a", ""}},
		{under: []string{"projects", "/b"}, want: []string{"x"}},
		{under: []string{"projects", "/a"}},
		{under: []string{"Projects"}},
		{under: []string{"n"}, err: mcpsetup.ErrNotServers},
		{under: []string{"projects", ""}, err: mcpsetup.ErrNotServers},
	} {
		got, err := doc.Names(c.under...)
		if !slices.Equal(got, c.want) || !errors.Is(err, c.err) {
			t.Errorf("under %q: %q with %v, want %q with %v", c.under, got, err, c.want, c.err)
		}
	}
	if got, err := (mcpsetup.Document{}).Names(); err == nil || got != nil {
		t.Errorf("no document: %q with %v", got, err)
	}
}
