#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Proves the npm package of the TypeScript client for make quality, publishing
# nothing. scripts/build-typescript-dist.sh builds the archive, holds its
# files, licence, manifest and version, installs it with no network and runs
# and type-checks a program that uses it. Then the client's whole test suite
# runs against the archive's own files: a hook resolves every import of
# src/<name>.ts to the archive's dist/<name>.js, and the run fails when a file
# of src/ is loaded all the same or a file of dist/ never was. The one
# exception is the copy of client.ts and wire.ts that test/version.test.ts
# makes of an older client by editing their text; what that copy imports still
# comes from dist/.
#
# node is the node on PATH and must be NODE_VERSION, with the npm of its own
# archive beside it; anything missing fails and nothing is skipped. The suite
# runs in an emptied environment, from a scratch directory, and nothing may be
# written into the tree. scripts/check-typescript-package-probe.sh plants what
# each step has to refuse.
#
#   scripts/check-typescript-package.sh
set -euo pipefail

_CHECK_TS_PACKAGE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_CHECK_TS_PACKAGE_DIR}/lib/repo-files.sh"
# shellcheck source=tool-versions.env
. "${_CHECK_TS_PACKAGE_DIR}/tool-versions.env"

die() {
  printf 'check-typescript-package: %s\n' "$*" >&2
  exit 1
}

write_hooks() {
  cat >"$1" <<'HOOKS'
import { appendFileSync } from "node:fs";
import { registerHooks } from "node:module";
import { pathToFileURL } from "node:url";
const below = (dir) => pathToFileURL(`${dir}/`).href;
const src = below(`${process.env.CHECK_PACKAGE_PROJECT}/src`);
const tests = below(`${process.env.CHECK_PACKAGE_PROJECT}/test`);
const dist = below(process.env.CHECK_PACKAGE_DIST);
const older = new Set(["client", "wire"].map((name) => `${src}${name}.ts?v1alpha1=.ts`));
const refuse = (what) => {
  appendFileSync(process.env.CHECK_PACKAGE_REFUSALS, `${what}\n`);
  throw new Error(`check-typescript-package: ${what} is not the package's`);
};
registerHooks({
  resolve(specifier, context, nextResolve) {
    // A package name is refused before it is looked for, found or not.
    if (!/^(node:|\.\.?\/|\/|file:)/.test(specifier)) {
      refuse(`${specifier} from ${context.parentURL}`);
    }
    const r = nextResolve(specifier, context);
    const source = r.url.startsWith(src) ? /^([^/?#]+)\.ts$/.exec(r.url.slice(src.length)) : null;
    return source === null ? r : { url: `${dist}${source[1]}.js`, format: "module", shortCircuit: true };
  },
  load(url, context, nextLoad) {
    if (url.startsWith(dist)) {
      appendFileSync(process.env.CHECK_PACKAGE_LOADED, `${url.slice(dist.length)}\n`);
    } else if (!url.startsWith("node:") && !older.has(url) && url !== import.meta.url &&
      !(url.startsWith(tests) && url.endsWith(".ts"))) {
      refuse(url);
    }
    return nextLoad(url, context);
  },
});
HOOKS
}

main() {
  [[ $# -eq 0 ]] || die "usage: scripts/check-typescript-package.sh"
  local root project node_bin have v installed archives held loaded rc=0 log last verdict written
  root="$(repo_root)"
  [[ -f "${root}/clients/typescript/test/run.ts" ]] || die "${root}/clients/typescript holds no runner"
  # The physical path, which is what a resolved module's URL names.
  project="$(cd "${root}/clients/typescript" && pwd -P)"
  [[ -n "${NODE_VERSION-}" ]] || die "NODE_VERSION is empty or missing in tool-versions.env"
  node_bin="$(command -v node)" || die "node is not on PATH; Node.js ${NODE_VERSION} is needed"
  have="$("${node_bin}" --version 2>/dev/null)" || die "node --version exited non-zero"
  [[ "${have}" == "v${NODE_VERSION}" ]] || die "node: want v${NODE_VERSION}, have ${have}"

  work="$(mktemp -d)"
  trap 'rm -rf "${work}"' EXIT
  work="$(cd "${work}" && pwd -P)"
  # Whatever the run reads and is newer than this at the end was written by it.
  : >"${work}/before"

  "${root}/scripts/build-typescript-dist.sh" "${work}/out" || die "the package does not build as it must"
  archives=("${work}"/out/*)
  [[ ${#archives[@]} -eq 1 && -f "${archives[0]}" ]] || die "the build left no single archive"
  mkdir "${work}/unpacked"
  tar -xzf "${archives[0]}" -C "${work}/unpacked" || die "the archive does not unpack"
  # Below a node_modules directory Node strips no types, so a .ts file the
  # package shipped would not run here either.
  installed="${work}/node_modules/unpacked"
  mkdir "${work}/node_modules"
  mv "${work}/unpacked/package" "${installed}"
  held="$(cd "${installed}/dist" && find . -name '*.js' -print | sed 's|^\./||' | LC_ALL=C sort)"
  [[ -n "${held}" ]] || die "the archive holds no dist/*.js"

  write_hooks "${work}/hooks.mjs"
  : >"${work}/refusals"
  : >"${work}/loaded"
  local clean=(env -i)
  for v in HOME PATH TMPDIR USER LOGNAME; do
    if [[ -n "${!v+x}" ]]; then
      clean+=("${v}=${!v}")
    fi
  done
  clean+=("NODE_OPTIONS=--import=${work}/hooks.mjs" "CHECK_PACKAGE_PROJECT=${project}" "CHECK_PACKAGE_DIST=${installed}/dist"
    "CHECK_PACKAGE_REFUSALS=${work}/refusals" "CHECK_PACKAGE_LOADED=${work}/loaded")

  log="${work}/tests.log"
  (cd "${work}" && "${clean[@]}" "${node_bin}" "${project}/test/run.ts" --testdata "${root}/testdata") 2>&1 |
    tee "${log}" || rc=$?
  [[ ! -s "${work}/refusals" ]] || die "the suite loads what is not the package's: $(tr '\n' ' ' <"${work}/refusals")"
  [[ ${rc} -eq 0 ]] || die "the tests fail against the packed files"
  # An exit status of 0 is what a run that left early also has; the verdict is
  # the runner's last line.
  last="$(tail -n 1 "${log}")"
  verdict="^run_tests: node ${NODE_VERSION//./\\.}: [1-9][0-9]* tests, 0 skipped, every required test ran\$"
  [[ "${last}" =~ ${verdict} ]] || die "the runner's last line is not its verdict: ${last}"
  loaded="$(LC_ALL=C sort -u "${work}/loaded")"
  [[ "${loaded}" == "${held}" ]] || die "the suite did not load each file of dist/: $(
    LC_ALL=C comm -3 <(printf '%s\n' "${held}") <(printf '%s\n' "${loaded}") | tr '\n\t' '  ')"

  written="$(cd "${root}" && find clients/typescript scripts/typescript testdata/digest testdata/enforce testdata/formats \
    testdata/ports -newer "${work}/before" -print)" || die "listing the project failed"
  [[ -z "${written}" ]] || die "something was written into the tree during the checks: ${written//$'\n'/ }"

  printf 'check-typescript-package: %s proved on node %s: %d files of dist/ under the whole suite, nothing published\n' \
    "$(basename "${archives[0]}")" "${NODE_VERSION}" "$(wc -l <<<"${held}")"
}

# The body is read whole before it runs, and nothing after this line is.
main "$@"; exit
