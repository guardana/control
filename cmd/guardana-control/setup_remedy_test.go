//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/mcpsetup/change"
)

// The steps a sentence of setup names, as it spells them.
const (
	setupByHand = "by hand, a regular file that holds the server's entry as the backup holds it"
	setupAnew   = "plan again, apply the new plan, make the calls again, export the evidence again, and verify with the new plan."
)

// namedBackup is the server's old entry as the backup an output names holds it.
func (r setupRig) namedBackup(t *testing.T, out string) string {
	t.Helper()
	path := r.backup(t)
	says(t, out, path)
	says(t, out, "file_base64")
	b, err := change.ReadBackup([]byte(setupRead(t, path)))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, found := strings.Cut(string(b.File), `"files" : `)
	entry, _, ended := strings.Cut(rest, ",\n")
	if !found || !ended {
		t.Fatalf("the backup holds no entry in %q", b.File)
	}
	return entry
}

// anew plans again, applies the new plan, makes the calls and verifies.
func (r setupRig) anew(t *testing.T) {
	t.Helper()
	r.plan = filepath.Join(r.base, "second-plan.json")
	r.planned(t)
	setupRun(t, exitOK, r.applyArgs()...)
	r.calls(t, setupAllowed, setupRefused)
	out, _ := setupRun(t, exitOK, r.verifyArgs()...)
	says(t, out, "result: shown\n")
}

const setupOnlyFiles = `{"mcpServers":{"files":@}}`

// setupChanges are the ways a client's file is no longer as a plan leaves it.
// Each lays one out, and says which file to put in its place by hand, given
// the server's old entry.
var setupChanges = map[string]struct {
	lay  func(*testing.T, setupRig)
	hand func(t *testing.T, r setupRig, entry string) string
	undo string
}{
	"a server beside the entry": {
		func(t *testing.T, r setupRig) {
			setupWrite(t, r.client, setupSwap(t, setupRead(t, r.client), `"other":`, `"added": {"command":"/bin/x"}, "other":`))
		}, func(t *testing.T, r setupRig, entry string) string {
			return setupSwap(t, setupRead(t, r.client), setupRouted, entry)
		}, "changed since"},
	"the entry itself": {
		func(t *testing.T, r setupRig) {
			setupWrite(t, r.client, setupSwap(t, setupRead(t, r.client), setupRouted, `{"command":"/bin/x"}`))
		}, func(t *testing.T, r setupRig, entry string) string {
			return setupSwap(t, setupRead(t, r.client), `{"command":"/bin/x"}`, entry)
		}, "changed since"},
	"text that is cut off": {
		func(t *testing.T, r setupRig) { setupWrite(t, r.client, `{"mcpServers":{`) },
		func(_ *testing.T, _ setupRig, entry string) string {
			return strings.Replace(setupOnlyFiles, "@", entry, 1)
		}, "changed since"},
	"no file": {
		func(t *testing.T, r setupRig) {
			if err := os.Remove(r.client); err != nil {
				t.Fatal(err)
			}
		}, func(_ *testing.T, _ setupRig, entry string) string {
			return strings.Replace(setupOnlyFiles, "@", entry, 1)
		}, "changed since"},
	"a link": {
		func(t *testing.T, r setupRig) { setupLink(t, r.client) },
		func(t *testing.T, r setupRig, entry string) string {
			return setupSwap(t, setupRead(t, r.client), setupRouted, entry)
		}, "not one that is changed"},
	"the file from before the plan": {
		func(t *testing.T, r setupRig) { setupRun(t, exitOK, r.undoArgs()...) },
		func(t *testing.T, r setupRig, entry string) string {
			return setupSwap(t, setupRead(t, r.client), entry, entry)
		}, ""},
}

// byHand puts a regular file of its own with the body in the place of the
// client's.
func (r setupRig) byHand(t *testing.T, body string) {
	t.Helper()
	if err := os.RemoveAll(r.client); err != nil {
		t.Fatal(err)
	}
	setupWrite(t, r.client, body)
}

// TestTheWayBackFromAChangedFile takes what verify says of a file that is not
// as the plan leaves it word for word, to a report that shows the calls.
func TestTheWayBackFromAChangedFile(t *testing.T) {
	for name, c := range setupChanges {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			c.lay(t, r)
			out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
			says(t, stderr, "not-shown: file-changed\n")
			says(t, out, "  file-changed: ", "Make it, "+setupByHand+", then "+setupAnew)
			r.byHand(t, c.hand(t, r, r.namedBackup(t, out)))
			r.anew(t)
		})
	}
}

// TestTheWayBackFromAChangedPlane is the same for a plane's configuration that
// is not the plan's, beside each file a client may have by then.
func TestTheWayBackFromAChangedPlane(t *testing.T) {
	for name, c := range setupChanges {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			setupWrite(t, r.config, setupPlaneYAML+"# x\n")
			c.lay(t, r)
			out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
			says(t, stderr, "not-shown: file-changed, plane-config-changed\n")
			says(t, out, "  plane-config-changed: ", "Undo the plan or, where undo refuses, make the client's file, "+setupByHand+". Then "+setupAnew)
			if c.undo == "" {
				setupRun(t, exitOK, r.undoArgs()...)
			} else {
				_, stderr := setupRun(t, exitFail, r.undoArgs()...)
				says(t, stderr, c.undo)
				r.byHand(t, c.hand(t, r, r.namedBackup(t, out)))
			}
			r.anew(t)
		})
	}
}

// TestTheWayBackFromARefusedUndo takes the refusal's own words.
func TestTheWayBackFromARefusedUndo(t *testing.T) {
	for name, c := range setupChanges {
		if c.undo != "changed since" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			c.lay(t, r)
			before := r.tree(t)
			for _, args := range [][]string{r.undoArgs("--dry-run"), r.undoArgs()} {
				_, stderr := setupRun(t, exitFail, args...)
				says(t, stderr, "the file was changed since the plan was applied", "undo leaves such a file alone: make it, by hand, a regular file that holds the server's entry as the backup "+r.backup(t)+" holds it",
					"; to call through the plane, plan again after that, apply the new plan, make the calls and verify with the new plan\n")
				r.untouched(t, before, "a refused undo")
				if len(args) == len(r.undoArgs()) {
					r.byHand(t, c.hand(t, r, r.namedBackup(t, stderr)))
				}
			}
			r.anew(t)
		})
	}
	t.Run("with no backup", func(t *testing.T) {
		r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
		setupChanges["a server beside the entry"].lay(t, r)
		if err := os.Rename(r.backup(t), filepath.Join(r.base, "backup.away")); err != nil {
			t.Fatal(err)
		}
		_, stderr := setupRun(t, exitFail, r.undoArgs()...)
		says(t, stderr, "the file was changed since the plan was applied", "a regular file that holds the server's entry as it was before the plan",
			"there is no backup to take it from: change: the directory holds no backup of this plan; to call through the plane, ")
		r.byHand(t, setupSwap(t, setupRead(t, r.client), setupRouted, setupEntry))
		r.anew(t)
	})
}

// TestTheWayBackFromAnEntryThatReachesThePlane takes what plan says of it, in
// a file as a plan left it, in one edited since, and in one no plan changed.
func TestTheWayBackFromAnEntryThatReachesThePlane(t *testing.T) {
	refused := func(t *testing.T, r setupRig) {
		t.Helper()
		stdout, stderr := setupRun(t, exitFail, r.planArgs()...)
		if stdout != "" {
			t.Errorf("printed %q", stdout)
		}
		says(t, stderr, "the entry reaches this plane already; to plan it again, undo the plan that was applied or, where undo refuses, make the file, "+
			setupByHand+"; where no plan was applied, write the entry that reaches the server itself in its place; "+
			"then plan again, apply the new plan, make the calls and verify with the new plan\n")
	}
	t.Run("as the plan left it", func(t *testing.T) {
		r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
		refused(t, r)
		setupRun(t, exitOK, r.undoArgs()...)
		r.anew(t)
	})
	t.Run("edited since", func(t *testing.T) {
		r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
		c := setupChanges["a server beside the entry"]
		c.lay(t, r)
		refused(t, r)
		_, stderr := setupRun(t, exitFail, r.undoArgs()...)
		r.byHand(t, c.hand(t, r, r.namedBackup(t, stderr)))
		r.anew(t)
	})
	t.Run("written by hand", func(t *testing.T) {
		r := newSetupRig(t, setupSwap(t, setupFile, setupEntry, setupRouted), setupPlaneYAML)
		refused(t, r)
		r.byHand(t, setupFile)
		r.anew(t)
	})
}

// TestSetupVerifyNamesTheBackupOnlyWhereItIsNeeded.
func TestSetupVerifyNamesTheBackupOnlyWhereItIsNeeded(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	shown, _ := setupRun(t, exitOK, r.verifyArgs()...)
	r.calls(t, setupAllowed)
	missing, _ := setupRun(t, exitFail, r.verifyArgs()...)
	for _, out := range []string{shown, missing} {
		if strings.Contains(out, "backup.json") {
			t.Errorf("names a backup nobody is sent to:\n%s", out)
		}
	}
}

// TestSetupVerifyCountsFromThePlanesConfiguration: calls made while the
// configuration was another are not shown by putting the plan's back.
func TestSetupVerifyCountsFromThePlanesConfiguration(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	setupRun(t, exitOK, r.applyArgs()...)
	time.Sleep(50 * time.Millisecond)
	setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, "/usr/local/bin/npx", "/opt/other/npx"))
	time.Sleep(50 * time.Millisecond)
	r.callsAt(t, time.Now(), setupAllowed, setupRefused)
	_, stderr := setupRun(t, exitFail, r.verifyArgs()...)
	says(t, stderr, "not-shown: plane-config-changed\n")

	time.Sleep(50 * time.Millisecond)
	setupWrite(t, r.config, setupPlaneYAML)
	info, err := os.Stat(r.config)
	if err != nil {
		t.Fatal(err)
	}
	counted := "calls counted from: " + info.ModTime().UTC().Format(time.RFC3339Nano) + ", the time of the plane's configuration file as it stands\n"
	out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
	says(t, stderr, "not-shown: no-allowed-call, no-refused-or-held-call\n")
	says(t, out, "result: not-shown\n", counted, "calls passed over: 2 before the time counted from")
	document, _ := setupRun(t, exitFail, r.verifyArgs("--format", "json")...)
	says(t, document, `"counted_from_time_of": "plane-config"`)

	r.calls(t, setupAllowed, setupRefused)
	out, _ = setupRun(t, exitOK, r.verifyArgs()...)
	says(t, out, "result: shown\n", counted)
}
