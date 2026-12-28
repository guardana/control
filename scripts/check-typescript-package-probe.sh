#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# The negative control of scripts/check-typescript-package.sh and of the build
# it calls. It stages both, their pins, the client, the fixtures, the licence
# and the changelog in a scratch tree, requires the clean staged tree to pass,
# then plants one thing at a time and requires the script to stop where the
# case says:
#   tools     another node version, a node with no npm beside it and a locked
#             package of another hash
#   build     a type error in src/, a file in src/ that is no source and a
#             compiler that writes more than one .js and one .d.ts per source
#   manifest  a version unlike the changelog's, a changelog with no dated
#             section, a postinstall script and a dependency
#   archive   an extra file and another LICENSE
#   consumer  an entry the manifest lost, one it gained, an entry that exports
#             another name, a consumer with one wrong type, and types that let
#             a wrong type pass
#   suite     a dist/ file edited after the build, a test that loads src/, a
#             dist/ file no test loads, a runner that exits 0 without its
#             verdict and a test that writes into the project
# Last, the build given a version: one it builds without writing the tree, one
# not spelled as a version, and a directory that exists.
set -euo pipefail

_PROBE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_PROBE_DIR}/lib/repo-files.sh"
# shellcheck source=tool-versions.env
. "${_PROBE_DIR}/tool-versions.env"

die() {
  printf 'check-typescript-package-probe: %s\n' "$*" >&2
  exit 1
}

# The functions below share main's variables: bash scopes them to its calls.

# stage: a fresh copy of what the two scripts read.
stage() {
  rm -rf "${tree}"
  mkdir -p "${tree}/scripts" "${tree}/clients" "${tree}/testdata"
  cp "${root}/scripts/check-typescript-package.sh" "${root}/scripts/build-typescript-dist.sh" \
    "${root}/scripts/tool-versions.env" "${tree}/scripts/"
  cp -R "${root}/scripts/lib" "${root}/scripts/typescript" "${tree}/scripts/"
  cp "${root}/LICENSE" "${root}/CHANGELOG.md" "${tree}/"
  cp -R "${root}/clients/typescript" "${tree}/clients/typescript"
  cp -R "${root}/testdata/digest" "${root}/testdata/enforce" "${root}/testdata/formats" "${root}/testdata/ports" \
    "${tree}/testdata/"
  find "${project}" -mindepth 1 -maxdepth 1 -name '.*' -exec rm -rf {} +
}

# edit <file in the tree> <perl substitution>: the substitution must change
# the file, or the case would test nothing.
edit() {
  local before
  before="$(cat "${tree}/$1")"
  perl -0pi -e "$2" "${tree}/$1"
  [[ "$(cat "${tree}/$1")" != "${before}" ]] || die "the edit $2 changed nothing in $1"
}

# after_build <file of the archive> <perl substitution>: the staged build then
# hands over an archive in which that file was edited once everything the build
# checks had passed.
after_build() {
  mv "${tree}/scripts/build-typescript-dist.sh" "${tree}/scripts/real-build.sh"
  cat >"${tree}/scripts/build-typescript-dist.sh" <<SH
#!/usr/bin/env bash
set -euo pipefail
export COPYFILE_DISABLE=1
"\$(dirname "\$0")/real-build.sh" "\$@"
archive="\$(find "\$1" -name '*.tgz')"
mkdir "\$1.edit"
tar -xzf "\${archive}" -C "\$1.edit"
file="\$1.edit/package/$1"
cp "\${file}" "\$1.before"
perl -0pi -e '$2' "\${file}"
if cmp -s "\${file}" "\$1.before"; then echo "the edit changed nothing" >&2; exit 1; fi
tar -czf "\${archive}" -C "\$1.edit" package
SH
  chmod +x "${tree}/scripts/build-typescript-dist.sh"
}

# run <PATH> <script> [<argument>...]: runs a staged script; sets out and rc.
run() {
  local path="$1" script="$2"
  shift 2
  rc=0
  out="$(PATH="${path}" /bin/bash "${tree}/scripts/${script}" "$@" 2>&1)" || rc=$?
  cases=$((cases + 1))
}

# held <what was wanted> <name>: reports the case; wanted is a status and a
# text the last run must have given.
held() {
  if [[ ${rc} -ne $1 || "${out}" != *"$2"* ]]; then
    printf 'FAIL %s: wanted exit %d and "%s", got exit %d: %s\n' "$3" "$1" "$2" "${rc}" "${out: -600}" >&2
    failed=$((failed + 1))
  else
    printf 'ok   %s\n' "$3"
  fi
}

# stops <what the script must say> <name> [<PATH>]
stops() {
  run "${3:-${PATH}}" check-typescript-package.sh
  held 1 "$1" "$2"
}

tools_cases() {
  stage
  mkdir "${tmp}/standin"
  printf '#!/bin/sh\necho v0.0.0\n' >"${tmp}/standin/node"
  chmod +x "${tmp}/standin/node"
  stops "node: want v${NODE_VERSION}, have v0.0.0" "another node version" "${tmp}/standin:${PATH}"
  mkdir -p "${tmp}/alone/bin"
  cp "$(node -p process.execPath)" "${tmp}/alone/bin/node"
  stops "npm is not beside node" "a node with no npm beside it" "${tmp}/alone/bin:${PATH}"
  stage
  # Npm reports an unreachable registry through the same refusal, so the
  # archive is a file here and npm's own error code has to say it was the hash.
  mkdir -p "${tmp}/locked/package"
  printf '{"name": "undici-types", "version": "7.24.6"}\n' >"${tmp}/locked/package/package.json"
  tar -czf "${tmp}/locked.tgz" -C "${tmp}/locked" package
  # shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
  edit scripts/typescript/package-lock.json 's/("node_modules\/undici-types".*?"integrity": "sha512-)W/$1X/s'
  edit scripts/typescript/package-lock.json 's|https://[^"]*/undici-types-[^"]*\.tgz|file:'"${tmp}"'/locked.tgz|'
  edit scripts/build-typescript-dist.sh 's/ ci --silent / ci --loglevel=error /'
  stops "the locked compiler could not be installed" "a locked package of another hash"
  held 1 "npm error code EINTEGRITY" "it is the hash npm refuses"
}

build_cases() {
  stage
  printf 'export const planted: number = "x";\n' >>"${project}/src/digest.ts"
  stops "the compiler finds an error in src/" "a type error in src/"
  stage
  printf 'export {};\n' >"${project}/src/planted.js"
  stops "src/ holds something other than .ts sources" "a file in src/ that is no source"
  stage
  edit scripts/typescript/tsconfig.json 's/"declaration": true,/"declaration": true, "declarationMap": true,/'
  stops "the compiler did not write one .js and one .d.ts for each source and nothing else" "a compiler that writes more"
}

manifest_cases() {
  stage
  edit scripts/typescript/manifest.json 's/"version": "[^"]*"/"version": "9.9.9"/'
  stops "the manifest's version is 9.9.9, and the newest dated section of CHANGELOG.md is" "a version unlike the changelog's"
  stage
  # shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
  edit CHANGELOG.md 's/^(## \[[^\]]+\]) - .*$/$1/mg'
  stops "CHANGELOG.md has no dated section" "a changelog with no dated section"
  stage
  edit scripts/typescript/manifest.json 's/"type": "module",/"type": "module", "scripts": {"postinstall": "true"},/'
  stops "the manifest holds what this package may not publish: scripts" "a postinstall script"
  stage
  edit scripts/typescript/manifest.json 's/"type": "module",/"type": "module", "dependencies": {"left-pad": "1.3.0"},/'
  stops "the manifest holds what this package may not publish: dependencies" "a dependency"
}

archive_cases() {
  stage
  # shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
  edit scripts/build-typescript-dist.sh 's/(\n  cp "\$\{project\}\/README\.md")/\n  : >"\$\{work\}\/package\/dist\/extra.js"$1/'
  stops "the archive holds other files than the package's: package/dist/extra.js" "an extra file in the archive"
  stage
  printf 'another line\n' >>"${project}/LICENSE"
  stops "the archive's licence is not the repository's LICENSE" "another LICENSE"
}

consumer_cases() {
  stage
  edit scripts/typescript/manifest.json 's/\n    "\.\/digest": \{.*?\n    \},//s'
  stops "Package subpath './digest' is not defined by \"exports\"" "an entry the manifest lost"
  stage
  # shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
  edit scripts/typescript/manifest.json 's/(\n    "\.\/digest": )/\n    ".\/json": ".\/dist\/json.js",$1/'
  stops "/json can be imported, and no entry names it" "an entry the manifest gained"
  stage
  printf 'export const planted = 1;\n' >>"${project}/src/notice.ts"
  stops "/notice exports other names" "an entry that exports another name"
  stage
  edit scripts/typescript/consumer.ts 's/const binding: string/const binding: boolean/'
  stops "a program that installed the package does not type-check" "a consumer with one wrong type"
  stage
  # shellcheck disable=SC2016 # a Perl substitution; $1 is Perl's capture
  edit clients/typescript/src/digest.ts 's/(export function argumentsHashV1\([^)]*\)): string/$1: any/'
  stops "a program with a wrong type type-checks" "types that let a wrong type pass"
}

suite_cases() {
  stage
  after_build dist/digest.js 's/agent-action-digest\/v1/agent-action-digest\/v2/'
  stops "the tests fail against the packed files" "a dist/ file edited after the build"
  stage
  printf 'await import("../src/json.ts?planted=.ts");\n' >>"${project}/test/unicode.test.ts"
  stops "the suite loads what is not the package's: file://" "a test that loads src/"
  stage
  printf 'export const planted = 1;\n' >"${project}/src/planted.ts"
  stops "the suite did not load each file of dist/: planted.js" "a dist/ file no test loads"
  stage
  printf 'process.stdout.write("all good\\n");\n' >"${project}/test/run.ts"
  stops "the runner's last line is not its verdict" "a runner that exits 0 without its verdict"
  stage
  printf 'import { writeFileSync } from "node:fs";\nwriteFileSync(new URL("../written.txt", import.meta.url), "x");\n' \
    >>"${project}/test/unicode.test.ts"
  stops "written into the tree" "a test that writes into the project"
}

version_cases() {
  stage
  run "${PATH}" build-typescript-dist.sh "${tmp}/snapshot" 0.0.1-rc.2.dev.3
  held 0 "-0.0.1-rc.2.dev.3.tgz sha256:" "a version given is the archive's"
  cmp -s "${tree}/scripts/typescript/manifest.json" "${root}/scripts/typescript/manifest.json" ||
    die "a build given a version wrote the tree's manifest"
  run "${PATH}" build-typescript-dist.sh "${tmp}/snapshot" 0.0.1
  held 1 "exists; give a directory that does not" "a directory that exists"
  run "${PATH}" build-typescript-dist.sh "${tmp}/other" 0.01.0
  held 1 "0.01.0 is not a version this script builds" "a version with a leading zero"
  [[ ! -e "${tmp}/other" ]] || die "a refused build left its directory"
}

main() {
  [[ $# -eq 0 ]] || die "usage: scripts/check-typescript-package-probe.sh"
  local root tree project out rc cases=0 failed=0
  root="$(repo_root)"
  [[ -f "${root}/scripts/check-typescript-package.sh" && -d "${root}/scripts/typescript" && -d "${root}/clients/typescript" ]] ||
    die "the script, its files or the client is missing"
  # Every case but the two about node needs the pinned node to get past the
  # version check; with another one they would all stop there.
  [[ "$(node --version 2>/dev/null)" == "v${NODE_VERSION}" ]] || die "node on PATH is not v${NODE_VERSION}"
  tmp="$(mktemp -d)"
  trap 'rm -rf "${tmp}"' EXIT
  tree="${tmp}/tree"
  project="${tree}/clients/typescript"

  stage
  run "${PATH}" check-typescript-package.sh
  held 0 "files of dist/ under the whole suite, nothing published" "the clean staged tree passes"
  tools_cases
  build_cases
  manifest_cases
  archive_cases
  consumer_cases
  suite_cases
  version_cases

  [[ ${failed} -eq 0 ]] || die "${failed} of ${cases} cases did not go as named"
  printf 'check-typescript-package-probe: %d cases, each went as named\n' "${cases}"
}

# The body is read whole before it runs, and nothing after this line is.
main "$@"; exit
