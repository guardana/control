//go:build unix

package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
)

// asHarness makes this test binary the harness, so the stub harness hands the
// report to the code under test.
const asHarness = "QUALIFY_TEST_AS_HARNESS"

func TestMain(m *testing.M) {
	if os.Getenv(asHarness) == "1" {
		os.Exit(run(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// rig is a repository of its own holding the script and what it reads, with
// stubs for all it starts: a decision point that writes its process id to pid
// and waits, a go that records its environment in ran, verifies the module cache
// as told, keeps a copy of what it was to build and lays down the binaries, a
// plane that exits as told and a harness that observes what every case expects,
// keeps a copy of the data it was to load and of the cases each of its other
// commands was given, and leaves the report to this package.
// committed is a clone of the one commit the script is to run.
type rig struct {
	t                      *testing.T
	repo, topaz, path, out string
	committed, source      string
	loaded, asked, seen    string
	atBuild, during        string
	built, planeEnd        string
	ran, verify, cache     string
	pid                    string
	// script is how the script is named and dir where it is run from.
	script, dir string
	// noOut leaves --out off, and direct has the script's own first line name
	// its shell.
	noOut, direct bool
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{t: t, repo: filepath.Join(dir, "repo"), topaz: filepath.Join(dir, "topaz"), path: filepath.Join(dir, "path"),
		out: filepath.Join(dir, "result.json"), committed: filepath.Join(dir, "committed"), source: filepath.Join(dir, "source"), loaded: filepath.Join(dir, "loaded"),
		atBuild: filepath.Join(dir, "at-build"), during: filepath.Join(dir, "during"), built: filepath.Join(dir, "built"), planeEnd: filepath.Join(dir, "plane-end"),
		ran: filepath.Join(dir, "ran"), verify: filepath.Join(dir, "verify"), cache: filepath.Join(dir, "module-cache"), pid: filepath.Join(dir, "pid"),
		asked: filepath.Join(dir, "asked"), seen: filepath.Join(dir, "seen")}
	r.script = filepath.Join(r.repo, "adapters", "authzen", "qualification", "qualify.sh")
	for _, d := range []string{r.topaz, r.path, r.ran, r.asked, r.seen} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	set := filepath.Join(r.repo, "adapters", "authzen", "qualification")
	if err := os.CopyFS(set, os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
	r.write(filepath.Join(r.repo, "internal", "brand", "brand.go"), r.read(filepath.Join("..", "..", "..", "..", "internal", "brand", "brand.go")), 0o600)
	r.write(filepath.Join(r.repo, ".gitignore"), "go.work\n", 0o600)
	r.write(r.atBuild, "", 0o600)
	r.write(r.during, "", 0o600)
	r.write(r.verify, "", 0o600)
	r.write(r.planeEnd, "exit 0\n", 0o600)

	r.pin("topazd", "#!/bin/bash\necho $$ >'"+r.pid+"'\nexec sleep 60\n")
	r.pin("topaz", "#!/bin/bash\n[ -r \"$4\" ]\n")
	r.observations(r.seen)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	r.write(filepath.Join(r.path, "harness"), fmt.Sprintf(`#!/bin/bash
cmd="$1"
[ "$cmd" = report ] && %s=1 exec '%s' "$@"
[ "$cmd" = ports ] && echo "20001 20002 20003 20004"
[ "$cmd" = scenarios ] && { echo one.json; . '%s'; }
phase="$cmd"
while [ $# -gt 0 ]; do
  [ "$1" = -phase ] && phase="$2"
  case "$1" in
    -cases) cat "$2" >"$(mktemp '%s/XXXXXX')" || exit 2 ;;
    -data) cp -R "$2" '%s' || exit 2 ;;
  esac
  [ "$1" = -out ] && cp "%s/$phase" "$2"
  shift
done
exit 0
`, asHarness, self, r.during, r.asked, r.loaded, r.seen), 0o700)
	r.write(filepath.Join(r.path, "plane"), "#!/bin/bash\n. '"+r.planeEnd+"'\n", 0o700)
	r.write(filepath.Join(r.path, "go"), fmt.Sprintf(`#!/bin/bash
[ "$*" = "env GOMODCACHE" ] && { echo '%s'; exit; }
env >'%s/'"$1"
[ "$*" = "mod verify" ] && { . '%s'; exit; }
echo "GOENV=${GOENV-unset} GOFLAGS=${GOFLAGS-unset} GOWORK=${GOWORK-unset} $1" >>'%s'
. '%s'
cp -R . '%s'
cp '%s/harness' "$3/harness"
for b in %s %s vulnerable-mcp-agent; do cp '%s/plane' "$3/$b"; done
`, r.cache, r.ran, r.verify, r.built, r.atBuild, r.source, r.path, brand.Gateway, brand.CLI, r.path), 0o700)

	r.git("init", "-q")
	r.git("config", "user.name", "t")
	r.git("config", "user.email", "t@example.com")
	// A commit can start a repack in the background, which takes away the
	// loose objects a test replaces and a clone of the repository is copying.
	r.git("config", "maintenance.auto", "false")
	r.git("add", "-f", ".")
	r.git("commit", "-q", "-m", "a")
	r.git("clone", "-q", ".", r.committed)
	return r
}

func (r *rig) read(path string) string {
	r.t.Helper()
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(raw)
}

func (r *rig) write(path, text string, mode fs.FileMode) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		r.t.Fatal(err)
	}
}

// pin writes a stub binary and its digest into the copy of upstream.txt.
func (r *rig) pin(name, text string) {
	r.t.Helper()
	r.write(filepath.Join(r.topaz, name), text, 0o700)
	path := filepath.Join(r.repo, "adapters", "authzen", "qualification", "upstream.txt")
	line := regexp.MustCompile(`(?m)^` + name + `_sha256=.*$`)
	r.write(path, line.ReplaceAllString(r.read(path), fmt.Sprintf("%s_sha256=%x", name, sha256.Sum256([]byte(text)))), 0o600)
}

// observations writes, per phase, what a run that passes every tracked case
// observes.
func (r *rig) observations(dir string) {
	r.t.Helper()
	set, _, err := loadCases(filepath.Join("..", "cases.json"))
	if err != nil {
		r.t.Fatal(err)
	}
	lines := map[string]string{phaseLive: "", phaseGateway: "", phaseStopped: ""}
	for _, c := range set.Cases {
		lines[c.Phase] += fmt.Sprintf(`{"id":%q,"observed":{"outcome":%q}}`+"\n", c.ID, c.Expected)
	}
	for phase, text := range lines {
		r.write(filepath.Join(dir, phase), text, 0o600)
	}
}

func (r *rig) git(args ...string) {
	r.t.Helper()
	if out, err := r.command("git", append([]string{"-C", r.repo}, args...)...).CombinedOutput(); err != nil {
		r.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
}

// command runs with none of this machine's git configuration, and with the
// stub go before any other.
func (r *rig) command(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...) //nolint:gosec // G204: git and the script under test, on paths this test made
	cmd.Env = []string{"PATH=" + r.path + ":" + os.Getenv("PATH"), "HOME=" + r.repo, "TMPDIR=" + r.t.TempDir(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1"}
	return cmd
}

// shell runs text in the repository.
func (r *rig) shell(text string) {
	r.t.Helper()
	if out, err := r.command("bash", "-c", "cd '"+r.repo+"' && "+text).CombinedOutput(); err != nil {
		r.t.Fatalf("%s: %v\n%s", text, err, out)
	}
}

// qualify runs the script with env beside its environment and returns its exit
// status, its output and the result at out, nil for none.
func (r *rig) qualify(env ...string) (int, string, *result) {
	r.t.Helper()
	args := []string{r.script, "--topaz-dir", r.topaz}
	if !r.noOut {
		args = append(args, "--out", r.out)
	}
	cmd := r.command("bash", args...)
	if r.direct {
		cmd = r.command(args[0], args[1:]...)
	}
	cmd.Dir = r.dir
	cmd.Env = append(cmd.Env, env...)
	text, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		r.t.Fatal(err)
	}
	raw, err := os.ReadFile(r.out)
	if errors.Is(err, fs.ErrNotExist) {
		return cmd.ProcessState.ExitCode(), string(text), nil
	}
	var res result
	if err == nil {
		err = json.Unmarshal(raw, &res)
	}
	if err != nil {
		r.t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), string(text), &res
}

// expectTheCommit requires a passing run whose result names the commit, whose
// go built that commit's files and no other, and whose cases and data were
// that commit's.
func (r *rig) expectTheCommit(status int, text string, res *result) {
	r.t.Helper()
	if status != 0 || res == nil {
		r.t.Fatalf("exit %d, a result %v; want 0 and one:\n%s", status, res != nil, text)
	}
	head, err := r.command("git", "-C", r.committed, "rev-parse", "HEAD").Output()
	if err != nil {
		r.t.Fatal(err)
	}
	if res.Tree != strings.TrimSpace(string(head)) || len(res.Results) == 0 {
		r.t.Errorf("the result names tree %q and holds %d cases, want %q and the tracked ones", res.Tree, len(res.Results), head)
	}
	if out, err := r.command("diff", "-r", "-x", ".git", r.committed, r.source).CombinedOutput(); err != nil {
		r.t.Errorf("what was built is not the commit: %v\n%s", err, out)
	}
	set := filepath.Join(r.committed, "adapters", "authzen", "qualification")
	if out, err := r.command("diff", "-r", filepath.Join(set, "data"), r.loaded).CombinedOutput(); err != nil {
		r.t.Errorf("the data loaded is not the commit's: %v\n%s", err, out)
	}
	cases := r.read(filepath.Join(set, "cases.json"))
	if want := fmt.Sprintf("%x", sha256.Sum256([]byte(cases))); res.CasesDigest != want {
		r.t.Errorf("the cases read have digest %s, the commit's %s", res.CasesDigest, want)
	}
	r.expectAsked(cases)
	r.expectBesideOut(r.out)
	if got := r.read(r.built); got != "GOENV=off GOFLAGS= GOWORK=off build\n" {
		r.t.Errorf("go ran as %q, want one build with GOENV=off, no GOFLAGS and GOWORK=off", got)
	}
}

// expectAsked requires that the live and the stopped cases, the scenarios and
// the scenario report were each read from cases.
func (r *rig) expectAsked(cases string) {
	r.t.Helper()
	given, err := os.ReadDir(r.asked)
	if err != nil {
		r.t.Fatal(err)
	}
	if len(given) != 4 {
		r.t.Errorf("%d commands were given cases, want 4", len(given))
	}
	for _, f := range given {
		if got := r.read(filepath.Join(r.asked, f.Name())); got != cases {
			r.t.Errorf("a command was given cases of %d bytes that are not the commit's %d", len(got), len(cases))
		}
	}
}

// TestACleanRunLeavesAResult: a run whose tree stood still writes the result,
// naming the commit that ran, and the go command it built with read no
// workspace file, though an ignored one lies in the tree.
func TestACleanRunLeavesAResult(t *testing.T) {
	r := newRig(t)
	r.write(filepath.Join(r.repo, "go.work"), "not a workspace\n", 0o600)
	r.expectTheCommit(r.qualify())
}

// TestWhatRanIsTheCommitWhateverTheTreeHolds: git calls each of these trees
// clean while it differs from the commit, or the environment names other code
// or another repository. The run passes on the commit's own files, so its
// result is right about what it names.
func TestWhatRanIsTheCommitWhateverTheTreeHolds(t *testing.T) {
	const (
		brandFile = "internal/brand/brand.go"
		cases     = "adapters/authzen/qualification/cases.json"
		data      = "adapters/authzen/qualification/data/objects.jsonl"
	)
	for name, c := range map[string]struct {
		before, atBuild, during string
		env                     func(r *rig) []string
	}{
		"GOFLAGS names an overlay": {env: func(*rig) []string { return []string{"GOFLAGS=-overlay=/nonexistent.json", "GOENV=/nonexistent"} }},
		"GIT_DIR names another repository": {env: func(r *rig) []string {
			return []string{"GIT_DIR=" + r.elsewhere() + "/.git", "GIT_WORK_TREE=" + r.elsewhere()}
		}},
		"a file .git/info/exclude hides": {before: "echo '*_mine.go' >>.git/info/exclude && echo 'package brand' >internal/brand/x_mine.go"},
		"changes under assume-unchanged": {before: "git update-index --assume-unchanged " + brandFile + " " + cases +
			" && echo '// changed' >>" + brandFile + " && echo >>" + cases},
		"directory data changed under assume-unchanged": {before: "git update-index --assume-unchanged " + data + " && echo >>" + data},
		"every file but the script gone under skip-worktree": {before: "git ls-files | grep -v qualify.sh >.git/hidden" +
			" && git update-index --skip-worktree --stdin <.git/hidden && xargs rm <.git/hidden"},
		"a change made for the build and undone": {atBuild: "echo '// changed' >>" + brandFile, during: "git checkout -q " + brandFile},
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
	r.shell("mkdir -p .git/xdg/git && echo '*_mine.go' >.git/xdg/git/ignore && echo 'package brand' >internal/brand/x_mine.go")
	r.refused("uncommitted changes")(r.qualify("XDG_CONFIG_HOME=" + r.repo + "/.git/xdg"))
}

// refused requires a run that ended with 2, saying says, and left no result.
func (r *rig) refused(says string) func(int, string, *result) {
	return func(status int, text string, res *result) {
		r.t.Helper()
		if status != 2 || res != nil || !strings.Contains(text, says) {
			r.t.Errorf("exit %d, a result %v; want 2, none and %q:\n%s", status, res != nil, says, text)
		}
	}
}

// exists reports whether something is at path, a link that leads nowhere
// included.
func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

// TestAnotherRepositoryDoesNotVouchForADirtyTree: the environment names a
// clean repository while the script's own tree holds a change.
func TestAnotherRepositoryDoesNotVouchForADirtyTree(t *testing.T) {
	r := newRig(t)
	r.shell("echo '// changed' >>internal/brand/brand.go")
	status, text, res := r.qualify("GIT_DIR="+r.elsewhere()+"/.git", "GIT_WORK_TREE="+r.elsewhere())
	if status != 2 || res != nil || !strings.Contains(text, "uncommitted changes") {
		t.Errorf("exit %d, a result %v; want 2, none and the changes named:\n%s", status, res != nil, text)
	}
}

// TestABinaryThatIsNotThePinnedOneLeavesNoResult: either binary differs from
// the digest upstream.txt pins, and nothing is built or asked.
func TestABinaryThatIsNotThePinnedOneLeavesNoResult(t *testing.T) {
	for _, name := range []string{"topazd", "topaz"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			path := filepath.Join(r.topaz, name)
			r.write(path, r.read(path)+"# another\n", 0o700)
			status, text, res := r.qualify()
			if status != 2 || res != nil || !strings.Contains(text, name+" has sha256") {
				t.Errorf("exit %d, a result %v; want 2, none and %s named:\n%s", status, res != nil, name, text)
			}
			if _, err := os.Stat(r.built); err == nil {
				t.Error("the binaries were built for a decision point that is not the pinned one")
			}
		})
	}
}

// marking is a stub binary that leaves marker once it runs, and otherwise does
// what the pinned one does.
func (r *rig) marking(name, marker string) string {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.repo), "other-"+name)
	r.write(path, strings.Replace(r.read(filepath.Join(r.topaz, name)), "\n", "\ntouch '"+marker+"'\n", 1), 0o700)
	return path
}

// TestABinaryReplacedAfterItWasHashedDoesNotRun: another binary takes the place
// of the pinned one in the operator's directory once its digest was read. The
// run goes on with the copy it hashed.
func TestABinaryReplacedAfterItWasHashedDoesNotRun(t *testing.T) {
	for _, name := range []string{"topazd", "topaz"} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			marker := filepath.Join(t.TempDir(), "ran")
			r.write(r.atBuild, "cat '"+r.marking(name, marker)+"' >'"+filepath.Join(r.topaz, name)+"'\n", 0o600)
			r.write(r.during, r.started(), 0o600)
			r.expectTheCommit(r.qualify())
			if exists(t, marker) {
				t.Errorf("the %s that replaced the hashed one ran", name)
			}
		})
	}
}

// TestACopyChangedAfterItWasHashedLeavesNoResult: the script's own copy is
// another by the time it is to start, and is not started; one changed after it
// started leaves no result, since what ran is then not known.
func TestACopyChangedAfterItWasHashedLeavesNoResult(t *testing.T) {
	const replace = `[ -f "$copy" ] || exit 9; rm -f "$copy"; cp '%s' "$copy"` + "\n"
	for _, name := range []string{"topazd", "topaz"} {
		t.Run(name+" before it starts", func(t *testing.T) {
			r := newRig(t)
			marker := filepath.Join(t.TempDir(), "ran")
			r.write(r.atBuild, "copy=../topaz/"+name+"; "+fmt.Sprintf(replace, r.marking(name, marker)), 0o600)
			r.refused("the copy of " + name + " has sha256")(r.qualify())
			if exists(t, marker) {
				t.Errorf("the changed copy of %s ran", name)
			}
		})
		t.Run(name+" during the run", func(t *testing.T) {
			r := newRig(t)
			// A system that judges a new program as it starts ends one whose file
			// is replaced under that, so the copy changes once topazd runs.
			r.write(r.during, r.started()+`copy="$(dirname "$0")/../topaz/`+name+`"; `+fmt.Sprintf(replace, r.marking(name, "/nonexistent/ran")), 0o600)
			r.refused(name + " that ran has sha256")(r.qualify())
		})
	}
}

// started is shell that waits, thirty seconds at most, for a topazd to run.
func (r *rig) started() string {
	return "for _ in $(seq 1 300); do [ -s '" + r.pid + "' ] && break; sleep 0.1; done\n"
}

// TestADecisionPointThatDiedLeavesNoResult: the pinned topazd is gone before
// the script stops it, so something else may have answered at its address.
func TestADecisionPointThatDiedLeavesNoResult(t *testing.T) {
	r := newRig(t)
	r.write(r.during, r.started()+"kill -KILL \"$(cat '"+r.pid+"')\"; sleep 1\n", 0o600)
	r.refused("topazd exited during the run")(r.qualify())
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

// TestARunWithoutOutIsAUsageError: no name stands in for the one the operator
// did not give, and nothing is built.
func TestARunWithoutOutIsAUsageError(t *testing.T) {
	r := newRig(t)
	r.noOut = true
	r.refused("usage: qualify.sh --topaz-dir <dir> --out <result.json>\n")(r.qualify())
	if exists(t, r.built) {
		t.Error("the binaries were built")
	}
}

// TestATreeNoCommitNamesLeavesNoResult: a tree changed before the run or
// during it, or whose commit moved, ends the run with no result.
func TestATreeNoCommitNamesLeavesNoResult(t *testing.T) {
	const tracked = "adapters/authzen/qualification/cases.json"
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
				t.Errorf("the binaries were built: %v; want that only of a tree clean at the start", err == nil)
			}
		})
	}
}

// TestAPlaneThatExitsNonZeroFailsTheRun: every case passed, and the plane
// they ran under then exited 7. The run fails and the result says why.
func TestAPlaneThatExitsNonZeroFailsTheRun(t *testing.T) {
	r := newRig(t)
	r.write(r.planeEnd, "exit 7\n", 0o600)
	status, text, res := r.qualify()
	if status != 1 || res == nil {
		t.Fatalf("exit %d, a result %v; want 1 and one:\n%s", status, res != nil, text)
	}
	if res.PlaneExit == nil || *res.PlaneExit != 7 {
		t.Errorf("the result does not hold the plane's exit, 7")
	}
	for _, c := range res.Results {
		if c.Verdict != verdictPass {
			t.Errorf("%s is %s; every case passed and the plane alone failed", c.ID, c.Verdict)
		}
	}
}
