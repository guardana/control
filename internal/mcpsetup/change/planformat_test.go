package change_test

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// readsBack is p as a document, which has to read as p and nothing else.
func readsBack(t testing.TB, p change.Plan) string {
	t.Helper()
	raw, err := change.Encode(p)
	if err != nil {
		t.Fatal(err)
	}
	back, err := change.Read(raw)
	if err != nil || !reflect.DeepEqual(back, p) {
		t.Fatalf("reads back as\n%+v with %v, want\n%+v", back, err, p)
	}
	return string(raw)
}

// document is a plan in the format's own words: a project's entry spelled
// apart from the upstream of a plane that asks for a token, and shadowed by a
// local server.
func document(t testing.TB) string {
	t.Helper()
	rel := func(k clients.Kind) string {
		f, _ := clients.Find(k)
		path, known := f.Path("linux")
		if !known {
			t.Fatalf("no path for %s", k)
		}
		return path
	}
	return `{
  "kind": "mcp-setup-plan/v1alpha1",
  "file_kind": "project-mcp-json",
  "path": "/work/a/.mcp.json",
  "project": "/work/a",
  "project_as_given": "/home/u/a",
  "server": "files",
  "applicable": false,
  "shadow": {
    "state": "shadowed",
    "because": [
      "local-server",
      "managed-file-not-looked-for"
    ]
  },
  "before_sha256": "` + strings.Repeat("a1", 32) + `",
  "after_sha256": "` + strings.Repeat("b2", 32) + `",
  "old_entry": {
    "name": "files",
    "transport": "stdio",
    "command": "npx",
    "arguments": 2,
    "variables": [
      "API_KEY",
      "HOME_DIR"
    ]
  },
  "new_entry": {
    "type": "http",
    "url": "http://127.0.0.1:8080/mcp",
    "headers": {
      "Authorization": "Bearer ${PLANE_TOKEN}"
    }
  },
  "token_variable": "PLANE_TOKEN",
  "plane": {
    "config": "/planes/files/plane.yaml",
    "config_sha256": "` + strings.Repeat("c3", 32) + `",
    "listener": "stateless_http",
    "address": "127.0.0.1:8080",
    "authenticator": "token_file",
    "mode": "ENFORCE",
    "principal": "me",
    "agent": "my-client",
    "upstream": {
      "name": "files",
      "transport": "stdio",
      "command": "node",
      "arguments": 2,
      "variables": [
        "HOME_DIR"
      ]
    },
    "overrides": 3
  },
  "differs": [
    "command",
    "arguments"
  ],
  "variables_not_passed": [
    "API_KEY"
  ],
  "managed_file": "not-looked-for",
  "project_writable_by": "group-or-others",
  "notes": [
    "file-usually-committed",
    "every-client-of-the-file",
    "outside-the-files",
    "plane-environment-not-read",
    "other-servers-not-routed",
    "token-from-the-clients-environment",
    "variables-not-passed",
    "variable-values-not-compared",
    "another-server-accepted",
    "relative-paths-not-compared",
    "project-directory-writable-by-others"
  ],
  "inventory": {
    "kind": "mcp-setup-inventory/v1alpha1",
    "system": "linux",
    "home": "/home/u",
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
              "API_KEY",
              "HOME_DIR"
            ]
          }
        ]
      },
      {
        "file_kind": "project-dir-mcp-json",
        "path": "/work/a/` + rel(clients.ProjectDirMCPJSON) + `",
        "project": "/work/a",
        "state": "absent"
      },
      {
        "file_kind": "home-state-json",
        "path": "/home/u/` + rel(clients.HomeStateJSON) + `",
        "state": "read",
        "mode": "0600",
        "owner": "self",
        "servers": [
          {
            "scope": "local",
            "project": "/work/a",
            "name": "files",
            "transport": "stdio",
            "command": "node"
          }
        ]
      },
      {
        "file_kind": "home-dir-mcp-json",
        "path": "/home/u/` + rel(clients.HomeDirMCPJSON) + `",
        "state": "absent"
      },
      {
        "file_kind": "desktop-app-json",
        "path": "/home/u/` + rel(clients.DesktopAppJSON) + `",
        "state": "absent"
      }
    ],
    "gaps": [
      {
        "code": "other-clients"
      },
      {
        "code": "servers-elsewhere"
      }
    ]
  }
}
`
}

func TestTheFormatIsReadAndWrittenAsItIs(t *testing.T) {
	want := document(t)
	p, err := change.Read([]byte(want))
	if err != nil {
		t.Fatal(err)
	}
	if got := readsBack(t, p); got != want {
		t.Errorf("written as\n%s\nwant\n%s", got, want)
	}
	if p.Applicable || p.Server != "files" || p.Plane.Overrides != 3 || p.Plane.Upstream.Command != "node" || p.New.Headers.Authorization != "Bearer ${PLANE_TOKEN}" {
		t.Errorf("read as %+v", p)
	}
	if _, err := change.Read([]byte(strings.Join(strings.Fields(want), " "))); err != nil {
		t.Errorf("the same document with other white space: %v", err)
	}
	if got, err := p.Result([]byte("{}")); !errors.Is(err, change.ErrNotApplicable) || got != nil {
		t.Errorf("its result is %q with %v", got, err)
	}
}

// TestReadRefusesAnotherDocument changes one thing of a document that reads.
func TestReadRefusesAnotherDocument(t *testing.T) {
	malformed := change.ErrMalformed
	for name, c := range map[string]struct {
		old, with string
		want      error
	}{
		"a later kind":         {`"mcp-setup-plan/v1alpha1"`, `"mcp-setup-plan/v1alpha2"`, change.ErrKind},
		"no kind":              {`"kind": "mcp-setup-plan/v1alpha1",`, ``, malformed},
		"a kind that is null":  {`"mcp-setup-plan/v1alpha1"`, `null`, malformed},
		"a later inventory":    {`"mcp-setup-inventory/v1alpha1"`, `"mcp-setup-inventory/v1alpha2"`, malformed},
		"a member it lacks":    {`"server"`, `"extra": "MARKER", "server"`, malformed},
		"one lower down":       {`"command": "npx"`, `"command": "npx", "args": ["MARKER"]`, malformed},
		"one of the new entry": {`"type": "http",`, `"type": "http", "env": {"MARKER": ""},`, malformed},
		"another header":       {`"Authorization": `, `"X-Key": "MARKER", "Authorization": `, malformed},
		"a member twice":       {`"server": "files"`, `"server": "files", "server": "files"`, malformed},
		"another case":         {`"server"`, `"Server"`, malformed},
		"a null":               {`"overrides": 3`, `"overrides": null`, malformed},
		"a number for a name":  {`"server": "files"`, `"server": 7`, malformed},
		"a member left out":    {`"managed_file": "not-looked-for",`, ``, malformed},
		"overrides left out":   {",\n    \"overrides\": 3", ``, malformed},
		"a second document":    {"\n}\n", "\n}\n{}", malformed},
		"a comment":            {`"server"`, `// MARKER` + "\n" + `"server"`, malformed},

		"another file":                 {`"file_kind": "project-mcp-json"`, `"file_kind": "project-dir-mcp-json"`, malformed},
		"a path beside the project":    {`"path": "/work/a/.mcp.json"`, `"path": "/work/b/.mcp.json"`, malformed},
		"another project":              {`"project": "/work/a"`, `"project": "/work/b"`, malformed},
		"another server":               {`"server": "files"`, `"server": "file"`, malformed},
		"a relative path as given":     {`"/home/u/a"`, `"a"`, malformed},
		"one with a way back":          {`"/home/u/a"`, `"/home/u/../a"`, malformed},
		"the project's own as given":   {`"/home/u/a"`, `"/work/a"`, malformed},
		"one over the bound":           {`"/home/u/a"`, `"/` + strings.Repeat("p", 4096) + `"`, malformed},
		"nobody who may write":         {`"project_writable_by": "group-or-others",`, ``, malformed},
		"a writer in other words":      {`"group-or-others"`, `"MARKER"`, malformed},
		"a writer the notes leave out": {`"group-or-others"`, `"owner-alone"`, malformed},
		"a writer they say otherwise":  {`"group-or-others"`, `"not-judged"`, malformed},
		"no server":                    {`"server": "files"`, `"server": ""`, malformed},
		"a digest in capitals":         {`a1a1`, `A1A1`, malformed},
		"another in capitals":          {`b2b2`, `B2B2`, malformed},
		"a digest that is short":       {`"a1a1`, `"a1`, malformed},
		"a digest that changes none":   {strings.Repeat("b2", 32), strings.Repeat("a1", 32), malformed},
		"an old entry of its own":      {`"arguments": 2`, `"arguments": 3`, malformed},
		"a new entry of another port":  {`8080/mcp`, `8081/mcp`, malformed},
		"a new entry off loopback":     {`"http://127.0.0.1:8080/mcp"`, `"https://h.example/mcp"`, malformed},
		"a new entry with a command":   {`"type": "http"`, `"type": "stdio"`, malformed},
		"a token for its variable":     {`Bearer ${PLANE_TOKEN}`, `Bearer MARKER`, malformed},
		"another variable":             {`"token_variable": "PLANE_TOKEN"`, `"token_variable": "PATH"`, malformed},
		"no variable":                  {`"token_variable": "PLANE_TOKEN",`, ``, malformed},

		"a plane by a relative path":      {`"/planes/files/plane.yaml"`, `"plane.yaml"`, malformed},
		"a path with a way back":          {`"/planes/files/plane.yaml"`, `"/planes/../plane.yaml"`, malformed},
		"a path over the bound":           {`"/planes/files/plane.yaml"`, `"/` + strings.Repeat("p", 4096) + `"`, malformed},
		"no digest of the plane":          {strings.Repeat("c3", 32), ``, malformed},
		"another listener":                {`"stateless_http"`, `"stdio"`, malformed},
		"every address":                   {`"address": "127.0.0.1:8080"`, `"address": "0.0.0.0:8080"`, malformed},
		"port 0":                          {`"address": "127.0.0.1:8080"`, `"address": "127.0.0.1:0"`, malformed},
		"an address in another way":       {`"address": "127.0.0.1:8080"`, `"address": "[::ffff:127.0.0.1]:8080"`, malformed},
		"an authenticator it lacks":       {`"token_file"`, `"odd"`, malformed},
		"nobody asked for the token":      {`"token_file"`, `"none"`, malformed},
		"a mode that does not run":        {`"ENFORCE"`, `"WARN"`, malformed},
		"a mode that says more":           {`"ENFORCE"`, `"OBSERVE"`, malformed},
		"no principal":                    {`"principal": "me"`, `"principal": ""`, malformed},
		"an agent of two lines":           {`"my-client"`, `"my\nclient"`, malformed},
		"overrides below none":            {`"overrides": 3`, `"overrides": -1`, malformed},
		"overrides that say more":         {`"overrides": 3`, `"overrides": 0`, malformed},
		"an upstream by a command line":   {`"command": "node"`, `"command": "node MARKER"`, malformed},
		"an upstream by a path":           {`"command": "node"`, `"command": "/MARKER/node"`, malformed},
		"an upstream with other members":  {`"command": "node"`, `"command": "node", "other_members": 1`, malformed},
		"an upstream over another way":    {"\"transport\": \"stdio\",\n      \"command\": \"node\",\n      \"arguments\": 2", `"transport": "sse", "endpoint": "https://h.example"`, malformed},
		"an upstream's variable's value":  {"        \"HOME_DIR\"\n      ]\n    },\n    \"overrides\"", "        \"HOME_DIR=MARKER\"\n      ]\n    },\n    \"overrides\"", malformed},
		"a difference left out":           {"\"command\",\n    \"arguments\"", `"arguments"`, malformed},
		"no difference":                   {"\"differs\": [\n    \"command\",\n    \"arguments\"\n  ],", ``, malformed},
		"a difference it cannot have":     {"\"command\",\n    \"arguments\"", `"command", "endpoint"`, malformed},
		"a difference twice":              {"\"command\",\n    \"arguments\"", `"command", "command"`, malformed},
		"differences in another order":    {"\"command\",\n    \"arguments\"", `"arguments", "command"`, malformed},
		"a variable that is not said":     {"\"variables_not_passed\": [\n    \"API_KEY\"\n  ],", ``, malformed},
		"another variable that is passed": {"\"variables_not_passed\": [\n    \"API_KEY\"", "\"variables_not_passed\": [\n    \"HOME_DIR\"", malformed},

		"applicable all the same":        {`"applicable": false`, `"applicable": true`, malformed},
		"a shadow that is not said":      {"\"state\": \"shadowed\",\n    \"because\": [\n      \"local-server\",\n      \"managed-file-not-looked-for\"\n    ]", `"state": "none"`, malformed},
		"a shadow said to be unknown":    {`"shadowed"`, `"unknown"`, malformed},
		"a reason left out":              {"\"local-server\",\n      \"managed-file-not-looked-for\"", `"local-server"`, malformed},
		"a managed file that is absent":  {`"not-looked-for"`, `"absent"`, malformed},
		"a managed file in other words":  {`"not-looked-for"`, `"no"`, malformed},
		"the local server taken out":     {"\"scope\": \"local\",\n            \"project\": \"/work/a\",\n            \"name\": \"files\"", `"scope": "local", "project": "/work/a", "name": "file"`, malformed},
		"a note left out":                {"    \"file-usually-committed\",\n", ``, malformed},
		"a note it lacks":                {`"file-usually-committed"`, `"all-is-well"`, malformed},
		"a note that does not hold":      {`"token-from-the-clients-environment"`, `"any-local-process"`, malformed},
		"an inventory with no gaps":      {"\n      {\n        \"code\": \"other-clients\"\n      },", ``, malformed},
		"an inventory of a refused file": {"\"state\": \"read\",\n        \"mode\": \"0644\"", `"state": "refused", "refusal": "not-json", "mode": "0644"`, malformed},
	} {
		doc := document(t)
		if !strings.Contains(doc, c.old) {
			t.Fatalf("%s: the document has no %q", name, c.old)
		}
		p, err := change.Read([]byte(strings.Replace(doc, c.old, c.with, 1)))
		if !errors.Is(err, c.want) || !reflect.DeepEqual(p, change.Plan{}) {
			t.Errorf("%s: read %+v with %v, want %v", name, p, err, c.want)
			continue
		}
		refuseMarker(t, err.Error())
	}
}

// TestAPlanBetweenURLsStatesItsDifferences: two hosts that are shown apart, and
// a transport no upstream has, cannot be left unsaid.
func TestAPlanBetweenURLsStatesItsDifferences(t *testing.T) {
	s := newSetup(t, `{"mcpServers":{"files":{"type":"sse","url":"https://g.example/MARKER"}}}`)
	o := s.options(t, plane(t, stdioUpstream, httpUpstream))
	o.AnotherServer = true
	raw := readsBack(t, build(t, o))
	const both = "\"transport\",\n    \"endpoint\""
	for _, with := range []string{`"endpoint"`, `"transport"`, `"command"`, "\"endpoint\", \"transport\""} {
		if _, err := change.Read([]byte(swap(t, raw, both, with))); !errors.Is(err, change.ErrMalformed) {
			t.Errorf("differs in %s: %v, want ErrMalformed", with, err)
		}
	}
}

// TestReadRefusesAPlaneThatIsConsistentlyWrong: each part is wrong by itself,
// with everything that follows from it changed along.
func TestReadRefusesAPlaneThatIsConsistentlyWrong(t *testing.T) {
	s := newSetup(t, file)
	o := s.options(t, plane(t, stdioUpstream, httpUpstream))
	o.AnotherServer = true
	raw := readsBack(t, build(t, o))
	const upstream = "\"transport\": \"http\",\n      \"endpoint\": \"https://h.example\""
	for name, pairs := range map[string][]string{
		"an address in another way": {`"127.0.0.1:8080"`, `"[::ffff:127.0.0.1]:8080"`, `http://127.0.0.1:8080/`, `http://[::ffff:127.0.0.1]:8080/`},
		"an authenticator it lacks": {`"authenticator": "none"`, `"authenticator": "odd"`},
		"an upstream over another":  {upstream, strings.Replace(upstream, `"http"`, `"sse"`, 1)},
		"an upstream with a header": {upstream, upstream + `, "headers": ["Authorization"]`},
	} {
		if _, err := change.Read([]byte(swap(t, raw, pairs...))); !errors.Is(err, change.ErrMalformed) {
			t.Errorf("%s: %v, want ErrMalformed", name, err)
		}
	}
	for name, spoil := range map[string]func(p *change.Plan, listed *inventory.Entry){
		"the name of another entry": func(p *change.Plan, _ *inventory.Entry) { p.Server = "web" },
		"a member that is lost":     func(p *change.Plan, listed *inventory.Entry) { p.Old.OtherMembers, listed.OtherMembers = 1, 1 },
		"an entry of no transport": func(p *change.Plan, listed *inventory.Entry) {
			p.Old.Transport, listed.Transport = mcpsetup.TransportUnknown, mcpsetup.TransportUnknown
			p.Differs = []change.Difference{change.DiffersEndpoint}
		},
	} {
		p, err := change.Read([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		spoil(&p, &p.Inventory.Files[0].Servers[1].Entry)
		if _, err := change.Encode(p); !errors.Is(err, change.ErrMalformed) {
			t.Errorf("%s: %v, want ErrMalformed", name, err)
		}
	}
}

func TestAnotherKindIsRefusedByName(t *testing.T) {
	for kind, want := range map[string]string{
		"mcp-setup-inventory/v1alpha1":  "it is mcp-setup-inventory/v1alpha1",
		"mcp-setup-plan/v1alpha2":       "it is mcp-setup-plan/v1alpha2",
		"name=MARKER":                   "than mcp-setup-plan/v1alpha1",
		strings.Repeat("x", 65) + "/v1": "than mcp-setup-plan/v1alpha1",
	} {
		_, err := change.Read(fmt.Appendf(nil, `{"kind":%q}`, kind))
		if !errors.Is(err, change.ErrKind) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("%s: %v, want it to end %q", kind, err, want)
		}
	}
}

func TestADocumentIsBounded(t *testing.T) {
	doc := document(t)
	fill := func(n int) []byte { return []byte(doc + strings.Repeat(" ", n-len(doc))) }
	if _, err := change.Read(fill(1 << 20)); err != nil {
		t.Errorf("1 MiB: %v", err)
	}
	if _, err := change.Read(fill(1<<20 + 1)); !errors.Is(err, change.ErrTooLarge) {
		t.Errorf("1 MiB and a byte: %v", err)
	}
}

// TestAPlanPastItsBoundIsNotWritten fills the inventory of a plan with one
// server's variables: each takes the same number of bytes, and a longer name
// takes its length more. A plan of 1 MiB holds an inventory of less.
func TestAPlanPastItsBoundIsNotWritten(t *testing.T) {
	filled := func(names int) (change.Plan, int) {
		p, err := change.Read([]byte(document(t)))
		if err != nil {
			t.Fatal(err)
		}
		s := inventory.Server{Scope: inventory.ScopeProject, Entry: inventory.Entry{Name: "a", Transport: mcpsetup.TransportUnknown}}
		for i := range names {
			s.Variables = append(s.Variables, fmt.Sprintf("V%07d%s", i, strings.Repeat("x", 92)))
		}
		p.Inventory.Files[0].Servers = append(p.Inventory.Files[0].Servers, s)
		raw, err := change.Encode(p)
		if err != nil {
			t.Fatalf("%d variables: %v", names, err)
		}
		return p, len(raw)
	}
	_, one := filled(1)
	_, two := filled(2)
	full, size := filled(1 + (1<<20-one)/(two-one))
	names := full.Inventory.Files[0].Servers[1].Variables
	for i := range 1<<20 - size {
		names[i%len(names)] += "y"
	}
	if raw, err := change.Encode(full); err != nil || len(raw) != 1<<20 {
		t.Fatalf("%d bytes with %v, want 1 MiB", len(raw), err)
	}
	names[len(names)-1] += "y"
	if raw, err := change.Encode(full); !errors.Is(err, change.ErrTooLarge) || raw != nil {
		t.Errorf("1 MiB and a byte: %d bytes with %v", len(raw), err)
	}
}

func TestEncodeRefusesWhatItWouldNotRead(t *testing.T) {
	s := newSetup(t, file)
	for name, spoil := range map[string]func(*change.Plan){
		"nothing":           func(p *change.Plan) { *p = change.Plan{} },
		"another kind":      func(p *change.Plan) { p.Kind = inventory.Kind },
		"no notes":          func(p *change.Plan) { p.Notes = nil },
		"a path not UTF-8":  func(p *change.Plan) { p.Plane.Config += "\xff" },
		"an argument":       func(p *change.Plan) { p.Plane.Upstream.Command = "npx " + marker },
		"a token":           func(p *change.Plan) { p.New.Headers = &change.Headers{Authorization: "Bearer " + marker} },
		"a shadow made up":  func(p *change.Plan) { p.Shadow.State = change.ShadowUnknown },
		"a managed file in": func(p *change.Plan) { p.Managed = change.ManagedPresent },
	} {
		p := build(t, s.options(t, plane(t)))
		spoil(&p)
		raw, err := change.Encode(p)
		if err == nil || raw != nil {
			t.Errorf("%s: written as %s", name, raw)
			continue
		}
		refuseMarker(t, err.Error())
	}
}
