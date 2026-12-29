#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Publishes the TypeScript client's npm package by trusted publishing, then
# reads the registry back until it lists that exact archive with a provenance
# attestation. Run by the release workflow only: the registry accepts the
# job's identity in place of a token, and nothing else holds one.
#
#   scripts/publish-typescript-dist.sh --list <directory>
#   scripts/publish-typescript-dist.sh <directory> npm|http://127.0.0.1:<port>/ <version> <file>
#
# --list prints the one archive with its digests. The job that builds it runs
# it straight after the build and hands its line to the publishing job as
# <file>, with the version it gave it: an archive that differs from that line,
# or whose manifest is not scripts/typescript/manifest.json, is refused. A
# version the registry already holds with the same digest is not sent again, so
# a job that failed after the publication can be run again; one it holds with
# another digest fails. A pre-release goes under the dist-tag next, never
# latest. The loopback address is for a trial against a stand-in registry.
#
# Node.js is the node on PATH, which must be NODE_VERSION, and npm the one its
# archive carries.
set -euo pipefail

_PUBLISH_TS_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=tool-versions.env
. "${_PUBLISH_TS_DIR}/tool-versions.env"

die() {
  printf 'publish-typescript-dist: %s\n' "$*" >&2
  exit 1
}

# file_of <directory>; its one archive, and nothing else, as
# "<name> sha256:<hex> sha512-<base64>", the last as the registry spells it.
# A digest that is not one fails here, never as an empty one that both sides
# of a comparison would share.
file_of() {
  local archives sha256 sha512
  archives=("$1"/*.tgz)
  [[ ${#archives[@]} -eq 1 && -f "${archives[0]}" && ! -L "${archives[0]}" ]] || die "$1 holds no single archive"
  [[ "$(find "$1" -mindepth 1 | wc -l | tr -d ' ')" == 1 ]] || die "$1 holds more than the archive"
  sha256="$(sha256sum <"${archives[0]}")" || die "no SHA-256 digest of ${archives[0]}"
  sha256="${sha256%% *}"
  [[ "${sha256}" =~ ^[0-9a-f]{64}$ ]] || die "no SHA-256 digest of ${archives[0]}"
  sha512="$(openssl dgst -sha512 -binary <"${archives[0]}" | openssl base64 -A)" || die "no SHA-512 digest of ${archives[0]}"
  [[ "${sha512}" =~ ^[A-Za-z0-9+/]{86}==$ ]] || die "no SHA-512 digest of ${archives[0]}"
  printf '%s sha256:%s sha512-%s\n' "$(basename "${archives[0]}")" "${sha256}" "${sha512}"
}

# The functions below share main's variables: bash scopes them to its calls.

# take_npm sets npm, to read with, and npm_as_job, which alone is given what
# the job's identity and its provenance are made from.
take_npm() {
  local node_bin have prefix npm_cli v clean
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
  # A configuration file could name another registry or hold a token, so npm is
  # given two that do not exist.
  clean+=("npm_config_userconfig=${work}/no-user-npmrc" "npm_config_globalconfig=${work}/no-global-npmrc"
    "npm_config_registry=${registry}" "npm_config_cache=${work}/cache" npm_config_ignore_scripts=true
    npm_config_update_notifier=false npm_config_logs_max=0)
  # A read is repeated below, and npm's own repeats and its five minutes for an
  # answer would outlast the job. npm counts the ten seconds from an open
  # connection: one that never opens is not bounded by them.
  npm=("${clean[@]}" npm_config_fetch_retries=0 npm_config_fetch_timeout=10000 "${node_bin}" "${npm_cli}")
  for v in CI GITHUB_ACTIONS ACTIONS_ID_TOKEN_REQUEST_URL ACTIONS_ID_TOKEN_REQUEST_TOKEN GITHUB_SERVER_URL \
    GITHUB_REPOSITORY GITHUB_REPOSITORY_ID GITHUB_REPOSITORY_OWNER_ID GITHUB_WORKFLOW_REF GITHUB_EVENT_NAME \
    GITHUB_REF GITHUB_SHA GITHUB_RUN_ID GITHUB_RUN_ATTEMPT RUNNER_ENVIRONMENT; do
    if [[ -n "${!v+x}" ]]; then
      clean+=("${v}=${!v}")
    fi
  done
  npm_as_job=("${clean[@]}" "${node_bin}" "${npm_cli}")
}

# read_registry sets seen to what the registry says of the version: exact,
# unattested, absent, or what kept it from being read. Another digest ends the
# script: a published version never changes, so no later answer would differ.
read_registry() {
  local answer integrity rc=0
  answer="$(cd "${work}" && "${npm[@]}" view "${name}@${want}" dist --json 2>"${work}/view.err")" || rc=$?
  if [[ ${rc} -ne 0 ]]; then
    seen="unreadable: $(tail -n 3 "${work}/view.err" | tr '\n' ' ')"
    if [[ "$(jq -r '.error.code? // empty' <<<"${answer}" 2>/dev/null)" == E404 ]]; then
      seen=absent
    fi
    return
  fi
  # npm prints one version's dist as an object, or as an array of one.
  answer="$(jq -ce 'if type == "array" and length == 1 then .[0] else . end
    | select(type == "object" and (.integrity | type) == "string")' <<<"${answer}" 2>/dev/null)" || {
    seen="unreadable: the answer names no integrity"
    return
  }
  integrity="$(jq -r .integrity <<<"${answer}")"
  [[ "${integrity}" == "${sha512}" ]] ||
    die "${registry} HOLDS ${name} ${want} WITH ANOTHER DIGEST: ${integrity}, not ${sha512}; the version is used up, release the next one"
  seen=unattested
  if jq -e '(.attestations.url | type == "string" and length > 0)
    and .attestations.provenance.predicateType == "https://slsa.dev/provenance/v1"' <<<"${answer}" >/dev/null 2>&1; then
    seen=exact
  fi
}

# publish sends the archive. --provenance makes npm fail before it sends
# anything when it cannot sign; left to decide for itself, it goes on without.
publish() {
  local tag=() said
  if [[ "${want}" == *-* ]]; then
    tag=(--tag next)
  fi
  if said="$(cd "${work}" && "${npm_as_job[@]}" publish "${archive}" --provenance ${tag[@]+"${tag[@]}"} 2>&1)"; then
    printf '%s\n' "${said}"
    return
  fi
  printf '%s\n' "${said}" >&2
  case "${said}" in
    # What the registry answers when it holds the version and has not listed it
    # yet; reading it back says whether it is this archive.
    *"cannot publish over the previously published version"*)
      printf 'publish-typescript-dist: %s says it holds %s %s already\n' "${registry}" "${name}" "${want}"
      ;;
    *"npm error code ENEEDAUTH"*)
      die "the publication to ${registry} failed; ENEEDAUTH means it does not trust this job: the trusted publisher is missing, has expired or names another workflow or environment"
      ;;
    *) die "the publication to ${registry} failed; npm's last lines: $(tail -n 3 <<<"${said}" | tr '\n' ' ')" ;;
  esac
}

main() {
  if [[ "${1:-}" == --list ]]; then
    [[ $# -eq 2 ]] || die "usage: scripts/publish-typescript-dist.sh --list <directory>"
    file_of "$2"
    return
  fi
  [[ $# -eq 4 ]] || die "usage: scripts/publish-typescript-dist.sh <directory> npm|http://127.0.0.1:<port>/ <version> <file>"
  local want="$3" built="$4" registry dir manifest file archive name sha512 seen attempt npm npm_as_job
  local n='(0|[1-9][0-9]*)'
  [[ "${want}" =~ ^${n}\.${n}\.${n}(-(alpha|beta|rc)(\.${n})?)?$ ]] || die "${want} is not a version a release gives"
  case "$2" in
    npm) registry=https://registry.npmjs.org/ ;;
    *)
      [[ "$2" =~ ^http://127\.0\.0\.1:[1-9][0-9]*/$ ]] || die "no registry named $2"
      registry="$2"
      ;;
  esac
  command -v jq >/dev/null 2>&1 || die "jq is not on PATH"
  dir="$(cd "$1" && pwd)" || die "no directory $1"
  manifest="${_PUBLISH_TS_DIR}/typescript/manifest.json"
  file="$(file_of "${dir}")"
  [[ "${file}" == "${built}" ]] || die "${dir} holds ${file}, not the archive the build listed: ${built}"
  archive="${dir}/${file%% *}"
  sha512="${file##* }"

  work="$(mktemp -d)"
  trap 'rm -rf "${work}"' EXIT
  tar -xzOf "${archive}" package/package.json >"${work}/package.json" || die "${archive} holds no manifest"
  cmp -s "${work}/package.json" "${manifest}" || die "the archive's manifest is not the committed one"
  name="$(jq -er .name "${manifest}")" || die "the manifest names no package"
  [[ "$(jq -r .version "${manifest}")" == "${want}" ]] || die "the archive is not of version ${want}"
  take_npm

  read_registry
  case "${seen}" in
    exact | unattested) printf 'publish-typescript-dist: %s holds this archive as %s %s already\n' "${registry}" "${name}" "${want}" ;;
    absent) publish ;;
    *) die "${registry} cannot be read, so nothing was sent: ${seen}" ;;
  esac

  # Caches in front of the registry keep an answer for up to five minutes, the
  # one from before the publication included.
  for ((attempt = 1; attempt <= 24; attempt++)); do
    read_registry
    if [[ "${seen}" == exact ]]; then
      printf 'publish-typescript-dist: %s lists %s %s with the built digest %s and its provenance\n' \
        "${registry}" "${name}" "${want}" "${sha512}"
      return
    fi
    [[ ${attempt} -eq 24 ]] || sleep 15
  done
  die "${registry} does not list ${name} ${want} with the built digest and a provenance attestation; the last answer: ${seen}"
}

# The body is read whole before it runs, and nothing after this line is.
main "$@"; exit
