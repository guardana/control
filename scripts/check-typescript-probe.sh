#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The negative control of scripts/check-typescript.sh. It stages the script,
# its pins, the client and the fixture directories in a scratch tree,
# requires the clean staged tree to pass, then plants one thing at a time and
# requires the script to stop where the case says:
#   node      another node version, and no node at all
#   fixtures  a wrong expected digest, a fixture file deleted, a case
#             directory gone, an empty vector file, a wrong notice id in a
#             port suite and a port suite gone
#   client    a client that ignores an execution's expiry
#   runner    a vector no test runs, a skipped test, a port case marked run
#             without its check, a format whose reader is named and not
#             called, a format reader that is not the one src exports, a
#             test no list names taken out or added, a test file gone or
#             without a count, and a runner that exits 0 without its verdict
#             as the last line
#   source    a symbolic link, a .js file, a declaration file, node_modules, a
#             dot-name below the top, a dependency in package.json, a package
#             import, an import from elsewhere in the tree and syntax that is
#             not erasable
#   tree      a test that writes into the project
#   evidence  a status page naming a test the suite lacks, a test it names
#             renamed with its file's count kept, one left only as a subtest,
#             a page naming no test of the suite and no page at all, and a
#             runner that writes no results or one line fewer than its verdict
# The staged tree holds no Go module, so the go on its PATH builds this
# repository's judge.
set -euo pipefail

_PROBE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_PROBE_DIR}/lib/repo-files.sh"
# shellcheck source=tool-versions.env
. "${_PROBE_DIR}/tool-versions.env"

die() {
  printf 'check-typescript-probe: %s\n' "$*" >&2
  exit 1
}

root="$(repo_root)"
[[ -f "${root}/scripts/check-typescript.sh" && -d "${root}/clients/typescript" ]] ||
  die "the script or the client is missing"
# Every case but the two about node needs the pinned node to get past the
# version check; with another one they would all stop there.
[[ "$(node --version 2>/dev/null)" == "v${NODE_VERSION}" ]] || die "node on PATH is not v${NODE_VERSION}"
go_bin="$(command -v go)" || die "go is not on PATH"

tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
mkdir "${tmp}/standin" "${tmp}/nonode" "${tmp}/realgo"
printf '#!/usr/bin/env bash\ncd %q && exec %q "$@"\n' "${root}" "${go_bin}" >"${tmp}/realgo/go"
chmod +x "${tmp}/realgo/go"
printf '#!/bin/sh\necho v0.0.0\n' >"${tmp}/standin/node"
chmod +x "${tmp}/standin/node"
for tool in dirname env find mktemp rm tail tee tr; do
  ln -s "$(command -v "${tool}")" "${tmp}/nonode/${tool}"
done

# stage: a fresh copy of what the script reads.
stage() {
  rm -rf "${tmp}/tree"
  mkdir -p "${tmp}/tree/scripts" "${tmp}/tree/clients" "${tmp}/tree/testdata" "${tmp}/tree/docs"
  cp "${root}/docs/status.md" "${tmp}/tree/docs/"
  cp "${root}/scripts/check-typescript.sh" "${root}/scripts/tool-versions.env" "${tmp}/tree/scripts/"
  cp -R "${root}/scripts/lib" "${tmp}/tree/scripts/lib"
  cp -R "${root}/clients/typescript" "${tmp}/tree/clients/typescript"
  cp -R "${root}/testdata/digest" "${root}/testdata/enforce" "${root}/testdata/formats" "${root}/testdata/ports" \
    "${tmp}/tree/testdata/"
  find "${tmp}/tree/clients/typescript" -mindepth 1 -maxdepth 1 -name '.*' -exec rm -rf {} +
  tree="${tmp}/tree"
  project="${tree}/clients/typescript"
}

# plant <path in the project> [<content>]
plant() {
  mkdir -p "$(dirname "${project}/$1")"
  printf '%b' "${2-}" >"${project}/$1"
}

# edit <file in the tree> <perl substitution>: the substitution must change
# the file, or the case would test nothing.
edit() {
  local before
  before="$(cat "${tree}/$1")"
  perl -0pi -e "$2" "${tree}/$1"
  [[ "$(cat "${tree}/$1")" != "${before}" ]] || die "the edit $2 changed nothing in $1"
}

cases=0
failed=0
# run_staged [<PATH>]: runs the staged script; sets out and rc.
run_staged() {
  rc=0
  out="$(PATH="${1:-${tmp}/realgo:${PATH}}" /bin/bash "${tree}/scripts/check-typescript.sh" 2>&1)" || rc=$?
  cases=$((cases + 1))
}

# stops <what the script must say> <name> [<PATH>]: the staged script must
# exit 1 and say it.
stops() {
  run_staged "${3-}"
  if [[ ${rc} -ne 1 ]]; then
    printf 'FAIL %s: wanted exit 1, got %d: %s\n' "$2" "${rc}" "${out: -400}" >&2
    failed=$((failed + 1))
  elif [[ "${out}" != *"$1"* ]]; then
    printf 'FAIL %s: nothing said "%s": %s\n' "$2" "$1" "${out: -400}" >&2
    failed=$((failed + 1))
  else
    printf 'ok   %s\n' "$2"
  fi
}

stage
run_staged
if [[ ${rc} -eq 0 && "${out}" == *"evidence test(s) passed, among "*"check-typescript: green on node ${NODE_VERSION}"* ]]; then
  printf 'ok   the clean staged tree passes\n'
else
  printf 'FAIL the clean staged tree: exit %d: %s\n' "${rc}" "${out: -400}" >&2
  failed=$((failed + 1))
fi

failing="the tests failed"
silent="the runner's last line is not its verdict"
stray="what would stand in for a source"

stage
stops "node: want v${NODE_VERSION}, have v0.0.0" "another node version" "${tmp}/standin:${PATH}"
stops "node is not on PATH" "no node at all" "${tmp}/nonode"

stage
edit testdata/digest/minimal.json 's/"sha256:423ea583/"sha256:523ea583/'
stops "${failing}" "a wrong expected digest"
stage
rm "${tree}/testdata/enforce/client/block/expect.json"
stops "${failing}" "a case's file deleted"
stage
rm -r "${tree}/testdata/enforce/client/pending"
stops "${failing}" "a case directory gone"
stage
: >"${tree}/testdata/enforce/answers/vectors.jsonl"
stops "${failing}" "an empty vector file"
stage
edit testdata/ports/notifier/cases.json 's/"notice_id": "ntc-501e5ce6/"notice_id": "ntc-601e5ce6/'
stops "${failing}" "a wrong notice id in a port suite"
stage
rm "${tree}/testdata/ports/sensor/cases.json"
stops "${failing}" "a port suite gone"

stage
# shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
edit clients/typescript/src/client.ts 's/(\nfunction expired\([^\n]*\{\n)/$1  return false;\n/'
stops "not ok: case execution-expired" "a client that ignores an execution's expiry"

stage
edit clients/typescript/test/vectors.test.ts 's/for \(const v of all\) \{/for (const v of all) {\n  if (v.id === "admit-execute-plain") continue;/'
stops "${failing}" "a vector no test runs"
stage
# shellcheck disable=SC2016 # a Perl substitution; the backquote is the test's
edit clients/typescript/test/cases.test.ts 's/test\(`case /test.skip(`case /'
stops "${failing}" "a skipped test"
stage
# shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
edit clients/typescript/test/incident.test.ts 's/(\n    runCase\(c, lines\[i\]\);)/\n    if (c.control !== true) { ran.add(id); return; }$1/'
stops "${failing}" "a port case marked run without its check"
stage
edit clients/typescript/test/formats.test.ts 's/read: bytes\(src\.readNotice\)/read: bytes((raw) => [src.readNotice, JSON.parse(new TextDecoder().decode(raw))])/'
stops "the one its fixtures run through: notifier/read-v1alpha1.json does not go through readNotice" "a format whose reader is named and not called"
stage
edit clients/typescript/test/formats.test.ts 's/ readNotice, readSignedLift,/ readNotice: (raw) => readNotice(raw), readSignedLift,/'
stops "this runner's readNotice is not the one notice.ts exports" "a format reader that is not the one src exports"
# Each count case must fail for the count alone. The wanted number is read
# from the runner, so a test added to the file does not change this script.
alone="0 failed, 0 skipped, 0 required test(s) did not pass, 1 file(s) off their count; "
count_of() {
  local n
  n="$(sed -n "s/^  \"$1\": \([0-9]*\),\$/\1/p" "${root}/clients/typescript/test/run.ts")"
  [[ "${n}" =~ ^[1-9][0-9]*$ ]] || die "the runner gives $1 no count"
  printf '%s' "${n}"
}
want="$(count_of version.test.ts)"
stage
edit clients/typescript/test/version.test.ts 's/\ntest\("only an unsupported version names the version".*?\n\}\);\n//s'
stops "${alone}test/version.test.ts: want ${want}, ran $((want - 1))" "a test no list names taken out"
stage
printf 'test("one more", () => {});\n' >>"${project}/test/version.test.ts"
stops "${alone}test/version.test.ts: want ${want}, ran $((want + 1))" "a test added without its count"
want="$(count_of webhook.test.ts)"
stage
rm "${project}/test/webhook.test.ts"
stops "${alone}test/webhook.test.ts: want ${want}, ran 0" "a test file gone"
stage
plant test/zz.test.ts 'export {};\n'
stops "${alone}test/zz.test.ts: want a count in TEST_COUNTS, ran 0" "a test file that runs no test and has no count"

stage
printf 'process.stdout.write("all good\\n");\n' >"${project}/test/run.ts"
stops "${silent}" "a runner that exits 0 without its verdict"
stage
printf 'process.stdout.write("run_tests: node 0.0.0: 5 tests, 0 skipped, every required test ran\\n");\n' >"${project}/test/run.ts"
stops "${silent}" "a runner with another node's verdict"

stage
ln -s "${tmp}" "${project}/src/vendor"
stops "${stray}" "a symbolic link"
stage
plant src/json.js 'export {};\n'
stops "./src/json.js" "a .js file beside the sources"
stage
plant src/json.d.ts 'export {};\n'
stops "./src/json.d.ts" "a declaration file"
stage
plant node_modules/x/index.js 'export {};\n'
stops "./node_modules" "a node_modules directory"
stage
plant test/.hidden.ts 'export {};\n'
stops "./test/.hidden.ts" "a dot-name below the top"
stage
printf '{"private": true, "type": "module", "dependencies": {"left-pad": "1.3.0"}}\n' >"${project}/package.json"
stops "package.json may say only" "a dependency in package.json"
stage
plant test/zz.test.ts 'import "left-pad";\n'
stops "the client loads modules from outside it" "a package import"
stage
mkdir -p "${tree}/elsewhere"
printf 'export const x = 1;\n' >"${tree}/elsewhere/x.ts"
plant test/zz.test.ts 'import { x } from "../../../elsewhere/x.ts";\nvoid x;\n'
stops "the client loads modules from outside it" "an import from elsewhere in the tree"
# The last two go into a file that has its count, which a file of their own
# would fail for lacking.
stage
printf 'enum E { A }\nvoid E.A;\n' >>"${project}/test/unicode.test.ts"
stops "${failing}" "syntax that is not erasable"
stage
printf 'import { writeFileSync } from "node:fs";\nwriteFileSync(new URL("../written.txt", import.meta.url), "x");\n' \
  >>"${project}/test/unicode.test.ts"
stops "written into the tree" "a test that writes into the project"

# The evidence. Each case leaves the runner's own verdict a pass, so that only
# the judge of the results can refuse it. The planted page names one test, and
# the clean run of it is the first case's own control.
page() {
  printf '# Status\n\n## Details\n\n### row-a\n\nPromotion checklist:\n\n- adversarial: %s\n- bounds: %s\n- fail-closed: %s\n- formats: n/a: it owns no versioned format\n- docs: [a](a.md)\n- qualification: n/a: no qualification run applies here\n- limits: none known\n' \
    "$1" "$1" "$1" >"${tree}/docs/status.md"
}
named="only an unsupported version names the version"
evidence() {
  printf "\`clients/typescript/test/version.test.ts\` \`%s\`" "$1"
}
unproved="EVIDENCE NOT PASSED clients/typescript/test/version.test.ts"
count="$(count_of version.test.ts)"
stage
page "$(evidence "${named}")"
run_staged
if [[ ${rc} -eq 0 && "${out}" == *"clients/typescript on ${NODE_VERSION}: 1 of 1 evidence test(s) passed, among "* ]]; then
  printf 'ok   a page naming one test that ran passes\n'
else
  printf 'FAIL a page naming one test that ran: exit %d: %s\n' "${rc}" "${out: -400}" >&2
  failed=$((failed + 1))
fi
stage
page "$(evidence "a test that is gone")"
stops "${unproved} a test that is gone: it did not run" "a page naming a test the suite lacks"
stage
page "$(evidence "${named}")"
edit clients/typescript/test/version.test.ts "s/\\ntest\\(\"${named}\"/\\ntest(\"renamed\"/"
stops "${unproved} ${named}: it did not run" "a named test renamed with its file's count kept"
stage
page "$(evidence "${named}")"
edit clients/typescript/test/version.test.ts "s/\\ntest\\(\"${named}\"/\\ntest(\"renamed\"/"
printf 'test("holds a subtest", async (t) => { await t.test("%s", () => {}); });\n' "${named}" >>"${project}/test/version.test.ts"
edit clients/typescript/test/run.ts "s/\"version.test.ts\": ${count},/\"version.test.ts\": $((count + 2)),/"
stops "${unproved} ${named}: it did not run" "a named test left only as a subtest"
stage
printf 'test("holds a subtest", async (t) => { await t.test("one", () => {}); });\n' >>"${project}/test/version.test.ts"
edit clients/typescript/test/run.ts "s/\"version.test.ts\": ${count},/\"version.test.ts\": $((count + 2)),/"
stops "the results do not hold the" "a subtest the verdict counts and the results do not"
stage
page "\`internal/a\` \`TestA\`"
stops "the evidence names no test of clients/typescript" "a page naming no test of the suite"
stage
rm "${tree}/docs/status.md"
stops "reading the evidence page" "no status page"
stage
edit clients/typescript/test/run.ts 's/if \(values\.results !== undefined\)/if (false)/'
stops "the runner wrote no results" "a runner that writes no results"
stage
page "$(evidence "${named}")"
edit clients/typescript/test/run.ts 's/\nif \(values\.results !== undefined\)/\nresults.shift();$&/'
stops "the results do not hold the" "results one line short of the verdict"
stage
page "$(evidence "${named}")"
edit clients/typescript/test/run.ts 's/ran: results\.length/ran: results.length + 1/'
stops "tests and the file holds" "a trailer one off its lines"

[[ ${failed} -eq 0 ]] || die "${failed} of ${cases} cases did not go as named"
printf 'check-typescript-probe: %d cases, each went as named\n' "${cases}"
