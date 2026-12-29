//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

const setupLeft = ".tmp-ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// TestSetupNamesWhereNoClientFileStands: a home directory that is mistyped is
// one the client keeps nothing in.
func TestSetupNamesWhereNoClientFileStands(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	out, _ := setupRun(t, exitOK, r.planArgs()...)
	says(t, out, "shadow: none\n")
	setupChmod(t, r.project, 0o777)
	out, _ = setupRun(t, exitOK, r.planArgs()...)
	_, noted, _ := strings.Cut(out, "note: home-holds-no-client-file: ")
	if _, next, _ := strings.Cut(noted, "\n"); !strings.HasPrefix(next, "  looked in: "+r.home+"\nnote: project-directory-writable-by-others: ") {
		t.Errorf("the note is not followed by where it looked:\n%s", out)
	}
	setupWrite(t, r.homeState, "{}")
	if out, _ = setupRun(t, exitOK, r.planArgs()...); strings.Contains(out, "home-holds-no-client-file") {
		t.Errorf("a home with the client's file is noted:\n%s", out)
	}
	for name, home := range map[string]string{"nowhere": r.home + ".none", "a file": r.homeState} {
		r.home = home
		stdout, stderr := setupRun(t, exitFail, r.planArgs()...)
		if stdout != "" {
			t.Errorf("%s: printed %q", name, stdout)
		}
		says(t, stderr, "not a directory that can be looked in")
	}
}

// TestSetupSaysWhoElseMayReplaceTheFile and changes it all the same.
func TestSetupSaysWhoElseMayReplaceTheFile(t *testing.T) {
	const note = "note: project-directory-writable-by-others: "
	for mode, noted := range map[os.FileMode]bool{0o777: true, 0o775: true, 0o1777: true, 0o755: false, 0o700: false} {
		r := newSetupRig(t, setupFile, setupPlaneYAML)
		setupChmod(t, r.project, mode&0o777|map[bool]os.FileMode{true: os.ModeSticky}[mode&0o1000 != 0])
		plan, _ := setupRun(t, exitOK, r.planArgs()...)
		r.planned(t)
		dry, _ := setupRun(t, exitOK, r.applyArgs("--dry-run")...)
		applied, _ := setupRun(t, exitOK, r.applyArgs()...)
		for _, out := range []string{plan, dry, applied} {
			if strings.Contains(out, note) != noted {
				t.Errorf("mode %04o is noted %t in\n%s", mode, !noted, out)
			}
		}
	}
	// The directory is judged by each act and not by the plan.
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	setupChmod(t, r.project, 0o777)
	out, _ := setupRun(t, exitOK, r.applyArgs()...)
	says(t, out, note)
}

// TestSetupNamesWhatAnExchangeLeft and leaves it as it is.
func TestSetupNamesWhatAnExchangeLeft(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	left := filepath.Join(r.project, setupLeft)
	setupWrite(t, left, setupFile)
	// Not one an exchange makes, so not one to speak of.
	setupWrite(t, filepath.Join(r.project, ".tmp-"+setupMarker), "")
	before := r.tree(t)[left]
	for _, args := range [][]string{r.discoverArgs(), r.applyArgs("--dry-run"), r.applyArgs(), r.applyArgs(), r.undoArgs("--dry-run"), r.undoArgs(), r.undoArgs()} {
		out, _ := setupRun(t, exitOK, args...)
		says(t, out, "left by an exchange: "+left+"\n", "it may hold the old file, with any credential in it, until you delete it\n")
	}
	document, _ := setupRun(t, exitOK, r.discoverArgs("--format", "json")...)
	says(t, document, `"leftovers": [`, `"`+left+`"`)
	setupWrite(t, r.client, setupFile+" ")
	for _, args := range [][]string{r.applyArgs(), r.undoArgs()} {
		_, stderr := setupRun(t, exitFail, args...)
		says(t, stderr, left)
	}
	if after := r.tree(t)[left]; after != before || setupRead(t, left) != setupFile {
		t.Errorf("the file was %q and is %q", before, after)
	}
}

// TestSetupSaysHowManyMoreAnExchangeLeft: sixteen are named, and each past them
// may hold a credential all the same.
func TestSetupSaysHowManyMoreAnExchangeLeft(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	add := func(from, to int) {
		for _, last := range "ABCDEFGHIJKLMNOPQRST"[from:to] {
			setupWrite(t, filepath.Join(r.project, setupLeft[:len(setupLeft)-1]+string(last)), "")
		}
	}
	named := func(more string, commands ...[]string) {
		t.Helper()
		for _, args := range commands {
			out, _ := setupRun(t, exitOK, args...)
			if n := strings.Count(out, "left by an exchange: "+r.project); n != 16 {
				t.Errorf("%q names %d, want 16", args, n)
			}
			if n := strings.Count(out, "left by an exchange: "); (n == 17) != (more != "") || !strings.Contains(out, more) {
				t.Errorf("%q says %d times what was left, want %q in\n%s", args, n, more, out)
			}
		}
	}
	add(0, 16)
	named("", r.discoverArgs(), r.planArgs(), r.applyArgs("--dry-run"), r.undoArgs())
	add(16, 17)
	const one = "left by an exchange: 1 more, not named here\n"
	named(one, r.discoverArgs(), r.planArgs(), r.applyArgs("--dry-run"), r.undoArgs())
	add(17, 20)
	const four = "left by an exchange: 4 more, not named here\n"
	named(four, r.discoverArgs(), r.planArgs(), r.applyArgs(), r.undoArgs("--dry-run"), r.undoArgs())

	setupWrite(t, r.client, setupFile+" ")
	for _, args := range [][]string{r.applyArgs(), r.undoArgs()} {
		_, stderr := setupRun(t, exitFail, args...)
		says(t, stderr, "a file that may hold the old one: ", " and 4 more")
	}
}

// TestAnApplyThatFailsNamesItsBackup: it holds what the client's file does.
func TestAnApplyThatFailsNamesItsBackup(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("no mode keeps the superuser from a directory")
	}
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	setupChmod(t, r.project, 0o500)
	t.Cleanup(func() { setupChmod(t, r.project, 0o700) })
	stdout, stderr := setupRun(t, exitFail, r.applyArgs()...)
	if stdout != "" || strings.Count(stderr, "\n") != 1 {
		t.Errorf("printed %q and %q", stdout, stderr)
	}
	says(t, stderr, "the old file is kept in the backup "+r.backup(t))
}

// TestADryRunSaysWhatItDidNotTry.
func TestADryRunSaysWhatItDidNotTry(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	const line = "nothing was written, and whether the file can be exchanged was not tried\n"
	out, _ := setupRun(t, exitOK, r.applyArgs("--dry-run")...)
	says(t, out, line)
	if out, _ = setupRun(t, exitOK, r.applyArgs()...); strings.Contains(out, line) {
		t.Errorf("an apply says so too:\n%s", out)
	}
}

// TestATokenInPlaceOfItsVariableGoesNowhere: it has the letters a name has, and
// no variable by it.
func TestATokenInPlaceOfItsVariableGoesNowhere(t *testing.T) {
	r := newSetupRig(t, setupFile, setupSwap(t, setupPlaneYAML, "  principal:\n", setupTokenFile+"  principal:\n"))
	token := strings.Repeat("Q7", 13) + "_" + setupMarker
	before := r.tree(t)
	for _, format := range []string{setupText, setupJSON} {
		stdout, stderr := setupRun(t, exitFail, r.planArgs("--token-env", token, "--format", format)...)
		if stdout != "" || strings.Contains(stderr, token[:8]) {
			t.Errorf("printed %q and %q", stdout, stderr)
		}
		says(t, stderr, "--token-env names no variable that is set here")
	}
	r.untouched(t, before, "a refused plan")
	t.Setenv("PLANE_TOKEN", token)
	out, _ := setupRun(t, exitOK, r.planArgs("--token-env", "PLANE_TOKEN")...)
	says(t, out, "  header Authorization: Bearer ${PLANE_TOKEN}\n")
	if strings.Contains(out, token[:8]) {
		t.Errorf("printed the variable's value:\n%s", out)
	}
}

// TestAConfigurationThatDoesNotLoadIsNotQuoted: its reader repeats an
// endpoint, whose path may hold a credential.
func TestAConfigurationThatDoesNotLoadIsNotQuoted(t *testing.T) {
	for name, endpoint := range map[string]string{
		"an escape that is none": "https://h.example/%zz" + setupMarker,
		"another scheme":         "ftp://h.example/" + setupMarker,
	} {
		t.Run(name, func(t *testing.T) {
			r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
			applied := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
			broken := setupSwap(t, setupPlaneYAML, setupStdioUpstream, "    endpoint: "+endpoint+"\n")
			setupWrite(t, r.config, broken)
			setupWrite(t, applied.config, broken)
			for _, args := range [][]string{r.planArgs(), r.applyArgs(), r.applyArgs("--dry-run"), applied.verifyArgs()} {
				_, stderr := setupRun(t, exitFail, args...)
				says(t, stderr, "the configuration does not load; "+brand.Gateway+" doctor --config says why")
			}
		})
	}
}

// TestSetupVerifyAlwaysSaysWhatItDidNotCheck, whether the calls are shown or
// not.
func TestSetupVerifyAlwaysSaysWhatItDidNotCheck(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).applied(t)
	shown, _ := setupRun(t, exitOK, r.verifyArgs()...)
	r.calls(t)
	notShown, _ := setupRun(t, exitFail, r.verifyArgs()...)
	for _, out := range []string{shown, notShown} {
		says(t, out, "gap: export-not-verified: ", "digests", "links", "signatures")
	}
}
