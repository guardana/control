//go:build unix

package main

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAScriptRewrittenInTheRunChangesNothing: longer text takes the place of
// the script in the file the shell has open, at the build and again in the
// run, and git is told not to see it. The shell runs none of it.
func TestAScriptRewrittenInTheRunChangesNothing(t *testing.T) {
	r := newRig(t)
	planted := filepath.Join(filepath.Dir(r.repo), "planted")
	other := filepath.Join(filepath.Dir(r.repo), "other.sh")
	// Wherever in the script the shell would go on reading, it finds empty lines
	// and then the command.
	r.write(other, strings.Repeat("\n", len(r.read(r.script)))+"echo x >'"+planted+"'\n", 0o600)
	r.shell("git update-index --assume-unchanged " + qualificationDir + "/qualify.sh")
	for _, at := range []string{r.atBuild, r.during} {
		r.write(at, "cat '"+other+"' >'"+r.script+"'\n", 0o600)
	}
	status, text, res := r.qualify()
	if exists(t, planted) {
		t.Error("the shell ran what was written over the script")
	}
	if r.read(r.script) != r.read(other) {
		t.Error("the script was not written over")
	}
	r.expectTheCommit(status, text, res)
}

// TestAHarnessChangedAfterItsBuildIsNotStarted: what go built is replaced by a
// harness that would do the same, once before the cases and once before the
// report, and the run ends at the next start of it.
func TestAHarnessChangedAfterItsBuildIsNotStarted(t *testing.T) {
	const replace = `{ cat "$h"; echo "# changed"; } >"$h.new" && chmod 700 "$h.new" && mv -f "$h.new" "$h"` + "\n"
	for name, before := range map[string]bool{"before the cases": true, "before the report": false} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			ran := filepath.Join(filepath.Dir(r.repo), "ran-the-cases")
			during := "echo x >'" + ran + "'\n"
			if before {
				r.afterFirstHash("harness", replace)
			} else {
				during += `h="$0"; ` + replace
			}
			r.write(r.during, during, 0o600)
			r.refused("the harness has sha256")(r.qualify())
			if exists(t, ran) == before {
				t.Errorf("the cases ran: %v, want %v", before, !before)
			}
		})
	}
}

// afterFirstHash has the hashing tool run does, with h naming the file, once
// it first hashed a file of that name.
func (r *rig) afterFirstHash(name, does string) {
	r.t.Helper()
	path, err := exec.LookPath("shasum")
	tool := "'" + path + "' -a 256"
	if err != nil {
		if path, err = exec.LookPath("sha256sum"); err != nil {
			r.t.Fatal(err)
		}
		tool = "'" + path + "'"
	}
	once := filepath.Join(filepath.Dir(r.repo), "hashed-once")
	r.write(filepath.Join(r.path, "sha256sum"), "#!/bin/bash\n"+tool+` "$@" || exit; h="${1-}"; [ "${h##*/}" = '`+name+"' ] || exit 0\n[ -e '"+once+"' ] && exit 0\n: >'"+once+"'\n"+does, 0o700)
}

// TestACommandThatFailsIsNotAFailedCase: 1 says that a case failed, so a
// command that ends with it, wherever it is in the run, ends the script with 2
// and a message. Each row is one call of a tool: the arguments it is known by
// and, for one that is made again, which of them fails.
func TestACommandThatFailsIsNotAFailedCase(t *testing.T) {
	for name, c := range map[string]struct {
		tool, args string
		passed     int
		says       string
	}{
		"the module cache":         {"go", "'env GOMODCACHE'", 0, "go names no module cache"},
		"the commit":               {"git", "*' rev-parse '*", 0, "the tree's commit cannot be read"},
		"the tree's state":         {"git", "*' status '*", 0, "the tree's state cannot be read"},
		"the layout":               {"mkdir", "*", 0, "the work directory cannot be laid out"},
		"the commit's files":       {"git", "*' ls-tree '*", 0, "the commit's files cannot be listed"},
		"counting odd names":       {"tr", "'-d '*", 0, "the commit's file names cannot be read"},
		"splitting the names":      {"tr", `'\0 \n'`, 0, "the commit's file names cannot be read"},
		"sorting the names":        {"sort", "*", 0, "the commit's files were not listed"},
		"the export's files":       {"find", "*", 0, "the export's files cannot be listed"},
		"the export's blobs":       {"git", "'hash-object '*", 0, "the export's files cannot be hashed"},
		"joining the export's":     {"paste", "*", 0, "the export's files were not listed"},
		"reading the pins":         {"cat", "*/upstream.txt", 0, "upstream.txt cannot be read"},
		"hashing the pins":         {"sha256sum", "", 0, "upstream.txt cannot be hashed"},
		"hashing the cases":        {"sha256sum", "*/cases.json", 0, "cases.json cannot be hashed"},
		"hashing the template":     {"sha256sum", "*/collector.yaml.tmpl", 0, "collector.yaml.tmpl cannot be hashed"},
		"a pin":                    {"sed", "*asset_sha256*", 0, "names no single asset_sha256"},
		"copying the asset":        {"cp", "*", 0, "was not copied"},
		"hashing the asset":        {"sha256sum", "*/asset.tar.gz", 0, "the copy of the asset cannot be hashed"},
		"the collector's mode":     {"chmod", "*", 0, "the collector's mode cannot be set"},
		"hashing the collector":    {"sha256sum", "*/otelcol-contrib", 0, "the collector cannot be hashed"},
		"the build":                {"go", "'build '*", 0, "the harness does not build"},
		"hashing the harness":      {"sha256sum", "*/bin/harness", 0, "the harness cannot be hashed"},
		"hashing it for the cases": {"sha256sum", "*/bin/harness", 1, "the harness cannot be hashed"},
		"the system":               {"uname", "*", 0, "the system cannot be named"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			calls := filepath.Join(filepath.Dir(r.repo), "calls")
			r.stub(c.tool, c.args, fmt.Sprintf("echo x >>'%s'; [ $(wc -l <'%s') -gt %d ] && exit 1", calls, calls, c.passed))
			r.refused(c.says)(r.qualify())
		})
	}
}

// TestAnUnnamedFailureIsNotAFailedCase: no message of the script's own is
// about this command, one that prints to an output that is closed.
func TestAnUnnamedFailureIsNotAFailedCase(t *testing.T) {
	r := newRig(t)
	cmd := r.command("bash", "-c", `exec bash "$@" >&-`, "-", r.script, "--asset", r.asset, "--out", r.out)
	text, _ := cmd.CombinedOutput()
	r.refused("a command failed with status 1")(cmd.ProcessState.ExitCode(), string(text), nil)
	if exists(t, r.out) || exists(t, r.built) {
		t.Error("the run went on")
	}
}

// TestTheResultHasToBeNamed: the result of the last run is tracked beside the
// script, so the script picks no name of its own.
func TestTheResultHasToBeNamed(t *testing.T) {
	r := newRig(t)
	cmd := r.command("bash", r.script, "--asset", r.asset)
	text, _ := cmd.CombinedOutput()
	r.refused("usage:")(cmd.ProcessState.ExitCode(), string(text), nil)
	if exists(t, r.built) {
		t.Error("the harness was built")
	}
	if out, err := r.command("git", "-C", r.repo, "status", "--porcelain").Output(); err != nil || len(out) != 0 {
		t.Errorf("the tree holds %q, %v; want it as it was", out, err)
	}
}
