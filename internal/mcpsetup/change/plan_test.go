package change_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// file is a project's file with the entry a plan changes and another one,
// spelled as nobody's encoder would.
const file = "{ \"other\" : 1e2,\r\n\t\"mcpServers\": {\"web\":{\"type\":\"http\",\"url\":\"https://w.example/x\"} ,\n" +
	`"files" : {"command":"/usr/local/bin/npx", "args":["-y","files-server"], "env":{"HOME_DIR":"/data","API_KEY":"` + marker + `"}}` + " }}\n\n"

const (
	filesEntry = `{"command":"/usr/local/bin/npx", "args":["-y","files-server"], "env":{"HOME_DIR":"/data","API_KEY":"` + marker + `"}}`
	routed     = `{"type":"http","url":"http://127.0.0.1:8080/mcp"}`
)

// TestAPlanReplacesOneEntry holds a plan to what its inputs say, spelled here.
func TestAPlanReplacesOneEntry(t *testing.T) {
	s := newSetup(t, file)
	pl, config, err := planeAt(t, planeYAML)
	if err != nil {
		t.Fatal(err)
	}
	after := swap(t, file, filesEntry, routed)
	want := change.Plan{
		Kind: "mcp-setup-plan/v1alpha1", FileKind: "project-mcp-json",
		Path: s.path(t, s.project, clients.ProjectMCPJSON), Project: s.project, Server: "files",
		Applicable: true, Shadow: change.Shadow{State: "none"}, Before: sum(file), After: sum(after),
		Old: inventory.Entry{Name: "files", Transport: "stdio", Command: "npx", Arguments: 2, Variables: []string{"HOME_DIR", "API_KEY"}},
		New: change.Routed{Type: "http", URL: "http://127.0.0.1:8080/mcp"},
		Plane: change.Facts{
			Config: config, SHA256: sum(planeYAML), Listener: "stateless_http", Address: "127.0.0.1:8080", Authenticator: "none",
			Mode: "OBSERVE", Principal: "me", Agent: "my-client",
			Upstream: inventory.Entry{Name: "files", Transport: "stdio", Command: "npx", Arguments: 2, Variables: []string{"HOME_DIR"}},
		},
		NotPassed: []string{"API_KEY"}, Managed: "absent", WritableBy: "owner-alone",
		Notes: []change.Note{"file-usually-committed", "every-client-of-the-file", "outside-the-files", "plane-environment-not-read", "managed-settings-not-seen",
			"other-servers-not-routed", "decided-not-blocked", "any-local-process", "no-tool-classified", "variables-not-passed", "variable-values-not-compared",
			"relative-paths-not-compared", "home-holds-no-client-file"},
		Inventory: s.inventory(t),
	}
	p := build(t, s.options(t, pl))
	if !reflect.DeepEqual(p, want) {
		t.Errorf("the plan is\n%+v\nwant\n%+v", p, want)
	}
	if !reflect.DeepEqual(pl.Facts(), want.Plane) {
		t.Errorf("the plane is %+v", pl.Facts())
	}
	got, err := p.Result([]byte(file))
	if err != nil || string(got) != after {
		t.Errorf("the result is\n%s with %v, want\n%s", got, err, after)
	}
}

// TestAPlanIsForItsBytesAlone: one byte more, and a file that already holds
// the change, are other files.
func TestAPlanIsForItsBytesAlone(t *testing.T) {
	s := newSetup(t, file)
	p := build(t, s.options(t, plane(t)))
	for name, other := range map[string]string{
		"a space more":       file + " ",
		"the changed file":   swap(t, file, filesEntry, routed),
		"another value":      swap(t, file, "/data", "/date"),
		"another entry more": swap(t, file, `"web"`, `"more":{},"web"`),
		"nothing":            "",
	} {
		if got, err := p.Result([]byte(other)); !errors.Is(err, change.ErrChanged) || got != nil {
			t.Errorf("%s: %q with %v, want ErrChanged", name, got, err)
		}
	}
	p.After = sum("another result")
	if got, err := p.Result([]byte(file)); !errors.Is(err, change.ErrMalformed) || got != nil {
		t.Errorf("another digest after: %q with %v", got, err)
	}
	if got, err := (change.Plan{}).Result([]byte(file)); err == nil || got != nil {
		t.Errorf("no plan gives %q", got)
	}
}

// TestAForgedPlanGivesNoResult: a new entry that leads elsewhere is refused
// although the digest after is that of the file with it.
func TestAForgedPlanGivesNoResult(t *testing.T) {
	const elsewhere = `{"type":"http","url":"https://h.example/mcp"}`
	s := newSetup(t, file)
	p := build(t, s.options(t, plane(t)))
	p.New.URL, p.After = "https://h.example/mcp", sum(swap(t, file, filesEntry, elsewhere))
	if got, err := p.Result([]byte(file)); !errors.Is(err, change.ErrMalformed) || got != nil {
		t.Errorf("%q with %v, want ErrMalformed", got, err)
	}
}

// TestPlanRefusesARouteThatWidens: each entry is one byte or member from one
// that is planned, which the first row is.
func TestPlanRefusesARouteThatWidens(t *testing.T) {
	entry := func(s string) string { return `{"mcpServers":{"files":` + s + `}}` }
	const known = `{"command":"/usr/local/bin/npx","args":["-y","files-server"]}`
	for name, c := range map[string]struct {
		file, server string
		want         error
	}{
		"the upstream":              {entry(known), "files", nil},
		"a member that is lost":     {entry(`{"command":"/usr/local/bin/npx","args":["-y","files-server"],"oauth":{"id":"MARKER"}}`), "files", change.ErrMembers},
		"a timeout that is lost":    {entry(`{"command":"/usr/local/bin/npx","args":["-y","files-server"],"timeout":1}`), "files", change.ErrMembers},
		"a member in another case":  {entry(`{"command":"/usr/local/bin/npx","Args":["-y","files-server"]}`), "files", change.ErrMembers},
		"a command and a URL":       {entry(`{"command":"/usr/local/bin/npx","url":"https://h.example/MARKER"}`), "files", change.ErrTransport},
		"neither":                   {entry(`{"args":["-y","files-server"]}`), "files", change.ErrTransport},
		"a type that does not fit":  {entry(`{"type":"http","command":"/usr/local/bin/npx","args":["-y","files-server"]}`), "files", change.ErrTransport},
		"a server that is not held": {entry(known), "file", mcpsetup.ErrNoServer},
		"one in another case":       {entry(known), "Files", mcpsetup.ErrNoServer},
		"no name":                   {entry(known), "", mcpsetup.ErrNoServer},
		"a name that is withheld":   {`{"mcpServers":{"key=MARKER":` + known + `}}`, "key=MARKER", change.ErrServerName},
		"no servers":                {`{}`, "files", mcpsetup.ErrNoServer},
		"an entry that is none":     {entry(`["MARKER"]`), "files", mcpsetup.ErrEntry},
		"an argument that is null":  {entry(`{"command":"/usr/local/bin/npx","args":["-y",null]}`), "files", mcpsetup.ErrEntry},
		"an argument that is not a string": {entry(`{"command":"/usr/local/bin/npx","args":["-y",{"MARKER":1}]}`), "files",
			mcpsetup.ErrEntry},
		"this plane's URL":            {entry(routed), "files", change.ErrRouted},
		"it with another type":        {entry(`{"type":"streamable-http","url":"http://127.0.0.1:8080/mcp"}`), "files", change.ErrRouted},
		"it with another path":        {entry(`{"type":"http","url":"http://127.0.0.1:8080/MARKER?k=MARKER"}`), "files", change.ErrRouted},
		"it by the name of loopback":  {entry(`{"type":"http","url":"http://LocalHost:8080"}`), "files", change.ErrRouted},
		"it mapped into IPv6":         {entry(`{"type":"http","url":"http://[::ffff:127.0.0.1]:8080"}`), "files", change.ErrRouted},
		"another port":                {entry(`{"type":"http","url":"http://127.0.0.1:8081/mcp"}`), "files", change.ErrAnotherServer},
		"another loopback address":    {entry(`{"type":"http","url":"http://127.0.0.2:8080/mcp"}`), "files", change.ErrAnotherServer},
		"over TLS":                    {entry(`{"type":"http","url":"https://127.0.0.1:8080/mcp"}`), "files", change.ErrAnotherServer},
		"no port":                     {entry(`{"type":"http","url":"http://127.0.0.1/mcp"}`), "files", change.ErrAnotherServer},
		"another entry with the URL":  {`{"mcpServers":{"files":` + known + `,"b":` + routed + `}}`, "files", change.ErrRoutedTwice},
		"another entry that is none":  {`{"mcpServers":{"files":` + known + `,"b":7,"c":{"url":7},"d":{"URL":"http://127.0.0.1:8080/mcp"}}}`, "files", nil},
		"another entry, another port": {`{"mcpServers":{"files":` + known + `,"b":{"url":"http://127.0.0.1:8081/mcp"}}}`, "files", nil},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSetup(t, c.file)
			o := s.options(t, plane(t))
			o.Server = c.server
			p, err := change.Build(o)
			if c.want == nil {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if !errors.Is(err, c.want) || !reflect.DeepEqual(p, change.Plan{}) {
				t.Fatalf("%+v with %v, want %v", p, err, c.want)
			}
			refuseMarker(t, err.Error())
		})
	}
}

// TestARoutedEntryIsKnownOnTheDefaultPort: a URL names no port for 80.
func TestARoutedEntryIsKnownOnTheDefaultPort(t *testing.T) {
	s := newSetup(t, `{"mcpServers":{"files":{"type":"http","url":"http://127.0.0.1/mcp"}}}`)
	if _, err := change.Build(s.options(t, plane(t, "127.0.0.1:8080", "127.0.0.1:80"))); !errors.Is(err, change.ErrRouted) {
		t.Errorf("%v, want ErrRouted", err)
	}
}

// TestAnotherServerIsRefusedUnlessTheOperatorSaysSo changes one part of an
// entry that is the upstream's.
func TestAnotherServerIsRefusedUnlessTheOperatorSaysSo(t *testing.T) {
	type d = []change.Difference
	const stdio, web = "", "http"
	for name, c := range map[string]struct {
		upstream, entry string
		want            d
	}{
		"the same command":             {stdio, `{"command":"/usr/local/bin/npx","args":["-y","files-server"]}`, nil},
		"another command":              {stdio, `{"command":"/usr/local/bin/npm","args":["-y","files-server"]}`, d{"command"}},
		"another of its name":          {stdio, `{"command":"/usr/bin/npx","args":["-y","files-server"]}`, d{"command"}},
		"another argument":             {stdio, `{"command":"/usr/local/bin/npx","args":["-y","MARKER"]}`, d{"arguments"}},
		"one argument less":            {stdio, `{"command":"/usr/local/bin/npx","args":["-y"]}`, d{"arguments"}},
		"no arguments":                 {stdio, `{"command":"/usr/local/bin/npx"}`, d{"arguments"}},
		"the arguments in another way": {stdio, `{"command":"/usr/local/bin/npx","args":["files-server","-y"]}`, d{"arguments"}},
		"both":                         {stdio, `{"command":"/usr/local/bin/npm","args":["MARKER"]}`, d{"command", "arguments"}},
		"a URL for a command":          {stdio, `{"type":"http","url":"https://h.example/MARKER"}`, d{"transport"}},
		"the same URL":                 {web, `{"type":"http","url":"https://h.example/mcp"}`, nil},
		"it with no type":              {web, `{"url":"https://h.example/mcp"}`, nil},
		"another path":                 {web, `{"type":"http","url":"https://h.example/MARKER"}`, d{"endpoint"}},
		"another host":                 {web, `{"type":"http","url":"https://g.example/mcp"}`, d{"endpoint"}},
		"a credential in the URL":      {web, `{"type":"http","url":"https://MARKER:MARKER@h.example/mcp?k=MARKER"}`, d{"endpoint"}},
		"another transport":            {web, `{"type":"sse","url":"https://h.example/mcp"}`, d{"transport"}},
		"another of both":              {web, `{"type":"sse","url":"https://h.example/sse"}`, d{"transport", "endpoint"}},
		"a command for a URL":          {web, `{"command":"/usr/local/bin/npx","args":["MARKER"]}`, d{"transport"}},
	} {
		t.Run(name, func(t *testing.T) {
			pl := plane(t)
			if c.upstream == web {
				pl = plane(t, stdioUpstream, httpUpstream)
			}
			s := newSetup(t, `{"mcpServers":{"files":`+c.entry+`}}`)
			o := s.options(t, pl)
			p, err := change.Build(o)
			if c.want == nil {
				if err != nil || p.Differs != nil || slices.Contains(p.Notes, change.NoteAnother) {
					t.Fatalf("differs in %v with %v", p.Differs, err)
				}
				return
			}
			refusedAsAnother(t, p, err, c.want)
			o.AnotherServer = true
			p = build(t, o)
			if !reflect.DeepEqual(p.Differs, c.want) || !slices.Contains(p.Notes, change.NoteAnother) {
				t.Errorf("differs in %v, want %v; notes %v", p.Differs, c.want, p.Notes)
			}
			if p.Plane.Upstream.Name != "files" || p.Old.Name != "files" {
				t.Errorf("a side is missing: %+v and %+v", p.Old, p.Plane.Upstream)
			}
			refuseMarker(t, readsBack(t, p))
		})
	}
}

// refusedAsAnother holds a refusal to naming each difference.
func refusedAsAnother(t *testing.T, p change.Plan, err error, want []change.Difference) {
	t.Helper()
	if !errors.Is(err, change.ErrAnotherServer) || !reflect.DeepEqual(p, change.Plan{}) {
		t.Fatalf("%+v with %v, want ErrAnotherServer", p, err)
	}
	refuseMarker(t, err.Error())
	for _, w := range want {
		if !strings.Contains(err.Error(), string(w)) {
			t.Errorf("the refusal does not name the %s: %v", w, err)
		}
	}
}

// TestAVariableInAnEntryIsNotTheUpstreamsText: a client replaces it, and the
// plane passes the text on.
func TestAVariableInAnEntryIsNotTheUpstreamsText(t *testing.T) {
	const text = "${DIR:-/data}"
	s := newSetup(t, `{"mcpServers":{"files":{"command":"/usr/local/bin/npx","args":["-y","`+text+`"]}}}`)
	o := s.options(t, plane(t, "- files-server", `- "`+text+`"`))
	if _, err := change.Build(o); !errors.Is(err, change.ErrAnotherServer) {
		t.Errorf("%v, want ErrAnotherServer", err)
	}
}

func TestPlanStatesModeAndIdentity(t *testing.T) {
	s := newSetup(t, file)
	const asks = tokenFile + "  agent:\n"
	for name, c := range map[string]struct {
		pairs    []string
		variable string
		mode     string
		notes    []change.Note
		header   string
	}{
		"observing for anybody":    {nil, "", "OBSERVE", []change.Note{change.NoteNotBlocked, change.NoteAnyProcess}, ""},
		"enforcing for anybody":    {[]string{"mode: OBSERVE", "mode: ENFORCE"}, "", "ENFORCE", []change.Note{change.NoteAnyProcess}, ""},
		"locked down":              {[]string{"mode: OBSERVE", "mode: LOCKDOWN"}, "", "LOCKDOWN", []change.Note{change.NoteAnyProcess}, ""},
		"observing for a token":    {[]string{"  agent:\n", asks}, "PLANE_TOKEN", "OBSERVE", []change.Note{change.NoteNotBlocked, change.NoteToken}, "Bearer ${PLANE_TOKEN}"},
		"enforcing it for a token": {[]string{"mode: OBSERVE", "mode: ENFORCE", "  agent:\n", asks}, "_T1", "ENFORCE", []change.Note{change.NoteToken}, "Bearer ${_T1}"},
	} {
		o := s.options(t, plane(t, c.pairs...))
		o.TokenVariable = c.variable
		p := build(t, o)
		if p.Plane.Mode != c.mode || p.Plane.Principal != "me" || p.Plane.Agent != "my-client" || p.TokenVariable != c.variable {
			t.Errorf("%s: the plan states %+v and %q", name, p.Plane, p.TokenVariable)
		}
		var stated []change.Note
		for _, n := range p.Notes {
			if slices.Contains([]change.Note{change.NoteNotBlocked, change.NoteAnyProcess, change.NoteToken}, n) {
				stated = append(stated, n)
			}
		}
		if !slices.Equal(stated, c.notes) {
			t.Errorf("%s: notes %v, want %v", name, stated, c.notes)
		}
		entry := routed
		if c.header != "" {
			entry = `{"type":"http","url":"http://127.0.0.1:8080/mcp","headers":{"Authorization":"` + c.header + `"}}`
		}
		if after, err := p.Result([]byte(file)); err != nil || string(after) != swap(t, file, filesEntry, entry) {
			t.Errorf("%s: the result is\n%s with %v", name, after, err)
		}
		refuseMarker(t, readsBack(t, p))
	}
}

// TestATokensVariableIsNamedWhenItIsAskedFor and only then.
func TestATokensVariableIsNamedWhenItIsAskedFor(t *testing.T) {
	s := newSetup(t, file)
	o := s.options(t, plane(t, "  agent:\n", tokenFile+"  agent:\n"))
	if _, err := change.Build(o); !errors.Is(err, change.ErrTokenNeeded) {
		t.Errorf("a token and no variable: %v", err)
	}
	o = s.options(t, plane(t))
	o.TokenVariable = "PLANE_TOKEN"
	if _, err := change.Build(o); !errors.Is(err, change.ErrVariableUnused) {
		t.Errorf("a variable and no token: %v", err)
	}
}

// TestEachNoteIsASentence: the codes are the format's, and a person reads the
// sentences.
func TestEachNoteIsASentence(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range []change.Note{
		change.NoteCommitted, change.NoteEveryClient, change.NoteOutside, change.NoteEnvironment, change.NoteManagedSettings, change.NoteOtherServers,
		change.NoteOtherProject, change.NoteNotBlocked, change.NoteAnyProcess, change.NoteToken, change.NoteNoOverrides,
		change.NoteVariables, change.NoteValues, change.NoteHeaders, change.NoteAnother, change.NoteRelative,
		change.NoteNoHomeFiles, change.NoteProjectShared, change.NoteProjectNotJudged,
	} {
		text := n.String()
		if !strings.HasSuffix(text, ".") || seen[text] {
			t.Errorf("%s reads %q", n, text)
		}
		seen[text] = true
	}
	if text := change.NoteCommitted.String(); !strings.Contains(text, "teammate") || !strings.Contains(text, "own loopback") {
		t.Errorf("the note on a committed file reads %q", text)
	}
}

// TestATokenIsNotTakenForItsVariable: the name goes into a file that is
// usually committed.
func TestATokenIsNotTakenForItsVariable(t *testing.T) {
	s := newSetup(t, file)
	o := s.options(t, plane(t, "  agent:\n", tokenFile+"  agent:\n"))
	for name, want := range map[string]error{
		"A": nil, "_9": nil, strings.Repeat("V", 128): nil,
		strings.Repeat("V", 129): change.ErrTokenVariable,
		"9A":                     change.ErrTokenVariable,
		"marker0a9f":             change.ErrTokenVariable,
		"MARKER-X":               change.ErrTokenVariable,
		"MARKER}${X":             change.ErrTokenVariable,
		"Bearer MARKER":          change.ErrTokenVariable,
		"$MARKER":                change.ErrTokenVariable,
		"MARKER\n":               change.ErrTokenVariable,
	} {
		o.TokenVariable = name
		_, err := change.Build(o)
		if !errors.Is(err, want) || err != nil && want == nil {
			t.Errorf("%q: %v, want %v", name, err, want)
		}
		if err != nil {
			refuseMarker(t, err.Error())
		}
	}
}

func TestTheNotesFollowTheOldEntry(t *testing.T) {
	for name, c := range map[string]struct {
		entry                                 string
		variables, values, headers, notPassed bool
	}{
		"nothing lost":                {`{"command":"/usr/local/bin/npx","args":["-y","files-server"],"env":{"HOME_DIR":"x"}}`, false, true, false, false},
		"a variable":                  {`{"command":"/usr/local/bin/npx","args":["-y","files-server"],"env":{"OTHER":"x"}}`, true, true, false, true},
		"a variable that is withheld": {`{"command":"/usr/local/bin/npx","args":["-y","files-server"],"env":{"A=MARKER":"x"}}`, true, false, false, false},
		"a header":                    {`{"type":"http","url":"https://h.example/","headers":{"Authorization":"MARKER"}}`, false, false, true, false},
		"a header that is withheld":   {`{"type":"http","url":"https://h.example/","headers":{"X: MARKER":"x"}}`, false, false, true, false},
	} {
		s := newSetup(t, `{"mcpServers":{"files":`+c.entry+`}}`)
		o := s.options(t, plane(t))
		o.AnotherServer = true
		p := build(t, o)
		if slices.Contains(p.Notes, change.NoteVariables) != c.variables || slices.Contains(p.Notes, change.NoteHeaders) != c.headers ||
			slices.Contains(p.Notes, change.NoteValues) != c.values ||
			(p.NotPassed != nil) != c.notPassed || slices.Contains(p.Notes, change.NoteOtherServers) {
			t.Errorf("%s: notes %v, not passed %v", name, p.Notes, p.NotPassed)
		}
		refuseMarker(t, readsBack(t, p))
	}
}

// TestAPlanNeedsAnInventoryOfItsFile: an inventory made of other bytes, of
// another project or by nobody says nothing of this file.
func TestAPlanNeedsAnInventoryOfItsFile(t *testing.T) {
	s := newSetup(t, file)
	other := newSetup(t, file)
	for name, spoil := range map[string]func(*change.Options){
		"none":              func(o *change.Options) { o.Inventory = inventory.Inventory{} },
		"another project":   func(o *change.Options) { o.Inventory = other.inventory(t) },
		"no project named":  func(o *change.Options) { o.Project = "" },
		"gaps taken out":    func(o *change.Options) { o.Inventory.Gaps = o.Inventory.Gaps[:1] },
		"a server fewer":    func(o *change.Options) { o.File = []byte(swap(t, file, `"web"`, `"more":{},"web"`)) },
		"the entry changed": func(o *change.Options) { o.File = []byte(swap(t, file, `"HOME_DIR"`, `"HOME_DIRS"`)) },
		"the file absent": func(o *change.Options) {
			o.Inventory.Files = slices.Clone(o.Inventory.Files)
			f := &o.Inventory.Files[0]
			*f = inventory.File{FileKind: f.FileKind, Path: f.Path, Project: f.Project, State: inventory.StateAbsent}
		},
		"the file refused": func(o *change.Options) {
			o.Inventory.Files = slices.Clone(o.Inventory.Files)
			f := &o.Inventory.Files[0]
			*f = inventory.File{FileKind: f.FileKind, Path: f.Path, Project: f.Project, State: inventory.StateRefused, Refusal: inventory.RefusalLink}
		},
	} {
		o := s.options(t, plane(t))
		spoil(&o)
		if p, err := change.Build(o); !errors.Is(err, change.ErrInventory) || !reflect.DeepEqual(p, change.Plan{}) {
			t.Errorf("%s: %+v with %v, want ErrInventory", name, p, err)
		} else if name == "the file refused" && !strings.HasSuffix(err.Error(), "refused symbolic-link") {
			t.Errorf("the refusal does not say why the file was not read: %v", err)
		}
	}
}

// TestTheFileIsReadAsStrictlyAsEver: the parser's refusals reach the caller,
// and its bound is the project file's.
func TestTheFileIsReadAsStrictlyAsEver(t *testing.T) {
	s := newSetup(t, file)
	o := s.options(t, plane(t))
	for text, want := range map[string]error{
		"":                                mcpsetup.ErrSyntax,
		`{"mcpServers":["MARKER"]}`:       mcpsetup.ErrNotServers,
		file + "// MARKER":                mcpsetup.ErrComment,
		file + strings.Repeat(" ", 1<<20): mcpsetup.ErrTooLarge,
		`{"MARKER":1,"MARKER":2}`:         mcpsetup.ErrRepeated,
	} {
		o.File = []byte(text)
		_, err := change.Build(o)
		if !errors.Is(err, want) {
			t.Errorf("%.40q: %v, want %v", text, err, want)
			continue
		}
		refuseMarker(t, err.Error())
	}
}

// TestAResultPastTheFilesBoundIsRefused: the entry a plan writes may be longer
// than the one it replaces.
func TestAResultPastTheFilesBoundIsRefused(t *testing.T) {
	const small = `{"mcpServers":{"files":{"command":"n"}}}`
	grown := len(routed) - len(`{"command":"n"}`)
	for spare, want := range map[int]error{grown: nil, grown - 1: mcpsetup.ErrTooLarge} {
		s := newSetup(t, small+strings.Repeat(" ", 1<<20-spare-len(small)))
		o := s.options(t, plane(t))
		o.AnotherServer = true
		if _, err := change.Build(o); !errors.Is(err, want) || err != nil && want == nil {
			t.Errorf("%d bytes to spare: %v, want %v", spare, err, want)
		}
	}
}
