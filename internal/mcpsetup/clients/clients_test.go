package clients_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
)

// TestTheTableIsWhatTheClientsDocument pins every literal of the table: a path
// or a member that moves is a change on purpose.
func TestTheTableIsWhatTheClientsDocument(t *testing.T) {
	want := []string{
		"project-mcp-json|Claude Code|project|1048576|mcpServers|[]|||.mcp.json|.mcp.json|.mcp.json",
		"project-dir-mcp-json|Cursor|project|1048576|mcpServers|[]|||.cursor/mcp.json|.cursor/mcp.json|.cursor/mcp.json",
		"home-state-json|Claude Code|home|16777216|mcpServers|[]|projects|CLAUDE_CONFIG_DIR|.claude.json|.claude.json|.claude.json",
		"home-dir-mcp-json|Cursor|home|16777216|mcpServers|[]|||.cursor/mcp.json|.cursor/mcp.json|.cursor/mcp.json",
		"desktop-app-json|Claude Desktop|home|16777216|mcpServers|[]|||" +
			"Library/Application Support/Claude/claude_desktop_config.json|.config/Claude/claude_desktop_config.json|unknown",
	}
	var got []string
	for _, f := range clients.Files() {
		row := fmt.Sprintf("%s|%s|%s|%d|%s|%v|%s|%s", f.Kind, f.Client, f.Root, f.MaxBytes, f.Servers.Member, f.Servers.Under, f.Projects, f.MovedBy)
		for _, system := range []string{"darwin", "linux", "windows"} {
			path, known := f.Path(system)
			if !known {
				path = "unknown"
			}
			row += "|" + path
		}
		got = append(got, row)
	}
	if !slices.Equal(got, want) {
		t.Errorf("the table is\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestAKindNamesNoClient: documents outside this package carry the kind, and
// no document there may name a client.
func TestAKindNamesNoClient(t *testing.T) {
	seen := map[clients.Kind]bool{}
	for _, f := range clients.Files() {
		if seen[f.Kind] {
			t.Errorf("%s stands in the table twice", f.Kind)
		}
		seen[f.Kind] = true
		for _, name := range []string{"claude", "cursor", "grok", "anthropic"} {
			if strings.Contains(string(f.Kind), name) {
				t.Errorf("the kind %s names a client", f.Kind)
			}
		}
	}
}

// TestAnAdministratorsFileIsWhereItIsDocumented pins the paths, and that no
// other file or system claims to know one.
func TestAnAdministratorsFileIsWhereItIsDocumented(t *testing.T) {
	documented := map[string][]string{
		"darwin":  {"/Library/Application Support/ClaudeCode/managed-mcp.json"},
		"linux":   {"/etc/claude-code/managed-mcp.json"},
		"windows": {`C:\Program Files\ClaudeCode\managed-mcp.json`},
	}
	for _, f := range clients.Files() {
		known := f.Kind == clients.ProjectMCPJSON || f.Kind == clients.HomeStateJSON
		for _, system := range []string{"darwin", "linux", "windows", "freebsd", ""} {
			var want []string
			if known {
				want = documented[system]
			}
			if got := f.ManagedPaths(system); !slices.Equal(got, want) {
				t.Errorf("%s on %q: %q, want %q", f.Kind, system, got, want)
			}
		}
	}
}

func TestFindAndServersOf(t *testing.T) {
	f, found := clients.Find(clients.HomeStateJSON)
	if !found || f.Kind != clients.HomeStateJSON {
		t.Fatalf("found %v, %v", f.Kind, found)
	}
	at, holds := f.ServersOf("/work/a")
	if !holds || at.Member != "mcpServers" || !slices.Equal(at.Under, []string{"projects", "/work/a"}) {
		t.Errorf("servers of one project at %+v, %v", at, holds)
	}
	if f, found := clients.Find("project-mcp"); found {
		t.Errorf("a kind outside the table is found as %v", f.Kind)
	}
	f, _ = clients.Find(clients.ProjectMCPJSON)
	if at, holds := f.ServersOf("/work/a"); holds {
		t.Errorf("a file with no servers of one project gives %+v", at)
	}
}
