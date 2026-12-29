//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestSetupVerifyShowsNothingOfAChangedPlane: whatever differs in the plane's
// configuration, the evidence may be of a plane the plan was not made from.
func TestSetupVerifyShowsNothingOfAChangedPlane(t *testing.T) {
	for name, c := range map[string]struct{ old, now string }{
		"the upstream's argument": {"- --token=" + setupMarker, "- --other=" + setupMarker},
		"the command's directory": {"/usr/local/bin/npx", "/opt/other/npx"},
		"the authenticator":       {"  principal:\n", setupTokenFile + "  principal:\n"},
		"the mode":                {"mode: ENFORCE", "mode: OBSERVE"},
		"a comment":               {"mode: ENFORCE\n", "mode: ENFORCE\n# nothing the plan names\n"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			setupRun(t, exitOK, r.verifyArgs()...)
			setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, c.old, c.now))
			for _, format := range []string{setupText, setupJSON} {
				out, stderr := setupRun(t, exitFail, r.verifyArgs("--format", format)...)
				says(t, out, "not-shown", "plane-config-changed")
				says(t, stderr, "setup verify: not-shown: plane-config-changed\n")
			}
		})
	}
}

// TestSetupIsShownAgainForAChangedPlane runs what the reason says to do, and
// that a step fewer does not do.
func TestSetupIsShownAgainForAChangedPlane(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	setupWrite(t, r.config, setupSwap(t, setupPlaneYAML, "id: my-client", "id: another"))
	out, _ := setupRun(t, exitFail, r.verifyArgs()...)
	says(t, out, "  plane-config-changed: ", "Undo the plan or, where undo refuses, ", ". Then "+setupAnew,
		"  the backup is "+r.backup(t)+"; its file_base64 is the old file in base64")

	_, stderr := setupRun(t, exitFail, r.planArgs()...)
	says(t, stderr, "the entry reaches this plane already")

	setupRun(t, exitOK, r.undoArgs()...)
	r.plan = filepath.Join(r.base, "second-plan.json")
	r.planned(t)
	setupRun(t, exitOK, r.applyArgs()...)
	out, _ = setupRun(t, exitOK, r.applyArgs()...)
	says(t, out, "already-applied: ")
	r.calls(t, setupAllowed, setupRefused)
	out, _ = setupRun(t, exitOK, r.verifyArgs()...)
	says(t, out, "result: shown\n")
}

// TestSetupVerifyCountsFromTheApplyInForce: the backup is the first apply's
// and stays, so its time alone counts calls no entry of the plan's sent.
func TestSetupVerifyCountsFromTheApplyInForce(t *testing.T) {
	uncounted := func(t *testing.T, r setupRig) {
		t.Helper()
		out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
		says(t, stderr, "not-shown: no-allowed-call, no-refused-or-held-call\n")
		says(t, out, "calls passed over: 2 before the time counted from")
		r.calls(t, setupAllowed, setupRefused)
		out, _ = setupRun(t, exitOK, r.verifyArgs()...)
		says(t, out, "result: shown\n", ", the time of the client's file as it stands\n")
	}
	t.Run("applied, undone and applied", func(t *testing.T) {
		r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
		setupRun(t, exitOK, r.applyArgs()...)
		setupRun(t, exitOK, r.undoArgs()...)
		r.callsAt(t, time.Now(), setupAllowed, setupRefused)
		time.Sleep(2 * time.Second)
		setupRun(t, exitOK, r.applyArgs()...)
		uncounted(t, r)
	})
	t.Run("a first apply that kept its backup and failed", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("no mode keeps the superuser from a directory")
		}
		r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
		setupChmod(t, r.project, 0o500)
		setupRun(t, exitFail, r.applyArgs()...)
		setupChmod(t, r.project, 0o700)
		r.backup(t)
		r.callsAt(t, time.Now(), setupAllowed, setupRefused)
		time.Sleep(2 * time.Second)
		setupRun(t, exitOK, r.applyArgs()...)
		uncounted(t, r)
	})
	t.Run("a file older than the backup", func(t *testing.T) {
		r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(r.client, old, old); err != nil {
			t.Fatal(err)
		}
		out, _ := setupRun(t, exitOK, r.verifyArgs()...)
		says(t, out, ", the time of the backup\n")
		r.callsAt(t, time.Now().Add(-30*time.Minute), setupAllowed, setupRefused)
		_, stderr := setupRun(t, exitFail, r.verifyArgs()...)
		says(t, stderr, "not-shown: no-allowed-call, no-refused-or-held-call\n")
	})
}

// TestTheSpellingTheOperatorGaveIsLookedForAgain: a client started where the
// operator pointed keeps its local servers under that spelling.
func TestTheSpellingTheOperatorGaveIsLookedForAgain(t *testing.T) {
	for name, gone := range map[string]bool{"a link that stands": false, "a link taken away": true} {
		t.Run(name, func(t *testing.T) {
			lay := func(t *testing.T) (setupRig, func()) {
				r := newSetupRig(t, setupFile, setupPlaneYAML)
				moved := filepath.Join(r.base, "moved")
				if err := os.Rename(r.project, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, r.project); err != nil {
					t.Fatal(err)
				}
				return r.planned(t), func() {
					setupWrite(t, r.homeState, `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"x"}}}}}`)
					if gone {
						if err := os.Remove(r.project); err != nil {
							t.Fatal(err)
						}
					}
				}
			}
			r, shadow := lay(t)
			says(t, setupRead(t, r.plan), `"project_as_given": "`+r.project+`"`)
			shadow()
			r.refused(t, "what the client reads first: project-spelled-another-way", r.applyArgs(), r.applyArgs("--dry-run"))

			r, shadow = lay(t)
			setupRun(t, exitOK, r.applyArgs()...)
			r.calls(t, setupAllowed, setupRefused)
			setupRun(t, exitOK, r.verifyArgs()...)
			shadow()
			out, stderr := setupRun(t, exitFail, r.verifyArgs()...)
			says(t, out, "shadow: unknown\n  project-spelled-another-way: ")
			says(t, stderr, "not-shown: shadow-unknown\n")
		})
	}
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	if document := setupRead(t, r.plan); strings.Contains(document, "project_as_given") {
		t.Errorf("a path given as it resolves is stated twice:\n%s", document)
	}
}
