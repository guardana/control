package change_test

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// TestTheShadowIsThreeValued: only what was looked at and found clear is none.
func TestTheShadowIsThreeValued(t *testing.T) {
	const entry = `{"command":"x"}`
	home, _ := clients.Find(clients.HomeStateJSON)
	type why = []change.Reason
	for name, c := range map[string]struct {
		body    string
		spoil   func(*testing.T, *setup)
		managed change.Managed
		state   change.ShadowState
		because why
	}{
		"no home file":     {"", nil, "absent", "none", nil},
		"an empty one":     {`{}`, nil, "absent", "none", nil},
		"a local server":   {`{"projects":{"@":{"mcpServers":{"files":` + entry + `}}}}`, nil, "absent", "shadowed", why{"local-server"}},
		"one that is none": {`{"projects":{"@":{"mcpServers":{"files":7}}}}`, nil, "absent", "shadowed", why{"local-server"}},
		"of another name":  {`{"projects":{"@":{"mcpServers":{"Files":` + entry + `}}}}`, nil, "absent", "none", nil},
		"of every project": {`{"mcpServers":{"files":` + entry + `}}`, nil, "absent", "none", nil},
		"of another one":   {`{"projects":{"/x":{"mcpServers":{"files":` + entry + `}}}}`, nil, "absent", "none", nil},
		"spelled another way": {`{"projects":{"@/":{"mcpServers":{"files":` + entry + `}}}}`, nil, "absent", "unknown",
			why{"project-spelled-another-way"}},
		"a file that is refused": {`{"projects":`, nil, "absent", "unknown", why{"home-file-refused"}},
		"no home given":          {`{}`, func(_ *testing.T, s *setup) { s.home = "" }, "absent", "unknown", why{"home-file-not-looked-for"}},
		"a file that is moved":   {`{}`, func(_ *testing.T, s *setup) { s.env[home.MovedBy] = "/elsewhere" }, "absent", "unknown", why{"home-file-maybe-moved"}},
		"a managed file":         {`{}`, nil, "present", "unknown", why{"managed-file"}},
		"one not looked for":     {`{}`, nil, "not-looked-for", "unknown", why{"managed-file-not-looked-for"}},
		"nothing said of it":     {`{}`, nil, "", "unknown", why{"managed-file-not-looked-for"}},
		"shadowed and unknown": {`{"projects":{"@":{"mcpServers":{"files":` + entry + `}}}}`,
			func(_ *testing.T, s *setup) { s.env[home.MovedBy] = "" }, "present", "shadowed",
			why{"local-server", "home-file-maybe-moved", "managed-file"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t, file)
			if c.body != "" {
				write(t, s.path(t, s.home, clients.HomeStateJSON), strings.ReplaceAll(c.body, "@", s.project))
			}
			if c.spoil != nil {
				c.spoil(t, s)
			}
			o := s.options(t, plane(t))
			o.Managed = c.managed
			p := build(t, o)
			if p.Shadow.State != c.state || !reflect.DeepEqual(p.Shadow.Because, c.because) {
				t.Errorf("shadow %+v, want %s for %v", p.Shadow, c.state, c.because)
			}
			readsBack(t, p)
			appliesOnlyUnshadowed(t, p, c.because)
		})
	}
}

// appliesOnlyUnshadowed holds a plan to giving a result exactly when nothing
// is said against it, and its refusal to saying what is.
func appliesOnlyUnshadowed(t *testing.T, p change.Plan, because []change.Reason) {
	t.Helper()
	got, err := p.Result([]byte(file))
	if because == nil {
		if !p.Applicable || err != nil {
			t.Errorf("applicable %v, and its result is refused: %v", p.Applicable, err)
		}
		return
	}
	if p.Applicable || got != nil || !errors.Is(err, change.ErrNotApplicable) {
		t.Fatalf("applicable %v, result %q with %v", p.Applicable, got, err)
	}
	for _, r := range because {
		if !strings.Contains(err.Error(), string(r)) {
			t.Errorf("the refusal does not say %s: %v", r, err)
		}
	}
}

// TestAnotherClientsHomeFileShadowsNothing: a refused file of a client that
// does not read the project's file leaves the plan applicable.
func TestAnotherClientsHomeFileShadowsNothing(t *testing.T) {
	s := newSetup(t, file)
	write(t, s.path(t, s.home, clients.HomeDirMCPJSON), `{"mcpServers":`)
	if err := os.MkdirAll(s.path(t, s.home, clients.DesktopAppJSON), 0o700); err != nil {
		t.Fatal(err)
	}
	if p := build(t, s.options(t, plane(t))); !p.Applicable {
		t.Errorf("shadow %+v", p.Shadow)
	}
}

// TestALocalServerOfAnotherProjectShadowsNothing: an inventory of two projects
// lists the local servers of both.
func TestALocalServerOfAnotherProjectShadowsNothing(t *testing.T) {
	s, other := newSetup(t, file), newSetup(t, file)
	write(t, s.path(t, s.home, clients.HomeStateJSON), `{"projects":{"`+other.project+`":{"mcpServers":{"files":{"command":"x"}}}}}`)
	pl := plane(t)
	o := s.options(t, pl)
	o.Inventory = s.inventory(t, other.project)
	if p := build(t, o); !p.Applicable {
		t.Errorf("shadow %+v", p.Shadow)
	}
	o.Project = other.project
	if p := build(t, o); p.Shadow.State != change.ShadowFound {
		t.Errorf("the other project's shadow is %+v", p.Shadow)
	}
}

func TestOtherProjectPathsAreNoted(t *testing.T) {
	s := newSetup(t, file)
	if p := build(t, s.options(t, plane(t))); slices.Contains(p.Notes, change.NoteOtherProject) {
		t.Errorf("notes %v with no other project", p.Notes)
	}
	write(t, s.path(t, s.home, clients.HomeStateJSON), `{"projects":{"/MARKER":{}}}`)
	p := build(t, s.options(t, plane(t)))
	if !slices.Contains(p.Notes, change.NoteOtherProject) || !p.Applicable {
		t.Errorf("notes %v, shadow %+v", p.Notes, p.Shadow)
	}
	refuseMarker(t, readsBack(t, p))
}
