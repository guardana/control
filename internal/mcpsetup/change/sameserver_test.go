package change_test

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// TestARelativeCommandIsNeverTheSameServer: the client looks it up from its
// own directory and path, and the plane from its configuration's directory.
func TestARelativeCommandIsNeverTheSameServer(t *testing.T) {
	const absolute = "/opt/servers/files"
	for name, c := range map[string]struct {
		entry, upstream string
		differs         []change.Difference
	}{
		"a bare name on both sides":    {"npx", "npx", []change.Difference{"command"}},
		"one from the directory":       {"./server.sh", "./server.sh", []change.Difference{"command"}},
		"one through the directory":    {"bin/../server.sh", "bin/../server.sh", []change.Difference{"command"}},
		"one from the home":            {"~/server.sh", "~/server.sh", []change.Difference{"command"}},
		"absolute in the entry alone":  {absolute, "files", []change.Difference{"command"}},
		"absolute upstream alone":      {"files", absolute, []change.Difference{"command"}},
		"an absolute one on both side": {absolute, absolute, nil},
	} {
		t.Run(name, func(t *testing.T) {
			// The project and the plane's configuration stand in two directories.
			s := newSetup(t, `{"mcpServers":{"files":{"command":"`+c.entry+`","args":["--root","."]}}}`)
			o := s.options(t, plane(t, stdioUpstream, "    command: "+c.upstream+"\n    args:\n      - --root\n      - .\n"))
			p, err := change.Build(o)
			if c.differs == nil {
				if err != nil || !p.Applicable || p.Differs != nil {
					t.Fatalf("applicable %t, differs in %v, with %v", p.Applicable, p.Differs, err)
				}
			} else {
				if !errors.Is(err, change.ErrAnotherServer) || !reflect.DeepEqual(p, change.Plan{}) {
					t.Fatalf("applicable %t with %v, want ErrAnotherServer", p.Applicable, err)
				}
				o.AnotherServer = true
				if p = build(t, o); !slices.Equal(p.Differs, c.differs) || !p.Applicable {
					t.Errorf("applicable %t, differs in %v, want %v", p.Applicable, p.Differs, c.differs)
				}
			}
			if !slices.Contains(p.Notes, "relative-paths-not-compared") {
				t.Errorf("notes %q say nothing of a directory", codes(p.Notes))
			}
			readsBack(t, p)
		})
	}
}

// TestAnEntryWithNoCommandHasNoDirectory to compare.
func TestAnEntryWithNoCommandHasNoDirectory(t *testing.T) {
	s := newSetup(t, `{"mcpServers":{"files":{"type":"http","url":"https://h.example/mcp"}}}`)
	p := build(t, s.options(t, plane(t, stdioUpstream, httpUpstream)))
	if slices.Contains(p.Notes, "relative-paths-not-compared") {
		t.Errorf("notes %q", codes(p.Notes))
	}
}

// codes is the notes' names, which print as their sentences.
func codes(notes []change.Note) []string {
	var out []string
	for _, n := range notes {
		out = append(out, string(n))
	}
	return out
}
