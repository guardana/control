//go:build unix

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// TestASetupUsageErrorExitsTwo: each command refuses a flag it does not have,
// one it needs and was not given, one given twice and an argument, before it
// reads a file.
func TestASetupUsageErrorExitsTwo(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	without := func(args []string, flag string) []string {
		for i, a := range args {
			if a == flag {
				return append(append([]string{}, args[:i]...), args[i+2:]...)
			}
		}
		t.Fatalf("%q does not hold %s", args, flag)
		return nil
	}
	cases := map[string][]string{
		"discover with no root": {"setup", "discover", "--format", "json"},
		"a client nobody knows": append(without(r.planArgs(), "--client"), "--client", "none"),
	}
	for _, c := range []struct {
		name  string
		args  []string
		needs []string
	}{
		{"discover", r.discoverArgs(), nil},
		{"plan", r.planArgs(), []string{"--client", "--project", "--server", "--plane"}},
		{"apply", r.applyArgs(), []string{"--plan", "--state"}},
		{"undo", r.undoArgs(), []string{"--plan", "--state"}},
		{"verify", r.verifyArgs(), []string{"--plan", "--state", "--evidence"}},
	} {
		cases[c.name+" with an unknown flag"] = append(c.args[:len(c.args):len(c.args)], "--force")
		cases[c.name+" with an argument"] = append(c.args[:len(c.args):len(c.args)], "more")
		for _, flag := range c.needs {
			cases[c.name+" without "+flag] = without(c.args, flag)
			cases[c.name+" with two "+flag] = append(c.args[:len(c.args):len(c.args)], flag, "x")
		}
		if c.name != "apply" && c.name != "undo" {
			cases[c.name+" in another format"] = append(c.args[:len(c.args):len(c.args)], "--format", "yaml")
		}
	}
	before := r.tree(t)
	for name, args := range cases {
		if stdout, stderr := setupRun(t, exitUsage, args...); stdout != "" || strings.Count(stderr, "\n") != 1 {
			t.Errorf("%s: printed %q and %q, want one line on standard error", name, stdout, stderr)
		}
	}
	r.untouched(t, before, "a usage error")
	_, stderr := setupRun(t, exitUsage, cases["a client nobody knows"]...)
	for _, f := range clients.Files() {
		says(t, stderr, string(f.Kind)+" ("+f.Client+")")
	}
}

// setupAsksForARun is what is said of a plane whose configuration sets runs.dir.
const setupAsksForARun = "the plane's runs.dir is set, so it takes a call only with a run's token, and the entry setup writes holds none: " +
	"the plane would refuse every request of the client; such a plane is reached not through setup but by a program that opens a run (" +
	brand.CLI + " runs open) and presents its token; setup undo takes back an entry applied before runs.dir was set\n"

// TestSetupPlanRefusals: what is refused with no plan printed, and why.
func TestSetupPlanRefusals(t *testing.T) {
	tokens := setupSwap(t, setupPlaneYAML, "  principal:\n", setupTokenFile+"  principal:\n")
	other := setupSwap(t, setupPlaneYAML, "command: /usr/local/bin/npx", "command: /usr/local/bin/npm")
	runs := setupSwap(t, setupPlaneYAML, "approvals:\n", setupRunsDir+"approvals:\n")
	t.Setenv("PLANE_TOKEN", setupMarker)
	t.Setenv("plane_token", setupMarker)
	for name, c := range map[string]struct {
		plane string
		lay   func(*testing.T, setupRig)
		more  []string
		want  string
	}{
		"a token is asked for and none is named": {tokens, nil, nil, "the plane asks for a token, and no variable that holds it is named; --token-env names it"},
		"a token is named and none is asked for": {setupPlaneYAML, nil, []string{"--token-env", "PLANE_TOKEN"}, "a variable for a token is named, and the plane asks for none"},
		"a token in place of a name":             {tokens, nil, []string{"--token-env", "Bearer " + setupMarker}, "--token-env names no variable that is set here"},
		"a variable no shell gives a name":       {tokens, nil, []string{"--token-env", "plane_token"}, "the variable's name is not upper-case letters, digits and underscores"},
		"a run's token is asked for":             {runs, nil, nil, setupAsksForARun},
		"another command": {other, nil, nil, "they differ in command; the entry is files: stdio, command npx, 1 argument, variables API_KEY; " +
			"the upstream is files: stdio, command npm, 1 argument; --same-server says that the two are one server"},
		"no file": {setupPlaneYAML, func(t *testing.T, r setupRig) {
			if err := os.Rename(r.client, r.client+".away"); err != nil {
				t.Fatal(err)
			}
		}, nil, "the file is absent"},
		"a link for a file": {setupPlaneYAML, func(t *testing.T, r setupRig) { setupLink(t, r.client) }, nil, "the file is refused symbolic-link"},
		"a server the file has not": {setupPlaneYAML, func(t *testing.T, r setupRig) {
			setupWrite(t, r.client, setupSwap(t, setupFile, `"files"`, `"Files"`))
		}, nil, "the file holds no server by that name"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, c.plane)
			if c.lay != nil {
				c.lay(t, r)
			}
			for _, format := range []string{setupText, setupJSON} {
				stdout, stderr := setupRun(t, exitFail, r.planArgs(append(c.more, "--format", format)...)...)
				if stdout != "" || !strings.Contains(stderr, c.want) {
					t.Errorf("printed %q and %q, want nothing and %q", stdout, stderr, c.want)
				}
			}
		})
	}
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	for _, f := range clients.Files() {
		if f.Kind == clients.ProjectMCPJSON {
			continue
		}
		args := r.planArgs()
		args[3] = string(f.Kind)
		if stdout, stderr := setupRun(t, exitFail, args...); stdout != "" || !strings.Contains(stderr, "no plan changes the file "+string(f.Kind)) {
			t.Errorf("%s: printed %q and %q", f.Kind, stdout, stderr)
		}
	}
}

// setupLink puts a link to the file in the file's place.
func setupLink(t *testing.T, path string) {
	t.Helper()
	if err := os.Rename(path, path+".target"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path+".target", path); err != nil {
		t.Fatal(err)
	}
}

// TestSetupTakesTheOperatorsWord: the same plans with the flag that answers
// the refusal.
func TestSetupTakesTheOperatorsWord(t *testing.T) {
	t.Setenv("PLANE_TOKEN", setupMarker)
	r := newSetupRig(t, setupFile, setupSwap(t, setupPlaneYAML, "  principal:\n", setupTokenFile+"  principal:\n"))
	out, _ := setupRun(t, exitOK, r.planArgs("--token-env", "PLANE_TOKEN")...)
	says(t, out, "  header Authorization: Bearer ${PLANE_TOKEN}\n", "authenticator token_file")
	r.applied(t, "--token-env", "PLANE_TOKEN")
	says(t, setupRead(t, r.client), `"files" : {"type":"http","url":"http://127.0.0.1:8080/mcp","headers":{"Authorization":"Bearer ${PLANE_TOKEN}"}},`)

	r = newSetupRig(t, setupFile, setupSwap(t, setupPlaneYAML, "command: /usr/local/bin/npx", "command: /usr/local/bin/npm"))
	out, _ = setupRun(t, exitOK, r.planArgs("--same-server")...)
	says(t, out, "old entry: files: stdio, command npx, 1 argument", "  upstream files: stdio, command npm, 1 argument\n",
		"differs from the upstream in: command\n", "note: another-server-accepted: ")
}

// TestAPlanNobodyCanApplyIsPrintedAndRefused: the plan says why, the command
// exits as a refusal does, and setup apply refuses what it printed.
func TestAPlanNobodyCanApplyIsPrintedAndRefused(t *testing.T) {
	home, _ := clients.Find(clients.HomeStateJSON)
	for name, c := range map[string]struct {
		lay         func(*testing.T, setupRig)
		noHome      bool
		state, code string
	}{
		"no home is given": {func(*testing.T, setupRig) {}, true, "unknown", "home-file-not-looked-for"},
		"the home file is moved": {func(t *testing.T, _ setupRig) { t.Setenv(home.MovedBy, "") }, false,
			"unknown", "home-file-maybe-moved"},
		"the home file is torn": {func(t *testing.T, r setupRig) { setupWrite(t, r.homeState, "{") }, false,
			"unknown", "home-file-refused"},
		"the project is spelled another way": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.homeState, `{"projects":{"`+r.project+`/":{}}}`)
		}, false, "unknown", "project-spelled-another-way"},
		"the client reads another first": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.homeState, `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"x"}}}}}`)
		}, false, "shadowed", "local-server"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML)
			c.lay(t, r)
			args := r.planArgs()
			if c.noHome {
				args = args[:len(args)-2]
			}
			out, stderr := setupRun(t, exitFail, args...)
			says(t, out, "applicable: false\n", "shadow: "+c.state+"\n", "  "+c.code+": ")
			says(t, stderr, "the plan cannot be applied: the shadow is "+c.state+": "+c.code)
			if strings.Contains(out, "  "+c.code+": \n") {
				t.Errorf("no sentence for %s", c.code)
			}
			document, _ := setupRun(t, exitFail, append(args, "--format", "json")...)
			if p, err := change.Read([]byte(document)); err != nil || p.Applicable || string(p.Shadow.State) != c.state {
				t.Errorf("the plan reads as %+v with %v", p.Shadow, err)
			}
			setupWrite(t, r.plan, document)
			r.refused(t, "the plan is not applicable: "+c.code, r.applyArgs(), r.applyArgs("--dry-run"))
		})
	}
}

// TestSetupPlanLooksForTheAdministratorsFile under a root of the test's own,
// at the client's own path.
func TestSetupPlanLooksForTheAdministratorsFile(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	asked := managedRoot
	t.Cleanup(func() { managedRoot = asked })
	managedRoot = filepath.Join(r.base, "system")
	out, _ := setupRun(t, exitOK, r.planArgs()...)
	says(t, out, "administrator's file: absent\n", "applicable: true\n")

	table, _ := clients.Find(clients.ProjectMCPJSON)
	at := filepath.Join(managedRoot, table.ManagedPaths(runtime.GOOS)[0])
	setupWrite(t, at, setupMarker)
	refused := func(answer, reason string) {
		t.Helper()
		out, stderr := setupRun(t, exitFail, r.planArgs()...)
		says(t, out, "administrator's file: "+answer+"\n", "applicable: false\n", "shadow: unknown\n  "+reason+": ")
		says(t, stderr, "the plan cannot be applied: the shadow is unknown: "+reason+"\n")
	}
	refused("present", "managed-file")
	if os.Geteuid() == 0 {
		return
	}
	setupChmod(t, filepath.Dir(at), 0)
	t.Cleanup(func() { setupChmod(t, filepath.Dir(at), 0o700) })
	refused("not-looked-for", "managed-file-not-looked-for")
}

// refused runs commands that have to exit 1 for the reason and write nothing.
func (r setupRig) refused(t *testing.T, want string, commands ...[]string) {
	t.Helper()
	before := r.tree(t)
	for _, args := range commands {
		if stdout, stderr := setupRun(t, exitFail, args...); stdout != "" || !strings.Contains(stderr, want) {
			t.Errorf("%q printed %q and %q, want nothing and %q", args, stdout, stderr, want)
		}
	}
	r.untouched(t, before, "a refusal")
}

// TestSetupActsOnTheOperatorsPlanAlone: a plan another account could have
// written, one that is another document, and a directory a backup must not go
// to are refused by both acts, dry or not.
func TestSetupActsOnTheOperatorsPlanAlone(t *testing.T) {
	for name, c := range map[string]struct {
		lay  func(*testing.T, *setupRig)
		want string
	}{
		"the plan is another account's": {func(t *testing.T, r *setupRig) { r.plan = anotherAccountsFile(t, r.base) },
			"the plan's file is not one to act on: files: owned by another account"},
		"the plan is a link": {func(t *testing.T, r *setupRig) { setupLink(t, r.plan) },
			"the plan's file is not one to act on: files: a symbolic link stands at the name"},
		"group may write the plan":  {func(t *testing.T, r *setupRig) { setupChmod(t, r.plan, 0o620) }, "the plan's file is not one to act on: files: the mode"},
		"others may write the plan": {func(t *testing.T, r *setupRig) { setupChmod(t, r.plan, 0o602) }, "the plan's file is not one to act on: files: the mode"},
		"the plan is an inventory": {func(t *testing.T, r *setupRig) {
			document, _ := setupRun(t, exitOK, r.discoverArgs("--format", "json")...)
			setupWrite(t, r.plan, document)
		}, "another kind of document than mcp-setup-plan/v1alpha1: it is mcp-setup-inventory/v1alpha1"},
		"the plan is of a later version": {func(t *testing.T, r *setupRig) {
			setupWrite(t, r.plan, setupSwap(t, setupRead(t, r.plan), "mcp-setup-plan/v1alpha1", "mcp-setup-plan/v1alpha2"))
		}, "another kind of document than mcp-setup-plan/v1alpha1: it is mcp-setup-plan/v1alpha2"},
		"the plan is its text": {func(t *testing.T, r *setupRig) { setupWrite(t, r.plan, "applicable: true\n") }, "malformed plan"},
		"the state is in the project": {func(t *testing.T, r *setupRig) {
			r.state = filepath.Join(r.project, "deep", "state")
			if err := os.MkdirAll(r.state, 0o700); err != nil {
				t.Fatal(err)
			}
		}, "the directory for backups is in the project"},
		"group may list the state": {func(t *testing.T, r *setupRig) { setupChmod(t, r.state, 0o750) }, "not a directory backups are kept in: files: the mode"},
		"the state is not there":   {func(_ *testing.T, r *setupRig) { r.state += ".none" }, "not a directory backups are kept in: "},
	} {
		t.Run(name, func(t *testing.T) {
			planned := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
			c.lay(t, &planned)
			planned.refused(t, c.want, planned.applyArgs(), planned.applyArgs("--dry-run"))
			applied := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			c.lay(t, &applied)
			applied.refused(t, c.want, applied.undoArgs(), applied.undoArgs("--dry-run"), applied.verifyArgs())
		})
	}
}

func setupChmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// anotherAccountsFile is a file this account may read and does not own: one
// of the system's, and for root, who owns those, one given away.
func anotherAccountsFile(t *testing.T, dir string) string {
	t.Helper()
	if os.Geteuid() != 0 {
		return "/etc/hosts"
	}
	path := filepath.Join(dir, "given-away.json")
	setupWrite(t, path, "{}")
	if err := os.Chown(path, 1, -1); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSetupApplyRefusesWhatChangedSinceThePlan: the file, the plane or what
// the client reads first.
func TestSetupApplyRefusesWhatChangedSinceThePlan(t *testing.T) {
	home, _ := clients.Find(clients.HomeStateJSON)
	for name, c := range map[string]struct {
		change func(*testing.T, setupRig)
		want   string
	}{
		"one byte of the file":  {func(t *testing.T, r setupRig) { setupWrite(t, r.client, setupFile+" ") }, "the file is not the one the plan was made from"},
		"one byte of the plane": {func(t *testing.T, r setupRig) { setupWrite(t, r.config, setupPlaneYAML+"\n") }, "what the plan was made from is no longer so: the plane's configuration"},
		"a plane that asks for a run's token": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, "approvals:\n", setupRunsDir+"approvals:\n"))
		}, "what the plan was made from is no longer so: change: " + setupAsksForARun},
		"a server the client reads first": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.homeState, `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"x"}}}}}`)
		}, "what the client reads first: local-server"},
		"where the client's home file is": {func(t *testing.T, _ setupRig) { t.Setenv(home.MovedBy, "/elsewhere") },
			"what the client reads first: home-file-maybe-moved"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
			c.change(t, r)
			r.refused(t, c.want, r.applyArgs(), r.applyArgs("--dry-run"))
		})
	}
}

// TestSetupUndoNeedsItsBackup, and a second apply without one says that the
// plan cannot be undone.
func TestSetupUndoNeedsItsBackup(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	if err := os.Rename(r.backup(t), filepath.Join(r.base, "backup.away")); err != nil {
		t.Fatal(err)
	}
	r.refused(t, "the directory holds no backup of this plan", r.undoArgs(), r.undoArgs("--dry-run"), r.verifyArgs())
	out, _ := setupRun(t, exitOK, r.applyArgs()...)
	says(t, out, "already-applied: ", "this plan cannot be undone: change: the directory holds no backup of this plan\n")
}

// TestSetupVerifyNeedsWhatApplyNeeded: a client that no longer reads the
// changed entry, or a plane that is not the plan's, shows nothing, whatever the calls.
func TestSetupVerifyNeedsWhatApplyNeeded(t *testing.T) {
	home, _ := clients.Find(clients.HomeStateJSON)
	for name, c := range map[string]struct {
		change func(*testing.T, setupRig)
		want   string
	}{
		"shadowed": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.homeState, `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"x"}}}}}`)
		}, "shadowed"},
		"unknown": {func(t *testing.T, _ setupRig) { t.Setenv(home.MovedBy, "/elsewhere") }, "shadow-unknown"},
		"moved": {func(t *testing.T, r setupRig) {
			setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, "127.0.0.1:8080", "127.0.0.1:8081"))
		}, "plane-config-changed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			setupRun(t, exitOK, r.verifyArgs()...)
			c.change(t, r)
			for _, format := range []string{setupText, setupJSON} {
				out, stderr := setupRun(t, exitFail, r.verifyArgs("--format", format)...)
				says(t, out, "not-shown", c.want)
				says(t, stderr, "setup verify: not-shown: "+c.want+"\n")
			}
		})
	}
}

// TestSetupVerifyRefusesAPlaneThatAsksForARunsToken, whatever the calls, and
// undo takes the entry back as the refusal says.
func TestSetupVerifyRefusesAPlaneThatAsksForARunsToken(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	setupRun(t, exitOK, r.verifyArgs()...)
	setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, "approvals:\n", setupRunsDir+"approvals:\n"))
	r.refused(t, "setup verify: change: "+setupAsksForARun, r.verifyArgs(), r.verifyArgs("--format", "json"))
	setupRun(t, exitOK, r.undoArgs()...)
	if got := setupRead(t, r.client); got != setupFile {
		t.Errorf("undo left %q", got)
	}
}

// TestSetupVerifyTakesOnlyTheOperatorsExport: whoever writes the export says
// what the plane did.
func TestSetupVerifyTakesOnlyTheOperatorsExport(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	setupChmod(t, r.export, 0o620)
	r.refused(t, "--evidence ", r.verifyArgs())
	setupChmod(t, r.export, 0o600)
	setupWrite(t, r.export, "")
	r.refused(t, "not an evidence export", r.verifyArgs())
}
