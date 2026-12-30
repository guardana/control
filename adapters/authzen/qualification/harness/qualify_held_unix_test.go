//go:build unix

package main

import (
	"bytes"
	"compress/zlib"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// output is what git prints for args in the repository.
func (r *rig) output(args ...string) string {
	r.t.Helper()
	out, err := r.command("git", append([]string{"-C", r.repo}, args...)...).Output()
	if err != nil {
		r.t.Fatalf("git %q: %v", args, err)
	}
	return string(out)
}

// rewritten is the script with each odd string of replaced in the place of the
// one before it, which it has to hold once.
func (r *rig) rewritten(replaced []string) string {
	r.t.Helper()
	text := r.read(r.script)
	for i := 0; i < len(replaced); i += 2 {
		if strings.Count(text, replaced[i]) != 1 {
			r.t.Fatalf("the script does not hold %q once", replaced[i])
		}
		text = strings.Replace(text, replaced[i], replaced[i+1], 1)
	}
	return text
}

// TestAScriptRewrittenDuringTheRunRunsAsItStarted: another script is written
// over the file the shell has open, where git is told not to look. The run ends
// as the one nobody touched does: the plane that was built ran, its exit and
// the commit are in the result, and no added line ran.
func TestAScriptRewrittenDuringTheRunRunsAsItStarted(t *testing.T) {
	plane := []string{`"${work}/bin/${gateway}" dev`, "/usr/bin/true dev"}
	for name, c := range map[string]struct {
		replaced  []string
		added     bool
		planeExit int
	}{
		"nothing rewritten":          {planeExit: 7},
		"the plane's start replaced": {replaced: plane, planeExit: 7},
		"the end checks replaced too": {replaced: append([]string{`ended="$(clean_commit)" || exit 2`, `ended="${commit}"`,
			`-tree "${commit}"`, "-tree " + strings.Repeat("1", 40)}, plane...), planeExit: 7},
		"a line added at the end": {added: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			planeRan, addedRan := filepath.Join(t.TempDir(), "plane"), filepath.Join(t.TempDir(), "added")
			r.write(r.planeEnd, fmt.Sprintf("touch '%s'\nexit %d\n", planeRan, c.planeExit), 0o600)
			text := r.rewritten(c.replaced)
			if c.added {
				text += "touch '" + addedRan + "'\n"
			}
			next := filepath.Join(t.TempDir(), "next")
			r.write(next, text, 0o600)
			r.shell("git update-index --assume-unchanged adapters/authzen/qualification/qualify.sh")
			r.write(r.during, "cat '"+next+"' >'"+r.script+"' || exit 9\n", 0o600)

			status, out, res := r.qualify()
			if r.read(r.script) != text {
				t.Fatal("the script was not rewritten")
			}
			if want := min(c.planeExit, 1); status != want || res == nil || res.PlaneExit == nil {
				t.Fatalf("exit %d, a result %v; want %d and one with the plane's exit:\n%s", status, res != nil, want, out)
			}
			if head := strings.TrimSpace(r.output("rev-parse", "HEAD")); res.Tree != head || *res.PlaneExit != c.planeExit {
				t.Errorf("the result names tree %s and the plane's exit %d, want %s and %d", res.Tree, *res.PlaneExit, head, c.planeExit)
			}
			if !exists(t, planeRan) || exists(t, addedRan) {
				t.Errorf("the built plane ran: %v, the added line ran: %v; want the plane alone", exists(t, planeRan), exists(t, addedRan))
			}
		})
	}
}

// TestABuiltBinaryReplacedLeavesNoResult: another binary takes the place of one
// this run built, before the plane starts or while it runs. The replacement is
// not started, nor is a plane that would use it, and there is no result.
func TestABuiltBinaryReplacedLeavesNoResult(t *testing.T) {
	for _, name := range []string{"harness", brand.Gateway, brand.CLI, "vulnerable-mcp-agent"} {
		for _, whilePlaneRuns := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s while the plane runs %v", name, whilePlaneRuns), func(t *testing.T) {
				r := newRig(t)
				planeRan, otherRan := filepath.Join(t.TempDir(), "plane"), filepath.Join(t.TempDir(), "other")
				source := "plane"
				if name == "harness" {
					source = "harness"
				}
				other := filepath.Join(filepath.Dir(r.repo), "other")
				r.write(other, strings.Replace(r.read(filepath.Join(r.path, source)), "\n", "\ntouch '"+otherRan+"'\n", 1), 0o700)
				replace := `built="$(dirname "$0")/` + name + `"; [ -f "$built" ] || exit 9; rm -f "$built"; cp '` + other + `' "$built"` + "\n"
				plane := "touch '" + planeRan + "'\n"
				if whilePlaneRuns {
					plane += replace
				} else {
					r.write(r.during, replace, 0o600)
				}
				r.write(r.planeEnd, plane+"exit 0\n", 0o600)

				r.refused("the built " + name + " has sha256")(r.qualify())
				// The harness is not started again until the plane has ended.
				wantPlane := whilePlaneRuns || name == "harness"
				if exists(t, planeRan) != wantPlane || exists(t, otherRan) {
					t.Errorf("the plane ran: %v, the replacement ran: %v; want %v and false", exists(t, planeRan), exists(t, otherRan), wantPlane)
				}
			})
		}
	}
}

// forge puts body at the id of an object whose bytes are others.
func (r *rig) forge(id, kind, body string) {
	r.t.Helper()
	var packed bytes.Buffer
	zw := zlib.NewWriter(&packed)
	if _, err := fmt.Fprintf(zw, "%s %d\x00%s", kind, len(body), body); err != nil {
		r.t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		r.t.Fatal(err)
	}
	path := filepath.Join(r.repo, ".git", "objects", id[:2], id[2:])
	if err := os.Remove(path); err != nil {
		r.t.Fatal(err)
	}
	r.write(path, packed.String(), 0o400)
}

// TestAForgedObjectIsNotTheCommit: an object the commit reaches holds the bytes
// of another, and git reads it by the id it is filed under. The files git
// then lists and exports agree with each other and are not the commit's.
func TestAForgedObjectIsNotTheCommit(t *testing.T) {
	const changed = "echo '// changed' >>internal/brand/brand.go && git add internal/brand/brand.go"
	for name, c := range map[string]struct {
		object, kind string
	}{
		"a directory's tree": {"HEAD:internal/brand", "tree"},
		"the commit itself":  {"HEAD", "commit"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			id := strings.TrimSpace(r.output("rev-parse", c.object))
			r.shell(changed + " && git commit -q -m b")
			body := r.output("cat-file", c.kind, c.object)
			r.shell("git update-ref HEAD " + strings.TrimSpace(r.output("rev-parse", "HEAD~1")))
			r.forge(id, c.kind, body)
			status, text, res := r.qualify()
			// A git that hashes the commit it archives refuses the forged one itself.
			archived := strings.Contains(text, "git archive exited")
			unequal := strings.Contains(text, "the export is not the commit")
			if status != 2 || res != nil || (!archived && !unequal) {
				t.Errorf("exit %d, a result %v; want 2, none and the commit refused:\n%s", status, res != nil, text)
			}
			if exists(t, r.built) {
				t.Error("the binaries were built")
			}
		})
	}
}

// TestTheCallersShellDoesNotReachTheFirstStart: started by its own first line,
// the script reads neither the start-up file the environment names nor a
// function it exports.
func TestTheCallersShellDoesNotReachTheFirstStart(t *testing.T) {
	for _, from := range []string{"a start-up file", "an exported function"} {
		t.Run(from, func(t *testing.T) {
			r := newRig(t)
			r.direct = true
			ran := filepath.Join(t.TempDir(), "ran")
			body := "() {  touch '" + ran + "'; builtin exec \"$@\"\n}"
			planted := "BASH_FUNC_exec%%=" + body
			if from == "a start-up file" {
				file := filepath.Join(t.TempDir(), "start-up")
				r.write(file, "exec"+body+"\n", 0o600)
				planted = "BASH_ENV=" + file
			}
			r.expectTheCommit(r.qualify(planted))
			if exists(t, ran) {
				t.Error("the caller's function ran")
			}
		})
	}
}

// TestAToolThatFailsIsNotAFailedCase: a command the script needs fails, so the
// run ends with 2 and says which, for 1 says that a case failed and 0 that
// every check was made.
func TestAToolThatFailsIsNotAFailedCase(t *testing.T) {
	for name, c := range map[string]struct {
		// tool fails where its arguments hold with, which no path the run makes
		// may hold; during runs in the scenarios. TOPAZ in says is the operator's
		// directory.
		tool, with, during string
		says               string
	}{
		"dirname":                         {tool: "dirname", with: "qualify.sh", says: "the script's directory cannot be read"},
		"the count of line breaks":        {tool: "tr", with: "-c", says: "line breaks cannot be counted"},
		"cat":                             {tool: "cat", with: "/cases.json", says: "cases.json cannot be read"},
		"cp":                              {tool: "cp", with: "/topaz/topazd", says: "TOPAZ/topazd was not copied"},
		"chmod":                           {tool: "chmod", with: "0500", says: "topazd cannot be made executable"},
		"topaz.yaml":                      {tool: "sed", with: "@GRPC@", says: "topaz.yaml was not written"},
		"the search for a placeholder":    {tool: "grep", with: "@[A-Z]*@", says: "topaz.yaml cannot be searched"},
		"the search for addresses":        {tool: "grep", with: "listen_address", says: "topaz.yaml names no address"},
		"the search for another address":  {tool: "grep", with: `127\.0\.0\.1`, says: "the addresses of topaz.yaml cannot be searched"},
		"gateway.yaml":                    {tool: "sed", with: "@PDP@", says: "gateway.yaml was not written"},
		"uname":                           {tool: "uname", with: "-sr", says: "the system cannot be named"},
		"the directory beside --out":      {tool: "mktemp", with: ".unfinished.", says: "no directory can be made beside"},
		"the scenario list is gone":       {during: `rm -f "$(dirname "$0")/../scenarios.txt"`, says: "the scenarios were not read"},
		"no file for the plane's answers": {during: `mkdir "$(dirname "$0")/../gateway.jsonl"`, says: "no file for what the plane's cases saw"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.tool != "" {
				tool, err := exec.LookPath(c.tool)
				if err != nil {
					t.Fatal(err)
				}
				failed := 1
				if c.tool == "grep" { // whose 1 says that no line matched
					failed = 2
				}
				r.write(filepath.Join(r.path, c.tool), fmt.Sprintf("#!/bin/bash\ncase \"$*\" in *'%s'*) exit %d ;; esac\nexec '%s' \"$@\"\n", c.with, failed, tool), 0o700)
			}
			r.write(r.during, c.during+"\n", 0o600)
			r.refused("qualify: " + strings.Replace(c.says, "TOPAZ", r.topaz, 1))(r.qualify())
		})
	}
}

// TestAClosedOutputIsNotAFailedCase: the script cannot say what it does.
func TestAClosedOutputIsNotAFailedCase(t *testing.T) {
	r := newRig(t)
	cmd := r.command("bash", "-c", `exec "$@" >&-`, "-", r.script, "--topaz-dir", r.topaz, "--out", r.out)
	text, _ := cmd.CombinedOutput()
	if got := cmd.ProcessState.ExitCode(); got != 2 || exists(t, r.out) || !strings.Contains(string(text), "qualify: nothing can be written to the output") {
		t.Errorf("exit %d, a result %v; want 2, none and the output named:\n%s", got, exists(t, r.out), text)
	}
}
