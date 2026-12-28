//go:build unix

package main

import (
	"bytes"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/inventory"
)

// TestSetupDiscoverExitsOneForAFileItCouldNotRead: absent files are no
// failure, and a file that is there and was not read is one, in the inventory
// that is printed all the same.
func TestSetupDiscoverExitsOneForAFileItCouldNotRead(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	setupRun(t, exitOK, r.discoverArgs()...)
	setupLink(t, r.client)
	_, one := setupRun(t, exitFail, r.discoverArgs()...)
	says(t, one, "setup discover: 1 of the files that are there could not be read")
	setupWrite(t, setupPath(t, r.home, clients.HomeDirMCPJSON), "{} //")
	out, stderr := setupRun(t, exitFail, r.discoverArgs()...)
	says(t, out, r.client+": refused, symbolic-link\n", ": refused, comment, mcpsetup: a comment, which JSON does not have at line 1, column 4, mode 0600")
	says(t, stderr, "setup discover: 2 of the files that are there could not be read")
	document, _ := setupRun(t, exitFail, r.discoverArgs("--format", "json")...)
	if inv, err := inventory.Read([]byte(document)); err != nil || inv.Files[0].State != inventory.StateRefused {
		t.Errorf("the inventory reads as %+v with %v", inv, err)
	}
}

// TestSetupDiscoverSaysWhatItDoesNotShow: each gap has its sentence, and a
// file that may be elsewhere names the variable that moves it.
func TestSetupDiscoverSaysWhatItDoesNotShow(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	home, _ := clients.Find(clients.HomeStateJSON)
	setupWrite(t, r.homeState, `{"projects":{"/x":{},"/y":{},"`+r.project+`/":{},"`+r.project+`":{"mcpServers":{"here":{"command":"x"}}}}}`)
	t.Setenv(home.MovedBy, "/elsewhere")
	all, _ := setupRun(t, exitOK, r.discoverArgs()...)
	says(t, all, "  server here: stdio, command x, 0 arguments (local "+r.project+")\n", "  projects not asked about: 2\n",
		"  projects that may be one asked about, spelled another way: 1\n",
		"gap: maybe-moved home-state-json ("+home.Client+"): the client may keep", ": "+home.MovedBy+"\n")
	noHome, _ := setupRun(t, exitOK, "setup", "discover", "--project", r.project)
	says(t, noHome, "gap: no-home: no home directory was given")
	noProject, _ := setupRun(t, exitOK, "setup", "discover", "--home", r.home)
	says(t, noProject, "gap: no-project: no project was given")
	for line := range strings.Lines(all + noHome + noProject) {
		if strings.HasPrefix(line, "gap: ") && strings.HasSuffix(line, ": \n") {
			t.Errorf("no sentence in %q", line)
		}
	}
}

// TestSetupSaysWhatItDidWhenItCannotBeWritten: an output that cannot be
// written is a failure of every command, and an act that was done says so.
func TestSetupSaysWhatItDidWhenItCannotBeWritten(t *testing.T) {
	r := newSetupRig(t, setupFile, setupPlaneYAML).planned(t)
	unwritten := func(args []string, want string) {
		t.Helper()
		var stderr bytes.Buffer
		if code := run(args, failingWriter{}, &stderr); code != exitFail || !strings.Contains(stderr.String(), want) {
			t.Errorf("%q exited %d with %q, want %d and %q", args, code, stderr.String(), exitFail, want)
		}
	}
	unwritten(r.discoverArgs(), "setup discover: writing to standard output: ")
	unwritten(r.planArgs("--format", "json"), "setup plan: writing to standard output: ")
	unwritten(r.applyArgs(), "setup apply: applied "+r.client+", and writing to standard output: ")
	r.calls(t, setupAllowed, setupRefused)
	unwritten(r.verifyArgs(), "setup verify: writing to standard output: ")
	unwritten(r.undoArgs(), "setup undo: undone "+r.client+", and writing to standard output: ")
}

// TestASetupPathReachesNoTerminalAsItIs: a directory's name may hold what a
// terminal obeys. The text quotes it, and the document spells it as an escape
// and still names the directory.
func TestASetupPathReachesNoTerminalAsItIs(t *testing.T) {
	// The reordering control, an eight-bit control and a character of two units.
	const obeyed = "a\u202eb\u009bc\U000e0001d é"
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	named := filepath.Join(r.base, obeyed)
	if err := os.Rename(r.project, named); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(named, r.project); err != nil {
		t.Fatal(err)
	}
	unsafe := func(out string) {
		t.Helper()
		if strings.ContainsAny(out, "\u202e\u009b\U000e0001") {
			t.Errorf("printed what a terminal obeys: %q", out)
		}
	}
	text, _ := setupRun(t, exitOK, r.planArgs()...)
	unsafe(text)
	document, _ := setupRun(t, exitOK, r.planArgs("--format", "json")...)
	unsafe(document)
	says(t, document, `a\u202eb\u009bc\udb40\udc01d é`)
	if p, err := change.Read([]byte(document)); err != nil || p.Project != named {
		t.Errorf("the plan names %q with %v, want %q", p.Project, err, named)
	}
	setupWrite(t, r.plan, document)
	out, _ := setupRun(t, exitOK, r.applyArgs()...)
	unsafe(out)
	listed, _ := setupRun(t, exitOK, r.discoverArgs("--format", "json")...)
	unsafe(listed)
}

// TestADocumentWithAKeyInAPathIsNotPrinted: the text withholds the key, and a
// document could name another path only by leaving it out.
func TestADocumentWithAKeyInAPathIsNotPrinted(t *testing.T) {
	key := base64.StdEncoding.EncodeToString([]byte(keytext.PKCS8Prefix))
	r := newSetupRig(t, setupFile, setupPlaneYAML)
	named := filepath.Join(r.base, key)
	if err := os.Rename(r.project, named); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(named, r.project); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{r.discoverArgs(), r.planArgs()} {
		out, _ := setupRun(t, exitOK, args...)
		says(t, out, keytext.Withheld)
		none, stderr := setupRun(t, exitFail, append(args, "--format", "json")...)
		says(t, stderr, "a path in the document holds the text of a private key")
		if none != "" || strings.Contains(out+stderr, key[:21]) {
			t.Errorf("%q printed %q, %q and %q", args, out, none, stderr)
		}
	}
}
