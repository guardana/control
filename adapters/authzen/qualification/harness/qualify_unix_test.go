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
// stubs for all it starts: a decision point that only waits, a go that records
// its environment and lays down the binaries, a plane that exits as told and a
// harness that observes what every case expects and leaves the report to this
// package.
type rig struct {
	t                       *testing.T
	repo, topaz, path, out  string
	during, built, planeEnd string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	r := &rig{t: t, repo: filepath.Join(dir, "repo"), topaz: filepath.Join(dir, "topaz"), path: filepath.Join(dir, "path"),
		out: filepath.Join(dir, "result.json"), during: filepath.Join(dir, "during"), built: filepath.Join(dir, "built"), planeEnd: filepath.Join(dir, "plane-end")}
	seen := filepath.Join(dir, "seen")
	for _, d := range []string{r.topaz, r.path, seen} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.CopyFS(filepath.Join(r.repo, "adapters", "authzen", "qualification"), os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
	r.write(filepath.Join(r.repo, "internal", "brand", "brand.go"), r.read(filepath.Join("..", "..", "..", "..", "internal", "brand", "brand.go")), 0o600)
	r.write(filepath.Join(r.repo, ".gitignore"), "go.work\n", 0o600)
	r.write(r.during, "", 0o600)
	r.write(r.planeEnd, "exit 0\n", 0o600)

	r.pin("topazd", "#!/bin/bash\nexec sleep 60\n")
	r.pin("topaz", "#!/bin/bash\nexit 0\n")
	r.observations(seen)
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
  [ "$1" = -out ] && cp "%s/$phase" "$2"
  shift
done
exit 0
`, asHarness, self, r.during, seen), 0o700)
	r.write(filepath.Join(r.path, "plane"), "#!/bin/bash\n. '"+r.planeEnd+"'\n", 0o700)
	r.write(filepath.Join(r.path, "go"), fmt.Sprintf(`#!/bin/bash
echo "GOWORK=${GOWORK:-unset} $1" >>'%s'
cp '%s/harness' "$3/harness"
cp '%s/plane' "$3/%s"
`, r.built, r.path, r.path, brand.Gateway), 0o700)

	r.git("init", "-q")
	r.git("add", "-f", ".")
	r.git("commit", "-q", "-m", "a")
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
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com"}
	return cmd
}

// qualify runs the script and returns its exit status, its output and the
// result it wrote, nil for none.
func (r *rig) qualify() (int, string, *result) {
	r.t.Helper()
	cmd := r.command("bash", filepath.Join(r.repo, "adapters", "authzen", "qualification", "qualify.sh"), "--topaz-dir", r.topaz, "--out", r.out)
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

// TestACleanRunLeavesAResult: a run whose tree stood still writes the result,
// naming the commit that ran, and the go command it built with read no
// workspace file, though an ignored one lies in the tree.
func TestACleanRunLeavesAResult(t *testing.T) {
	r := newRig(t)
	r.write(filepath.Join(r.repo, "go.work"), "not a workspace\n", 0o600)
	status, text, res := r.qualify()
	if status != 0 || res == nil {
		t.Fatalf("exit %d, a result %v; want 0 and one:\n%s", status, res != nil, text)
	}
	head, err := r.command("git", "-C", r.repo, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if res.Tree != strings.TrimSpace(string(head)) || len(res.Results) == 0 {
		t.Errorf("the result names tree %q and holds %d cases, want %q and the tracked ones", res.Tree, len(res.Results), head)
	}
	if got := r.read(r.built); got != "GOWORK=off build\n" {
		t.Errorf("go ran as %q, want one build with GOWORK=off", got)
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
				if out, err := r.command("bash", "-c", "cd '"+r.repo+"' && "+c.before).CombinedOutput(); err != nil {
					t.Fatalf("%v\n%s", err, out)
				}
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
