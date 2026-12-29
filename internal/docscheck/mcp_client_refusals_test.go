package docscheck

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
)

// mcpCheckFiles is what the check reads of the tree it runs in.
var mcpCheckFiles = []string{
	mcpClientScript,
	"scripts/tool-versions.env",
	"scripts/lib/python-env.sh",
	mcpCheckUpstream,
	"adapters/mcp/qualification/cases.json",
	"examples/connect-a-filesystem-server/plane.yaml",
	"examples/connect-a-filesystem-server/package-lock.json",
	"examples/connect-a-filesystem-server/client/drive.py",
	"examples/connect-a-filesystem-server/client/uv.lock",
	"examples/starter-packs/approval-for-writes/policy.json",
}

const mcpCheckUpstream = "adapters/mcp/qualification/upstream.txt"

// mcpCheckStandIns are the commands the check starts, as stand-ins that
// install, serve and judge nothing. @STATE@ is the rig's own directory: up is
// there while a plane would answer, built once anything was built, judged holds
// the arguments of the judge, and judge and session the statuses the judge and
// the client's stdio session exit with. git, tar and the text tools are real.
var mcpCheckStandIns = map[string]string{
	"bin/curl": "#!/bin/bash\n[[ -e '@STATE@/up' ]]\n",
	"bin/npm":  "#!/bin/bash\n",
	"bin/node": `#!/bin/bash
. '@STATE@/versions'
if [[ "$1" == --version ]]; then echo "v${NODE_VERSION}"; else echo "${server_version}"; fi
`,
	"bin/uv": `#!/bin/bash
. '@STATE@/versions'
if [[ "$1" == --version ]]; then echo "uv ${UV_VERSION}"; exit; fi
mkdir -p "${UV_PROJECT_ENVIRONMENT}/bin" && cp '@STATE@/python' "${UV_PROJECT_ENVIRONMENT}/bin/python"
`,
	"bin/go": `#!/bin/bash
case "$*" in
  "mod verify") ;;
  "-C "*" env GOVERSION") echo go0 ;;
  "-C "*" build -o "*)
    : >'@STATE@/built'
    [[ "$6" != . ]] || set -- "${@:1:5}" "$2"
    for package in "${@:6}"; do mkdir -p "$5" && cp '@STATE@/program' "$5/${package##*/}" || exit 1; done
    ;;
  *) echo "stand-in go: unexpected arguments: $*" >&2; exit 64 ;;
esac
`,
	// Every program the check builds. A step a test wrote a file for runs that
	// file in its place.
	"program": `#!/bin/bash
step="$1 ${2-}"
if [[ -f "@STATE@/steps/${step}" ]]; then . "@STATE@/steps/${step}"; exit; fi
serve() { for _ in $(seq 1 1200); do sleep 0.1; done; exit 1; }
case "${step}" in
  "policy keygen") printf 'key_id: k\npublic_key: p\n' ;;
  "collect --listen") trap 'exit 0' TERM; serve ;;
  "run --config") trap 'rm "@STATE@/up"; exit 0' TERM; : >'@STATE@/up'; serve ;;
  "doctor --config") echo "14 tool(s) listed, 14 classified, 0 unclassified" ;;
  "setup apply") echo '{"url": "http://plane"}' >../project/.mcp.json ;;
  "setup verify") echo "result: shown" ;;
  "setup undo") cp ../original.json ../project/.mcp.json ;;
esac
`,
	"python": `#!/bin/bash
. '@STATE@/versions'
if [[ "$2" == -c ]]; then
  code="$3"
  shift 3
  case "${code}" in
    *socket*) echo $((20000 + $$ % 20000)) ;;
    *importlib.metadata*) echo "${client_version}" ;;
    *'.get(sys.argv[1], ""))'*) [[ "$1" != text ]] || echo "read through the plane" ;;
    *mcpServers*) grep -o 'http://[a-z]*' "$1"; : >"$2" ;;
    *file_kind*) echo a-client ;;
    *'"approval", "end"'*) ;;
    *) echo "stand-in python: unexpected program: ${code}" >&2; exit 64 ;;
  esac
  exit
fi
shift 2
case "$1" in
  steps) printf 'list\t{"do": "list"}\n' ;;
  ask)
    [[ "$*" != *client.json* ]] || : >'@STATE@/up'
    while read -r _; do echo '{}'; done
    [[ "$*" != *client.json* ]] || { rm '@STATE@/up'; exit "$(<'@STATE@/session')"; }
    ;;
  judge)
    echo "$*" >'@STATE@/judged'
    while [[ $# -gt 0 ]]; do [[ "$1" != --out ]] || echo judged >"$2"; shift; done
    exit "$(<'@STATE@/judge')"
    ;;
esac
`,
}

// mcpCheck is a repository of its own that holds the check at one commit, with
// the stand-ins before any other command. out is where a result would go.
type mcpCheck struct {
	t                    *testing.T
	repo, state, out     string
	env                  []string
	clientVer, serverVer string
}

func newMCPCheck(t *testing.T) *mcpCheck {
	t.Helper()
	dir := t.TempDir()
	r := &mcpCheck{t: t, repo: filepath.Join(dir, "repo"), state: filepath.Join(dir, "state"), out: filepath.Join(dir, "result.json")}
	for _, d := range []string{filepath.Join(r.state, "bin"), filepath.Join(r.state, "steps"), filepath.Join(dir, "tmp"),
		filepath.Join(r.repo, "examples", "evidence-report")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, rel := range mcpCheckFiles {
		raw, err := os.ReadFile(filepath.Join(repoRoot(t), rel)) //nolint:gosec // G304: a path this repository names
		if err != nil {
			t.Fatal(err)
		}
		r.write(filepath.Join(r.repo, rel), string(raw))
	}
	r.write(filepath.Join(r.repo, "examples", "evidence-report", "main.go"), "package main\n")
	for name, body := range mcpCheckStandIns {
		writeExecutable(t, filepath.Join(r.state, name), strings.ReplaceAll(body, "@STATE@", r.state))
	}
	upstream := readMaybe(t, filepath.Join(r.repo, mcpCheckUpstream))
	versions := regexp.MustCompile(`(?m)^(client|server)_version=.*$`).FindAllString(upstream, -1)
	if len(versions) != 2 {
		t.Fatalf("%s names the versions %q, want the client's and the server's", mcpCheckUpstream, versions)
	}
	r.clientVer = strings.TrimPrefix(versions[0], "client_version=")
	r.serverVer = strings.TrimPrefix(versions[1], "server_version=")
	r.write(filepath.Join(r.state, "versions"), readMaybe(t, filepath.Join(r.repo, "scripts", "tool-versions.env"))+strings.Join(versions, "\n")+"\n")
	r.write(filepath.Join(r.state, "judge"), "0\n")
	r.write(filepath.Join(r.state, "session"), "0\n")
	r.env = append(gitEnv(t), "PATH="+filepath.Join(r.state, "bin")+":"+os.Getenv("PATH"), "TMPDIR="+filepath.Join(dir, "tmp"),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.invalid", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.invalid")
	r.shell("git init -q --template= && mkdir -p .git/info && git add -f . && git commit -q -m a")
	return r
}

func (r *mcpCheck) write(path, text string) {
	r.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// step has text run in the place of one step of every program the check builds.
func (r *mcpCheck) step(name, text string) {
	r.t.Helper()
	r.write(filepath.Join(r.state, "steps", name), text+"\n")
}

// shell runs text in the repository and returns what it printed.
func (r *mcpCheck) shell(text string) string {
	r.t.Helper()
	cmd := exec.Command("/bin/bash", "-c", text) //nolint:gosec // G204: text this test names
	cmd.Dir, cmd.Env = r.repo, r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("%s: %v\n%s", text, err, out)
	}
	return strings.TrimSpace(string(out))
}

// run runs the check and returns its exit status and output. A check that
// hangs is a failure of the test.
func (r *mcpCheck) run(args ...string) (int, string) {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(r.t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/bash", append([]string{filepath.Join(r.repo, mcpClientScript)}, args...)...) //nolint:gosec // G204: a staged copy of the repository's script
	cmd.Env, cmd.WaitDelay = r.env, 30*time.Second
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ctx.Err() != nil || err != nil && !errors.As(err, &exit) {
		r.t.Fatalf("the check did not run to its end: %v, %v\n%s", err, ctx.Err(), out)
	}
	return cmd.ProcessState.ExitCode(), string(out)
}

// has reports whether something is at path, a link that leads nowhere included.
func (r *mcpCheck) has(path string) bool {
	r.t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		r.t.Fatal(err)
	}
	return err == nil
}

func (r *mcpCheck) built() bool { return r.has(filepath.Join(r.state, "built")) }

// refuses runs the check, which must exit 1 with a last line that is its own
// and says says, and leave no result.
func (r *mcpCheck) refuses(says string, args ...string) {
	r.t.Helper()
	status, out := r.run(args...)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if last := lines[len(lines)-1]; status != 1 || !strings.HasPrefix(last, "check-mcp-client: "+says) {
		r.t.Errorf("exit %d, want 1 and a last line that says %q:\n%s", status, says, out)
	}
	if r.has(r.out) {
		r.t.Error("a refused run left a result")
	}
}

// TestTheMCPClientCheckOverStandInsPasses is the control of the tests below:
// with nothing planted the check passes, and with --out the judge is handed the
// commit and writes the result.
func TestTheMCPClientCheckOverStandInsPasses(t *testing.T) {
	for _, qualifies := range []bool{false, true} {
		t.Run(map[bool]string{false: "without --out", true: "with --out"}[qualifies], func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			var args []string
			if qualifies {
				args = []string{"--out", r.out}
			}
			status, out := r.run(args...)
			if status != 0 || !strings.Contains(out, "\ncheck-mcp-client: ok: ") {
				t.Fatalf("exit %d, want 0 and ok:\n%s", status, out)
			}
			judged := readMaybe(t, filepath.Join(r.state, "judged"))
			if !strings.HasPrefix(judged, "judge --cases ") {
				t.Errorf("the judge was run as %q", judged)
			}
			if named := strings.Contains(judged, " --out "+r.out+" ") && strings.Contains(judged, " --tree "+r.shell("git rev-parse HEAD")+" "); named != qualifies {
				t.Errorf("the judge was handed a result to write at the commit: %v, want %v: %s", named, qualifies, judged)
			}
			if r.has(r.out) != qualifies {
				t.Errorf("a result was left: %v, want %v", !qualifies, qualifies)
			}
		})
	}
}

// TestTheMCPClientCheckRefusesItsArguments: nothing is built for a command line
// the check does not know, or an --out it could not write.
func TestTheMCPClientCheckRefusesItsArguments(t *testing.T) {
	const usage = "usage: check-mcp-client.sh [--out <result.json>]"
	for name, c := range map[string]struct {
		args []string
		says string
	}{
		"--out and no file":       {[]string{"--out"}, usage},
		"--out and an empty name": {[]string{"--out", ""}, "--out names no file"},
		"a file and no --out":     {[]string{"result.json"}, usage},
		"an empty argument":       {[]string{""}, usage},
		"an argument more":        {[]string{"--out", "result.json", "more"}, usage},
		"no such directory":       {[]string{"--out", "/nonexistent/result.json"}, "there is no directory for /nonexistent/result.json"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			r.refuses(c.says, c.args...)
			if r.built() {
				t.Error("the programs were built")
			}
		})
	}
}

// TestTheMCPClientCheckRefusesAResultPathThatIsTaken: a file at --out, or a link
// wherever it leads, ends the check before it builds anything, and stays.
func TestTheMCPClientCheckRefusesAResultPathThatIsTaken(t *testing.T) {
	for name, c := range map[string]struct{ file, link bool }{
		"a file":                    {file: true},
		"a link to a file":          {file: true, link: true},
		"a link that leads nowhere": {link: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			target := r.out
			if c.link {
				target = filepath.Join(t.TempDir(), "target")
				if err := os.Symlink(target, r.out); err != nil {
					t.Fatal(err)
				}
			}
			if c.file {
				r.write(target, "earlier")
			}
			status, out := r.run("--out", r.out)
			if status != 1 || !strings.Contains(out, "/result.json already exists; name another --out\n") {
				t.Errorf("exit %d, want 1 and the path named:\n%s", status, out)
			}
			if !r.has(r.out) || r.has(target) != c.file || c.file && readMaybe(t, target) != "earlier" {
				t.Error("what was at the path, or where it leads, changed")
			}
			if r.built() {
				t.Error("the programs were built")
			}
		})
	}
}

// TestTheMCPClientCheckFailsOnAProblemOutsideTheCases: every case passed, and
// something else was not as it should be. The check fails with that as its last
// word, and a run with --out does not hand the judge a result to write.
func TestTheMCPClientCheckFailsOnAProblemOutsideTheCases(t *testing.T) {
	const undone = "the client's file is not, byte for byte, the one before setup: "
	for name, c := range map[string]struct{ step, text, says string }{
		"setup verify does not show the calls": {"setup verify", "echo 'result: not shown'; exit 1", "setup verify does not show the client's calls: result: not shown"},
		"setup verify reports nothing":         {"setup verify", ":", "setup verify made no report"},
		"setup undo fails":                     {"setup undo", "cp ../original.json ../project/.mcp.json; exit 1", "setup undo refused to put the client's file back: "},
		"setup undo leaves another file":       {"setup undo", "echo >>../project/.mcp.json", undone},
		"the trail is broken":                  {"trail trail", "exit 1", "the trail is not one unbroken chain per request"},
		"the collector fails as it stops":      {"collect --listen", "trap 'exit 3' TERM; while :; do sleep 0.1; done", "the collector did not stop cleanly"},
		"the first of two problems is named":   {"setup verify", "echo 9 >'@STATE@/session'", "setup verify made no report"},
		"the client's session fails":           {"setup plan", "echo 9 >'@STATE@/session'", "the client did not end its session cleanly:"},
	} {
		for _, qualifies := range []bool{false, true} {
			t.Run(name+map[bool]string{false: "", true: ", with --out"}[qualifies], func(t *testing.T) {
				t.Parallel()
				r := newMCPCheck(t)
				r.step(c.step, strings.ReplaceAll(c.text, "@STATE@", r.state))
				var args []string
				if qualifies {
					args = []string{"--out", r.out}
				}
				r.refuses(c.says, args...)
				if judged := readMaybe(t, filepath.Join(r.state, "judged")); judged == "" || strings.Contains(judged, "--out") {
					t.Errorf("the judge was run as %q, want a run that writes no result", judged)
				}
			})
		}
	}
}

// TestTheMCPClientCheckFailsAsItsJudgeDoes: a case that did not pass, and a judge
// that gave no verdict, each fail the check, and are told apart.
func TestTheMCPClientCheckFailsAsItsJudgeDoes(t *testing.T) {
	for status, says := range map[string]string{
		"3": "a case failed or did not run",
		"1": "the cases were not judged",
		"2": "the cases were not judged",
	} {
		t.Run("the judge exits "+status, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			r.write(filepath.Join(r.state, "judge"), status+"\n")
			r.refuses(says)
		})
	}
}

// TestTheMCPClientCheckRefusesAnExportThatIsNotTheCommit: the repository's own
// attributes or the unpacking change what the check would build, which ends it
// before it builds, or a file of the export changes in the run, which ends it
// before the judge is handed a result to write.
func TestTheMCPClientCheckRefusesAnExportThatIsNotTheCommit(t *testing.T) {
	const policy = "examples/starter-packs/approval-for-writes/policy.json"
	tar, err := exec.LookPath("tar")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct{ before, unpacked, during string }{
		"a file is left out":          {before: "echo 'policy.json export-ignore' >.git/info/attributes"},
		"a setting rewrites them":     {before: "git config core.autocrlf true"},
		"a mode is added":             {unpacked: "chmod u+x " + policy},
		"a file appears":              {unpacked: "echo x >new.go"},
		"a file changes in the run":   {during: "echo >>" + policy},
		"a mode changes in the run":   {during: "chmod u+x " + policy},
		"a file appears in the run":   {during: "echo x >new.go"},
		"a file goes away in the run": {during: "rm " + policy},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			if c.before != "" {
				r.shell(c.before)
			}
			if c.unpacked != "" {
				writeExecutable(t, filepath.Join(r.state, "bin", "tar"), "#!/bin/bash\n'"+tar+"' \"$@\" && cd \"$4\" && "+c.unpacked+"\n")
			}
			if c.during != "" {
				r.step("trail trail", "cd ../src && "+c.during)
			}
			r.refuses("the export is not the commit "+r.shell("git rev-parse HEAD"), "--out", r.out)
			if want := c.during != ""; r.built() != want {
				t.Errorf("the programs were built: %v, want %v", !want, want)
			}
			if judged := readMaybe(t, filepath.Join(r.state, "judged")); judged != "" {
				t.Errorf("the judge was run: %s", judged)
			}
		})
	}
}

// TestTheMCPClientCheckRefusesARunNoCommitNames: with --out the tree, the script
// and the programs have to be those of one commit, at both ends of the run.
func TestTheMCPClientCheckRefusesARunNoCommitNames(t *testing.T) {
	const dirty = "the tree has uncommitted changes, so no commit names what would run"
	unseen := func(rel string) string {
		return "git update-index --assume-unchanged " + rel + " && echo '# changed' >>" + rel
	}
	for name, c := range map[string]struct{ before, during, says string }{
		"a file git does not hold":          {before: "echo x >new.go", says: dirty},
		"a script git was told not to see":  {before: unseen(mcpClientScript), says: mcpClientScript + " is not the commit's"},
		"versions git was told not to see":  {before: unseen("scripts/tool-versions.env"), says: "scripts/tool-versions.env is not the commit's"},
		"a library git was told not to see": {before: unseen("scripts/lib/python-env.sh"), says: "scripts/lib/python-env.sh is not the commit's"},
		"a file changed in the run":         {during: "cd '@REPO@' && echo x >new.go", says: dirty},
		"a commit made in the run":          {during: "git -C '@REPO@' commit -q --allow-empty -m b", says: "the tree moved from "},
		"a program replaced in the run":     {during: `echo '# changed' >>"$0"`, says: "@PROGRAM@ is not the program this run built: "},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			if c.before != "" {
				r.shell(c.before)
			}
			if c.during != "" {
				r.step("trail trail", strings.ReplaceAll(c.during, "@REPO@", r.repo))
			}
			r.refuses(strings.ReplaceAll(c.says, "@PROGRAM@", brand.Gateway), "--out", r.out)
			if want := c.during != ""; r.built() != want {
				t.Errorf("the programs were built: %v, want %v", !want, want)
			}
		})
	}
}

// TestTheMCPClientCheckRefusesAResultUpstreamDoesNotPin: what the run installed
// or locks is not what upstream.txt names. With --out that ends the check, and
// without it the check says so and goes on.
func TestTheMCPClientCheckRefusesAResultUpstreamDoesNotPin(t *testing.T) {
	control := newMCPCheck(t)
	for key, says := range map[string]string{
		"client_version":         "the client is version " + control.clientVer,
		"client_asset_sha256":    "examples/connect-a-filesystem-server/client/uv.lock locks another client",
		"server_version":         "the server is version " + control.serverVer,
		"server_asset_integrity": "examples/connect-a-filesystem-server/package-lock.json locks another server",
	} {
		t.Run(key, func(t *testing.T) {
			t.Parallel()
			r := newMCPCheck(t)
			upstream := filepath.Join(r.repo, mcpCheckUpstream)
			lines := strings.Split(readMaybe(t, upstream), "\n")
			at := slices.IndexFunc(lines, func(line string) bool { return strings.HasPrefix(line, key+"=") })
			if at < 0 {
				t.Fatalf("%s names no %s", mcpCheckUpstream, key)
			}
			lines[at] = key + "=0"
			r.write(upstream, strings.Join(lines, "\n"))
			r.shell("git commit -q -a -m b")
			r.refuses("upstream.txt does not pin what would run: "+says, "--out", r.out)
			if judged := readMaybe(t, filepath.Join(r.state, "judged")); judged != "" {
				t.Errorf("the judge was run: %s", judged)
			}
			status, out := r.run()
			if status != 0 || !strings.Contains(out, "check-mcp-client: upstream.txt does not pin what runs, so --out would be refused: "+says+"\n") {
				t.Errorf("without --out: exit %d, want 0 and the difference named:\n%s", status, out)
			}
		})
	}
}
