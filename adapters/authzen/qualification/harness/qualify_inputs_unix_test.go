//go:build unix

package main

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	casesPath = "adapters/authzen/qualification/cases.json"
	pinPath   = "adapters/authzen/qualification/upstream.txt"
)

// changed is the file at path in the repository with old, which it has to hold,
// replaced once, in a file of its own.
func (r *rig) changed(path, old, with string) string {
	r.t.Helper()
	text := r.read(filepath.Join(r.repo, path))
	if !strings.Contains(text, old) {
		r.t.Fatalf("%s does not hold %q", path, old)
	}
	other := filepath.Join(r.t.TempDir(), filepath.Base(path))
	r.write(other, strings.Replace(text, old, with, 1), 0o600)
	return other
}

// atUname runs text in the export as the script asks for the system's name,
// which it does after it last compared the export.
func (r *rig) atUname(text string) {
	r.t.Helper()
	uname, err := exec.LookPath("uname")
	if err != nil {
		r.t.Fatal(err)
	}
	src := filepath.Join(filepath.Dir(r.repo), "src")
	r.write(r.atBuild, "pwd >'"+src+"'\n", 0o600)
	r.write(filepath.Join(r.path, "uname"), "#!/bin/bash\n(cd \"$(cat '"+src+"')\" && "+text+") || exit 9\nexec '"+uname+"' \"$@\"\n", 0o700)
}

// TestTheReportJudgesByTheCommitsCases: a case saw what the commit does not
// expect, and after the last comparison the export's cases are rewritten to
// expect it. The case fails, and the result names the commit's cases.
func TestTheReportJudgesByTheCommitsCases(t *testing.T) {
	r := newRig(t)
	live := filepath.Join(r.seen, phaseLive)
	const saw = `{"id":"allow","observed":{"outcome":"%s"}}`
	observed := strings.Replace(r.read(live), fmt.Sprintf(saw, "allowed"), fmt.Sprintf(saw, "denied"), 1)
	if observed == r.read(live) {
		t.Fatal("no case allow was observed as allowed")
	}
	r.write(live, observed, 0o600)
	r.atUname("cat '" + r.changed(casesPath, `"expected": "allowed"`, `"expected": "denied"`) + "' >" + casesPath)

	status, text, res := r.qualify()
	if status != 1 || res == nil {
		t.Fatalf("exit %d, a result %v; want 1 and one:\n%s", status, res != nil, text)
	}
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(r.read(filepath.Join(r.committed, casesPath))))); res.CasesDigest != want {
		t.Errorf("the result names cases %s, the commit's are %s", res.CasesDigest, want)
	}
	for _, c := range res.Results {
		if c.ID == "allow" && (c.Expected != "allowed" || c.Verdict != verdictFail) {
			t.Errorf("allow is %s against %q, want fail against \"allowed\"", c.Verdict, c.Expected)
		}
	}
}

// TestTheReportNamesTheCommitsPin: the export's upstream.txt names another
// version after the last comparison. The result names the commit's.
func TestTheReportNamesTheCommitsPin(t *testing.T) {
	r := newRig(t)
	r.atUname("cat '" + r.changed(pinPath, "\nversion=", "\nversion=9") + "' >" + pinPath)
	status, text, res := r.qualify()
	r.expectTheCommit(status, text, res)
	if want := "\nversion=" + res.Upstream.Version + "\n"; !strings.Contains(r.read(filepath.Join(r.committed, pinPath)), want) {
		t.Errorf("the result names version %s, which the commit's upstream.txt does not", res.Upstream.Version)
	}
}

// TestCasesChangedDuringTheRunAreNotAsked: the export's cases change as the
// binaries are built. Every command is given the commit's, and the change
// leaves no result.
func TestCasesChangedDuringTheRunAreNotAsked(t *testing.T) {
	r := newRig(t)
	r.write(r.atBuild, "echo >>"+casesPath+"\n", 0o600)
	r.refused("the export is not the commit")(r.qualify())
	r.expectAsked(r.read(filepath.Join(r.committed, casesPath)))
}

// TestAPinChangedDuringTheRunVouchesForNoCopy: the script's copy of a binary is
// replaced as the others are built, and the export's upstream.txt with it, which
// then pins the replacement. It is not started.
func TestAPinChangedDuringTheRunVouchesForNoCopy(t *testing.T) {
	for _, name := range []string{"topazd", "topaz"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			marker := filepath.Join(t.TempDir(), "ran")
			other := r.marking(name, marker)
			digest := func(path string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(r.read(path)))) }
			pin := r.changed(pinPath, name+"_sha256="+digest(filepath.Join(r.topaz, name)), name+"_sha256="+digest(other))
			r.write(r.atBuild, "cat '"+pin+"' >"+pinPath+" && rm -f ../topaz/"+name+" && cp '"+other+"' ../topaz/"+name+" || exit 9\n", 0o600)
			r.refused("the copy of " + name + " has sha256")(r.qualify())
			if exists(t, marker) {
				t.Errorf("the changed copy of %s ran", name)
			}
		})
	}
}

// TestAnInputReadOtherThanTheCommitsIsRefused: the export's file is the commit's
// and what the script reads of it is not.
func TestAnInputReadOtherThanTheCommitsIsRefused(t *testing.T) {
	cat, err := exec.LookPath("cat")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cases.json", "upstream.txt"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.write(filepath.Join(r.path, "cat"), "#!/bin/bash\n'"+cat+"' \"$@\"\ncase \"$*\" in */"+name+") echo; echo x ;; esac\n", 0o700)
			r.refused("the export is not the commit: what was read of " + name)(r.qualify())
			if exists(t, r.built) {
				t.Error("the binaries were built")
			}
		})
	}
}

// TestAPlaneThatNeverStartedLeavesNoResult: env ends with 125, 126 or 127 where
// it cannot start what it is given, which says nothing about a case. The
// statuses beside those three are the plane's own.
func TestAPlaneThatNeverStartedLeavesNoResult(t *testing.T) {
	for _, ends := range []int{125, 126, 127} {
		t.Run(fmt.Sprint("ends ", ends), func(t *testing.T) {
			r := newRig(t)
			r.write(r.planeEnd, fmt.Sprintf("exit %d\n", ends), 0o600)
			r.refused(fmt.Sprintf("the plane could not be started: env ended with %d", ends))(r.qualify())
		})
	}
	for says, plane := range map[string]struct {
		text string
		mode fs.FileMode
	}{
		"126": {"#!/bin/bash\n", 0o600},
		"127": {"#!/nonexistent/interpreter\n", 0o700},
	} {
		t.Run("env itself ends "+says, func(t *testing.T) {
			r := newRig(t)
			path := filepath.Join(r.path, "plane")
			r.write(path, plane.text, 0o700)
			if err := os.Chmod(path, plane.mode); err != nil {
				t.Fatal(err)
			}
			r.refused("the plane could not be started: env ended with " + says)(r.qualify())
		})
	}
	for _, ends := range []int{124, 128} {
		t.Run(fmt.Sprint("the plane ends ", ends), func(t *testing.T) {
			r := newRig(t)
			r.write(r.planeEnd, fmt.Sprintf("exit %d\n", ends), 0o600)
			status, text, res := r.qualify()
			if status != 1 || res == nil || res.PlaneExit == nil || *res.PlaneExit != ends {
				t.Errorf("exit %d, a result %v; want 1 and one with the plane's exit:\n%s", status, res != nil, text)
			}
		})
	}
}

// expectBesideOut requires that the files at --out, or whose names start with
// it, are want.
func (r *rig) expectBesideOut(want ...string) {
	r.t.Helper()
	got, err := filepath.Glob(r.out + "*")
	if err != nil {
		r.t.Fatal(err)
	}
	if !slices.Equal(got, want) {
		r.t.Errorf("at --out and beside it are %q, want %q", got, want)
	}
}

// TestAReportThatDidNotJudgeLeavesNoResult: the report is not started, ends as
// a judged run does without having written a result, or writes one and ends as
// no judged run does. Each ends the run with 2, for 0, 1 and 3 promise a result,
// and leaves no file a later reader could take for one.
func TestAReportThatDidNotJudgeLeavesNoResult(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	writes := asHarness + "=1 '" + self + "' \"$@\" || exit 9; "
	for name, c := range map[string]struct{ report, says string }{
		"it cannot be started":        {says: "the report ended with 126"},
		"it ends 0 without one":       {"exit 0", "the report ended with 0 and wrote none"},
		"it ends 1 without one":       {"exit 1", "the report ended with 1 and wrote none"},
		"it ends 3 without one":       {"exit 3", "the report ended with 3 and wrote none"},
		"it writes one and ends 5":    {writes + "exit 5", "the report ended with 5"},
		"it writes one and is killed": {writes + "kill -KILL $$", "the report ended with 137"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.report == "" {
				r.atUname("chmod a-x ../bin/harness")
			} else {
				path := filepath.Join(r.path, "harness")
				r.write(path, strings.Replace(r.read(path), "\n", "\n[ \"$1\" = report ] && { "+c.report+"; }\n", 1), 0o700)
			}
			r.refused("qualify: there is no result: " + c.says)(r.qualify())
			r.expectBesideOut()
		})
	}
}
