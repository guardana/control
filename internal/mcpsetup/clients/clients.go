package clients

import (
	"slices"

	"github.com/guardana/control/internal/mcpsetup"
)

// Kind names one configuration file of one client, and no client.
type Kind string

// The kinds. A document that names a file by its kind keeps the name for good.
const (
	// ProjectMCPJSON is the servers file at the root of a project.
	ProjectMCPJSON Kind = "project-mcp-json"
	// HomeStateJSON is a client's own state in a home directory, which holds
	// servers for every project and servers for one project each.
	HomeStateJSON Kind = "home-state-json"
	// ProjectDirMCPJSON is a servers file in a client's directory in a project.
	ProjectDirMCPJSON Kind = "project-dir-mcp-json"
	// HomeDirMCPJSON is a servers file in a client's directory in a home
	// directory.
	HomeDirMCPJSON Kind = "home-dir-mcp-json"
	// DesktopAppJSON is a desktop application's configuration file.
	DesktopAppJSON Kind = "desktop-app-json"
)

// Root is the directory a file's path starts from.
type Root string

// The roots.
const (
	RootProject Root = "project"
	RootHome    Root = "home"
)

// File is one configuration file of one client.
type File struct {
	Kind Kind
	// Client is the client's name, for a person to read.
	Client string
	Root   Root
	// MaxBytes bounds the file, as mcpsetup.ParseDocument takes it.
	MaxBytes int
	// Servers is where the servers are that apply wherever the file does.
	Servers mcpsetup.Place
	// Projects is the member whose members are project paths, each holding
	// servers for that project alone. It is empty for a file that has none.
	Projects string
	// MovedBy is an environment variable that has the client keep the file in
	// another directory. It is empty when none is documented.
	MovedBy string

	// everywhere is the path on every system, and on the path on each system
	// a file is documented for when it is not the same on all.
	everywhere string
	on         map[string]string
	// managed is, on each system one is documented for, the files with which an
	// administrator takes the client's servers over.
	managed map[string][]string
}

const serversMember = "mcpServers"

// Files is the table, in the order the files are reported in.
func Files() []File {
	servers := mcpsetup.Place{Member: serversMember}
	managed := map[string][]string{
		"darwin":  {"/Library/Application Support/ClaudeCode/managed-mcp.json"},
		"linux":   {"/etc/claude-code/managed-mcp.json"},
		"windows": {`C:\Program Files\ClaudeCode\managed-mcp.json`},
	}
	return []File{
		{
			Kind: ProjectMCPJSON, Client: "Claude Code", Root: RootProject,
			MaxBytes: mcpsetup.MaxProjectFileBytes, Servers: servers,
			everywhere: ".mcp.json", managed: managed,
		},
		{
			Kind: ProjectDirMCPJSON, Client: "Cursor", Root: RootProject,
			MaxBytes: mcpsetup.MaxProjectFileBytes, Servers: servers,
			everywhere: ".cursor/mcp.json",
		},
		{
			Kind: HomeStateJSON, Client: "Claude Code", Root: RootHome,
			MaxBytes: mcpsetup.MaxHomeFileBytes, Servers: servers,
			Projects: "projects", MovedBy: "CLAUDE_CONFIG_DIR",
			everywhere: ".claude.json", managed: managed,
		},
		{
			Kind: HomeDirMCPJSON, Client: "Cursor", Root: RootHome,
			MaxBytes: mcpsetup.MaxHomeFileBytes, Servers: servers,
			everywhere: ".cursor/mcp.json",
		},
		{
			Kind: DesktopAppJSON, Client: "Claude Desktop", Root: RootHome,
			MaxBytes: mcpsetup.MaxHomeFileBytes, Servers: servers,
			on: map[string]string{
				"darwin": "Library/Application Support/Claude/claude_desktop_config.json",
				"linux":  ".config/Claude/claude_desktop_config.json",
			},
		},
	}
}

// Find is the file of the kind.
func Find(kind Kind) (File, bool) {
	files := Files()
	i := slices.IndexFunc(files, func(f File) bool { return f.Kind == kind })
	if i < 0 {
		return File{}, false
	}
	return files[i], true
}

// Path is where the file stands under its root on system, a value of
// runtime.GOOS, with slashes between its elements. It is false for a system
// the table has no path for, which is not to say that the client has no file
// there.
func (f File) Path(system string) (string, bool) {
	if f.everywhere != "" {
		return f.everywhere, true
	}
	path, known := f.on[system]
	return path, known
}

// ManagedPaths is where the files stand on system with which an administrator
// takes the client's servers over from this one, absolute and as the system
// spells them. None is a system or a client no such path is known for, which
// is not to say that there is no such file.
func (f File) ManagedPaths(system string) []string { return f.managed[system] }

// ServersOf is where the file keeps the servers for project alone, project
// being spelled as the file spells it. It is false for a file that keeps none.
func (f File) ServersOf(project string) (mcpsetup.Place, bool) {
	if f.Projects == "" {
		return mcpsetup.Place{}, false
	}
	return mcpsetup.Place{Member: serversMember, Under: []string{f.Projects, project}}, true
}
