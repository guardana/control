package inventory_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// sized is a file with one server, padded to n bytes.
func sized(n int) string {
	const body = `{"mcpServers":{"files":{"command":"npx"}}}`
	return body + strings.Repeat(" ", n-len(body))
}

// TestDiscoverNamesWhatItCouldNotRead: a file that was not read has its own
// state and reason, and is never one without servers.
func TestDiscoverNamesWhatItCouldNotRead(t *testing.T) {
	text := func(s string) func(*testing.T, string) {
		return func(t *testing.T, path string) { write(t, path, s) }
	}
	for name, c := range map[string]struct {
		kind    clients.Kind
		put     func(t *testing.T, path string)
		state   inventory.State
		refusal inventory.Refusal
		detail  string
		servers int
	}{
		"absent":            {kind: clients.ProjectMCPJSON, put: func(*testing.T, string) {}, state: "absent"},
		"read":              {kind: clients.ProjectMCPJSON, put: text(sized(50)), state: "read", servers: 1},
		"no servers":        {kind: clients.ProjectMCPJSON, put: text(`{"other":1}`), state: "read"},
		"mode 000":          {kind: clients.ProjectMCPJSON, put: unreadable, state: "refused", refusal: "unreadable"},
		"a directory":       {kind: clients.ProjectMCPJSON, put: directory, state: "refused", refusal: "not-a-regular-file"},
		"1 MiB":             {kind: clients.ProjectMCPJSON, put: text(sized(1 << 20)), state: "read", servers: 1},
		"1 MiB and a byte":  {kind: clients.ProjectMCPJSON, put: text(sized(1<<20 + 1)), state: "refused", refusal: "too-large"},
		"in a directory":    {kind: clients.ProjectDirMCPJSON, put: text(sized(1<<20 + 1)), state: "refused", refusal: "too-large"},
		"home, over 1 MiB":  {kind: clients.HomeDirMCPJSON, put: text(sized(1<<20 + 1)), state: "read", servers: 1},
		"16 MiB":            {kind: clients.HomeStateJSON, put: text(sized(16 << 20)), state: "read", servers: 1},
		"16 MiB and a byte": {kind: clients.HomeStateJSON, put: text(sized(16<<20 + 1)), state: "refused", refusal: "too-large"},
		"desktop, over":     {kind: clients.DesktopAppJSON, put: text(sized(16<<20 + 1)), state: "refused", refusal: "too-large"},
		"its directory a file": {kind: clients.ProjectDirMCPJSON, put: func(t *testing.T, path string) {
			if err := os.Remove(filepath.Dir(path)); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Dir(path), "{}")
		}, state: "refused", refusal: "not-a-directory"},

		"empty":           {kind: clients.HomeStateJSON, put: text(""), state: "refused", refusal: "not-json", detail: "mcpsetup: not JSON at line 1, column 1"},
		"byte-order mark": {kind: clients.HomeStateJSON, put: text("\xef\xbb\xbf{}"), state: "refused", refusal: "byte-order-mark", detail: "line 1, column 1"},
		"not UTF-8":       {kind: clients.HomeStateJSON, put: text("{\"\xff\":1}"), state: "refused", refusal: "not-utf-8", detail: "line 1, column 3"},
		"a comment":       {kind: clients.HomeStateJSON, put: text("{\n// MARKER\n}"), state: "refused", refusal: "comment", detail: "line 2, column 1"},
		"two documents":   {kind: clients.HomeStateJSON, put: text("{} {}"), state: "refused", refusal: "text-after-the-document", detail: "line 1, column 4"},
		"too deep":        {kind: clients.HomeStateJSON, put: text(`{"a":` + strings.Repeat("[", 64) + strings.Repeat("]", 64) + "}"), state: "refused", refusal: "nested-too-deep", detail: "line 1, column 69"},
		"a surrogate":     {kind: clients.HomeStateJSON, put: text(`{"\ud800":1}`), state: "refused", refusal: "unpaired-surrogate", detail: "line 1, column 3"},
		"named twice":     {kind: clients.HomeStateJSON, put: text(`{"a":1,"a":1}`), state: "refused", refusal: "member-named-twice", detail: "line 1, column 8"},
		"an array":        {kind: clients.HomeStateJSON, put: text(`[]`), state: "refused", refusal: "not-an-object", detail: "line 1, column 1"},
		"servers a list":  {kind: clients.HomeStateJSON, put: text(`{"mcpServers":[]}`), state: "refused", refusal: "servers-not-an-object", detail: "line 1, column 15"},
		"projects a list": {kind: clients.HomeStateJSON, put: text(`{"projects":[]}`), state: "refused", refusal: "servers-not-an-object", detail: "line 1, column 13"},
		"a long name":     {kind: clients.HomeStateJSON, put: text(`{"mcpServers":{"` + strings.Repeat("n", 129) + `":{}}}`), state: "refused", refusal: "server-name-too-long", detail: "line 1, column 148"},
	} {
		t.Run(name, func(t *testing.T) {
			project, home := dirs(t)
			root := home
			if strings.HasPrefix(string(c.kind), "project-") {
				root = project
			}
			path := at(t, root, c.kind)
			c.put(t, path)
			inv := discover(t, home, project)
			got := file(t, inv, c.kind)
			if got.State != c.state || got.Refusal != c.refusal || len(got.Servers) != c.servers || got.Path != path {
				t.Errorf("%s: %s, refused %q, %d servers; want %s, %q, %d at %s",
					got.Path, got.State, got.Refusal, len(got.Servers), c.state, c.refusal, c.servers, path)
			}
			if (got.Servers != nil) != (c.state == "read") {
				t.Errorf("servers %#v in a file that is %s", got.Servers, got.State)
			}
			checkDetail(t, got.Detail, c.detail)
			othersAreAbsent(t, inv, c.kind)
			readsBack(t, inv)
		})
	}
}

// checkDetail holds a refusal's detail to its end, or to none, and to nothing
// of the file's own text.
func checkDetail(t *testing.T, got, end string) {
	t.Helper()
	if !strings.HasSuffix(got, end) || (got == "") != (end == "") || strings.Contains(got, "MARKER") {
		t.Errorf("detail %q, want %q", got, end)
	}
}

func othersAreAbsent(t *testing.T, inv inventory.Inventory, but clients.Kind) {
	t.Helper()
	for _, k := range kinds {
		if k != but && file(t, inv, k).State != "absent" {
			t.Errorf("%s is not absent beside it", k)
		}
	}
}

func unreadable(t *testing.T, path string) {
	write(t, path, sized(50))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		t.Skip("the superuser reads a file whatever its mode")
	}
}

func directory(t *testing.T, path string) {
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

// TestALinkIsNeverFollowed: the target would be read if the link were, so a
// link at the file, and one at a directory on the way to it, is refused.
func TestALinkIsNeverFollowed(t *testing.T) {
	link := func(t *testing.T, target, name string) {
		if err := os.Symlink(target, name); err != nil {
			t.Fatal(err)
		}
	}
	for name, put := range map[string]func(t *testing.T, path string){
		"the file, inside the root": func(t *testing.T, path string) {
			write(t, filepath.Join(filepath.Dir(path), "real.json"), sized(50))
			link(t, "real.json", path)
		},
		"the file, outside the root": func(t *testing.T, path string) {
			target := filepath.Join(t.TempDir(), "real.json")
			write(t, target, sized(50))
			link(t, target, path)
		},
		"the file, to nothing": func(t *testing.T, path string) { link(t, "nothing", path) },
		"its directory": func(t *testing.T, path string) {
			write(t, path, sized(50))
			moved := filepath.Join(filepath.Dir(filepath.Dir(path)), "moved")
			if err := os.Rename(filepath.Dir(path), moved); err != nil {
				t.Fatal(err)
			}
			link(t, "moved", filepath.Dir(path))
		},
	} {
		t.Run(name, func(t *testing.T) {
			project, _ := dirs(t)
			put(t, at(t, project, clients.ProjectDirMCPJSON))
			got := file(t, discover(t, "", project), clients.ProjectDirMCPJSON)
			if got.State != "refused" || got.Refusal != "symbolic-link" || got.Mode != "" || got.Owner != "" {
				t.Errorf("%+v, want it refused as a link", got)
			}
		})
	}
}

// TestARootIsReportedWithItsLinksResolved: a root may be reached by a link,
// and a home file's servers for it are found under its own path.
func TestARootIsReportedWithItsLinksResolved(t *testing.T) {
	project, home := dirs(t)
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(project, alias); err != nil {
		t.Fatal(err)
	}
	write(t, at(t, home, clients.HomeStateJSON), fmt.Sprintf(
		`{"projects":{%q:{"mcpServers":{"own":{}}},%q:{"mcpServers":{"by-link":{}}}}}`, project, alias))
	inv := discover(t, home, alias, project, project+"/.")
	if !slices.Equal(inv.Projects, []string{project}) {
		t.Errorf("projects %q, want %s once", inv.Projects, project)
	}
	got := file(t, inv, clients.HomeStateJSON)
	if len(got.Servers) != 1 || got.Servers[0].Name != "own" || got.OtherSpellings != 1 || got.OtherProjects != 0 {
		t.Errorf("%+v, want the server of the resolved path, and the link's path as another spelling", got)
	}
}

func TestOtherProjectsAreCountedNotNamed(t *testing.T) {
	project, home := dirs(t)
	// Whether the two cases of a name are one directory is the file system's
	// word, asked here with a name of the test's own.
	folded := 0
	directory(t, filepath.Join(filepath.Dir(project), "case"))
	if _, err := os.Stat(filepath.Join(filepath.Dir(project), "CASE")); err == nil {
		folded = 1
	}
	for name, c := range map[string]struct {
		names                    []string
		other, spelled, unjudged int
	}{
		"the project alone":      {names: []string{project}},
		"three projects":         {names: []string{"/srv/MARKER", project, "/srv/other"}, other: 2},
		"none":                   {},
		"a trailing slash":       {names: []string{project + "/"}, spelled: 1},
		"a dot in it":            {names: []string{project + "/x/.."}, spelled: 1},
		"its name in capitals":   {names: []string{strings.ToUpper(project)}, other: 1 - folded, spelled: folded},
		"no absolute path":       {names: []string{strings.ReplaceAll(project, "/", `\`), "work", ""}, unjudged: 3},
		"a directory in it":      {names: []string{project + "/sub"}, other: 1},
		"a directory beside it":  {names: []string{project + "2"}, other: 1},
		"the directory above it": {names: []string{filepath.Dir(project)}, other: 1},
	} {
		t.Run(name, func(t *testing.T) {
			var entries []string
			for _, n := range c.names {
				entries = append(entries, fmt.Sprintf(`%q:{"mcpServers":{"in-MARKER":{"command":"npx"}},"history":["MARKER"]}`, n))
			}
			write(t, at(t, home, clients.HomeStateJSON),
				`{"mcpServers":{"wide":{"command":"npx"}},"projects":{`+strings.Join(entries, ",")+`}}`)
			inv := discover(t, home, project)
			got := file(t, inv, clients.HomeStateJSON)
			if got.OtherProjects != c.other || got.OtherSpellings != c.spelled || got.UnjudgedProjects != c.unjudged {
				t.Errorf("%d others, %d spelled another way and %d not judged, want %d, %d and %d",
					got.OtherProjects, got.OtherSpellings, got.UnjudgedProjects, c.other, c.spelled, c.unjudged)
			}
			want := []string{"user  wide"}
			if slices.Contains(c.names, project) {
				want = append(want, "local "+project+" in-MARKER")
			}
			var listed []string
			for _, s := range got.Servers {
				listed = append(listed, fmt.Sprintf("%s %s %s", s.Scope, s.Project, s.Name))
			}
			if !slices.Equal(listed, want) {
				t.Errorf("listed %q, want %q", listed, want)
			}
			if raw := readsBack(t, inv); strings.Contains(raw, "/srv/") || strings.Count(raw, "MARKER") != len(want)-1 {
				t.Errorf("the inventory names another project:\n%s", raw)
			}
		})
	}
}

// TestAFilesServersAreBoundedTogether: each member of the file is within the
// parser's bound, and only their sum is over.
func TestAFilesServersAreBoundedTogether(t *testing.T) {
	several := func(n int) string {
		var all []string
		for i := range n {
			all = append(all, fmt.Sprintf(`"s%d":{}`, i))
		}
		return `"mcpServers":{` + strings.Join(all, ",") + "}"
	}
	project, home := dirs(t)
	second := filepath.Join(filepath.Dir(project), "second")
	directory(t, second)
	for last, want := range map[int]inventory.State{56: "read", 57: "refused"} {
		write(t, at(t, home, clients.HomeStateJSON), fmt.Sprintf(`{%s,"projects":{%q:{%s},%q:{%s},"/other":{%s}}}`,
			several(100), project, several(100), second, several(last), several(200)))
		got := file(t, discover(t, home, project, second), clients.HomeStateJSON)
		if got.State != want {
			t.Errorf("%d servers: %s, want %s", 200+last, got.State, want)
		}
		if want == "refused" && (got.Refusal != "too-many-servers" || got.Servers != nil) {
			t.Errorf("refused as %q with %d servers", got.Refusal, len(got.Servers))
		}
		if want == "read" && len(got.Servers) != 256 {
			t.Errorf("%d servers listed, want 256", len(got.Servers))
		}
	}
}

// snapshot is every entry under dir: its mode, size, time and contents.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v %d %v", path, info.Mode(), info.Size(), info.ModTime())
		if info.Mode().IsRegular() {
			raw, err := os.ReadFile(path) //nolint:gosec // G304: a file this test wrote
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, " %s", raw)
		}
		b.WriteString("\n")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestDiscoverChangesAndStartsNothing(t *testing.T) {
	project, home := dirs(t)
	started := filepath.Join(filepath.Dir(project), "started")
	script := filepath.Join(project, "server.sh")
	write(t, script, "#!/bin/sh\n: > '"+started+"'\n")
	if err := os.Chmod(script, 0o700); err != nil { //nolint:gosec // G302: a script has to be one the account can run
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"mcpServers":{"files":{"command":%q},"touch":{"command":"touch","args":[%q]}}}`, script, started)
	for _, k := range kinds {
		root := home
		if strings.HasPrefix(string(k), "project-") {
			root = project
		}
		write(t, at(t, root, k), body)
	}
	before := snapshot(t, filepath.Dir(project))
	inv := discover(t, home, project)
	for _, f := range inv.Files {
		if f.State != "read" || len(f.Servers) != 2 {
			t.Errorf("%s: %s with %d servers", f.FileKind, f.State, len(f.Servers))
		}
	}
	if after := snapshot(t, filepath.Dir(project)); after != before {
		t.Errorf("the tree was\n%s\nand is\n%s", before, after)
	}
}

func TestNoCredentialIsInAnInventory(t *testing.T) {
	project, home := dirs(t)
	body := `{"account":"MARKER","mcpServers":{
		"stdio":{"command":"/opt/MARKER/npx","args":["--token","MARKER"],"env":{"TOKEN":"MARKER","A=MARKER":"x"}},
		"words":{"command":"npx --token MARKER"},
		"http":{"type":"http","url":"https://MARKER:MARKER@h.example/MARKER?t=MARKER#MARKER","headers":{"Authorization":"Bearer MARKER"}},
		"odd\nMARKER":{"command":"npx","oauth":{"secret":"MARKER"}},
		"wrong":{"command":["MARKER"]},
		"token=MARKER":"MARKER"}}`
	write(t, at(t, project, clients.ProjectMCPJSON), body)
	write(t, at(t, home, clients.DesktopAppJSON), `{"mcpServers":{"a":{"env":{"T":"MARKER"} "MARKER"`)
	inv := discover(t, home, project)
	raw := readsBack(t, inv)
	want := []string{
		"stdio: stdio, command npx, 2 arguments, variables TOKEN, 1 name withheld",
		"words: stdio, command withheld, 0 arguments",
		"http: http, endpoint https://h.example, headers Authorization",
		"(name withheld): stdio, command npx, 0 arguments, 1 name withheld, 1 other member",
		"wrong: not a server entry",
		"(name withheld): not a server entry",
	}
	var lines []string
	for _, s := range file(t, inv, clients.ProjectMCPJSON).Servers {
		lines = append(lines, s.String())
	}
	if !slices.Equal(lines, want) {
		t.Errorf("listed\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
	if got := file(t, inv, clients.DesktopAppJSON); got.Refusal != "not-json" {
		t.Errorf("the second file is refused as %q", got.Refusal)
	}
	if strings.Contains(raw+strings.Join(lines, ""), "MARKER") {
		t.Errorf("a credential is repeated:\n%s", raw)
	}
}

func TestWhoMayReadAFileIsListed(t *testing.T) {
	project, _ := dirs(t)
	path := at(t, project, clients.ProjectMCPJSON)
	write(t, path, "{}")
	for _, mode := range []fs.FileMode{0o600, 0o644, 0o666} {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
		got := file(t, discover(t, "", project), clients.ProjectMCPJSON)
		if want := fmt.Sprintf("%#o", mode); got.Mode != want || got.Owner != "self" {
			t.Errorf("mode %q owned by %q, want %s and this account", got.Mode, got.Owner, want)
		}
	}
}

func TestTheGapsAreStated(t *testing.T) {
	project, home := dirs(t)
	set := func(name string) (string, bool) { return "", name != "" }
	for name, c := range map[string]struct {
		o    inventory.Options
		want string
	}{
		"both roots":        {inventory.Options{Projects: []string{project}, Home: home, LookupEnv: notMoved, System: "linux"}, ""},
		"no home":           {inventory.Options{Projects: []string{project}, LookupEnv: set, System: "linux"}, "no-home "},
		"no project":        {inventory.Options{Home: home, LookupEnv: notMoved, System: "linux"}, "no-project "},
		"moved":             {inventory.Options{Projects: []string{project}, Home: home, LookupEnv: set, System: "linux"}, "maybe-moved home-state-json"},
		"environment unset": {inventory.Options{Projects: []string{project}, Home: home, System: "darwin"}, "maybe-moved home-state-json"},
		"no path":           {inventory.Options{Projects: []string{project}, Home: home, LookupEnv: notMoved, System: "windows"}, "no-path-on-this-system desktop-app-json"},
	} {
		inv, err := inventory.Discover(c.o)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"other-clients ", "servers-elsewhere "}
		if c.want != "" {
			want = append(want, c.want)
		}
		var got []string
		for _, g := range inv.Gaps {
			got = append(got, string(g.Code)+" "+string(g.FileKind))
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: gaps %q, want %q", name, got, want)
		}
		readsBack(t, inv)
	}
}

func TestDiscoverRefusesARootItCannotLookIn(t *testing.T) {
	project, home := dirs(t)
	plain := filepath.Join(project, "plain")
	write(t, plain, "{}")
	var sixteen []string
	for i := range 16 {
		d := filepath.Join(project, fmt.Sprint(i))
		directory(t, d)
		sixteen = append(sixteen, d)
	}
	for name, c := range map[string]struct {
		o    inventory.Options
		want error
	}{
		"nowhere":               {inventory.Options{}, inventory.ErrNoRoot},
		"a missing project":     {inventory.Options{Projects: []string{project + "/none"}}, inventory.ErrRoot},
		"a missing home":        {inventory.Options{Home: home + "/none"}, inventory.ErrRoot},
		"a home that is a file": {inventory.Options{Home: plain}, inventory.ErrRoot},
		"a file":                {inventory.Options{Projects: []string{plain}}, inventory.ErrRoot},
		"an empty project":      {inventory.Options{Projects: []string{""}, Home: home}, inventory.ErrRoot},
		"sixteen projects":      {inventory.Options{Projects: sixteen, Home: home, System: system}, nil},
		"seventeen projects":    {inventory.Options{Projects: append(sixteen[:16:16], project), Home: home}, inventory.ErrTooManyProjects},
	} {
		inv, err := inventory.Discover(c.o)
		if !errors.Is(err, c.want) || (err != nil && inv.Kind != "") {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if c.want == nil && len(inv.Files) != 35 {
			t.Errorf("%s: %d files", name, len(inv.Files))
		}
	}
}
