//go:build unix

package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestAnExportThatIsNotTheCommitLeavesNoResult: the repository's own attributes
// and settings change what git archives, or a file of the export changes once it
// was compared.
func TestAnExportThatIsNotTheCommitLeavesNoResult(t *testing.T) {
	const template = "adapters/authzen/qualification/topaz.yaml.tmpl"
	tar, err := exec.LookPath("tar")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		before, unpacked, during string
		built                    bool
	}{
		"a file is left out": {before: "echo 'objects.jsonl export-ignore' >.git/info/attributes"},
		"a file is rewritten": {before: "echo '# $Format:%H$' >>" + template + " && git commit -q -m b " + template +
			" && echo 'topaz.yaml.tmpl export-subst' >.git/info/attributes"},
		"a setting of the repository rewrites them": {before: "git config core.autocrlf true"},
		"a mode is dropped":                         {unpacked: `chmod a-x "$4/adapters/authzen/qualification/qualify.sh"`},
		"a mode is added":                           {unpacked: `chmod u+x "$4/` + template + `"`},
		"a file becomes a link":                     {unpacked: `cd "$4" && mv ` + template + ` ../kept && ln -s "$PWD/../kept" ` + template},
		"a link appears":                            {unpacked: `ln -s qualify.sh "$4/adapters/authzen/qualification/another"`},
		"a file changes in the run":                 {during: `echo >>"$(dirname "$0")/../src/` + template + `"`, built: true},
		"a file appears in the run":                 {during: `echo x >"$(dirname "$0")/../src/new.go"`, built: true},
		"a file goes away in the run":               {during: `rm "$(dirname "$0")/../src/` + template + `"`, built: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.before != "" {
				r.shell(c.before)
			}
			if c.unpacked != "" {
				r.write(filepath.Join(r.path, "tar"), "#!/bin/bash\n"+tar+" \"$@\" && "+c.unpacked+"\n", 0o700)
			}
			r.write(r.during, c.during+"\n", 0o600)
			r.refused("the export is not the commit")(r.qualify())
			if exists(t, r.built) != c.built {
				t.Errorf("the binaries were built: %v, want %v", !c.built, c.built)
			}
		})
	}
}

// TestACommitTheExportCannotHoldIsRefused: a link is neither of the two modes
// the comparison knows, a line break in a name would split it, and git, given the
// other two names one to a line, hashes their neighbour n.
func TestACommitTheExportCannotHoldIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ add, path, says string }{
		"a link":                        {"ln -s .gitignore ", "link", "neither a plain file nor an executable one"},
		"a line break in a name":        {"echo x >", `$'a\nb'`, "a line break"},
		"a carriage return ends a name": {"echo x >n && git add n && echo x >", `$'n\r'`, "a carriage return"},
		"a double quote starts a name":  {"echo x >n && git add n && echo x >", `'"n"'`, "starts with a double quote"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.shell(c.add + c.path + " && git add " + c.path + " && git commit -q -m b")
			r.refused(c.says)(r.qualify())
			if exists(t, r.built) {
				t.Error("the binaries were built")
			}
		})
	}
}

// TestAReplacedObjectIsNotExported: git reads another file in the place of one
// the commit names, and calls the tree clean.
func TestAReplacedObjectIsNotExported(t *testing.T) {
	r := newRig(t)
	r.shell("cp internal/brand/brand.go .git/other && echo '// changed' >>.git/other" +
		" && git replace \"$(git rev-parse HEAD:internal/brand/brand.go)\" \"$(git hash-object -w .git/other)\"")
	r.expectTheCommit(r.qualify())
}

// TestAScriptThatIsNotTheCommitsLeavesNoResult: git is told not to see that
// the script differs from the commit's.
func TestAScriptThatIsNotTheCommitsLeavesNoResult(t *testing.T) {
	r := newRig(t)
	r.shell("git update-index --assume-unchanged adapters/authzen/qualification/qualify.sh" +
		" && echo '# changed' >>adapters/authzen/qualification/qualify.sh")
	r.refused("this script is not the commit's")(r.qualify())
	if exists(t, r.built) {
		t.Error("the binaries were built")
	}
}

// TestAFailedExportNamesItsSide: whichever of git and tar fails, the message
// says which and with what status.
func TestAFailedExportNamesItsSide(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	stub := func(does string) string {
		return "#!/bin/bash\nfor a in \"$@\"; do [ \"$a\" = archive ] && " + does + "; done\nexec '" + git + "' \"$@\"\n"
	}
	for name, c := range map[string]struct{ tool, text, says string }{
		"git exits 7":   {"git", stub("exit 7"), "git archive exited 7"},
		"git is killed": {"git", stub("kill -KILL $$"), "git archive was ended by signal 9"},
		"tar exits 5":   {"tar", "#!/bin/bash\nexit 5\n", "tar exited 5"},
		"tar is killed": {"tar", "#!/bin/bash\nkill -KILL $$\n", "tar was ended by signal 9"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.write(filepath.Join(r.path, c.tool), c.text, 0o700)
			r.refused(c.says)(r.qualify())
			if exists(t, r.built) {
				t.Error("the binaries were built")
			}
		})
	}
}

// TestAResultPathTakenDuringTheRunIsNotWritten: nothing was at --out as the run
// started. A file that appears there stays as it is, and a link is not followed.
func TestAResultPathTakenDuringTheRunIsNotWritten(t *testing.T) {
	const planted = `{"tree": "planted"}`
	for _, link := range []bool{false, true} {
		r := newRig(t)
		target := filepath.Join(t.TempDir(), "target")
		plant := "echo '" + planted + "' >'" + r.out + "'\n"
		if link {
			plant = "ln -s '" + target + "' '" + r.out + "'\n"
		}
		r.write(r.during, plant, 0o600)
		status, text, _ := r.qualify()
		if status != 2 || !strings.Contains(text, r.out+": file exists") {
			t.Errorf("a link %v: exit %d; want 2 and what is there named:\n%s", link, status, text)
		}
		if exists(t, target) {
			t.Error("the result was written through the link")
		}
		if !link && r.read(r.out) != planted+"\n" {
			t.Errorf("the file that was there now holds:\n%.200s", r.read(r.out))
		}
	}
}

// TestALinkAtTheResultPathIsRefused: a link counts as something at --out
// whether or not it leads anywhere, and nothing is built.
func TestALinkAtTheResultPathIsRefused(t *testing.T) {
	for _, live := range []bool{true, false} {
		r := newRig(t)
		target := filepath.Join(t.TempDir(), "target")
		if live {
			r.write(target, "{}", 0o600)
		}
		r.shell("ln -s '" + target + "' '" + r.out + "'")
		status, text, _ := r.qualify()
		if status != 2 || !strings.Contains(text, r.out+" already exists") {
			t.Errorf("leading somewhere %v: exit %d; want 2 and the link named:\n%s", live, status, text)
		}
		if exists(t, r.built) || exists(t, target) != live {
			t.Errorf("leading somewhere %v: something was built, or the target changed", live)
		}
	}
}
