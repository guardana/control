#!/bin/bash -p
# shellcheck source-path=SCRIPTDIR
#
# Qualifies the AuthZEN adapter against an independent decision point: the
# Topaz release upstream.txt pins, run from its binaries on 127.0.0.1 only,
# with its database and certificates in a new work directory. It copies topazd
# and topaz there, refuses a copy whose sha256 is not the pinned one, and runs
# the copies, each hashed again before it starts and as the run ends. It
# loads manifest.yaml and data/ into Topaz's directory, asks every live case of
# cases.json through the adapter's client as the plane does, runs the gateway
# cases as scenarios through the plane under dev, stops Topaz and asks the
# stopped cases, then judges every case into the result file. Client and plane
# both run with pdp.allow_missing_request_id on and over plaintext loopback;
# each live case also records, as a control, what the client reads with that
# setting off. A case that did not run, or whose check could not tell, is
# unknown, never passed.
#
#   qualify.sh --topaz-dir <dir> --out <result.json>
#
# <dir> holds topazd and topaz from the pinned asset. The result goes to --out,
# which has to be named. Anything there as the run starts is refused, and what
# appears there later is not written over. The report writes in a directory beside
# it, and its file is linked to --out only once the report ended as a judged run
# does, so --out has to be where hard links can be made.
# The result names the commit that ran: the code built and the cases read come
# from an export of that commit. Before the build and again as the run ends, the
# export has to make, from its own bytes, the tree the commit's id names. This
# script is read whole at its start, so a write to its file changes nothing that
# runs, and compared with the commit's before the build. cases.json and
# upstream.txt are read once, before the build, and held to the commit's bytes;
# what judges a case, checks a binary or reaches the result is what was read then.
# The binaries the build made are hashed once built, before each start and as the
# run ends. A tree with uncommitted changes is refused before anything runs all the
# same, and one that changed during the run leaves no result, so nobody believes it
# qualified their edits.
#
# The script starts itself again with the variables named below and no other, so
# the caller's go, git and shell settings reach nothing it runs. Its first line
# keeps the caller's BASH_ENV and exported functions out of the first start;
# "bash qualify.sh" passes that line by and lets both in. The repository's own
# .git/config does reach git archive: a setting there that changes the export,
# such as core.autocrlf or tar.umask, is refused with it, not ignored. What the
# script still trusts:
#   - the tools on PATH, and what a shell started without -p did before the
#     second start;
#   - that the caller preloads no library (LD_PRELOAD on Linux, the DYLD_
#     variables on macOS): one reaches the first start before the script can clear
#     its environment, and is the caller's to keep out;
#   - the Go toolchain in the module cache, which go mod verify leaves out, and
#     that cache from go mod verify to the end of the build;
#   - the work directory's own observation files, logs and generated
#     configurations;
#   - that nothing was changed and put back unseen: a file of the export or a
#     binary between two comparisons, this script between its start and its own;
#   - that the answers are topazd's, which only the port and a live process id
#     tie to it;
#   - the caller's working directory and open descriptors, which topazd, topaz
#     and the plane inherit.
#
# Exit status: 0 every case passed, 1 one failed or the plane the scenarios ran
# through did not exit 0, 3 none failed and some are unknown, 2 the run could
# not be made or what ran is not known, and this run left no result.
main() {
  set -euo pipefail
  unset CDPATH
  die() {
    printf 'qualify: %s\n' "$*" >&2 || true
    exit 2
  }
  say() { printf 'qualify: %s\n' "$*" || die "nothing can be written to the output"; }

  here="$(dirname "${BASH_SOURCE[0]}")" || die "the script's directory cannot be read"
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
    shopt -s execfail
    exec /usr/bin/env -i "PATH=${PATH}" "TMPDIR=${TMPDIR:-/tmp}" "GOMODCACHE=${modules}" "${named[@]}" \
      /bin/bash --noprofile --norc -p "${here}/qualify.sh" --named-environment "$@" ||
      die "the script cannot start itself again"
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
  done <<<"${exported_names}" || die "the exported variables cannot be read"

  usage="usage: qualify.sh --topaz-dir <dir> --out <result.json>"
  topaz_dir=""
  out=""
  while (($#)); do
    [[ $# -ge 2 ]] || die "${usage}"
    case "$1" in
      --topaz-dir) topaz_dir="$2" ;;
      --out) out="$2" ;;
      *) die "${usage}" ;;
    esac
    shift 2
  done
  [[ -n "${topaz_dir}" && -n "${out}" ]] || die "${usage}"
  topaz_dir="$(cd "${topaz_dir}" >/dev/null 2>&1 && pwd)" || die "no directory ${topaz_dir}"
  # A run that is refused would leave an earlier pass standing for it.
  [[ ! -e "${out}" && ! -L "${out}" ]] || die "${out} already exists; remove it or name another --out"

  # brand <constant> prints a product name from internal/brand, the one place
  # that spells it.
  brand() {
    local value
    value="$(sed -n -E "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*\"([^\"]*)\".*\$/\1/p" "${src}/internal/brand/brand.go")" ||
      die "internal/brand/brand.go cannot be read"
    [[ -n "${value}" && "${value}" != *$'\n'* ]] || die "cannot read ${1} from internal/brand/brand.go"
    printf '%s\n' "${value}"
  }
  # hold <name> puts the export's cases.json or upstream.txt, without its last line
  # break, into held once what it read is the commit's. The file is not read again:
  # it can change after the export was last compared.
  hold() {
    local got want
    held="$(cat "${exported}/$1")" || die "$1 cannot be read"
    got="$(printf '%s\n' "${held}" | git -C "${root}" hash-object --no-filters --stdin)" || die "$1 cannot be hashed"
    want="$(git -C "${root}" rev-parse "${commit}:adapters/authzen/qualification/$1")" || die "the commit names no $1"
    [[ "${got}" == "${want}" ]] ||
      die "the export is not the commit: what was read of $1 has the id ${got}, the commit names ${want}"
  }
  # pinned <key> prints a value of upstream.txt, which the harness reads again
  # strictly for the result.
  pinned() {
    local value
    value="$(printf '%s\n' "${upstream}" | sed -n "s/^$1=//p")" || die "upstream.txt cannot be read"
    [[ -n "${value}" && "${value}" != *$'\n'* ]] || die "upstream.txt names no single ${1}"
    printf '%s\n' "${value}"
  }
  # ran <command> <status> ends the run over a command that failed, by its name
  # and how it ended.
  ran() {
    if (($2 > 128)); then die "$1 was ended by signal $(($2 - 128))"; fi
    die "$1 exited $2"
  }
  sha256() {
    if command -v sha256sum >/dev/null 2>&1; then
      sha256sum "$1" | cut -d' ' -f1
    else
      shasum -a 256 "$1" | cut -d' ' -f1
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
  # pinned_copy <bin> fails unless the run's copy of it has the pinned digest.
  pinned_copy() {
    local got want
    got="$(sha256 "${copies}/$1")" || die "cannot hash the copy of $1"
    want="$(pinned "$1_sha256")" || exit 2
    [[ "${got}" == "${want}" ]] || die "the copy of $1 has sha256 ${got}, not the pinned ${want}"
  }
  # unchanged <bin>... fails unless each binary the run built is still the one
  # the build made.
  unchanged() {
    local bin got
    for bin in "$@"; do
      got="$(sha256 "${work}/bin/${bin}")" || die "cannot hash the built ${bin}"
      [[ $'\n'"${built}" == *$'\n'"${got} ${bin}"$'\n'* ]] ||
        die "the built ${bin} has sha256 ${got}, not the one the build gave it"
    done
  }
  # filled <file> fails unless every placeholder of its template was replaced.
  filled() {
    local status=0
    grep -q '@[A-Z]*@' "$1" || status=$?
    [[ ${status} -le 1 ]] || die "${1##*/} cannot be searched"
    [[ ${status} -eq 1 ]] || die "a placeholder of ${1##*/}.tmpl is left"
  }
  # commit_files and export_files print one line for each file, its mode, its
  # blob id and its path, as the commit lists it and as the export holds it.
  # export_files <objects> stores the blobs in that git directory too.
  commit_files() {
    local status=0 strange quoted breaks
    git -C "${root}" ls-tree -r -z "${commit}" >"${work}/commit.tree" || die "the commit's files cannot be listed"
    # hash-object is given one name to a line, takes a carriage return off its end
    # and reads one that starts with a double quote as quoted.
    breaks="$(tr -d -c '\n\r' <"${work}/commit.tree" | wc -c)" ||
      die "line breaks cannot be counted in the commit's file names"
    [[ "${breaks}" -eq 0 ]] || die "a file name of the commit holds a line break or a carriage return"
    tr '\0' '\n' <"${work}/commit.tree" >"${work}/commit.lines" || die "the commit's files cannot be split into lines"
    strange="$(grep -v -E '^(100644|100755) blob ' "${work}/commit.lines")" || status=$?
    [[ ${status} -eq 1 ]] || die "the commit holds what is neither a plain file nor an executable one: ${strange}"
    status=0
    quoted="$(grep -E $'^[^\t]*\t"' "${work}/commit.lines")" || status=$?
    [[ ${status} -eq 1 ]] || die "a file name of the commit starts with a double quote: ${quoted}"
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
    (cd "${src}" && cut -d' ' -f2- "${work}/export.modes" | git --git-dir="$1" hash-object -w --no-filters --stdin-paths) \
      >"${work}/export.blobs" || die "the export's files cannot be hashed"
    paste -d' ' "${work}/export.blobs" "${work}/export.modes" |
      sed -E "s/^([0-9a-f]+) ([^ ]+) (.*)\$/\\2 \\1${tab}\\3/" | sort
  }
  # commit_tree <objects> prints the tree the commit's id names. The commit's bytes
  # are hashed first: git reads an object by the id it is filed under.
  commit_tree() {
    local id tree
    git -C "${root}" cat-file commit "${commit}" >"${work}/commit.object" || die "the commit cannot be read"
    id="$(git --git-dir="$1" hash-object -t commit --no-filters "${work}/commit.object")" ||
      die "the commit cannot be hashed"
    [[ "${id}" == "${commit}" ]] || die "the export is not the commit: what git reads as ${commit} has the id ${id}"
    tree="$(sed -n '1s/^tree //p' "${work}/commit.object")" || die "the commit's tree cannot be read"
    [[ -n "${tree}" ]] || die "the commit names no tree"
    printf '%s\n' "${tree}"
  }
  # export_is_commit fails unless the export holds the commit's files and no other,
  # each with the commit's mode and bytes: attributes and settings of the
  # repository can have git archive leave files out or rewrite them. The list of
  # files says where the two differ. The tree decides, for that list is what the
  # repository's objects say: it is written from the export's bytes in a new git
  # directory with no other object, configuration, attribute or ignore file.
  export_is_commit() {
    local objects named written
    objects="$(mktemp -d "${work}/objects.XXXXXX")" || die "no empty object directory can be made"
    # The result names a commit of 40 digits, whatever git's own default is.
    git init -q --bare --object-format=sha1 --template= "${objects}" || die "the empty object directory cannot be laid out"
    named="$(commit_tree "${objects}")" || exit 2
    commit_files >"${work}/commit.files" || die "the commit's files were not listed"
    export_files "${objects}" >"${work}/export.files" || die "the export's files were not listed"
    [[ -s "${work}/commit.files" ]] || die "the commit lists no file"
    cmp -s "${work}/commit.files" "${work}/export.files" ||
      die "the export is not the commit: $(diff "${work}/commit.files" "${work}/export.files" | head -5)"
    tr '\n' '\0' <"${work}/export.files" | git --git-dir="${objects}" update-index -z --index-info ||
      die "the export's files cannot be indexed"
    written="$(git --git-dir="${objects}" write-tree)" || die "the export's tree cannot be written"
    [[ "${written}" == "${named}" ]] ||
      die "the export is not the commit: its files make the tree ${written}, the commit names ${named}"
  }
  commit="$(clean_commit)" || exit 2

  work="$(mktemp -d "${TMPDIR}/qualify.XXXXXX")" || die "no work directory can be made in ${TMPDIR}"
  work="$(cd "${work}" && pwd -P)" || die "the work directory cannot be entered"
  copies="${work}/topaz"
  src="${work}/src"
  topaz_pid=""
  unfinished=""
  # stop <pid> ends a process this script started, by force after five seconds.
  stop() {
    kill -TERM "$1" 2>/dev/null || true
    for _ in $(seq 1 50); do
      kill -0 "$1" 2>/dev/null || break
      sleep 0.1 || break
    done
    kill -KILL "$1" 2>/dev/null || true
    wait "$1" 2>/dev/null || true
  }
  # shellcheck disable=SC2329 # the trap below calls it
  cleanup() {
    [[ -z "${topaz_pid}" ]] || stop "${topaz_pid}"
    rm -rf "${src}" "${work}/src.tar" "${work}/go-cache" "${work}"/objects.* || true
    [[ -z "${unfinished}" ]] || rm -rf -- "${unfinished}" || true
  }
  trap cleanup EXIT
  mkdir -p "${src}" "${work}/bin" "${work}/home" "${work}/db" "${work}/certs" "${work}/decisions" "${work}/gateway" \
    "${copies}" "${work}/go-home" "${work}/go-cache" || die "the work directory cannot be laid out"
  export HOME="${work}/go-home" GOCACHE="${work}/go-cache"
  status=0
  git -C "${root}" archive --format=tar -o "${work}/src.tar" "${commit}" || status=$?
  [[ ${status} -eq 0 ]] || ran "git archive" "${status}"
  tar -xf "${work}/src.tar" -C "${src}" || status=$?
  [[ ${status} -eq 0 ]] || ran tar "${status}"
  export_is_commit
  exported="${src}/adapters/authzen/qualification"
  cmp -s "${here}/qualify.sh" "${exported}/qualify.sh" || die "this script is not the commit's"
  hold cases.json
  cases="${held}"
  hold upstream.txt
  upstream="${held}"
  control="$(brand CLI)" || exit 2
  gateway="$(brand Gateway)" || exit 2

  for bin in topazd topaz; do
    [[ -f "${topaz_dir}/${bin}" && -x "${topaz_dir}/${bin}" ]] || die "${topaz_dir}/${bin} is not an executable file"
    cp "${topaz_dir}/${bin}" "${copies}/${bin}" || die "${topaz_dir}/${bin} was not copied"
    chmod 0500 "${copies}/${bin}" || die "${bin} cannot be made executable"
    pinned_copy "${bin}"
  done
  version="$(pinned version)" || exit 2
  say "Topaz ${version}, the copies of both binaries match upstream.txt"
  say "work directory ${work}"

  # This holds the cache to its own record of what it downloaded, and the build
  # holds that record to go.sum; neither does both.
  (cd "${src}" && go mod verify) || ran "go mod verify" "$?"
  say "building the harness, the plane and the example server from ${commit}"
  (cd "${src}" && go build -o "${work}/bin/" ./adapters/authzen/qualification/harness \
    "./cmd/${control}" "./cmd/${gateway}" ./examples/vulnerable-mcp-agent) || die "the binaries do not build"
  # The plane starts the CLI beside it and the example server.
  bins=(harness "${control}" "${gateway}" vulnerable-mcp-agent)
  built=""
  for bin in "${bins[@]}"; do
    digest="$(sha256 "${work}/bin/${bin}")" || die "cannot hash the built ${bin}"
    built+="${digest} ${bin}"$'\n'
  done
  # harness <command> <argument>... runs it with the commit's cases.json on
  # descriptor 3 and its upstream.txt on 4.
  harness() {
    unchanged harness
    (
      exec 3< <(printf '%s\n' "${cases}") 4< <(printf '%s\n' "${upstream}") ||
        die "the harness was not given the cases and the pin"
      # Under set -e bash 3.2 ends with 1 where a command cannot be started, which
      # is a report's word for a failed case.
      set +e
      "${work}/bin/harness" "$@"
    )
  }

  ports="$(harness ports -n 4)" || die "no free loopback ports"
  read -r grpc rest health metrics <<<"${ports}" || die "the loopback ports cannot be read"
  [[ -n "${metrics}" ]] || die "fewer than four loopback ports"
  sed -e "s/@GRPC@/${grpc}/g" -e "s/@GATEWAY@/${rest}/g" -e "s/@HEALTH@/${health}/g" -e "s/@METRICS@/${metrics}/g" \
    "${exported}/topaz.yaml.tmpl" >"${work}/topaz.yaml" || die "topaz.yaml was not written"
  filled "${work}/topaz.yaml"
  grep -E 'listen_address|address:' "${work}/topaz.yaml" >"${work}/addresses" || die "topaz.yaml names no address"
  status=0
  grep -v -q '"127\.0\.0\.1:[0-9]*"' "${work}/addresses" || status=$?
  [[ ${status} -le 1 ]] || die "the addresses of topaz.yaml cannot be searched"
  [[ ${status} -eq 1 ]] || die "topaz.yaml names an address off the loopback"
  identifier="http://127.0.0.1:${rest}"

  # Topaz is given no variable of this environment: its home, configuration, data
  # and certificates are the work directory's. The working directory and the open
  # descriptors stay the caller's.
  topaz_env=(env -i "PATH=/usr/bin:/bin" "HOME=${work}/home" "XDG_CONFIG_HOME=${work}/home/.config"
    "XDG_DATA_HOME=${work}/home/.local/share" "TOPAZ_DB_DIR=${work}/db" "TOPAZ_CERTS_DIR=${work}/certs"
    "TOPAZ_DECISIONS_DIR=${work}/decisions" "TOPAZ_NO_CHECK=true" "TOPAZ_NO_COLOR=true")
  say "starting topazd, its directory gateway at ${identifier}"
  pinned_copy topazd
  "${topaz_env[@]}" "${copies}/topazd" run -c "${work}/topaz.yaml" >"${work}/topazd.log" 2>&1 &
  topaz_pid=$!
  harness wait -url "${identifier}/.well-known/authzen-configuration" -timeout 60s ||
    die "topazd did not answer: $(tail -5 "${work}/topazd.log")"
  kill -0 "${topaz_pid}" 2>/dev/null || die "topazd exited: $(tail -5 "${work}/topazd.log")"

  pinned_copy topaz
  "${topaz_env[@]}" "${copies}/topaz" directory set manifest "${exported}/manifest.yaml" \
    --host "127.0.0.1:${grpc}" --insecure >"${work}/manifest.log" 2>&1 ||
    die "the manifest was not set: $(cat "${work}/manifest.log")"
  harness load -directory "${identifier}" -data "${exported}/data" || die "the directory data was not written"

  harness ask -cases /dev/fd/3 -identifier "${identifier}" -phase live -out "${work}/live.jsonl" ||
    die "the live cases did not run"

  harness scenarios -cases /dev/fd/3 -dir "${work}/gateway" >"${work}/scenarios.txt" ||
    die "the scenarios were not written"
  sed -e "s|@PDP@|${identifier}|g" -e "s|@UPSTREAM@|${work}/bin/vulnerable-mcp-agent|g" \
    "${exported}/gateway.yaml.tmpl" >"${work}/gateway/gateway.yaml" || die "gateway.yaml was not written"
  filled "${work}/gateway/gateway.yaml"
  scenario_args=()
  while IFS= read -r path; do
    [[ -z "${path}" ]] || scenario_args+=(--scenario "${path}")
  done <"${work}/scenarios.txt" || die "the scenarios were not read"
  gateway_status=none
  if [[ ${#scenario_args[@]} -gt 0 ]]; then
    say "running $((${#scenario_args[@]} / 2)) scenario(s) through the plane under dev"
    unchanged "${control}" "${gateway}" vulnerable-mcp-agent
    gateway_status=0
    # dev refuses any variable of the product's own in its environment.
    env -i "PATH=/usr/bin:/bin" "HOME=${work}/home" "TMPDIR=${TMPDIR}" \
      "${work}/bin/${gateway}" dev --config "${work}/gateway/gateway.yaml" --policy "${work}/gateway/policy.json" \
      --state "${work}/gateway/state" "${scenario_args[@]}" >"${work}/gateway.log" 2>&1 || gateway_status=$?
    # What env ends with where it did not start the plane.
    [[ ${gateway_status} -lt 125 || ${gateway_status} -gt 127 ]] ||
      die "the plane could not be started: env ended with ${gateway_status}: $(tail -5 "${work}/gateway.log")"
    say "dev exited ${gateway_status}"
  fi
  : >"${work}/gateway.jsonl" || die "no file for what the plane's cases saw"
  harness gateway -cases /dev/fd/3 -log "${work}/gateway.log" -out "${work}/gateway.jsonl" ||
    die "the scenario report was not read"

  # An answer at the address of a topazd that is gone was another program's.
  kill -0 "${topaz_pid}" 2>/dev/null || die "topazd exited during the run: $(tail -5 "${work}/topazd.log")"
  say "stopping topazd"
  stop "${topaz_pid}"
  topaz_pid=""
  harness ask -cases /dev/fd/3 -identifier "${identifier}" -phase stopped -out "${work}/stopped.jsonl" ||
    die "the stopped cases did not run"

  ended="$(clean_commit)" || exit 2
  [[ "${ended}" == "${commit}" ]] || die "the tree moved from ${commit} to ${ended} during the run"
  export_is_commit
  unchanged "${bins[@]}"
  system="$(uname -sr)" || die "the system cannot be named"
  say "logs ${work}/topazd.log and ${work}/gateway.log"
  say "results ${out}"
  unfinished="$(mktemp -d -- "${out}.unfinished.XXXXXX")" || die "no directory can be made beside ${out}"
  status=0
  harness report -cases /dev/fd/3 -cases-name adapters/authzen/qualification/cases.json \
    -observed "${work}/live.jsonl,${work}/gateway.jsonl,${work}/stopped.jsonl" -upstream /dev/fd/4 \
    -binaries "${copies}" -tree "${commit}" -plane-exit "${gateway_status}" -os "${system}" \
    -out "${unfinished}/result.json" || status=$?
  # The report ends with 2 where it wrote no result, and says why.
  [[ ${status} -eq 0 || ${status} -eq 1 || ${status} -eq 3 ]] || die "there is no result: the report ended with ${status}"
  [[ -f "${unfinished}/result.json" ]] || die "there is no result: the report ended with ${status} and wrote none"
  # link, unlike ln, puts nothing inside a directory that has appeared at --out.
  link -- "${unfinished}/result.json" "${out}" ||
    die "there is no result: ${out}: file exists, or no hard link can be made there"
  return "${status}"
}
# On one line, so the shell has read the exit before main runs.
main "$@"; exit
