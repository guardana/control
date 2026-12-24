package formatseeds

import (
	"io/fs"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

func planted() fstest.MapFS {
	return fstest.MapFS{
		"notes/read-1.0/a.json":   {Data: []byte("a1")},
		"notes/read-1.0/b.meta":   {Data: []byte("b1")},
		"notes/refuse-2.0/a.json": {Data: []byte("a2")},
		"marks/read-1.0.json":     {Data: []byte("m1")},
		"marks/lock":              {},
		"blank/read-1.0.json":     {},
		"bare":                    {Mode: fs.ModeDir | 0o755},
	}
}

func TestReadHandsOverTheFilesItsPatternsName(t *testing.T) {
	for _, c := range []struct {
		slug     string
		patterns []string
		want     []string
	}{
		{"notes", nil, []string{"a1", "b1", "a2"}},
		{"notes", []string{"*/*.json"}, []string{"a1", "a2"}},
		{"notes", []string{"*/a.json", "read-*/*"}, []string{"a1", "b1", "a2"}},
		{"marks", nil, []string{"", "m1"}},
	} {
		files, err := read(planted(), c.slug, c.patterns...)
		var got []string
		for _, f := range files {
			got = append(got, string(f))
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("read(%s, %q) = %q, %v; want %q", c.slug, c.patterns, got, err, c.want)
		}
	}
}

// A target that would start from no fixture is told so, whatever the reason.
func TestReadRefusesFixturesThatAreNotThere(t *testing.T) {
	for name, c := range map[string]struct {
		slug     string
		patterns []string
		want     string
	}{
		"a missing directory":                {"gone", nil, "file does not exist"},
		"an empty directory":                 {"bare", nil, "hold nothing to start from"},
		"files with no byte":                 {"blank", nil, "hold nothing to start from"},
		"a pattern of no file":               {"notes", []string{"*/*.jsonl"}, `matches "*/*.jsonl"`},
		"one pattern of no file beside one":  {"notes", []string{"*/*.json", "*.json"}, `matches "*.json"`},
		"a pattern that names a directory":   {"notes", []string{"read-1.0"}, `matches "read-1.0"`},
		"a pattern path.Match cannot read":   {"notes", []string{"[/a"}, "syntax error in pattern"},
		"a pattern that leaves the fixtures": {"notes", []string{"../marks/*"}, `matches "../marks/*"`},
	} {
		if files, err := read(planted(), c.slug, c.patterns...); err == nil || files != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: read = %q, %v; want a refusal saying %q", name, files, err, c.want)
		}
	}
}

func TestPayloadIsTheEnvelopesDecodedBody(t *testing.T) {
	body, err := payload([]byte(`{"payloadType":"x","payload":"e30=","signatures":[]}`))
	if err != nil || string(body) != "{}" {
		t.Errorf("payload = %q, %v; want {}", body, err)
	}
	for _, raw := range []string{"", "[]", `{"payloadType":"x"}`, `{"payload":""}`, `{"payload":"e30"}`, `{"payload":7}`} {
		if body, err := payload([]byte(raw)); err == nil {
			t.Errorf("payload(%s) = %q, want a refusal", raw, body)
		}
	}
}
