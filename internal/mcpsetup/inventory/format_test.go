package inventory_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// readsBack is inv as a document, which has to read as inv and nothing else.
func readsBack(t testing.TB, inv inventory.Inventory) string {
	t.Helper()
	raw, err := inventory.Encode(inv)
	if err != nil {
		t.Fatal(err)
	}
	back, err := inventory.Read(raw)
	if err != nil || !reflect.DeepEqual(back, inv) {
		t.Fatalf("reads back as\n%+v with %v, want\n%+v", back, err, inv)
	}
	return string(raw)
}

// document is an inventory in the format's own words, of one project with a
// file that was read, one that was refused, and no home directory.
func document(t testing.TB) string {
	t.Helper()
	f, _ := clients.Find(clients.ProjectDirMCPJSON)
	second, known := f.Path("linux")
	if !known {
		t.Fatal("no path for the second file")
	}
	return `{
  "kind": "mcp-setup-inventory/v1alpha1",
  "system": "linux",
  "projects": [
    "/work/a"
  ],
  "files": [
    {
      "file_kind": "project-mcp-json",
      "path": "/work/a/.mcp.json",
      "project": "/work/a",
      "state": "read",
      "mode": "0644",
      "owner": "self",
      "servers": [
        {
          "scope": "project",
          "name": "files",
          "transport": "stdio",
          "command": "npx",
          "arguments": 2,
          "variables": [
            "TOKEN",
            "HOME_DIR"
          ],
          "names_withheld": 1
        },
        {
          "scope": "project",
          "name": "web",
          "transport": "http",
          "endpoint": "https://h.example:8443",
          "headers": [
            "Authorization"
          ],
          "other_members": 1
        },
        {
          "scope": "project",
          "refused": true,
          "transport": "unknown",
          "names_withheld": 1
        }
      ]
    },
    {
      "file_kind": "project-dir-mcp-json",
      "path": "/work/a/` + second + `",
      "project": "/work/a",
      "state": "refused",
      "refusal": "not-json",
      "detail": "mcpsetup: not JSON at line 1, column 2",
      "mode": "0600",
      "owner": "another"
    }
  ],
  "gaps": [
    {
      "code": "other-clients"
    },
    {
      "code": "servers-elsewhere"
    },
    {
      "code": "no-home"
    }
  ]
}
`
}

func TestTheFormatIsReadAndWrittenAsItIs(t *testing.T) {
	want := document(t)
	inv, err := inventory.Read([]byte(want))
	if err != nil {
		t.Fatal(err)
	}
	if got := readsBack(t, inv); got != want {
		t.Errorf("written as\n%s\nwant\n%s", got, want)
	}
	first := inv.Files[0].Servers
	if inv.Projects[0] != "/work/a" || first[0].Command != "npx" || first[0].Arguments != 2 || first[1].Endpoint != "https://h.example:8443" ||
		!first[2].Refused || inv.Files[1].Refusal != inventory.RefusalNotJSON || inv.Files[1].Owner != inventory.OwnerAnother {
		t.Errorf("read as %+v", inv)
	}
	if _, err := inventory.Read([]byte(strings.Join(strings.Fields(want), " "))); err != nil {
		t.Errorf("the same document with other white space: %v", err)
	}
}

// TestReadRefusesAnotherDocument changes one thing of a document that reads.
func TestReadRefusesAnotherDocument(t *testing.T) {
	malformed := inventory.ErrMalformed
	for name, c := range map[string]struct {
		old, with string
		want      error
	}{
		"a later kind":          {`inventory/v1alpha1`, `inventory/v1alpha2`, inventory.ErrKind},
		"no kind":               {`"kind": "mcp-setup-inventory/v1alpha1",`, ``, malformed},
		"a kind that is null":   {`"mcp-setup-inventory/v1alpha1"`, `null`, malformed},
		"a member it lacks":     {`"system"`, `"extra": 1, "system"`, malformed},
		"one lower down":        {`"command": "npx"`, `"command": "npx", "args": ["MARKER"]`, malformed},
		"a member twice":        {`"system": "linux"`, `"system": "linux", "system": "linux"`, malformed},
		"another case":          {`"system"`, `"System"`, malformed},
		"a null":                {`"arguments": 2`, `"arguments": null`, malformed},
		"a number for a string": {`"npx"`, `7`, malformed},
		"a second document":     {"\n}\n", "\n}\n{}", malformed},
		"a comment":             {`"system"`, `// MARKER` + "\n" + `"system"`, malformed},
		"no servers":            {`"servers": [`, `"other_projects": [`, malformed},
		"an empty member":       {`"system"`, `"home": "", "system"`, malformed},
		"no system":             {`"linux"`, `""`, malformed},
		"a system with a slash": {`"linux"`, `"lin/ux"`, malformed},

		"a path that is not the table's": {`"/work/a/.mcp.json"`, `"/work/a/.mcp.jsonc"`, malformed},
		"a path under no root":           {`"/work/a/.mcp.json"`, `"/work/b/.mcp.json"`, malformed},
		"a file of no kind":              {`"project-mcp-json"`, `"project-mcp"`, malformed},
		"a file left out":                {`"files": [`, `"files": [], "x": [`, malformed},
		"a project of no file":           {"\"/work/a\"\n", "\"/work/a\", \"/work/b\"\n", malformed},
		"a project twice":                {"\"/work/a\"\n", "\"/work/a\", \"/work/a\"\n", malformed},
		"a root with no name":            {"\"/work/a\"\n", "\"\"\n", malformed},

		"a state it lacks":           {`"state": "read"`, `"state": "partial"`, malformed},
		"absent with servers":        {`"state": "read"`, `"state": "absent"`, malformed},
		"refused with servers":       {`"state": "read"`, `"state": "refused", "refusal": "not-json"`, malformed},
		"read with a refusal":        {`"state": "read"`, `"state": "read", "refusal": "not-json"`, malformed},
		"refused with no reason":     {`"refusal": "not-json",`, ``, malformed},
		"a reason it lacks":          {`"refusal": "not-json"`, `"refusal": "odd"`, malformed},
		"a detail of two lines":      {`"mcpsetup: not JSON`, `"mcpsetup:\nnot JSON`, malformed},
		"a detail that is long":      {`"mcpsetup: not JSON`, `"` + strings.Repeat("x", 257), malformed},
		"no owner":                   {`"owner": "self",`, ``, malformed},
		"an owner it lacks":          {`"owner": "self"`, `"owner": "me"`, malformed},
		"a mode past the bits":       {`"0644"`, `"4644"`, malformed},
		"a mode that is not octal":   {`"0644"`, `"0648"`, malformed},
		"a mode that is short":       {`"0644"`, `"644"`, malformed},
		"projects in a project file": {`"mode": "0644"`, `"other_projects": 1, "mode": "0644"`, malformed},
		"a count below none":         {`"arguments": 2`, `"arguments": -1`, malformed},

		"a scope of another file":     {`"scope": "project",` + "\n" + `          "name": "web"`, `"scope": "user", "name": "web"`, malformed},
		"a local server here":         {`"scope": "project",` + "\n" + `          "name": "web"`, `"scope": "local", "project": "/work/a", "name": "web"`, malformed},
		"a server with a project":     {`"scope": "project",` + "\n" + `          "name": "web"`, `"scope": "project", "project": "/work/a", "name": "web"`, malformed},
		"a name with a line break":    {`"web"`, `"we\nb"`, malformed},
		"a name that is a pair":       {`"web"`, `"token=MARKER"`, malformed},
		"no name and none withheld":   {`"name": "web",`, ``, malformed},
		"a command that is a path":    {`"npx"`, `"/opt/MARKER/npx"`, malformed},
		"a command line":              {`"npx"`, `"npx --token MARKER"`, malformed},
		"a command shown and not":     {`"npx"`, `"npx", "command_withheld": true`, malformed},
		"an endpoint with a path":     {`h.example:8443`, `h.example:8443/MARKER`, malformed},
		"an endpoint with a user":     {`h.example:8443`, `MARKER@h.example:8443`, malformed},
		"a variable that is a pair":   {`"HOME_DIR"`, `"A=MARKER"`, malformed},
		"a variable twice":            {`"HOME_DIR"`, `"TOKEN"`, malformed},
		"a header with a colon":       {`"Authorization"`, `"Authorization: MARKER"`, malformed},
		"a transport it lacks":        {`"transport": "stdio"`, `"transport": "pipe"`, malformed},
		"a transport of another":      {`"transport": "stdio"`, `"transport": "http"`, malformed},
		"a refused entry with a part": {`"refused": true,`, `"refused": true, "other_members": 1,`, malformed},

		"a standing gap left out": {"{\n      \"code\": \"other-clients\"\n    },", ``, malformed},
		"no home and not said":    {",\n    {\n      \"code\": \"no-home\"\n    }", ``, malformed},
		"a gap it lacks":          {`"code": "no-home"`, `"code": "no-hope"`, malformed},
		"a gap of another file":   {`"code": "no-home"`, `"code": "no-home", "file_kind": "home-state-json"`, malformed},
	} {
		doc := document(t)
		if !strings.Contains(doc, c.old) {
			t.Fatalf("%s: the document has no %q", name, c.old)
		}
		inv, err := inventory.Read([]byte(strings.Replace(doc, c.old, c.with, 1)))
		if !errors.Is(err, c.want) || inv.Kind != "" {
			t.Errorf("%s: read %+v with %v, want %v", name, inv, err, c.want)
			continue
		}
		if strings.Contains(err.Error(), "MARKER") {
			t.Errorf("%s: the refusal repeats the document: %v", name, err)
		}
	}
}

func TestAnotherKindIsRefusedByName(t *testing.T) {
	for kind, want := range map[string]string{
		"mcp-setup-plan/v1alpha1":       "it is mcp-setup-plan/v1alpha1",
		"mcp-setup-inventory/v1alpha2":  "it is mcp-setup-inventory/v1alpha2",
		"name=MARKER":                   "than mcp-setup-inventory/v1alpha1",
		strings.Repeat("x", 65) + "/v1": "than mcp-setup-inventory/v1alpha1",
	} {
		_, err := inventory.Read(fmt.Appendf(nil, `{"kind":%q}`, kind))
		if !errors.Is(err, inventory.ErrKind) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: %v, want it to end %q", kind, err, want)
		}
	}
}

func TestADocumentIsBounded(t *testing.T) {
	doc := document(t)
	fill := func(n int) []byte { return []byte(doc + strings.Repeat(" ", n-len(doc))) }
	if _, err := inventory.Read(fill(1 << 20)); err != nil {
		t.Errorf("1 MiB: %v", err)
	}
	if _, err := inventory.Read(fill(1<<20 + 1)); !errors.Is(err, inventory.ErrTooLarge) {
		t.Errorf("1 MiB and a byte: %v", err)
	}

}

// holding is an inventory whose one file that was read holds the servers.
func holding(t *testing.T, servers ...inventory.Server) inventory.Inventory {
	t.Helper()
	inv, err := inventory.Read([]byte(document(t)))
	if err != nil {
		t.Fatal(err)
	}
	inv.Files[0].Servers = servers
	return inv
}

func TestAFilesServersAreBoundedInTheFormat(t *testing.T) {
	servers := make([]inventory.Server, 257)
	for i := range servers {
		servers[i] = inventory.Server{Scope: inventory.ScopeProject, Entry: inventory.Entry{Name: "a", Transport: mcpsetup.TransportUnknown}}
	}
	if _, err := inventory.Encode(holding(t, servers[:256]...)); err != nil {
		t.Errorf("256 servers: %v", err)
	}
	if _, err := inventory.Encode(holding(t, servers...)); !errors.Is(err, mcpsetup.ErrTooManyServers) {
		t.Errorf("257 servers: %v", err)
	}
}

// TestAnInventoryPastItsBoundIsNotWritten fills a document with one server's
// variables: each takes the same number of bytes, and a longer name takes its
// length more.
func TestAnInventoryPastItsBoundIsNotWritten(t *testing.T) {
	filled := func(names int) (inventory.Inventory, int) {
		s := inventory.Server{Scope: inventory.ScopeProject, Entry: inventory.Entry{Name: "a", Transport: mcpsetup.TransportUnknown}}
		for i := range names {
			s.Variables = append(s.Variables, fmt.Sprintf("V%07d%s", i, strings.Repeat("x", 92)))
		}
		inv := holding(t, s)
		raw, err := inventory.Encode(inv)
		if err != nil {
			t.Fatalf("%d variables: %v", names, err)
		}
		return inv, len(raw)
	}
	_, one := filled(1)
	_, two := filled(2)
	full, size := filled(1 + (1<<20-one)/(two-one))
	names := full.Files[0].Servers[0].Variables
	for i := range 1<<20 - size {
		names[i%len(names)] += "y"
	}
	if raw, err := inventory.Encode(full); err != nil || len(raw) != 1<<20 {
		t.Fatalf("%d bytes with %v, want 1 MiB", len(raw), err)
	}
	names[len(names)-1] += "y"
	if raw, err := inventory.Encode(full); !errors.Is(err, inventory.ErrTooLarge) || raw != nil {
		t.Errorf("1 MiB and a byte: %d bytes with %v", len(raw), err)
	}
}

func TestAnInventoryOfTooManyRootsIsRefused(t *testing.T) {
	made := func(n, bytes int) []byte {
		var roots, listed []string
		for i := range n {
			root := fmt.Sprintf("/w%02d", i)
			root += strings.Repeat("d", bytes-len(root))
			roots = append(roots, fmt.Sprintf("%q", root))
			for _, k := range kinds[:2] {
				f, _ := clients.Find(k)
				rel, _ := f.Path("linux")
				listed = append(listed, fmt.Sprintf(`{"file_kind":%q,"path":%q,"project":%q,"state":"absent"}`, k, root+"/"+rel, root))
			}
		}
		return fmt.Appendf(nil, `{"kind":"mcp-setup-inventory/v1alpha1","system":"linux","projects":[%s],"files":[%s],`+
			`"gaps":[{"code":"other-clients"},{"code":"servers-elsewhere"},{"code":"no-home"}]}`,
			strings.Join(roots, ","), strings.Join(listed, ","))
	}
	for name, c := range map[string]struct {
		n, bytes int
		want     error
	}{
		"sixteen":        {16, 10, nil},
		"seventeen":      {17, 10, inventory.ErrTooManyProjects},
		"a path in full": {1, 4096, nil},
		"and a byte":     {1, 4097, inventory.ErrMalformed},
	} {
		if _, err := inventory.Read(made(c.n, c.bytes)); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

func TestEncodeRefusesWhatItWouldNotRead(t *testing.T) {
	project, _ := dirs(t)
	for name, change := range map[string]func(*inventory.Inventory){
		"nothing":         func(inv *inventory.Inventory) { *inv = inventory.Inventory{} },
		"a file left out": func(inv *inventory.Inventory) { inv.Files = inv.Files[:1] },
		"no gaps":         func(inv *inventory.Inventory) { inv.Gaps = nil },
		"a root not UTF-8": func(inv *inventory.Inventory) {
			inv.Projects[0] += "\xff"
			for i := range inv.Files {
				inv.Files[i].Project = inv.Projects[0]
				inv.Files[i].Path = strings.Replace(inv.Files[i].Path, project, inv.Projects[0], 1)
			}
		},
	} {
		inv := discover(t, "", project)
		change(&inv)
		if raw, err := inventory.Encode(inv); err == nil || raw != nil {
			t.Errorf("%s: written as %s", name, raw)
		}
	}
}
