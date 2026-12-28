#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The negative control of scripts/check-python.sh. It stages the script, its
# pins and the Python project in a scratch tree, plants one thing at a time
# that would make the target examine something other than the commit, and
# requires the script to stop where the case says:
#   lock      a workspace declared at the repository root or above it, a uv
#             configuration beside the project and a project file its lock
#             no longer matches: the first three are not obeyed, the last is
#             refused
#   stand-in  a symbolic link, bytecode, a stub, an extension module, a
#             dot-name below the top and a directory a checker skips by name
#   checks    a file an ignore file names or a directory name hides from the
#             linter, and a nearer or differently named configuration of the
#             linter, the formatter and the type checker
#   runner    a runner that exits 0 without its verdict as the last line, and
#             the client's own runner with a test no list names taken out
#   evidence  a status page naming a test the results lack, a test it names
#             renamed in the client's own suite with its file's count kept, a
#             page naming no test of the suite, and a runner that writes no
#             results, one line fewer than its verdict, or results without the
#             named test on the newer interpreter alone
#   harness   a file of the qualification harness the linter refuses, and,
#             behind a client runner that passes, a failing test of the harness
#             and the harness with a test no list names taken out
# A case that must get past the checks to the runner uses a stand-in runner
# that passes them and a stand-in go that writes two empty commands; the
# cases of the client's own runner build this repository's commands, and every
# case that reaches the results builds this repository's judge of them. Not
# controlled here: that a locked tool is never built from source, that Python
# runs isolated, and that nothing is written into the tree.
set -euo pipefail

_PROBE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_PROBE_DIR}/lib/repo-files.sh"

die() {
  printf 'check-python-probe: %s\n' "$*" >&2
  exit 1
}

root="$(repo_root)"
set -- "${root}"/internal/hookbridge/profiles/*/qualification
harness_dir="${1#"${root}/"}"
[[ -f "${root}/scripts/check-python.sh" && -d "${root}/clients/python" && -d "${root}/${harness_dir}" ]] ||
  die "the script, the project or the harness is missing"
command -v uv >/dev/null 2>&1 || die "uv is not on PATH; make bootstrap installs it"
go_bin="$(command -v go)" || die "go is not on PATH"
# shellcheck source=tool-versions.env
. "${_PROBE_DIR}/tool-versions.env"

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
mkdir "${tmp}/standin" "${tmp}/realgo" "${tmp}/elsewhere"
# The staged tree holds no Go module, so this go builds the repository's own.
printf '#!/usr/bin/env bash\ncd %q && exec %q "$@"\n' "${root}" "${go_bin}" >"${tmp}/realgo/go"
chmod +x "${tmp}/realgo/go"
cat >"${tmp}/standin/go" <<'GO'
#!/usr/bin/env bash
# Stands in for `go build -o <dir>/ ./cmd/...`: two empty commands. The judge
# of the results is built for real.
if [[ "${*: -1}" == scripts/test-report.go ]]; then
  exec "$(dirname "$0")/../realgo/go" "$@"
fi
out=""
while [[ $# -gt 0 ]]; do
  if [[ "$1" == -o ]]; then
    out="$2"
  fi
  shift
done
[[ -n "${out}" ]] || exit 1
printf '#!/bin/sh\n' >"${out}one-gateway"
printf '#!/bin/sh\n' >"${out}one"
chmod +x "${out}one-gateway" "${out}one"
GO
chmod +x "${tmp}/standin/go"

# stage: a fresh copy of what the script reads, without the dot-names and the
# bytecode a developer's own runs may have left in the work tree.
stage() {
  rm -rf "${tmp}/tree"
  mkdir -p "${tmp}/tree/scripts" "${tmp}/tree/clients" "${tmp}/tree/docs"
  cp "${root}/docs/status.md" "${tmp}/tree/docs/"
  cp "${root}/scripts/check-python.sh" "${root}/scripts/build-python-dist.sh" \
    "${root}/scripts/tool-versions.env" "${tmp}/tree/scripts/"
  cp -R "${root}/scripts/lib" "${tmp}/tree/scripts/lib"
  cp -R "${root}/clients/python" "${tmp}/tree/clients/python"
  mkdir -p "$(dirname "${tmp}/tree/${harness_dir}")"
  cp -R "${root}/${harness_dir}" "${tmp}/tree/${harness_dir}"
  find "${tmp}/tree/clients/python" "${tmp}/tree/${harness_dir}" -mindepth 1 \
    \( -name '.*' -o -name __pycache__ \) -prune -exec rm -rf {} +
  tree="${tmp}/tree"
  project="${tree}/clients/python"
  harness="${tree}/${harness_dir}"
}

# plant <path in the project> [<content>]
plant() {
  mkdir -p "$(dirname "${project}/$1")"
  printf '%b' "${2-}" >"${project}/$1"
}

# runner <line>: a stand-in runner that passes the linter, the formatter and
# the type checker and writes <line>, {v} in it being the interpreter's own
# version. The tests of the real runner go, since they import its names. What
# results planted in the tree it writes as its own, the same {v} filled in.
runner() {
  rm -f "${project}/tests/test_gate.py"
  cat >"${project}/run_tests.py" <<PY
"""Stands in for the runner."""

import platform
import sys
from pathlib import Path

LINE = "$1"
VERSION = platform.python_version()
PLANTED = Path(__file__).resolve().parents[2]
for planted in (PLANTED / f"results-{VERSION}", PLANTED / "results"):
    if planted.is_file():
        text = planted.read_text().replace("{v}", VERSION)
        Path(sys.argv[sys.argv.index("--results") + 1]).write_text(text)
        break
sys.stdout.write(LINE.format(v=VERSION))
PY
}

# results <file> <test>...: plants results in which each test of the stand-in
# class passed.
results() {
  local file="$1" name
  shift
  {
    printf '{"suite": "clients/python", "runtime": "{v}"}\n'
    for name in "$@"; do
      printf '{"file": "clients/python/tests/test_it.py", "test": "It.%s", "result": "pass"}\n' "${name}"
    done
    printf '{"ran": %d}\n' "$#"
  } >"${tree}/${file}"
}

# page <evidence>: a status page whose one checklist names it.
page() {
  printf '# Status\n\n## Details\n\n### row-a\n\nPromotion checklist:\n\n- adversarial: %s\n- bounds: %s\n- fail-closed: %s\n- formats: n/a: it owns no versioned format\n- docs: [a](a.md)\n- qualification: n/a: no qualification run applies here\n- limits: none known\n' \
    "$1" "$1" "$1" >"${tree}/docs/status.md"
}

cases=0
failed=0
# stops <what the script must say> <name> [<directory of go>]: runs the staged
# script, which must exit 1 and say it.
stops() {
  local needle="$1" name="$2" out rc=0
  out="$(PATH="${3-"${tmp}/standin"}:${PATH}" /bin/bash "${tree}/scripts/check-python.sh" 2>&1)" || rc=$?
  cases=$((cases + 1))
  if [[ ${rc} -ne 1 ]]; then
    printf 'FAIL %s: wanted exit 1, got %d: %s\n' "${name}" "${rc}" "${out: -400}" >&2
    failed=$((failed + 1))
  elif [[ "${out}" != *"${needle}"* ]]; then
    printf 'FAIL %s: nothing said "%s": %s\n' "${name}" "${needle}" "${out: -400}" >&2
    failed=$((failed + 1))
  else
    printf 'ok   %s\n' "${name}"
  fi
}

silent="the runner's last line is not its verdict"
pass='5 tests, 0 skipped, every required test ran'

# The lock: each of the first three gets as far as the runner, which it would
# not if uv had obeyed what was planted, since no other lock exists.
stage
runner ""
printf '[tool.uv.workspace]\nmembers = ["clients/python"]\n' >"${tree}/pyproject.toml"
stops "${silent}" "a workspace at the repository root does not take the project's lock away"
stage
runner ""
printf '[tool.uv.workspace]\nmembers = ["tree/clients/python"]\n' >"${tmp}/pyproject.toml"
stops "${silent}" "a workspace above the repository does not either"
rm -f "${tmp}/pyproject.toml"
stage
runner ""
plant uv.toml 'required-version = "==0.0.1"\n'
stops "${silent}" "a uv configuration beside the project is not read"
stage
sed 's/^version = ".*"$/version = "9.9.9"/' "${root}/clients/python/pyproject.toml" >"${project}/pyproject.toml"
stops "the locked tools could not be installed" "a project file the lock does not match"

# What would stand in for a source, or hide from a check and still be imported.
stage
ln -s "${tmp}/elsewhere" "${project}/src/vendor"
stops "./src/vendor" "a symbolic link"
stage
plant src/socketserver.pyc
stops "./src/socketserver.pyc" "bytecode with no source beside it"
stage
plant tests/__pycache__/test_wire.cpython-314.pyc
stops "./tests/__pycache__/test_wire.cpython-314.pyc" "bytecode in a cache directory"
stage
plant tests/test_wire.pyi
stops "./tests/test_wire.pyi" "a stub beside a source"
stage
plant src/fast.abi3.so
stops "./src/fast.abi3.so" "an extension module"
stage
plant tests/.hidden/mod.py
stops "./tests/.hidden" "a dot-name below the top"
stage
plant src/node_modules/mod.py
stops "./src/node_modules" "a directory the type checker skips: node_modules"
stage
plant tests/site-packages/mod.py
stops "./tests/site-packages" "a directory the type checker skips: site-packages"

# The checks read every file, under the project file alone.
unused='"""Planted."""\n\nimport os\n'
stage
plant tests/planted.py "${unused}"
plant .ignore 'planted.py\n'
stops "ruff check found problems" "a file an ignore file names is linted"
stage
plant tests/dist/planted.py "${unused}"
stops "ruff check found problems" "a directory the linter skips by default is linted"
stage
plant tests/planted.py "${unused}"
plant .ruff.toml 'extend = "pyproject.toml"\n[lint]\nselect = ["E9"]\n'
stops "ruff check found problems" "a linter configuration of another name is not obeyed"
stage
plant tests/planted.py '"""Planted."""\n\nX = '"'a'"'\n'
plant .ruff.toml 'extend = "pyproject.toml"\n[format]\nexclude = ["planted.py"]\n'
stops "ruff format would change files" "a formatter configuration of another name is not obeyed"
stage
plant tests/planted.py '"""Planted."""\n\nBAD: int = "x"\n'
plant mypy.ini '[mypy]\nfiles = src, tests, run_tests.py, check_wheel.py\nmypy_path = src, .\nignore_errors = True\n'
stops "mypy found problems" "a type checker configuration of another name is not obeyed"

# The runner's verdict is its last line, whole, for the interpreter that ran.
stage
runner ""
stops "${silent}" "a runner that exits 0 and says nothing"
stage
runner "run_tests: python 0.0.0: ${pass}\\n"
stops "${silent}" "a runner with another interpreter's verdict"
stage
runner "run_tests: python {v}: 0 tests, 0 skipped, every required test ran\\n"
stops "${silent}" "a runner that claims no test and a pass"
stage
runner "run_tests: python {v}: 5 tests, 1 skipped, every required test ran\\n"
stops "${silent}" "a runner that reports a skip"
stage
runner "run_tests: python {v}: 5 tests, 0 skipped, 2 required test(s) did not run\\n"
stops "${silent}" "a runner whose line begins as a verdict and ends otherwise"
stage
runner "run_tests: python {v}: ${pass}\\nand more\\n"
stops "${silent}" "a runner that writes a line after its verdict"

# The runner itself, over the staged tests: with one test gone its verdict
# names the file's count and nothing else. The wanted number is read from the
# runner, so a test added to the file does not change this script.
stage
ln -s "${root}/testdata" "${tree}/testdata"
ln -s "${root}/api" "${tree}/api"
want="$(sed -n 's/^    "tests\/test_versions\.py": \([0-9]*\),$/\1/p' "${project}/run_tests.py")"
[[ "${want}" =~ ^[1-9][0-9]*$ ]] || die "the runner gives test_versions.py no count"
perl -0pi -e 's/\n    def test_an_answer_with_no_decision_is_left_to_its_outcome\(.*?(?=\n\n|\z)/\n/s; s/\n+\z/\n/' \
  "${project}/tests/test_versions.py"
stops "run_tests: python ${CLIENT_PYTHON_FLOOR_VERSION}: tests/test_versions.py: want ${want}, ran $((want - 1))"$'\n' \
  "a test no list names taken out" "${tmp}/realgo"

# The evidence. Each stand-in's verdict is a pass, so that only the judge of
# its results can refuse the run; the harness's case below is the control in
# which the same page and results are taken.
five=(test_a test_b test_c test_d test_e)
held="\`clients/python/tests/test_it.py\` \`It.test_a\`"
unproved="EVIDENCE NOT PASSED clients/python/tests/test_it.py It.test_a: it did not run"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held}"
stops "python ${CLIENT_PYTHON_FLOOR_VERSION}: the runner wrote no results" "a runner that writes no results"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held/test_a/test_gone}"
results results "${five[@]}"
stops "EVIDENCE NOT PASSED clients/python/tests/test_it.py It.test_gone: it did not run" "a page naming a test the suite lacks"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "\`internal/a\` \`TestA\`"
results results "${five[@]}"
stops "the evidence names no test of clients/python" "a page naming no test of the suite"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held}"
results results "${five[@]:0:4}"
stops "the results do not hold the 5 tests of the runner's verdict" "results one line short of the verdict"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held}"
results results "${five[@]}"
results "results-${CLIENT_PYTHON_VERSION}" test_z "${five[@]:1}"
stops "clients/python on ${CLIENT_PYTHON_VERSION}: ${unproved}" "a named test the newer interpreter alone did not run"

# The client's own suite, with a named test renamed and its file's count kept:
# no list of the runner names this test, so its verdict is a pass.
stage
ln -s "${root}/testdata" "${tree}/testdata"
ln -s "${root}/api" "${tree}/api"
page "\`clients/python/tests/test_versions.py\` \`DecisionVersions.test_an_answer_with_no_decision_is_left_to_its_outcome\`"
perl -pi -e 's/def test_an_answer_with_no_decision_is_left_to_its_outcome\(/def test_renamed(/' "${project}/tests/test_versions.py"
grep -q 'def test_renamed(' "${project}/tests/test_versions.py" || die "the edit renamed no test"
stops "EVIDENCE NOT PASSED clients/python/tests/test_versions.py DecisionVersions.test_an_answer_with_no_decision_is_left_to_its_outcome: it did not run" \
  "a named test renamed with its file's count kept" "${tmp}/realgo"

# The harness: its linter refuses a file, and a failing test of it fails the
# target although the client's runner passed.
stage
printf '"""Planted."""\n\nimport os\n' >"${harness}/tests/planted.py"
stops "ruff check found problems in the harness" "a harness file the linter refuses"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held}"
results results "${five[@]}"
printf '"""Planted."""\n\nimport unittest\n\n\nclass Planted(unittest.TestCase):\n    def test_planted(self) -> None:\n        self.fail("planted")\n' \
  >"${harness}/tests/test_planted.py"
stops "the harness's tests failed" "a failing test of the harness"
stage
runner "run_tests: python {v}: ${pass}\\n"
page "${held}"
results results "${five[@]}"
want="$(sed -n 's/^    "tests\/test_commands\.py": \([0-9]*\),$/\1/p' "${harness}/run_tests.py")"
[[ "${want}" =~ ^[1-9][0-9]*$ ]] || die "the harness's runner gives test_commands.py no count"
perl -0pi -e 's/\n\n    def test_a_file_already_there_is_not_written_over\(.*?(?=\n\n)//s' "${harness}/tests/test_commands.py"
stops "harness_tests: python ${CLIENT_PYTHON_FLOOR_VERSION}: tests/test_commands.py: want ${want}, ran $((want - 1))"$'\n' \
  "a harness test no list names taken out"

[[ ${failed} -eq 0 ]] || die "${failed} of ${cases} cases did not go as named"
printf 'check-python-probe: %d cases, each stopped as named\n' "${cases}"
