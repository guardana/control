package change_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// keyed is the plan of a project whose client keeps a local server under the
// key.
func keyed(t *testing.T, s *setup, key string) change.Plan {
	t.Helper()
	name, err := json.Marshal(key)
	if err != nil {
		t.Fatal(err)
	}
	write(t, s.path(t, s.home, clients.HomeStateJSON), `{"projects":{`+string(name)+`:{"mcpServers":{"files":{"command":"x"}}}}}`)
	p := build(t, s.options(t, plane(t)))
	readsBack(t, p)
	return p
}

func shadowIs(t *testing.T, p change.Plan, reason change.Reason) {
	t.Helper()
	want := change.Shadow{State: "none"}
	if reason != "" {
		want = change.Shadow{State: "unknown", Because: []change.Reason{reason}}
	}
	if p.Shadow.State != want.State || len(p.Shadow.Because) != len(want.Because) || reason != "" && p.Shadow.Because[0] != reason {
		t.Errorf("shadow %+v, want %+v", p.Shadow, want)
	}
}

// TestAProjectIsKnownByAnySpellingOfItsDirectory: the client compares text and
// the file system does not.
func TestAProjectIsKnownByAnySpellingOfItsDirectory(t *testing.T) {
	t.Run("a link", func(t *testing.T) {
		s := newSetup(t, file)
		at := filepath.Join(s.home, "alias")
		link(t, s.project, at)
		shadowIs(t, keyed(t, s, at), "project-spelled-another-way")
	})
	t.Run("a link on the way", func(t *testing.T) {
		s := newSetup(t, file)
		at := filepath.Join(s.home, "above")
		link(t, filepath.Dir(s.project), at)
		shadowIs(t, keyed(t, s, filepath.Join(at, "work")), "project-spelled-another-way")
	})
	t.Run("the letter in two forms", func(t *testing.T) {
		const composed, decomposed = "za\u017c\u00f3\u0142\u0107", "zaz\u0307o\u0301\u0142c\u0301"
		if !takesForOne(t, composed, decomposed) {
			t.Skip("this file system keeps the two forms of a name as two directories")
		}
		s := newSetup(t, file)
		named := filepath.Join(filepath.Dir(s.project), composed)
		rename(t, s.project, named)
		s.project = named
		other := filepath.Join(filepath.Dir(named), decomposed)
		if _, err := os.Stat(other); err != nil {
			t.Fatalf("the project's directory is not there in the other form: %v", err)
		}
		shadowIs(t, keyed(t, s, other), "project-spelled-another-way")
	})
	t.Run("the volume it is on", func(t *testing.T) {
		if runtime.GOOS != "darwin" {
			t.Skip("only macOS has a second path to every directory of its data volume")
		}
		s := newSetup(t, file)
		shadowIs(t, keyed(t, s, "/System/Volumes/Data"+s.project), "project-spelled-another-way")
	})
}

// TestADirectoryThatIsAnotherIsNoSpelling although its name is alike.
func TestADirectoryThatIsAnotherIsNoSpelling(t *testing.T) {
	s := newSetup(t, file)
	beside := s.project + "2"
	if err := os.Mkdir(beside, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{beside, filepath.Dir(s.project), s.project + "/none", "/no/such/directory"} {
		shadowIs(t, keyed(t, s, key), "")
	}
}

// TestAKeyUnderWhatIsNowAFileIsNoProject: no directory stands there, as none
// does under a path that is gone.
func TestAKeyUnderWhatIsNowAFileIsNoProject(t *testing.T) {
	s := newSetup(t, file)
	now := s.path(t, s.project, clients.ProjectMCPJSON)
	for _, key := range []string{now + "/sub", now + "/sub/deeper", now + ".gone/sub"} {
		p := keyed(t, s, key)
		if p.Shadow.State != "none" || !p.Applicable {
			t.Errorf("a home file with the key %s: shadow %+v, applicable %t", key, p.Shadow, p.Applicable)
		}
	}
}

// TestAKeyThatCannotBeJudgedIsNotAnotherProject.
func TestAKeyThatCannotBeJudgedIsNotAnotherProject(t *testing.T) {
	keys := map[string]func(*testing.T, *setup) string{
		"no path":          func(*testing.T, *setup) string { return "" },
		"a relative one":   func(*testing.T, *setup) string { return "work" },
		"another system's": func(*testing.T, *setup) string { return `Z:work` },
		"with a NUL in it": func(_ *testing.T, s *setup) string { return s.home + "/a\x00b" },
		"past any name":    func(_ *testing.T, s *setup) string { return s.home + "/" + strings.Repeat("n", 5000) },
		"where it may not look": func(t *testing.T, s *setup) string {
			if !files.PermissionBits || os.Geteuid() == 0 {
				t.Skip("no permission bits hold here")
			}
			shut := filepath.Join(s.home, "shut")
			if err := os.MkdirAll(filepath.Join(shut, "in"), 0o700); err != nil {
				t.Fatal(err)
			}
			chmod(t, shut, 0)
			t.Cleanup(func() { chmod(t, shut, 0o700) })
			return filepath.Join(shut, "in")
		},
	}
	for name, key := range keys {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t, file)
			p := keyed(t, s, key(t, s))
			shadowIs(t, p, "project-path-not-judged")
			if p.Applicable {
				t.Error("the plan can be applied")
			}
		})
	}
}
