package docscheck

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// twoAccountsStandIns are the commands scripts/two-accounts.sh runs, as
// stand-ins: sudo runs its command, id names an account other than root, and
// go builds a test binary for a package whose path ends in a_b alone, as go
// test -c writes nothing for a package with no test files; a built program is
// an empty one unless STAND_IN_NOTIFIER says "none". test2json runs
// the binary, logs whose binary ran under which package, reports a pass of
// every listed test and exits as the binary did; the checker of runs logs how
// many events it read. What each binary was told to run, its last argument,
// goes to the file STAND_IN_SELECTED names. The build, the binary and the
// checker pass unless the variable named after each gives another status, so a
// run fails by the script's own refusals or by the one status a case sets.
var twoAccountsStandIns = map[string]string{
	"sudo": "#!/bin/sh\n[ \"$1\" = -n ] && shift\nexec \"$@\"\n",
	"id":   "#!/bin/sh\necho 1000\n",
	"go": `#!/bin/bash
set -eu
case "$1 $2" in
  "build -o")
    [[ "${STAND_IN_NOTIFIER:-}" != fails ]] || exit 1
    [[ "${STAND_IN_NOTIFIER:-}" == none ]] || { : >"$3"; chmod 0755 "$3"; }
    ;;
  "test -c")
    out="" pkg="${*: -1}"
    while [[ $# -gt 0 ]]; do [[ "$1" == -o ]] && out="$2"; shift; done
    [[ "${STAND_IN_BUILD:-0}" == 0 ]] || exit "${STAND_IN_BUILD}"
    if [[ "${pkg}" == *_b ]]; then
      printf '#!/bin/sh\n[ -x "$GUARDANA_TEST_NOTIFIER" ] || exit 65\necho "binary of %s"\nexit "${STAND_IN_BINARY:-0}"\n' "${pkg}" >"${out}"
      chmod 0755 "${out}"
    fi
    ;;
  "list -f") pwd ;;
  "tool test2json")
    pkg="$5"
    shift 5
    printf '%s %s\n' "${pkg}" "${*: -1}" >>"${STAND_IN_SELECTED:-/dev/null}"
    rc=0
    said="$("$@")" || rc=$?
    printf '%s ran %s\n' "${pkg}" "${said}" >>"${STAND_IN_LOG}"
    printf '{"Action":"run","Package":"%s","Test":"TestX"}\n{"Action":"pass","Package":"%s","Test":"TestX"}\n{"Action":"pass","Package":"%s"}\n' "${pkg}" "${pkg}" "${pkg}"
    exit "${rc}"
    ;;
  "run scripts/check-runs.go")
    printf 'checked %d events\n' "$(grep -c .)" >>"${STAND_IN_LOG}"
    exit "${STAND_IN_CHECKER:-0}"
    ;;
  *) echo "stand-in go: unexpected arguments: $*" >&2; exit 64 ;;
esac
`,
}

// runTwoAccounts runs scripts/two-accounts.sh over the stand-ins and the list
// of expected runs, with env added, and returns what the script printed, what
// the stand-ins logged and the script's error.
func runTwoAccounts(t *testing.T, runs string, env ...string) (out, ran string, err error) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(filepath.Join(dir, "scripts"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(bin, 0o750); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "two-accounts.sh"))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"scripts/two-accounts.sh": string(script), "scripts/expected-runs.txt": runs}
	for name, body := range twoAccountsStandIns {
		files["bin/"+name] = body
	}
	for name, body := range files {
		writeExecutable(t, filepath.Join(dir, name), body)
	}
	log := filepath.Join(dir, "ran.log")
	cmd := exec.Command("/bin/bash", filepath.Join(dir, "scripts", "two-accounts.sh")) //nolint:gosec // G204: a staged copy of the repository's script
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "STAND_IN_LOG="+log,
		"GUARDANA_TEST_OTHER_UID=1001", "GUARDANA_TEST_THIRD_UID=1002")
	cmd.Env = append(cmd.Env, env...)
	said, err := cmd.CombinedOutput()
	return string(said), readMaybe(t, log), err
}

// TestTwoAccountsRunsEachPackageItsOwnBinary: two packages whose import
// paths differ only by a slash and an underscore, the second with no test
// file in the tagged build, must not share one binary file name, so the
// first package's binary never runs labelled as the second.
func TestTwoAccountsRunsEachPackageItsOwnBinary(t *testing.T) {
	out, ran, err := runTwoAccounts(t, "example.com/m/internal/a_b TestX\nexample.com/m/internal/a/b TestX\n")
	if strings.Contains(ran, "example.com/m/internal/a/b ran binary of example.com/m/internal/a_b") {
		t.Errorf("the binary of example.com/m/internal/a_b ran labelled example.com/m/internal/a/b:\n%s", ran)
	}
	if !strings.Contains(ran, "example.com/m/internal/a_b ran binary of example.com/m/internal/a_b") {
		t.Errorf("the binary of example.com/m/internal/a_b did not run under its own name, so the case examined nothing:\n%s", ran)
	}
	const want = "two-accounts: example.com/m/internal/a/b built no test binary"
	if err == nil || !strings.Contains(out, want) {
		t.Errorf("two-accounts.sh = %v, want a failure saying %q:\n%s", err, want, out)
	}
}

// TestTwoAccountsKeepsEachFailure: a build, a test binary or the checker of
// runs that fails alone, while everything else passes, fails the script, and
// each still hands the checker what was written. Without the notifier's binary,
// which every test binary is handed, no test runs.
func TestTwoAccountsKeepsEachFailure(t *testing.T) {
	const (
		pkg      = "example.com/m/internal/a_b"
		ranOne   = pkg + " ran binary of " + pkg + "\n"
		threeEvs = "checked 3 events\n"
	)
	for _, c := range []struct {
		name, env, ran, says string
		status               int
	}{
		{"everything passes", "STAND_IN_CHECKER=0", ranOne + threeEvs, "", 0},
		{"the checker fails", "STAND_IN_CHECKER=1", ranOne + threeEvs, "", 1},
		{"a test binary fails", "STAND_IN_BINARY=1", ranOne + threeEvs, "two-accounts: a test of " + pkg + " failed", 1},
		{"a build fails", "STAND_IN_BUILD=1", "checked 0 events\n", "two-accounts: " + pkg + " does not build", 1},
		{"the notifier does not build", "STAND_IN_NOTIFIER=fails", "", "two-accounts: the notifier does not build", 1},
		{"the notifier's build writes nothing", "STAND_IN_NOTIFIER=none", "", "two-accounts: the notifier's build wrote no binary", 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			out, ran, err := runTwoAccounts(t, pkg+" TestX\n", c.env)
			status := 0
			if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
				status = exit.ExitCode()
			} else if err != nil {
				t.Fatal(err)
			}
			if status != c.status {
				t.Errorf("two-accounts.sh exited %d, want %d:\n%s", status, c.status, out)
			}
			if ran != c.ran || !strings.Contains(out, c.says) {
				t.Errorf("the stand-ins logged %q and the script said %q; want %q and %q", ran, out, c.ran, c.says)
			}
		})
	}
}

// TestTwoAccountsSelectsEachTopLevelTestOnce: however many subtests of a test
// the list names, and wherever, the binary is asked for the test once and for
// no part of a subtest's name, which is no regular expression.
func TestTwoAccountsSelectsEachTopLevelTestOnce(t *testing.T) {
	const (
		one = "example.com/m/internal/a_b"
		two = "example.com/m/internal/c_b"
	)
	selected := filepath.Join(t.TempDir(), "selected")
	list := strings.Join([]string{
		one + " TestXY",
		one + " TestX/a.*|TestOther",
		one + " TestX",
		two + " TestX",
		one + " TestX/(b)/c$",
		one + " TestX/[",
		two + " TestZ/only_its_subtest",
	}, "\n") + "\n"
	out, _, err := runTwoAccounts(t, list, "STAND_IN_SELECTED="+selected)
	if err != nil {
		t.Fatalf("two-accounts.sh = %v:\n%s", err, out)
	}
	const want = one + " ^(TestXY|TestX)$\n" + two + " ^(TestX|TestZ)$\n"
	if got := readMaybe(t, selected); got != want {
		t.Errorf("the binaries were told to run %q, want %q", got, want)
	}
}
