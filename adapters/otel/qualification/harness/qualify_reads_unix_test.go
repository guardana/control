//go:build unix

package main

import (
	"archive/tar"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// inTheExport is the qualification's directory in the run's export, as a tool
// the script starts can name it.
const inTheExport = `"$HOME/../src/` + qualificationDir + `/"`

// stub has the script's own calls of tool whose arguments match the shell
// pattern args run does first. The rig's other stubs use the same tools and are
// left alone.
func (r *rig) stub(tool, args, does string) {
	r.t.Helper()
	path := filepath.Join(r.path, tool)
	kept := path + ".kept"
	if exists(r.t, path) {
		r.write(kept, r.read(path), 0o700)
	} else {
		found, err := exec.LookPath(tool)
		if err != nil {
			r.t.Fatal(err)
		}
		kept = found
	}
	r.write(path, fmt.Sprintf("#!/bin/bash\ncase \"$(ps -ww -o command= -p $PPID)|$*\" in\n  *qualify.sh*'|'%s)\n%s\n;;\nesac\nexec '%s' \"$@\"\n", args, does, kept), 0o700)
}

// changedFile is a file holding what the repository's file name holds with old,
// where it first stands, replaced.
func (r *rig) changedFile(name, old, with string) string {
	r.t.Helper()
	text := r.read(filepath.Join(r.repo, qualificationDir, name))
	if !strings.Contains(text, old) {
		r.t.Fatalf("%s does not hold %q", name, old)
	}
	path := filepath.Join(filepath.Dir(r.repo), "changed-"+name)
	r.write(path, strings.Replace(text, old, with, 1), 0o600)
	return path
}

// readFiles is each file the harness reads from the export and a change that
// leaves it one the harness can read.
var readFiles = map[string]struct{ old, with string }{
	"cases.json":          {`"stored": [1, 2, 3]`, `"stored": [1, 3]`},
	"upstream.txt":        {"\nversion=0.167.0\n", "\nversion=0.167.1\n"},
	"collector.yaml.tmpl": {`"receivers"`, ` "receivers"`},
}

// TestTheReportReadsTheCommitsFiles: a file is rewritten after the export was
// last compared with the commit. In the first of these the collector lost a
// record and the rewritten expectation asks for no more than it kept.
func TestTheReportReadsTheCommitsFiles(t *testing.T) {
	for name, c := range readFiles {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if name == "cases.json" {
				r.write(r.seen, strings.Replace(r.read(r.seen), `"stored":[1,2,3]`, `"stored":[1,3]`, 1), 0o600)
			}
			r.stub("uname", "-srm", "cp '"+r.changedFile(name, c.old, c.with)+"' "+inTheExport+name)
			r.refused(name + " has sha256")(r.qualify())
		})
	}
}

// TestTheCasesRunOnTheCommitsFiles: a file is rewritten before the cases run
// and put back before the export is compared again.
func TestTheCasesRunOnTheCommitsFiles(t *testing.T) {
	for name, c := range readFiles {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			binary, _ := writeCollector(t)
			r.pin(r.read(binary))
			r.realHarness()
			r.recommit()
			at := inTheExport + name
			r.write(r.atBuild, "cp "+at+" '"+r.repo+"/../kept' && cp '"+r.changedFile(name, c.old, c.with)+"' "+at+"\n", 0o600)
			r.stub("git", "*rev-parse*", "[ -e '"+r.repo+"/../kept' ] && cp '"+r.repo+"/../kept' "+at)
			r.refused(name + " has sha256")(r.qualify())
		})
	}
}

// TestThePinsAreReadOnce: another archive is given, and its digest is written
// over the pinned one in the export as the archive is copied.
func TestThePinsAreReadOnce(t *testing.T) {
	r := newRig(t)
	pinned := fmt.Sprintf("asset_sha256=%s", digestOf(r.read(r.asset)))
	other := r.packed(tar.Header{Typeflag: tar.TypeReg, Name: "otelcol-contrib", Linkname: "#!/bin/bash\nexit 1\n"})
	r.write(r.asset, other, 0o600)
	changed := r.changedFile("upstream.txt", pinned, "asset_sha256="+digestOf(other))
	r.stub("cp", "*asset.tar.gz", "/bin/cp '"+changed+"' "+inTheExport+"upstream.txt")
	r.refused("the copy of the asset has sha256 " + digestOf(other))(r.qualify())
}

// TestAProgramThatCannotStartIsNoVerdict: the shell and env end with these
// statuses for a program they could not start, and a file of no known format
// cannot be started at all. No case can be judged on a collector or a harness
// that never ran.
func TestAProgramThatCannotStartIsNoVerdict(t *testing.T) {
	for name, text := range map[string]string{
		"125": "#!/bin/bash\nexit 125\n", "126": "#!/bin/bash\nexit 126\n", "127": "#!/bin/bash\nexit 127\n", "no program": "no program\n",
	} {
		t.Run("the collector ends "+name, func(t *testing.T) {
			r := newRig(t)
			r.pin(text)
			r.realHarness()
			r.recommit()
			status, out, res := r.qualify()
			r.refused("the collector cannot be started")(status, out, res)
			r.refused("the cases did not run")(status, out, res)
		})
	}
	for _, status := range []string{"126", "127"} {
		t.Run("the harness ends "+status+" for the cases", func(t *testing.T) {
			r := newRig(t)
			r.write(r.during, "exit "+status+"\n", 0o600)
			r.refused("the cases did not run")(r.qualify())
		})
		t.Run("the harness ends "+status+" for the report", func(t *testing.T) {
			r := newRig(t)
			harness := filepath.Join(r.path, "harness")
			r.write(harness, strings.Replace(r.read(harness), "\n", "\n[ \"$1\" = report ] && exit "+status+"\n", 1), 0o700)
			r.refused("the report exited " + status)(r.qualify())
		})
	}
}
