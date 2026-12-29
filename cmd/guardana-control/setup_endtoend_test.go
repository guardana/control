//go:build unix

package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// TestSetupEndToEnd takes one project from its first inventory to the file it
// began with. Each command that inspects, each dry run and each second act
// leaves every name under the rig as it was.
func TestSetupEndToEnd(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	before := r.tree(t)

	out, _ := setupRun(t, exitOK, r.discoverArgs()...)
	says(t, out, "file: "+string(clients.ProjectMCPJSON)+" (", r.client+": read, mode 0600, owner self\n",
		"  server files: stdio, command npx, 1 argument, variables API_KEY (project)\n",
		"  server other: http, endpoint https://o.example, headers X-Key (project)\n", r.homeState+": absent\n")
	document, _ := setupRun(t, exitOK, r.discoverArgs("--format", "json")...)
	inv, err := inventory.Read([]byte(document))
	if err != nil || inv.Home != r.home || !reflect.DeepEqual(inv.Projects, []string{r.project}) {
		t.Errorf("the inventory reads as %+v with %v", inv, err)
	}

	out, _ = setupRun(t, exitOK, r.planArgs()...)
	says(t, out, "applicable: true\n", "shadow: none\n", "old entry: files: stdio, command npx, 1 argument, variables API_KEY\n",
		"new entry: files: http, url http://127.0.0.1:8080/mcp\n", "mode ENFORCE", "principal me, agent my-client",
		"variable not passed by the plane: API_KEY\n", "note: file-usually-committed: The file is usually committed",
		"note: any-local-process: ", "gap: servers-elsewhere: ")
	r.untouched(t, before, "discover or plan")
	r.planned(t)

	before = r.tree(t)
	out, _ = setupRun(t, exitOK, r.applyArgs("--dry-run")...)
	says(t, out, "would-apply: "+r.client+"\n", "nothing was written, and whether the file can be exchanged was not tried\n", "backup would be: "+r.state)
	r.untouched(t, before, "the dry run of apply")

	start := time.Now()
	out, _ = setupRun(t, exitOK, r.applyArgs()...)
	says(t, out, "applied: "+r.client+"\n", "backup: "+r.state)
	if got, want := setupRead(t, r.client), strings.Replace(setupFile, setupEntry, setupRouted, 1); got != want {
		t.Errorf("the file is\n%s\nwant\n%s", got, want)
	}
	r.oneBackup(t, start)

	before = r.tree(t)
	out, _ = setupRun(t, exitOK, r.applyArgs()...)
	says(t, out, "already-applied: "+r.client+", and nothing was written\n", "backup: "+r.state)
	r.untouched(t, before, "the second apply")

	r.verified(t)

	before = r.tree(t)
	out, _ = setupRun(t, exitOK, r.undoArgs("--dry-run")...)
	says(t, out, "would-undo: "+r.client+"\n", "nothing was written, and whether the file can be exchanged was not tried\n")
	r.untouched(t, before, "the dry run of undo")
	out, _ = setupRun(t, exitOK, r.undoArgs()...)
	says(t, out, "undone: "+r.client+"\n", "backup: "+r.state)
	if got := setupRead(t, r.client); got != setupFile {
		t.Errorf("undo left\n%s\nwant\n%s", got, setupFile)
	}
	before = r.tree(t)
	out, _ = setupRun(t, exitOK, r.undoArgs()...)
	says(t, out, "nothing-to-undo: "+r.client+", and nothing was written\n")
	r.untouched(t, before, "the second undo")
}

// oneBackup fails unless the state directory holds one owner-only backup of
// the original file, made since start.
func (r setupRig) oneBackup(t *testing.T, start time.Time) {
	t.Helper()
	path := r.backup(t)
	info, err := os.Lstat(path)
	if err != nil || info.Mode() != 0o600 {
		t.Errorf("the backup is %v, %v; want mode 0600", info, err)
	}
	b, err := change.ReadBackup([]byte(setupRead(t, path)))
	if err != nil || string(b.File) != setupFile || b.CreatedAt.Before(start) || b.CreatedAt.After(time.Now()) {
		t.Errorf("the backup was made at %v and holds %q, %v", b.CreatedAt, b.File, err)
	}
}

// verified holds setup verify to what each export and the client's file show.
// Its last export shows both calls.
func (r setupRig) verified(t *testing.T) {
	t.Helper()
	notShown := func(why string, calls ...setupCall) {
		t.Helper()
		r.calls(t, calls...)
		out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
		says(t, out, "result: not-shown\n")
		if want := ": setup verify: not-shown: " + why + "\n"; !strings.HasSuffix(stderr, want) {
			t.Errorf("verify said %q, want %q", stderr, want)
		}
	}
	notShown("no-allowed-call, no-refused-or-held-call")
	notShown("no-refused-or-held-call", setupAllowed)
	notShown("no-allowed-call", setupRefused)
	notShown("no-allowed-call", setupHeld)

	for _, second := range []setupCall{setupHeld, setupRefused} {
		r.calls(t, setupAllowed, second)
		before := r.tree(t)
		out, _ := setupRun(t, exitOK, r.verifyArgs()...)
		says(t, out, "result: shown\n", "file: as-applied\n", "call r1: ran, tool read_file, effect READ, mode ENFORCE\n",
			"  shows: allowed\n", "call "+second.request+": ", "  shows: refused-or-held\n", "rules [rule-of-r1]", "Evidence cannot show which program made a call")
		document, _ := setupRun(t, exitOK, r.verifyArgs("--format", "json")...)
		if got, err := verify.Read([]byte(document)); err != nil || got.Result != verify.Shown || len(got.Chains) != 2 {
			t.Errorf("the report reads as %+v with %v", got, err)
		}
		r.untouched(t, before, "verify")
	}

	routed := setupRead(t, r.client)
	setupWrite(t, r.client, routed+" ")
	out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
	says(t, out, "result: not-shown\n", "file: changed\n")
	says(t, stderr, "not-shown: file-changed\n")
	setupRun(t, exitFail, r.undoArgs()...)
	if got := setupRead(t, r.client); got != routed+" " {
		t.Errorf("a refused undo left %q", got)
	}
	setupWrite(t, r.client, routed)
}
