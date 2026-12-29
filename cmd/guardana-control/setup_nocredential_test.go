//go:build unix

package main

import (
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/clients"
)

// setupHomeFile is a client's home file with a server for every project and
// one for the rig's project alone, each with credentials.
const setupHomeFile = `{"account":"` + setupMarker + `","mcpServers":{"everywhere":{"command":"run --key ` + setupMarker + ` now"}},` +
	`"projects":{"@":{"mcpServers":{"here":{"command":"/usr/local/bin/npx","args":["` + setupMarker + `"],"env":{"K=` + setupMarker + `":"x"}}}},"/` + setupMarker + `":{}}}`

// setupServers are entries that hold credentials wherever an entry can, each
// with the upstream it is planned against and the flags that takes.
var setupServers = map[string]struct {
	entry, upstream string
	flags           []string
}{
	"arguments and a value": {setupEntry, setupStdioUpstream, nil},
	"a command with spaces": {`{"command":"npx --key ` + setupMarker + `","args":["` + setupMarker + `"]}`,
		setupStdioUpstream, []string{"--same-server"}},
	"a URL and a header": {`{"type":"http","url":"https://u:` + setupMarker + `@h.example/` + setupMarker + `?k=` + setupMarker +
		`","headers":{"Authorization":"Bearer ` + setupMarker + `","X=` + setupMarker + `":"x"}}`,
		setupHTTPUpstream, []string{"--same-server"}},
	"a URL the upstream has": {`{"type":"http","url":"https://u:` + setupMarker + `@h.example/` + setupMarker + `?k=` + setupMarker + `"}`,
		"    endpoint: https://u:" + setupMarker + "@h.example/" + setupMarker + "?k=" + setupMarker + "\n", nil},
}

// setupCommand is one command line and what the tests call it.
type setupCommand struct {
	name string
	args []string
}

// everyCommand is each setup command in each format, dry and not, undo last.
func (r setupRig) everyCommand(flags ...string) []setupCommand {
	return []setupCommand{
		{"discover", r.discoverArgs()}, {"discover json", r.discoverArgs("--format", "json")},
		{"plan", r.planArgs(flags...)}, {"plan json", r.planArgs(append([]string{"--format", "json"}, flags...)...)},
		{"apply dry", r.applyArgs("--dry-run")}, {"apply", r.applyArgs()},
		{"verify", r.verifyArgs()}, {"verify json", r.verifyArgs("--format", "json")},
		{"undo dry", r.undoArgs("--dry-run")}, {"undo", r.undoArgs()},
	}
}

// TestSetupPrintsNoCredential: no output of a setup command repeats an
// argument, a value, or a URL's user, path or query, whatever the entry that
// holds it and whatever refuses it.
func TestSetupPrintsNoCredential(t *testing.T) {
	for name, s := range setupServers {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupSwap(t, setupFile, setupEntry, s.entry), setupSwap(t, setupPlaneYAML, setupStdioUpstream, s.upstream))
			r.hold(t)
			if s.flags != nil {
				_, stderr := setupRun(t, exitFail, r.planArgs()...)
				says(t, stderr, "the entry is files: ", "the upstream is files: ", "--same-server")
			}
			r.applied(t, s.flags...)
			for _, c := range r.everyCommand(s.flags...) {
				exit := exitOK
				if strings.HasPrefix(c.name, "plan") {
					exit = exitFail
				}
				setupRun(t, exit, c.args...)
			}
			setupRun(t, exitOK, r.planArgs(s.flags...)...)
		})
	}
}

// hold puts credentials in every other file a client's servers may be in.
func (r setupRig) hold(t *testing.T) {
	t.Helper()
	for _, f := range clients.Files() {
		switch root := map[clients.Root]string{clients.RootHome: r.home, clients.RootProject: r.project}[f.Root]; f.Kind {
		case clients.ProjectMCPJSON:
		case clients.HomeStateJSON:
			setupWrite(t, r.homeState, setupSwap(t, setupHomeFile, "@", r.project))
		default:
			setupWrite(t, setupPath(t, root, f.Kind), setupFile)
		}
	}
}

// TestASetupRefusalPrintsNoCredential spoils one file at a time, with a
// credential in what is wrong with it, and names the commands that then refuse
// and a part of what each says. Every command is run, and none may repeat it.
func TestASetupRefusalPrintsNoCredential(t *testing.T) {
	file := func(body string) func(*testing.T, setupRig) {
		return func(t *testing.T, r setupRig) { setupWrite(t, r.client, body) }
	}
	entry := func(body string) func(*testing.T, setupRig) {
		return file(`{"mcpServers":{"files":` + body + `}}`)
	}
	appended := func(path func(setupRig) string) func(*testing.T, setupRig) {
		return func(t *testing.T, r setupRig) {
			setupWrite(t, path(r), setupRead(t, path(r))+`{"`+setupMarker+`":1}`)
		}
	}
	type refusals map[string]string
	for name, c := range map[string]struct {
		spoil func(*testing.T, setupRig)
		want  refusals
	}{
		"text that is cut off": {file(`{"mcpServers":{"files":{"args":["` + setupMarker + `"`),
			refusals{"discover": "could not be read", "plan": "the file is refused not-json", "apply": "not the one the plan was made from",
				"undo": "changed since", "verify": "file-changed"}},
		"a comment":                {file("{ // " + setupMarker + "\n}"), refusals{"discover": "could not be read", "plan": "refused comment"}},
		"text after the document":  {file(`{} ` + setupMarker), refusals{"discover": "could not be read", "plan": "refused text-after-the-document"}},
		"servers in a list":        {file(`{"mcpServers":["` + setupMarker + `"]}`), refusals{"plan": "refused servers-not-an-object"}},
		"a name given twice":       {entry(`{"` + setupMarker + `":1,"` + setupMarker + `":2}`), refusals{"plan": "refused member-named-twice"}},
		"an argument that is none": {entry(`{"command":"/usr/local/bin/npx","args":["` + setupMarker + `",7]}`), refusals{"plan": "an argument is not a string"}},
		"values that are text":     {entry(`{"command":"/usr/local/bin/npx","env":"` + setupMarker + `"}`), refusals{"plan": "its env is not of the kind it takes"}},
		"a member that is lost":    {entry(`{"command":"/usr/local/bin/npx","oauth":{"secret":"` + setupMarker + `"}}`), refusals{"plan": "has a member that is none of"}},
		"an entry for the plane": {entry(`{"type":"http","url":"http://127.0.0.1:8080/` + setupMarker + `"}`),
			refusals{"plan": "reaches this plane already", "apply": "not the one the plan was made from"}},
		"a home file that is cut off": {func(t *testing.T, r setupRig) { setupWrite(t, r.homeState, `{"`+setupMarker) },
			refusals{"discover": "could not be read", "verify": "shadow-unknown"}},
		"a plan with more in it": {appended(func(r setupRig) string { return r.plan }),
			refusals{"apply": "malformed plan", "undo": "malformed plan", "verify": "malformed plan"}},
		"a backup with more in it": {appended(func(r setupRig) string { return r.backup(t) }),
			refusals{"undo": "malformed backup", "verify": "malformed backup"}},
		"an export with more in it": {appended(func(r setupRig) string { return r.export }), refusals{"verify": "not an evidence export"}},
		"a plane that is none": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, setupStdioUpstream, "    endpoint: ftp://u:"+setupMarker+"@h.example\n"))
		}, refusals{"plan": "not a plane's configuration", "verify": "not a plane's configuration"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			c.spoil(t, r)
			for _, command := range r.everyCommand() {
				code, stdout, stderr := invoke(t, command.args...)
				refuseSetupMarker(t, command.args, stdout, stderr)
				if want, refused := c.want[command.name]; refused {
					if code != exitFail {
						t.Errorf("%s exited %d, want %d:\n%s%s", command.name, code, exitFail, stdout, stderr)
					}
					says(t, stderr, want)
				}
			}
		})
	}
}
