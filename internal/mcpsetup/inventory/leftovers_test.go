package inventory_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// left is the name of the n-th temporary file an exchange may leave.
func left(n int) string {
	const letters = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	return ".tmp-" + strings.Repeat("A", 25) + letters[n:n+1]
}

// TestWhatAnExchangeLeftIsNamed: by its path alone, in a project's directory
// alone, and only when its name is one an exchange makes.
func TestWhatAnExchangeLeftIsNamed(t *testing.T) {
	project, home := dirs(t)
	second := filepath.Join(filepath.Dir(project), "second")
	directory(t, second)
	if inv := discover(t, home, project, second); inv.Leftovers != nil {
		t.Errorf("leftovers %q in empty directories", inv.Leftovers)
	}
	for _, path := range []string{
		filepath.Join(project, left(1)), filepath.Join(project, left(0)), filepath.Join(second, left(2)),
		filepath.Join(home, left(3)), filepath.Join(project, ".tmp-MARKER"), filepath.Join(project, left(4)+".json"),
	} {
		write(t, path, `{"mcpServers":{"a":{"command":"MARKER"}}}`)
	}
	inv := discover(t, home, project, second)
	want := []string{filepath.Join(project, left(0)), filepath.Join(project, left(1)), filepath.Join(second, left(2))}
	if !slices.Equal(inv.Leftovers, want) {
		t.Errorf("leftovers %q, want %q", inv.Leftovers, want)
	}
	if raw := readsBack(t, inv); strings.Contains(raw, "MARKER") {
		t.Errorf("the inventory repeats a name or a leftover's bytes:\n%s", raw)
	}
}

// TestTheLeftoversNamedAreBounded: sixteen in one directory, and the next
// directory has its own.
func TestTheLeftoversNamedAreBounded(t *testing.T) {
	project, _ := dirs(t)
	second := filepath.Join(filepath.Dir(project), "second")
	directory(t, second)
	for n := range 17 {
		write(t, filepath.Join(project, left(n)), "")
	}
	write(t, filepath.Join(second, left(0)), "")
	inv := discover(t, "", project, second)
	if len(inv.Leftovers) != 17 || inv.Leftovers[15] != filepath.Join(project, left(15)) || inv.Leftovers[16] != filepath.Join(second, left(0)) {
		t.Errorf("%d leftovers: %q", len(inv.Leftovers), inv.Leftovers)
	}
	// The document has no member for how many more there are.
	raw, err := inventory.Encode(inv)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := inventory.Read(raw); err != nil || !slices.Equal(back.Leftovers, inv.Leftovers) || back.MoreLeftovers() != 0 {
		t.Errorf("reads back as %q and %d more with %v", back.Leftovers, back.MoreLeftovers(), err)
	}
	inv.Leftovers = slices.Insert(inv.Leftovers, 16, filepath.Join(project, left(16)))
	if _, err := inventory.Encode(inv); !errors.Is(err, inventory.ErrMalformed) {
		t.Errorf("a seventeenth of one directory: %v", err)
	}
}

// TestTheLeftoversPastTheBoundAreCounted, those of every directory together.
func TestTheLeftoversPastTheBoundAreCounted(t *testing.T) {
	project, _ := dirs(t)
	second := filepath.Join(filepath.Dir(project), "second")
	directory(t, second)
	at := 0
	for _, c := range []struct {
		to   int
		more int
	}{{16, 0}, {17, 2}, {20, 8}} {
		for ; at < c.to; at++ {
			write(t, filepath.Join(project, left(at)), "")
			write(t, filepath.Join(second, left(at)), "")
		}
		if inv := discover(t, "", project, second); len(inv.Leftovers) != 32 || inv.MoreLeftovers() != c.more {
			t.Errorf("of %d in each of two, %d are named and %d more, want 32 and %d", c.to, len(inv.Leftovers), inv.MoreLeftovers(), c.more)
		}
	}
}

// TestALeftoverThatIsNoneIsRefused: a document that names another file as one
// has the operator delete it.
func TestALeftoverThatIsNoneIsRefused(t *testing.T) {
	member := func(paths ...string) string {
		var quoted []string
		for _, p := range paths {
			quoted = append(quoted, fmt.Sprintf("%q", p))
		}
		return `"leftovers": [` + strings.Join(quoted, ",") + `], "gaps"`
	}
	one, two := "/work/a/"+left(0), "/work/a/"+left(1)
	for name, c := range map[string]struct {
		leftovers string
		want      error
	}{
		"one":                       {member(one), nil},
		"two":                       {member(one, two), nil},
		"none, stated":              {member(), inventory.ErrMalformed},
		"one twice":                 {member(one, one), inventory.ErrMalformed},
		"out of order":              {member(two, one), inventory.ErrMalformed},
		"the client's file":         {member("/work/a/.mcp.json"), inventory.ErrMalformed},
		"of another directory":      {member("/work/b/" + left(0)), inventory.ErrMalformed},
		"of a directory in it":      {member("/work/a/sub/" + left(0)), inventory.ErrMalformed},
		"one through the directory": {member("/work/a/../b/" + left(0)), inventory.ErrMalformed},
	} {
		doc := strings.Replace(document(t), `"gaps"`, c.leftovers, 1)
		if _, err := inventory.Read([]byte(doc)); !errors.Is(err, c.want) || err != nil && c.want == nil {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// TestAnUnjudgedProjectIsCountedInAHomeFileAlone, and no document has fewer
// than none.
func TestAnUnjudgedProjectIsCountedInAHomeFileAlone(t *testing.T) {
	project, home := dirs(t)
	write(t, at(t, home, clients.HomeStateJSON), `{"projects":{"MARKER":{}}}`)
	raw := readsBack(t, discover(t, home, project))
	if !strings.Contains(raw, `"unjudged_projects": 1`) || strings.Contains(raw, "MARKER") {
		t.Errorf("the inventory is\n%s", raw)
	}
	for name, doc := range map[string]string{
		"below none":        strings.Replace(raw, `"unjudged_projects": 1`, `"unjudged_projects": -1`, 1),
		"in a project file": strings.Replace(document(t), `"mode": "0644"`, `"mode": "0644", "unjudged_projects": 1`, 1),
	} {
		if _, err := inventory.Read([]byte(doc)); !errors.Is(err, inventory.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestDiscoverReadsNoLeftover: one that cannot be opened is named all the same,
// and each stands as it did.
func TestDiscoverReadsNoLeftover(t *testing.T) {
	project, _ := dirs(t)
	shut := filepath.Join(project, left(0))
	write(t, shut, "x")
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(project, left(1))); err != nil {
		t.Fatal(err)
	}
	inv := discover(t, "", project)
	if len(inv.Leftovers) != 2 {
		t.Errorf("leftovers %q", inv.Leftovers)
	}
}
