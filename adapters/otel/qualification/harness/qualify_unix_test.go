//go:build unix

package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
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

// qualificationDir is where the script lies in its repository.
const qualificationDir = "adapters/otel/qualification"

// rig is a repository of its own holding the script and what it reads, an
// asset holding a stub collector, and stubs for the go and the harness: a go
// that records its environment in ran, verifies the module cache as told, keeps
// a copy of what it was to build and lays down the harness, and a harness that
// observes what every case expects and leaves the report to this package.
// committed is a clone of the one commit the script is to run.
type rig struct {
	t                       *testing.T
	repo, asset, path, out  string
	committed, source, seen string
	atBuild, during, built  string
	ran, verify, cache      string
	// script is how the script is named and dir where it is run from.
	script, dir string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	dir := t.TempDir()
	in := func(name string) string { return filepath.Join(dir, name) }
	r := &rig{t: t, repo: in("repo"), asset: in("asset.tar.gz"), path: in("path"), out: in("result.json"), committed: in("committed"),
		source: in("source"), seen: in("seen.jsonl"), atBuild: in("at-build"), during: in("during"), built: in("built"), ran: in("ran"),
		verify: in("verify"), cache: in("module-cache")}
	r.script = filepath.Join(r.repo, qualificationDir, "qualify.sh")
	for _, d := range []string{r.path, r.ran} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	set := filepath.Join(r.repo, qualificationDir)
	if err := os.CopyFS(set, os.DirFS("..")); err != nil {
		t.Fatal(err)
	}
	r.write(filepath.Join(r.repo, "internal", "other", "other.go"), "package other\n", 0o600)
	r.write(filepath.Join(r.repo, ".gitignore"), "go.work\n", 0o600)
	for _, name := range []string{r.atBuild, r.during, r.verify} {
		r.write(name, "", 0o600)
	}
	r.pin("#!/bin/bash\nexit 1\n")
	r.observations()
	r.stubs()
	r.git("init", "-q")
	r.git("config", "user.name", "t")
	r.git("config", "user.email", "t@example.com")
	// A commit can start a repack in the background, which takes away the
	// loose objects a clone of the repository is copying.
	r.git("config", "maintenance.auto", "false")
	r.git("add", "-f", ".")
	r.git("commit", "-q", "-m", "a")
	r.git("clone", "-q", ".", r.committed)
	return r
}

// stubs lays down the go and the harness it builds.
func (r *rig) stubs() {
	r.t.Helper()
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(filepath.Join(r.path, "harness"), fmt.Sprintf(`#!/bin/bash
[ "$1" = report ] && %s=1 exec '%s' "$@"
[ "$1" = run ] || exit 2
while [ $# -gt 0 ]; do
  case "$1" in
    -cases | -upstream | -template) [ -r "$2" ] || exit 2 ;;
    -collector) [ -x "$2" ] || exit 2 ;;
    -work) [ -d "$2" ] || exit 2 ;;
    -out) cp '%s' "$2" || exit 2 ;;
  esac
  shift
done
. '%s'
`, asHarness, self, r.seen, r.during), 0o700)
	r.write(filepath.Join(r.path, "go"), fmt.Sprintf(`#!/bin/bash
[ "$*" = "env GOMODCACHE" ] && { echo '%s'; exit; }
env >'%s/'"$1"
[ "$*" = "mod verify" ] && { . '%s'; exit; }
echo "$1 $4" >>'%s'
. '%s'
cp -R . '%s'
cp '%s/harness' "$3/harness"
`, r.cache, r.ran, r.verify, r.built, r.atBuild, r.source, r.path), 0o700)
}

// realHarness makes what go builds the harness itself, so the cases run.
func (r *rig) realHarness() {
	r.t.Helper()
	self, err := os.Executable()
	if err != nil {
		r.t.Fatal(err)
	}
	r.write(filepath.Join(r.path, "harness"), fmt.Sprintf("#!/bin/bash\n%s=1 exec '%s' \"$@\"\n", asHarness, self), 0o700)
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

// packed is a gzipped tar of the members given.
func (r *rig) packed(members ...tar.Header) string {
	r.t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	tw := tar.NewWriter(zw)
	for _, h := range members {
		// A plain member's text comes in Linkname, which a plain member has no
		// use for.
		text := ""
		if h.Typeflag == tar.TypeReg {
			text, h.Linkname = h.Linkname, ""
		}
		h.Mode, h.Size = 0o755, int64(len(text))
		if err := tw.WriteHeader(&h); err != nil {
			r.t.Fatal(err)
		}
		if _, err := tw.Write([]byte(text)); err != nil {
			r.t.Fatal(err)
		}
	}
	if err := errors.Join(tw.Close(), zw.Close()); err != nil {
		r.t.Fatal(err)
	}
	return b.String()
}

// pin makes the asset one that holds text as the collector, and pins both in
// the copy of upstream.txt.
func (r *rig) pin(text string) {
	r.t.Helper()
	r.pinAsset(r.packed(tar.Header{Typeflag: tar.TypeReg, Name: "README.md", Linkname: "x"}, tar.Header{Typeflag: tar.TypeReg, Name: "otelcol-contrib", Linkname: text}))
	r.pinLine("binary_sha256", fmt.Sprintf("%x", sha256.Sum256([]byte(text))))
}

func (r *rig) pinAsset(asset string) {
	r.t.Helper()
	r.write(r.asset, asset, 0o600)
	r.pinLine("asset_sha256", fmt.Sprintf("%x", sha256.Sum256([]byte(asset))))
}

func (r *rig) pinLine(key, value string) {
	r.t.Helper()
	path := filepath.Join(r.repo, qualificationDir, "upstream.txt")
	line := regexp.MustCompile(`(?m)^` + key + `=.*$`)
	r.write(path, line.ReplaceAllString(r.read(path), key+"="+value), 0o600)
}

// recommit commits what changed and clones the commit again.
func (r *rig) recommit() {
	r.t.Helper()
	r.git("commit", "-q", "-a", "-m", "b")
	r.committed += "-again"
	r.git("clone", "-q", ".", r.committed)
}

// observations writes what a run that passes every tracked case observes.
func (r *rig) observations(but ...string) {
	r.t.Helper()
	var seen []observation
	for _, c := range trackedCases(r.t, 0).Cases {
		o := observation{ID: c.ID, Observed: observed{Stored: c.Stored, Quarantined: c.Quarantined}}
		for _, s := range c.Steps {
			step := observedStep{Acknowledged: s.Expect.Acknowledged, Refused: s.Expect.Refused, Retried: map[string]uint64{}}
			if s.Expect.MinRetries > 0 {
				step.Retried[s.Expect.Retried[0]] = s.Expect.MinRetries
			}
			for _, status := range s.Expect.Statuses {
				step.Exchanges = append(step.Exchanges, exchange{Status: status, Times: 1})
			}
			for _, kind := range s.Expect.Failures {
				step.Exchanges = append(step.Exchanges, exchange{Failure: kind, Times: 1})
			}
			o.Observed.Steps = append(o.Observed.Steps, step)
		}
		if strings.Join(but, "") != c.ID {
			seen = append(seen, o)
		}
	}
	if err := writeObservations(r.seen, seen); err != nil {
		r.t.Fatal(err)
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
	cmd := r.command("bash", r.script, "--asset", r.asset, "--out", r.out)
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
// go built that commit's files and no other, and whose cases were that
// commit's.
func (r *rig) expectTheCommit(status int, text string, res *result) {
	r.t.Helper()
	if status != 0 || res == nil {
		r.t.Fatalf("exit %d, a result %v; want 0 and one:\n%s", status, res != nil, text)
	}
	head, err := r.command("git", "-C", r.committed, "rev-parse", "HEAD").Output()
	if err != nil {
		r.t.Fatal(err)
	}
	if res.Tree != strings.TrimSpace(string(head)) || len(res.Results) != 8 {
		r.t.Errorf("the result names tree %q and holds %d cases, want %q and the 8 tracked ones", res.Tree, len(res.Results), head)
	}
	if out, err := r.command("diff", "-r", "-x", ".git", r.committed, r.source).CombinedOutput(); err != nil {
		r.t.Errorf("what was built is not the commit: %v\n%s", err, out)
	}
	set := filepath.Join(r.committed, qualificationDir)
	for name, got := range map[string]string{"cases.json": res.CasesDigest, "collector.yaml.tmpl": res.CollectorDigest} {
		if want := fmt.Sprintf("%x", sha256.Sum256([]byte(r.read(filepath.Join(set, name))))); got != want {
			r.t.Errorf("the %s read has digest %s, the commit's %s", name, got, want)
		}
	}
	if got := r.read(r.built); got != "build ./"+qualificationDir+"/harness\n" {
		r.t.Errorf("go ran as %q, want one build of the harness", got)
	}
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

// TestTheScriptRunsEveryCase: with the harness itself and a stand-in for the
// collector in the asset, the script starts the collector for each case and
// its result passes them all, holds the digests a qualification result needs
// and names neither the product nor a path of this machine.
func TestTheScriptRunsEveryCase(t *testing.T) {
	r := newRig(t)
	binary, _ := writeCollector(t)
	r.pin(r.read(binary))
	r.realHarness()
	r.recommit()
	status, text, res := r.qualify()
	r.expectTheCommit(status, text, res)
	raw := r.read(r.out)
	if !sha256Hex.MatchString(res.CasesDigest) || !treeHex.MatchString(res.Tree) || res.Ran.BinarySHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(r.read(binary)))) {
		t.Errorf("the result names cases %q, tree %q and binary %q", res.CasesDigest, res.Tree, res.Ran.BinarySHA256)
	}
	for _, name := range []string{brand.Slug, brand.OTelNamespace, brand.ModulePath, os.TempDir(), r.repo} {
		if strings.Contains(raw, name) {
			t.Errorf("the result holds %q", name)
		}
	}
	if left := processesNaming(t, filepath.Dir(r.repo)); left != "" {
		t.Errorf("a process of the run is left:\n%s", left)
	}
}

// TestTheScriptsStatusIsTheReports: a case the harness did not observe is
// unknown and ends the script with 3, and one that failed ends it with 1, each
// with a result that says so.
func TestTheScriptsStatusIsTheReports(t *testing.T) {
	r := newRig(t)
	r.observations("overloaded")
	status, text, res := r.qualify()
	if status != 3 || res == nil || res.Results[5].ID != "overloaded" || res.Results[5].Verdict != verdictUnknown {
		t.Errorf("exit %d; want 3 and a result where overloaded is unknown:\n%s", status, text)
	}
	r = newRig(t)
	r.write(r.seen, strings.Replace(r.read(r.seen), `"stored":[1,2,3]`, `"stored":[1,3]`, 1), 0o600)
	status, text, res = r.qualify()
	if status != 1 || res == nil || res.Results[0].Verdict != verdictFail {
		t.Errorf("exit %d; want 1 and a result where accept failed:\n%s", status, text)
	}
}

// TestACleanRunLeavesAResult: a run whose tree stood still writes the result,
// naming the commit that ran, though an ignored workspace file lies in the
// tree, and takes the large copies away.
func TestACleanRunLeavesAResult(t *testing.T) {
	r := newRig(t)
	r.write(filepath.Join(r.repo, "go.work"), "not a workspace\n", 0o600)
	status, text, res := r.qualify()
	r.expectTheCommit(status, text, res)
	_, rest, _ := strings.Cut(text, "work directory ")
	work, _, _ := strings.Cut(rest, "\n")
	if !exists(t, filepath.Join(work, "observed.jsonl")) || exists(t, filepath.Join(work, "collector")) || exists(t, filepath.Join(work, "src")) {
		t.Errorf("the work directory %q keeps the wrong files", work)
	}
}

// TestAnAssetThatIsNotThePinnedOneLeavesNoResult: the archive, or the binary
// in it, is not the one upstream.txt pins or holds no collector, and nothing is
// built.
func TestAnAssetThatIsNotThePinnedOneLeavesNoResult(t *testing.T) {
	for name, c := range map[string]struct {
		change func(r *rig)
		says   string
	}{
		"another archive": {func(r *rig) { r.write(r.asset, r.read(r.asset)+"x", 0o600) }, "the copy of the asset has sha256"},
		"another binary": {func(r *rig) {
			r.pinAsset(r.packed(tar.Header{Typeflag: tar.TypeReg, Name: "otelcol-contrib", Linkname: "another"}))
			r.recommit()
		}, "the collector has sha256 " + fmt.Sprintf("%x", sha256.Sum256([]byte("another")))},
		"no collector": {func(r *rig) {
			r.pinAsset(r.packed(tar.Header{Typeflag: tar.TypeReg, Name: "README.md", Linkname: "x"}))
			r.recommit()
		}, "holds no otelcol-contrib"},
		"a link for the collector": {func(r *rig) {
			r.pinAsset(r.packed(tar.Header{Typeflag: tar.TypeSymlink, Name: "otelcol-contrib", Linkname: "/bin/ls"}))
			r.recommit()
		}, "no plain file"},
		"no archive": {func(r *rig) { r.asset += ".gone" }, "upstream.txt names otelcol-contrib_0.167.0_darwin_arm64.tar.gz"},
		"no binary digest pinned": {func(r *rig) { r.pinLine("binary_sha256", ""); r.recommit() },
			"pins no binary_sha256 yet. The collector in the pinned asset has sha256 " + fmt.Sprintf("%x", sha256.Sum256([]byte("#!/bin/bash\nexit 1\n")))},
		"no asset digest pinned": {func(r *rig) { r.pinLine("asset_sha256", ""); r.recommit() }, "names no single asset_sha256"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.change(r)
			r.refused(c.says)(r.qualify())
			if exists(t, r.built) {
				t.Error("the harness was built for a collector that is not the pinned one")
			}
		})
	}
}

// TestAnAssetReplacedAfterItWasHashedDoesNotRun: another archive takes the
// place of the pinned one once its digest was read, and the run goes on with
// its own copy.
func TestAnAssetReplacedAfterItWasHashedDoesNotRun(t *testing.T) {
	r := newRig(t)
	r.write(r.atBuild, "echo another >'"+r.asset+"'\n", 0o600)
	r.expectTheCommit(r.qualify())
}

// TestACopyChangedInTheRunLeavesNoResult: the run's own copy of the collector
// or of its asset is another by the end, so what ran is not known.
func TestACopyChangedInTheRunLeavesNoResult(t *testing.T) {
	for file, says := range map[string]string{"otelcol-contrib": "the collector that ran has sha256", "asset.tar.gz": "the asset that ran has sha256"} {
		r := newRig(t)
		r.write(r.during, `copy="$(dirname "$0")/../collector/`+file+`"; [ -f "$copy" ] || exit 9; rm -f "$copy"; echo another >"$copy"`+"\n", 0o600)
		r.refused(says)(r.qualify())
	}
}

// TestAHarnessThatFailsLeavesNoResult: the cases ended before their time.
func TestAHarnessThatFailsLeavesNoResult(t *testing.T) {
	r := newRig(t)
	r.write(r.during, "exit 7\n", 0o600)
	r.refused("the cases did not run")(r.qualify())
}
