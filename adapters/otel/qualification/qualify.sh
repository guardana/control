#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
#
# Qualifies the OTLP exporter against an independent collector: the
# OpenTelemetry Collector Contrib release upstream.txt pins, run from its
# binary on 127.0.0.1 only, over TLS with authorities made for the run, in a
# new work directory. It copies the release asset there, refuses a copy whose
# sha256 is not the pinned one, unpacks the collector from the copy, refuses a
# binary whose sha256 is not the pinned one, and runs that binary, hashed again
# before each start and as the run ends. For each case of cases.json the
# harness starts the collector on a configuration of collector.yaml.tmpl,
# drives the exporter over a real spool into it, and compares what the
# collector's file exporter wrote with the lines the spool held, byte for byte.
# A case that did not run, or whose check could not tell, is unknown, never
# passed. The script downloads nothing.
#
# What it qualifies is the adapter: the collector's authority reaches it
# through the client option, and no plane and no plane's configuration runs.
#
#   qualify.sh --asset <file.tar.gz> --out <result.json>
#
# <file.tar.gz> is the release asset upstream.txt names. While upstream.txt
# holds no binary_sha256 the script unpacks the asset, prints the digest of the
# binary in it and refuses to run. The result goes to --out, which has no
# default: a name of the script's own would be the last run's tracked result.
# Anything there as the run starts is refused, and what appears there later is
# not written over. The result names the commit that ran: the code built and the
# cases read come from an export of that commit, compared with it file by file
# before the build and again as the run ends, and this script has to be that
# commit's. The cases, the pins and the configuration are hashed as the first
# comparison passes, and what reads them later, the report too, refuses other
# bytes. A setting in the repository's own .git/config still reaches git
# archive; one that changes the bytes of a file or whether it is executable is
# refused, not ignored. The harness is hashed as it is built and compared before
# each start, the last of which writes the result. A tree with uncommitted
# changes is refused before anything runs all the same, and one that changed
# during the run leaves no result, so nobody believes it qualified their edits.
#
# The script starts itself again with the variables named below and no other, so
# the caller's go, git and shell settings reach nothing it runs. What it still
# trusts is the tools on PATH, the Go toolchain in the module cache, which go
# mod verify leaves out, and what the caller's shell did before that start. A
# library the caller has the system preload, by LD_PRELOAD or a DYLD_ variable,
# is in that first shell before it can clear anything, and is the caller's to
# keep out. Nothing holds what the run wrote in its own work directory, the
# observations among it, against another program of the same user.
#
# Exit status: 0 every case passed, 1 one failed, 3 none failed and some are
# unknown, 2 the harness itself could not run, which a message always explains.
# A collector that cannot be started, or that ends with 125, 126 or 127 before it
# answers, as a shell and env do for a program they cannot start, is a 2.
#
# The shell reads a script as it runs it. Everything here is in functions that
# the last line starts, and that line ends the shell, so the whole file is read
# before anything runs and a change of it during the run changes nothing.

set -euo pipefail
unset CDPATH
work="" src="" copies="" judged="" explained=""

die() {
  printf 'qualify: %s\n' "$*" >&2
  stop
}
# stop ends the run where a message already says why.
stop() {
  explained=yes
  exit 2
}
say() { printf 'qualify: %s\n' "$*"; }

# vacant refuses a result path something is at: a run that is refused would
# leave an earlier pass standing for it.
vacant() {
  [[ ! -e "$1" && ! -L "$1" ]] || die "$1 already exists; remove it or name another --out"
}
# pinned <key> prints a value of upstream.txt as it was read, once, for its
# digest; the harness reads the file again by that digest, and strictly.
pinned() {
  local value
  value="$(printf '%s' "${upstream}" | sed -n "s/^$1=//p")"
  [[ -n "${value}" && "${value}" != *$'\n'* ]] || die "upstream.txt names no single ${1}"
  printf '%s\n' "${value}"
}
# ran <command> <status> ends the run over a command that failed, by its name
# and how it ended.
ran() {
  if (($2 > 128)); then die "$1 was ended by signal $(($2 - 128))"; fi
  die "$1 exited $2"
}
# sha256 [<file>] prints the digest of a file, or of its input.
sha256() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$@" | cut -d' ' -f1
  else
    shasum -a 256 "$@" | cut -d' ' -f1
  fi
}
# clean_commit prints the commit the tree is at, and fails where the tree holds
# a change that commit does not.
clean_commit() {
  local commit porcelain
  commit="$(git -C "${root}" rev-parse HEAD)" || die "the tree's commit cannot be read"
  porcelain="$(git -C "${root}" status --porcelain --untracked-files=normal)" || die "the tree's state cannot be read"
  [[ -z "${porcelain}" ]] || die "the tree has uncommitted changes, so no commit names what would run"
  printf '%s\n' "${commit}"
}
# commit_files and export_files print one line for each file, its mode, its
# blob id and its path, as the commit lists it and as the export holds it. Git
# reads the paths to hash one to a line, drops a carriage return that ends one
# and takes the quotes off one that starts with a double quote, so a name with
# either character could be hashed as its neighbour.
commit_files() {
  local status=0 strange odd
  git -C "${root}" ls-tree -r -z "${commit}" >"${work}/commit.tree" || die "the commit's files cannot be listed"
  odd="$(tr -d -c '\n\r"' <"${work}/commit.tree" | wc -c)" || die "the commit's file names cannot be read"
  [[ "${odd}" -eq 0 ]] || die "a file name of the commit holds a line break, a carriage return or a double quote"
  tr '\0' '\n' <"${work}/commit.tree" >"${work}/commit.lines" || die "the commit's file names cannot be read"
  strange="$(grep -v -E '^(100644|100755) blob ' "${work}/commit.lines")" || status=$?
  [[ ${status} -eq 1 ]] || die "the commit holds what is neither a plain file nor an executable one: ${strange}"
  sed -E 's/^([0-9]+) blob /\1 /' "${work}/commit.lines" | sort
}
export_files() {
  local tab=$'\t'
  (
    cd "${src}" &&
      find . ! -type d ! -type f | sed -e 's|^\./|other |' &&
      find . -type f -perm -100 | sed -e 's|^\./|100755 |' &&
      find . -type f ! -perm -100 | sed -e 's|^\./|100644 |'
  ) >"${work}/export.modes" || die "the export's files cannot be listed"
  (cd "${src}" && cut -d' ' -f2- "${work}/export.modes" | git hash-object --no-filters --stdin-paths) \
    >"${work}/export.blobs" || die "the export's files cannot be hashed"
  paste -d' ' "${work}/export.blobs" "${work}/export.modes" |
    sed -E "s/^([0-9a-f]+) ([^ ]+) (.*)\$/\\2 \\1${tab}\\3/" | sort
}
# export_is_commit fails unless the export holds the commit's files and no other,
# each with the commit's mode and bytes: attributes and settings of the
# repository can have git archive leave files out or rewrite them.
export_is_commit() {
  commit_files >"${work}/commit.files" || die "the commit's files were not listed"
  export_files >"${work}/export.files" || die "the export's files were not listed"
  [[ -s "${work}/commit.files" ]] || die "the commit lists no file"
  cmp -s "${work}/commit.files" "${work}/export.files" ||
    die "the export is not the commit: $(diff "${work}/commit.files" "${work}/export.files" | head -5)"
}
# built_harness fails unless the harness is still what the build left.
built_harness() {
  local got
  got="$(sha256 "${work}/bin/harness")" || die "the harness cannot be hashed"
  [[ "${got}" == "${built}" ]] || die "the harness has sha256 ${got}, not the ${built} it was built with"
}
harness() {
  built_harness
  "${work}/bin/harness" "$@"
}
# ended runs as the script exits. The collector and its asset are large, and the
# result keeps their digests. A run that no report judged and no message
# explained could not be made, whatever its last command's status was.
# shellcheck disable=SC2329 # the EXIT trap calls it
ended() {
  local status=$?
  if [[ -n "${work}" ]]; then
    rm -rf "${src}" "${work}/src.tar" "${work}/go-cache" "${copies}" || true
  fi
  [[ -n "${judged}${explained}" ]] || die "a command failed with status ${status} and said no more"
}

main() {
  trap ended EXIT
  self="${BASH_SOURCE[0]}"
  here="."
  [[ "${self}" != */* ]] || here="${self%/*}"
  here="$(cd "${here}" >/dev/null 2>&1 && pwd)" || die "the script's directory cannot be entered"
  root="$(cd "${here}/../../.." >/dev/null 2>&1 && pwd)" || die "the repository cannot be entered"

  # What the run exports besides PATH, TMPDIR and GOMODCACHE, which are the
  # caller's, and HOME and GOCACHE, which are new directories of the run's own.
  # GOTOOLCHAIN stays out: go.mod names the version, and an older installed go has
  # to be free to start it.
  named=(GOENV=off GOFLAGS='' GOWORK=off GOPROXY=off CGO_ENABLED=0
    GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 GIT_NO_REPLACE_OBJECTS=1)
  if [[ "${1-}" != --named-environment ]]; then
    # Asked of the user's own go settings, which may move the cache.
    modules="$(cd / && env -i "PATH=${PATH}" "HOME=${HOME-}" ${GOPATH:+"GOPATH=${GOPATH}"} \
      ${GOMODCACHE:+"GOMODCACHE=${GOMODCACHE}"} go env GOMODCACHE)" || die "go names no module cache"
    [[ -n "${modules}" ]] || die "go names no module cache"
    exec /usr/bin/env -i "PATH=${PATH}" "TMPDIR=${TMPDIR:-/tmp}" "GOMODCACHE=${modules}" "${named[@]}" \
      /bin/bash --noprofile --norc -p "${here}/qualify.sh" --named-environment "$@"
  fi
  shift
  # Without -p this shell took the caller's functions in, which no list of
  # variables shows.
  [[ "$-" == *p* ]] || die "the shell runs without -p; start this script without --named-environment"
  for pair in "${named[@]}"; do
    name="${pair%%=*}"
    [[ "${!name-unset}" == "${pair#*=}" ]] || die "${name} is not \"${pair#*=}\""
  done
  exported_names="$(compgen -e)" || die "the exported variables cannot be listed"
  while IFS= read -r name; do
    case "${name}" in
      # The shell sets the last four by itself.
      PATH | TMPDIR | GOMODCACHE | PWD | OLDPWD | SHLVL | _) ;;
      *) [[ " ${named[*]}" == *" ${name}="* ]] || die "${name} is exported; start this script without --named-environment" ;;
    esac
  done <<<"${exported_names}"

  usage="usage: qualify.sh --asset <file.tar.gz> --out <result.json>"
  asset=""
  out=""
  while (($#)); do
    [[ $# -ge 2 ]] || die "${usage}"
    case "$1" in
      --asset) asset="$2" ;;
      --out) out="$2" ;;
      *) die "${usage}" ;;
    esac
    shift 2
  done
  [[ -n "${asset}" && -n "${out}" ]] || die "${usage}"
  vacant "${out}"
  commit="$(clean_commit)" || stop

  dir="$(mktemp -d "${TMPDIR}/qualify.XXXXXX")" || die "no work directory can be made in ${TMPDIR}"
  dir="$(cd "${dir}" && pwd -P)" || die "the work directory cannot be entered"
  copies="${dir}/collector"
  src="${dir}/src"
  work="${dir}"
  mkdir -p "${src}" "${work}/bin" "${work}/cases" "${copies}" "${work}/go-home" "${work}/go-cache" ||
    die "the work directory cannot be laid out"
  export HOME="${work}/go-home" GOCACHE="${work}/go-cache"
  status=0
  git -C "${root}" archive --format=tar -o "${work}/src.tar" "${commit}" || status=$?
  [[ ${status} -eq 0 ]] || ran "git archive" "${status}"
  tar -xf "${work}/src.tar" -C "${src}" || status=$?
  [[ ${status} -eq 0 ]] || ran tar "${status}"
  export_is_commit
  exported="${src}/adapters/otel/qualification"
  cmp -s "${here}/qualify.sh" "${exported}/qualify.sh" || die "this script is not the commit's"

  # The export is compared again after the cases ran, so a file that was another
  # by now does not pass that; every later read is of bytes with these digests.
  # The dot keeps the line breaks that end the file.
  upstream="$(cat "${exported}/upstream.txt" && echo .)" || die "upstream.txt cannot be read"
  upstream="${upstream%.}"
  upstream_sha256="$(printf '%s' "${upstream}" | sha256)" || die "upstream.txt cannot be hashed"
  cases_sha256="$(sha256 "${exported}/cases.json")" || die "cases.json cannot be hashed"
  template_sha256="$(sha256 "${exported}/collector.yaml.tmpl")" || die "collector.yaml.tmpl cannot be hashed"
  held=(-cases "${exported}/cases.json" -cases-sha256 "${cases_sha256}"
    -upstream "${exported}/upstream.txt" -upstream-sha256 "${upstream_sha256}"
    -template "${exported}/collector.yaml.tmpl" -template-sha256 "${template_sha256}")

  version="$(pinned version)" || stop
  [[ -f "${asset}" ]] || die "there is no file ${asset}; upstream.txt names $(pinned asset) of $(pinned source)"
  cp "${asset}" "${copies}/asset.tar.gz" || die "${asset} was not copied"
  want="$(pinned asset_sha256)" || stop
  got="$(sha256 "${copies}/asset.tar.gz")" || die "the copy of the asset cannot be hashed"
  [[ "${got}" == "${want}" ]] || die "the copy of the asset has sha256 ${got}, not the pinned ${want}"
  binary="${copies}/otelcol-contrib"
  tar -xzf "${copies}/asset.tar.gz" -C "${copies}" otelcol-contrib || die "the asset holds no otelcol-contrib that unpacks"
  [[ -f "${binary}" && ! -L "${binary}" ]] || die "otelcol-contrib in the asset is no plain file"
  chmod 0500 "${binary}" || die "the collector's mode cannot be set"
  got="$(sha256 "${binary}")" || die "the collector cannot be hashed"
  if [[ $'\n'"${upstream}" == *$'\nbinary_sha256=\n'* ]]; then
    die "upstream.txt pins no binary_sha256 yet. The collector in the pinned asset has sha256 ${got}: write it there, commit it, and run this again"
  fi
  want="$(pinned binary_sha256)" || stop
  [[ "${got}" == "${want}" ]] || die "the collector has sha256 ${got}, not the pinned ${want}"
  say "collector ${version}, the asset and the binary in it match upstream.txt"
  say "work directory ${work}"

  # This holds the cache to its own record of what it downloaded, and the build
  # holds that record to go.sum; neither does both.
  (cd "${src}" && go mod verify) || ran "go mod verify" "$?"
  say "building the harness from ${commit}"
  (cd "${src}" && go build -o "${work}/bin/" ./adapters/otel/qualification/harness) || die "the harness does not build"
  built="$(sha256 "${work}/bin/harness")" || die "the harness cannot be hashed"

  say "running the cases"
  harness run "${held[@]}" -collector "${binary}" -work "${work}/cases" -out "${work}/observed.jsonl" ||
    die "the cases did not run"

  now="$(clean_commit)" || stop
  [[ "${now}" == "${commit}" ]] || die "the tree moved from ${commit} to ${now} during the run"
  export_is_commit
  system="$(uname -srm)" || die "the system cannot be named"
  say "each case's configuration and logs are under ${work}/cases"
  say "results ${out}"
  status=0
  harness report "${held[@]}" -cases-name adapters/otel/qualification/cases.json \
    -template-name adapters/otel/qualification/collector.yaml.tmpl -observed "${work}/observed.jsonl" \
    -asset "${copies}/asset.tar.gz" -collector "${binary}" -tree "${commit}" -os "${system}" -out "${out}" || status=$?
  case ${status} in
    0 | 1 | 3) judged=yes ;;
    *) ran "the report" "${status}" ;;
  esac
  return "${status}"
}
main "$@"; exit
