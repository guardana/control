//go:build unix

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestWhatRanIsTheCommitWhateverTheTreeHolds: git calls each of these trees
// clean while it differs from the commit, or the environment names other code
// or another repository. The run passes on the commit's own files, so its
// result is right about what it names.
func TestWhatRanIsTheCommitWhateverTheTreeHolds(t *testing.T) {
	const (
		source   = "internal/other/other.go"
		cases    = "adapters/otel/qualification/cases.json"
		template = "adapters/otel/qualification/collector.yaml.tmpl"
	)
	for name, c := range map[string]struct {
		before, atBuild, during string
		env                     func(r *rig) []string
	}{
		"GOFLAGS names an overlay": {env: func(*rig) []string { return []string{"GOFLAGS=-overlay=/nonexistent.json", "GOENV=/nonexistent"} }},
		"GIT_DIR names another repository": {env: func(r *rig) []string {
			return []string{"GIT_DIR=" + r.elsewhere() + "/.git", "GIT_WORK_TREE=" + r.elsewhere()}
		}},
		"a file .git/info/exclude hides": {before: "echo '*_mine.go' >>.git/info/exclude && echo 'package other' >internal/other/x_mine.go"},
		"changes under assume-unchanged": {before: "git update-index --assume-unchanged " + source + " " + cases +
			" && echo '// changed' >>" + source + " && echo >>" + cases},
		"the template changed under assume-unchanged": {before: "git update-index --assume-unchanged " + template + " && echo >>" + template},
		"every file but the script gone under skip-worktree": {before: "git ls-files | grep -v qualify.sh >.git/hidden" +
			" && git update-index --skip-worktree --stdin <.git/hidden && xargs rm <.git/hidden"},
		"a change made for the build and undone": {atBuild: "echo '// changed' >>" + source, during: "git checkout -q " + source},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.before != "" {
				r.shell(c.before)
			}
			for path, text := range map[string]string{r.atBuild: c.atBuild, r.during: c.during} {
				if text != "" {
					r.write(path, "(cd '"+r.repo+"' && "+text+") >&2\n", 0o600)
				}
			}
			var env []string
			if c.env != nil {
				env = c.env(r)
			}
			r.expectTheCommit(r.qualify(env...))
		})
	}
}

// elsewhere is another repository, clean and at a commit of its own.
func (r *rig) elsewhere() string {
	r.t.Helper()
	dir := filepath.Join(filepath.Dir(r.repo), "elsewhere")
	if _, err := os.Stat(dir); err == nil {
		return dir
	}
	r.git("init", "-q", dir)
	r.git("-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "b")
	return dir
}

// TestAFileTheUsersGitHidesIsSeen: the user's own ignore file does not speak
// for the tree, so a file only it hides is an uncommitted change.
func TestAFileTheUsersGitHidesIsSeen(t *testing.T) {
	r := newRig(t)
	r.shell("mkdir -p .git/xdg/git && echo '*_mine.go' >.git/xdg/git/ignore && echo 'package other' >internal/other/x_mine.go")
	r.refused("uncommitted changes")(r.qualify("XDG_CONFIG_HOME=" + r.repo + "/.git/xdg"))
}

// TestAnotherRepositoryDoesNotVouchForADirtyTree: the environment names a
// clean repository while the script's own tree holds a change.
func TestAnotherRepositoryDoesNotVouchForADirtyTree(t *testing.T) {
	r := newRig(t)
	r.shell("echo '// changed' >>internal/other/other.go")
	status, text, res := r.qualify("GIT_DIR="+r.elsewhere()+"/.git", "GIT_WORK_TREE="+r.elsewhere())
	if status != 2 || res != nil || !strings.Contains(text, "uncommitted changes") {
		t.Errorf("exit %d, a result %v; want 2, none and the changes named:\n%s", status, res != nil, text)
	}
}

// TestAnEarlierResultIsNeverTakenForThisRuns: a file already at --out ends the
// run before anything else is looked at, and stays as it was: a later run that
// is refused would otherwise leave an earlier pass standing for it.
func TestAnEarlierResultIsNeverTakenForThisRuns(t *testing.T) {
	r := newRig(t)
	r.expectTheCommit(r.qualify())
	earlier := r.read(r.out)
	for _, before := range []string{"true", "echo x >new.go"} {
		r.shell(before)
		status, text, _ := r.qualify()
		if status != 2 || !strings.Contains(text, r.out+" already exists") {
			t.Errorf("after %q: exit %d; want 2 and the earlier file named:\n%s", before, status, text)
		}
	}
	if r.read(r.out) != earlier {
		t.Error("the earlier result was changed")
	}
	if got := strings.Count(r.read(r.built), "build"); got != 1 {
		t.Errorf("%d builds, want the first run's alone", got)
	}
}

// TestATreeNoCommitNamesLeavesNoResult: a tree changed before the run or
// during it, or whose commit moved, ends the run with no result.
func TestATreeNoCommitNamesLeavesNoResult(t *testing.T) {
	const tracked = "adapters/otel/qualification/cases.json"
	for name, c := range map[string]struct {
		before, during, says string
	}{
		"a tracked file changed":            {"echo >>" + tracked, "", "uncommitted changes"},
		"an untracked file":                 {"echo x >new.go", "", "uncommitted changes"},
		"a tracked file changed in the run": {"", "echo >>" + tracked, "uncommitted changes"},
		"an untracked file in the run":      {"", "echo x >new.go", "uncommitted changes"},
		"a commit in the run":               {"", "git commit -q --allow-empty -m b", "the tree moved"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if c.before != "" {
				r.shell(c.before)
			}
			if c.during != "" {
				r.write(r.during, "(cd '"+r.repo+"' && "+c.during+") >&2\n", 0o600)
			}
			status, text, res := r.qualify()
			if status != 2 || res != nil || !strings.Contains(text, c.says) {
				t.Errorf("exit %d, a result %v; want 2, none and %q:\n%s", status, res != nil, c.says, text)
			}
			if _, err := os.Stat(r.built); (err == nil) != (c.before == "") {
				t.Errorf("the harness was built: %v; want that only of a tree clean at the start", err == nil)
			}
		})
	}
}

// TestAnExportThatIsNotTheCommitLeavesNoResult: the repository's own attributes
// and settings change what git archives, or a file of the export changes once it
// was compared.
func TestAnExportThatIsNotTheCommitLeavesNoResult(t *testing.T) {
	const template = "adapters/otel/qualification/collector.yaml.tmpl"
	tar, err := exec.LookPath("tar")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		before, unpacked, during string
		built                    bool
	}{
		"a file is left out": {before: "echo 'cases.json export-ignore' >.git/info/attributes"},
		"a file is rewritten": {before: "echo '# $Format:%H$' >>" + template + " && git commit -q -m b " + template +
			" && echo 'collector.yaml.tmpl export-subst' >.git/info/attributes"},
		"the repository sets other line ends": {before: "git config core.autocrlf true"},
		"a mode is dropped":                   {unpacked: `chmod a-x "$4/adapters/otel/qualification/qualify.sh"`},
		"a mode is added":                     {unpacked: `chmod u+x "$4/` + template + `"`},
		"a file becomes a link":               {unpacked: `cd "$4" && mv ` + template + ` ../kept && ln -s "$PWD/../kept" ` + template},
		"a link appears":                      {unpacked: `ln -s qualify.sh "$4/adapters/otel/qualification/another"`},
		"a file changes in the run":           {during: `echo >>"$(dirname "$0")/../src/` + template + `"`, built: true},
		"a file appears in the run":           {during: `echo x >"$(dirname "$0")/../src/new.go"`, built: true},
		"a file goes away in the run":         {during: `rm "$(dirname "$0")/../src/` + template + `"`, built: true},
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
				t.Errorf("the harness was built: %v, want %v", !c.built, c.built)
			}
		})
	}
}

// TestAnExportWithoutItsModesLeavesNoResult: the repository's own settings take
// the owner's x from every file and directory of the archive.
func TestAnExportWithoutItsModesLeavesNoResult(t *testing.T) {
	r := newRig(t)
	// A directory without x cannot be emptied as the test ends.
	t.Cleanup(func() { _ = exec.Command("chmod", "-R", "u+rwx", filepath.Dir(t.TempDir())).Run() }) //nolint:gosec // G204: this test's own directory
	r.shell("git config tar.umask 0177")
	status, text, res := r.qualify()
	// A find that reports a directory it cannot enter ends the listing; one
	// that passes over it leaves the comparison to refuse what it did list.
	unlisted := strings.Contains(text, "the export's files cannot be listed")
	unequal := strings.Contains(text, "the export is not the commit")
	if status != 2 || res != nil || (!unlisted && !unequal) {
		t.Errorf("exit %d, a result %v; want 2, none and the export refused:\n%s", status, res != nil, text)
	}
	if exists(t, r.built) {
		t.Error("the harness was built")
	}
}

// TestACommitTheExportCannotHoldIsRefused: a link is neither of the two modes
// the comparison knows, a line break in a name would split it, and git hashes
// another file for a name with one of the other two characters.
func TestACommitTheExportCannotHoldIsRefused(t *testing.T) {
	for name, c := range map[string]struct{ add, path, says string }{
		"a link":                 {"ln -s .gitignore ", "link", "neither a plain file nor an executable one"},
		"a line break in a name": {"echo x >", `$'a\nb'`, "a line break"},
		// git reads both of these as n, whose bytes are the same here.
		"a name a carriage return ends": {"echo x >n && git add n && echo x >", `$'n\r'`, "a carriage return"},
		"a name in double quotes":       {"echo x >n && git add n && echo x >", `'"n"'`, "a double quote"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.shell(c.add + c.path + " && git add " + c.path + " && git commit -q -m b")
			r.refused(c.says)(r.qualify())
			if exists(t, r.built) {
				t.Error("the harness was built")
			}
		})
	}
}

// TestAReplacedObjectIsNotExported: git reads another file in the place of one
// the commit names, and calls the tree clean.
func TestAReplacedObjectIsNotExported(t *testing.T) {
	r := newRig(t)
	r.shell("cp internal/other/other.go .git/other && echo '// changed' >>.git/other" +
		" && git replace \"$(git rev-parse HEAD:internal/other/other.go)\" \"$(git hash-object -w .git/other)\"")
	r.expectTheCommit(r.qualify())
}

// TestAScriptThatIsNotTheCommitsLeavesNoResult: git is told not to see that
// the script differs from the commit's.
func TestAScriptThatIsNotTheCommitsLeavesNoResult(t *testing.T) {
	r := newRig(t)
	r.shell("git update-index --assume-unchanged adapters/otel/qualification/qualify.sh" +
		" && echo '# changed' >>adapters/otel/qualification/qualify.sh")
	r.refused("this script is not the commit's")(r.qualify())
	if exists(t, r.built) {
		t.Error("the harness was built")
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
				t.Error("the harness was built")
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
