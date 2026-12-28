#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Builds the TypeScript client's npm package into a directory and checks it as
# a release may hold it. The pinned compiler, installed from the lockfile into
# a scratch directory with every install script off, turns each source into one
# .js and one .d.ts; the manifest is scripts/typescript/manifest.json, since
# the client's own package.json stays private; and npm packs them with the
# client's README and licence. The archive has to hold exactly those files,
# byte for byte, under the version of the newest dated section of
# CHANGELOG.md, or the one given. It is then installed with no network into an
# empty project, where scripts/typescript/consumer.ts runs and type-checks, and
# fails to type-check once one of its types is wrong.
#
#   scripts/build-typescript-dist.sh <new directory> [<version>]
#
# Given a version, the scratch copy of the manifest carries it; a dry run
# builds a snapshot so. The tree is never written. Node.js is the node on
# PATH, which must be NODE_VERSION, and npm the one its archive carries. The
# only network use is npm's fetch of the locked packages from the public
# registry. The last line names the archive with its digests, the SHA-512 one
# spelled as the registry spells it.
set -euo pipefail

_BUILD_TS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/repo-files.sh
. "${_BUILD_TS_DIR}/lib/repo-files.sh"
# shellcheck source=tool-versions.env
. "${_BUILD_TS_DIR}/tool-versions.env"

die() {
  printf 'build-typescript-dist: %s\n' "$*" >&2
  exit 1
}

# changelog_version <file>; the version of its newest dated section.
changelog_version() {
  sed -n -E 's/^## \[([^]]+)\] - [0-9]{4}-[0-9]{2}-[0-9]{2}$/\1/p' "$1" | sed -n 1p
}

# files_in <directory>; every file, link or other thing below it that is no
# directory, by its path, sorted.
files_in() {
  (cd "$1" && find . -mindepth 1 ! -type d -print) | sed 's|^\./||' | LC_ALL=C sort
}

# The functions below share main's variables: bash scopes them to its calls.

# take_node sets node_bin, the clean environment and npm. npm comes from the
# archive the running node came from, so NODE_VERSION pins both.
take_node() {
  local have prefix v
  [[ -n "${NODE_VERSION-}" ]] || die "NODE_VERSION is empty or missing in tool-versions.env"
  node_bin="$(command -v node)" || die "node is not on PATH; Node.js ${NODE_VERSION} is needed"
  have="$("${node_bin}" --version 2>/dev/null)" || die "node --version exited non-zero"
  [[ "${have}" == "v${NODE_VERSION}" ]] || die "node: want v${NODE_VERSION}, have ${have}"
  clean=(env -i)
  for v in HOME PATH TMPDIR USER LOGNAME; do
    if [[ -n "${!v+x}" ]]; then
      clean+=("${v}=${!v}")
    fi
  done
  prefix="$("${clean[@]}" "${node_bin}" -p 'require("node:path").resolve(process.execPath, "../..")')" ||
    die "node could not say where it is installed"
  npm_cli="${prefix}/lib/node_modules/npm/bin/npm-cli.js"
  [[ -f "${npm_cli}" ]] || die "npm is not beside node: Node.js ${NODE_VERSION}'s archive carries it at lib/node_modules/npm"
  # A user's or a machine's npm configuration could name another registry or
  # turn install scripts on, so npm is given two files that do not exist.
  npm=("${clean[@]}" "npm_config_userconfig=${work}/no-user-npmrc" "npm_config_globalconfig=${work}/no-global-npmrc"
    npm_config_registry=https://registry.npmjs.org/ npm_config_ignore_scripts=true npm_config_audit=false
    npm_config_fund=false npm_config_update_notifier=false npm_config_logs_max=0)
}

# compile leaves the compiler's output in ${work}/build/dist.
compile() {
  local strays f cache=()
  strays="$(find "${project}/src" -mindepth 1 ! \( -type f -name '*.ts' ! -name '*.d.ts' ! -name '.*' \) -print)" ||
    die "listing the sources failed"
  [[ -z "${strays}" ]] || die "src/ holds something other than .ts sources: ${strays//$'\n'/ }"
  modules=()
  for f in "${project}"/src/*.ts; do
    [[ -f "${f}" ]] || die "src/ holds no source"
    modules+=("$(basename "${f}" .ts)")
  done
  mkdir "${work}/build"
  cp "${tools}/package.json" "${tools}/package-lock.json" "${tools}/tsconfig.json" "${work}/build/"
  cp -R "${project}/src" "${work}/build/src"
  # Only the cache is the caller's: what npm takes from it is held to the
  # lockfile's hashes like a download.
  if [[ -n "${npm_config_cache-}" ]]; then
    cache=("npm_config_cache=${npm_config_cache}")
  fi
  (cd "${work}/build" && "${npm[@]}" ${cache[@]+"${cache[@]}"} "${node_bin}" "${npm_cli}" ci --silent --ignore-scripts) ||
    die "the locked compiler could not be installed; npm ci refused the lockfile or could not reach the registry"
  (cd "${work}/build" && "${clean[@]}" "${node_bin}" node_modules/typescript/bin/tsc --project tsconfig.json --pretty false) ||
    die "the compiler finds an error in src/"
  emitted="$(files_in "${work}/build/dist")" || die "the compiler wrote nothing"
  wanted="$(for f in "${modules[@]}"; do printf '%s.d.ts\n%s.js\n' "${f}" "${f}"; done | LC_ALL=C sort)"
  [[ "${emitted}" == "${wanted}" ]] ||
    die "the compiler did not write one .js and one .d.ts for each source and nothing else: ${emitted//$'\n'/ }"
}

# write_manifest puts the package's manifest in ${work}/package and sets
# package_name and version.
write_manifest() {
  local pattern='^  "version": "[^"]*",$' given="$1" have odd
  odd="$("${clean[@]}" "${node_bin}" -e '
    const known = ["name", "version", "description", "license", "homepage", "repository", "type", "engines", "sideEffects",
      "files", "exports", "publishConfig"];
    const manifest = JSON.parse(require("node:fs").readFileSync(process.argv[1], "utf8"));
    process.stdout.write(Object.keys(manifest).filter((k) => !known.includes(k)).join(" "));
  ' "${tools}/manifest.json")" || die "the manifest does not read as JSON"
  [[ -z "${odd}" ]] || die "the manifest holds what this package may not publish: ${odd}"
  [[ "$(grep -c -- "${pattern}" "${tools}/manifest.json")" == 1 ]] || die "the manifest does not hold exactly one version line"
  have="$(sed -n -E 's/^  "version": "([^"]*)",$/\1/p' "${tools}/manifest.json")"
  if [[ -n "${given}" ]]; then
    version="${given}"
  else
    version="$(changelog_version "${root}/CHANGELOG.md")"
    [[ -n "${version}" ]] || die "CHANGELOG.md has no dated section"
    [[ "${have}" == "${version}" ]] ||
      die "the manifest's version is ${have}, and the newest dated section of CHANGELOG.md is ${version}"
  fi
  # The forms a release tag and a snapshot are spelled in: 1.2.3, 1.2.3-rc.1,
  # 1.2.3-dev.45, 1.2.3-rc.1.dev.45.
  local n='(0|[1-9][0-9]*)'
  [[ "${version}" =~ ^${n}\.${n}\.${n}(-((alpha|beta|rc)(\.${n})?(\.dev\.${n})?|dev\.${n}))?$ ]] ||
    die "${version} is not a version this script builds"
  sed "s/${pattern}/  \"version\": \"${version}\",/" "${tools}/manifest.json" >"${work}/package/package.json"
  package_name="$("${clean[@]}" "${node_bin}" -p 'require(process.argv[1]).name' "${work}/package/package.json")" ||
    die "the manifest names no package"
}

# pack writes the archive to ${work}/out and holds it to what went in, leaving it
# unpacked in ${work}/unpacked/package.
pack() {
  local listed wanted types
  cp -R "${work}/build/dist" "${work}/package/dist"
  cp "${project}/README.md" "${project}/LICENSE" "${work}/package/"
  mkdir "${work}/out"
  (cd "${work}/package" && "${npm[@]}" "npm_config_cache=${work}/cache" npm_config_offline=true \
    "${node_bin}" "${npm_cli}" pack --silent --ignore-scripts --pack-destination "${work}/out") >/dev/null ||
    die "npm could not pack the package"
  archive="${package_name#@}"
  archive="${archive//\//-}-${version}.tgz"
  [[ "$(files_in "${work}/out")" == "${archive}" ]] || die "npm did not write ${archive} and nothing else"
  listed="$(tar -tzf "${work}/out/${archive}" | LC_ALL=C sort)" || die "${archive} does not read as an archive"
  wanted="$({
    printf 'package/%s\n' LICENSE README.md package.json
    files_in "${work}/build/dist" | sed 's|^|package/dist/|'
  } | LC_ALL=C sort)"
  [[ "${listed}" == "${wanted}" ]] || die "the archive holds other files than the package's: $(
    LC_ALL=C comm -3 <(printf '%s\n' "${listed}") <(printf '%s\n' "${wanted}") | tr '\n\t' '  ')"
  types="$(tar -tvzf "${work}/out/${archive}" | cut -c1 | LC_ALL=C sort -u)"
  [[ "${types}" == - ]] || die "the archive holds something that is no regular file"
  mkdir "${work}/unpacked"
  tar -xzf "${work}/out/${archive}" -C "${work}/unpacked" || die "${archive} does not unpack"
  cmp -s "${work}/unpacked/package/LICENSE" "${root}/LICENSE" || die "the archive's licence is not the repository's LICENSE"
  cmp -s "${work}/unpacked/package/package.json" "${work}/package/package.json" ||
    die "the archive's manifest is not the committed one"
  cmp -s "${work}/unpacked/package/README.md" "${project}/README.md" || die "the archive's README is not the client's"
  diff -r "${work}/build/dist" "${work}/unpacked/package/dist" >&2 || die "the archive does not hold what the compiler wrote"
}

# install_archive installs the archive as a user would, but with no network.
install_archive() {
  local said there
  mkdir "${work}/consumer"
  printf '{"private": true, "type": "module"}\n' >"${work}/consumer/package.json"
  said="$(cd "${work}/consumer" && "${npm[@]}" "npm_config_cache=${work}/cache" \
    "${node_bin}" "${npm_cli}" install --offline --ignore-scripts "${work}/out/${archive}" 2>&1)" ||
    die "the archive does not install without a network: ${said}"
  there="$(cd "${work}/consumer/node_modules" && find . -name package.json -print)"
  [[ "${there}" == "./${package_name}/package.json" ]] || die "the install brought more than the package: ${there//$'\n'/ }"
  diff -r "${work}/unpacked/package" "${work}/consumer/node_modules/${package_name}" >&2 ||
    die "the installed files are not the archive's"
}

# consumer_types <file>: type-checks one program beside the installed package,
# printing what the compiler says.
consumer_types() {
  (cd "${work}/consumer" && "${clean[@]}" "${node_bin}" "${work}/build/node_modules/typescript/bin/tsc" --noEmit --strict \
    --module nodenext --target es2024 --lib es2024 --skipLibCheck false --types node \
    --typeRoots "${work}/build/node_modules/@types" --pretty false "$1") 2>&1
}

consume() {
  local said right='const hash: string = ' wrong='const hash: number = '
  cp "${tools}/consumer.ts" "${work}/consumer/consumer.ts"
  said="$(cd "${work}/consumer" && "${clean[@]}" "${node_bin}" consumer.ts "${modules[@]}" 2>&1)" ||
    die "a program that installed the package does not run: ${said}"
  [[ "${said}" =~ ^consumer:\ [1-9][0-9]*\ entries\ hold\ their\ names,\ [1-9][0-9]*\ other\ paths\ are\ refused$ ]] ||
    die "the program that installed the package gave no verdict: ${said}"
  printf '%s\n' "${said}"
  said="$(consumer_types consumer.ts)" || die "a program that installed the package does not type-check: ${said}"
  [[ "$(grep -c "^${right}" "${work}/consumer/consumer.ts")" == 1 ]] || die "consumer.ts holds no one line to give a wrong type"
  sed "s/^${right}/${wrong}/" "${work}/consumer/consumer.ts" >"${work}/consumer/wrong.ts"
  if said="$(consumer_types wrong.ts)"; then
    die "a program with a wrong type type-checks, so the package's types say nothing"
  fi
  [[ "${said}" =~ ^wrong\.ts\([0-9]+,[0-9]+\):\ error\ TS2322:\  && "$(grep -c 'error TS' <<<"${said}")" == 1 ]] ||
    die "a program with one wrong type fails for another reason: ${said}"
}

main() {
  [[ $# -eq 1 || $# -eq 2 ]] || die "usage: scripts/build-typescript-dist.sh <new directory> [<version>]"
  [[ $# -eq 1 || -n "$2" ]] || die "the version given is empty"
  local out="$1" root project tools node_bin npm_cli package_name version archive emitted wanted digests
  local clean=() npm=() modules=()
  [[ ! -e "${out}" && ! -L "${out}" ]] || die "${out} exists; give a directory that does not"
  root="$(repo_root)"
  project="${root}/clients/typescript"
  tools="${root}/scripts/typescript"
  [[ -d "${project}/src" && -f "${tools}/manifest.json" ]] || die "the client's sources or its manifest are missing"
  work="$(mktemp -d)"
  trap 'rm -rf "${work}"' EXIT
  mkdir "${work}/package"

  take_node
  write_manifest "${2-}"
  compile
  pack
  install_archive
  consume

  # shellcheck disable=SC2016 # a JavaScript template, not the shell's
  digests="$("${clean[@]}" "${node_bin}" -e '
    const { createHash } = require("node:crypto");
    const archive = require("node:fs").readFileSync(process.argv[1]);
    const of = (name, form) => createHash(name).update(archive).digest(form);
    process.stdout.write(`sha256:${of("sha256", "hex")} sha512-${of("sha512", "base64")}`);
  ' "${work}/out/${archive}")" || die "no digest of ${archive}"
  # Only an archive that passed is left where the caller asked for it.
  mkdir -p "${out}"
  cp "${work}/out/${archive}" "${out}/${archive}"
  printf 'build-typescript-dist: %s %s\n' "${archive}" "${digests}"
}

# The body is read whole before it runs, and nothing after this line is.
main "$@"; exit
