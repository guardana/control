#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
#
# Runs docs/guides/connect-an-existing-mcp-setup.md end to end with an MCP
# client this module does not contain: the MCP project's Python SDK, locked in
# examples/connect-a-filesystem-server/client/uv.lock, against the reference
# filesystem server locked in that example's package-lock.json, through a
# plane built from this tree. Doctor has to classify all 14 tools. The client
# then takes every case of adapters/mcp/qualification/cases.json twice, over
# HTTP and with the plane started as its own child on stdio, and each step it
# observed is judged against that file. A case that did not run to its end is
# "not run", which fails the check as a failed one does. Over HTTP the client
# connects to what a project's configuration file says, which the setup
# commands change from the server to the plane before the cases, hold the
# calls against and put back byte for byte after them. The trail has to be an
# unbroken chain the report program reads, holding the rows the cases leave and
# no other. It is not part of make quality; CI runs it as a job of its own on
# every pull request (ADR-0057).
#
#   scripts/check-mcp-client.sh [--out <result.json>]
#
# With --out the run is a qualification and leaves one result: what
# upstream.txt pins, the digest of the case file, the commit that ran, and each
# case's expectation, observation and verdict. Anything at that path is refused
# before the run, and never written over. What is built and read then comes
# from an export of the commit, compared with it file by file at both ends, and
# a tree with uncommitted changes is refused. No result is left where the trail
# or a program's stop was not as it should be. What such a run still trusts is
# the shell that starts it, the tools on PATH, the Go toolchain, the caches of
# uv and npm, and its own work directory. Of what that holds, the export
# and the programs built from it are checked at both ends and not in between;
# the installed client and server, the state and the trail are not checked.
#
# Node.js is the node on PATH and must be NODE_VERSION; uv must be UV_VERSION.
set -euo pipefail

# The whole check is one function, called on the last line, so bash has read
# all of this file before the first step and a rewrite of it changes no later
# one. docscheck reads some of these lines from their first column.
main() {
_CHECK_MCP_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=tool-versions.env
. "${_CHECK_MCP_DIR}/tool-versions.env"
# shellcheck source=lib/python-env.sh
. "${_CHECK_MCP_DIR}/lib/python-env.sh"

root="$(cd "${_CHECK_MCP_DIR}/.." >/dev/null 2>&1 && pwd)"
qualification=adapters/mcp/qualification
# The cases this check runs, over each transport. The case file is the list
# that is judged, so one missing here is "not run".
run_list=(list allow block hold-then-approve upstream-refusal)
# The product's names, as scripts/rename-product.sh rewrites them.
control=guardana-control
gateway=guardana-gateway
ns=guardana.control/

die() {
  printf 'check-mcp-client: %s\n' "$*" >&2
  exit 1
}

say() { printf 'check-mcp-client: %s\n' "$*"; }

out=""
case "$#:${1-}" in
  0:) ;;
  2:--out) out="$2" ;;
  *) die "usage: check-mcp-client.sh [--out <result.json>]" ;;
esac
[[ $# -eq 0 || -n "${out}" ]] || die "--out names no file"

# clean_commit prints the commit the tree is at, and fails where the tree holds
# a change that commit does not.
clean_commit() {
  local at changes
  at="$(git -C "${root}" rev-parse --verify 'HEAD^{commit}')" || die "the tree's commit cannot be read"
  changes="$(git -C "${root}" status --porcelain --untracked-files=normal)" || die "the tree's state cannot be read"
  [[ -z "${changes}" ]] || die "the tree has uncommitted changes, so no commit names what would run"
  printf '%s\n' "${at}"
}
commit=""
if [[ -n "${out}" ]]; then
  out_dir="$(cd "$(dirname "${out}")" >/dev/null 2>&1 && pwd)" || die "there is no directory for ${out}"
  out="${out_dir}/$(basename "${out}")"
  [[ ! -e "${out}" && ! -L "${out}" ]] || die "${out} already exists; name another --out"
  # The caller's git and go settings can point both at other bytes.
  git_variables="$(git rev-parse --local-env-vars)" || die "git does not name its variables"
  while IFS= read -r name; do unset "${name}"; done <<<"${git_variables}"
  export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 GIT_ATTR_NOSYSTEM=1 GIT_NO_REPLACE_OBJECTS=1
  export GOENV=off GOFLAGS='' GOWORK=off CGO_ENABLED=0
  commit="$(clean_commit)" || exit 1
fi

have_node="$(node --version 2>/dev/null)" || die "node is not on PATH; Node.js ${NODE_VERSION} is needed"
[[ "${have_node}" == "v${NODE_VERSION}" ]] || die "node: want v${NODE_VERSION}, have ${have_node}"
python_uv_pinned || die "uv is not the pinned one"

work="$(mktemp -d)"
work="$(cd "${work}" && pwd -P)"
pids=()
# stop <pid> ends a process this script started, by force after five
# seconds, and forgets it.
# shellcheck disable=SC2329 # cleanup calls it
stop() {
  local pid="$1" left i
  kill -TERM "${pid}" 2>/dev/null || true
  for i in $(seq 1 50); do
    kill -0 "${pid}" 2>/dev/null || break
    sleep 0.1
  done
  kill -KILL "${pid}" 2>/dev/null || true
  wait "${pid}" 2>/dev/null || true
  left=()
  for i in ${pids[@]+"${pids[@]}"}; do [[ "${i}" == "${pid}" ]] || left+=("${i}"); done
  pids=(${left[@]+"${left[@]}"})
}
# shellcheck disable=SC2329 # the EXIT trap calls it
cleanup() {
  local pid
  for pid in ${pids[@]+"${pids[@]}"}; do stop "${pid}"; done
  rm -rf "${work}"
}
trap cleanup EXIT

# export_is_commit fails unless the export holds the commit's files and no
# other, each with the commit's mode and bytes: attributes and settings of the
# repository can have git archive leave files out or rewrite them.
export_is_commit() {
  git -C "${root}" -c core.quotePath=false ls-tree -r "${commit}" >"${work}/commit.tree" ||
    die "the commit's files cannot be listed"
  (cd "${src}" && find . -type f -perm -100 | sed 's|^\./|100755 |' &&
    find . ! -type d ! \( -type f -perm -100 \) | sed 's|^\./|100644 |') >"${work}/export.modes" ||
    die "the export's files cannot be listed"
  (cd "${src}" && cut -d' ' -f2- "${work}/export.modes" | git hash-object --no-filters --stdin-paths) \
    >"${work}/export.blobs" || die "the export's files cannot be hashed"
  sed -E $'s/^([0-9]+) [a-z]+ ([0-9a-f]+)\t/\\2 \\1 /' "${work}/commit.tree" | LC_ALL=C sort >"${work}/commit.files"
  paste -d' ' "${work}/export.blobs" "${work}/export.modes" | LC_ALL=C sort >"${work}/export.files"
  [[ -s "${work}/commit.files" ]] || die "the commit lists no file"
  cmp -s "${work}/commit.files" "${work}/export.files" || die "the export is not the commit ${commit}"
}
# digest_of prints a file's SHA-256. Output of another shape fails here, never
# as an empty digest that both sides of the comparison would share.
digest_of() {
  local printed sum
  printed="$(sha256sum <"$1")" || return 1
  sum="${printed%% *}"
  [[ "${sum}" =~ ^[0-9a-f]{64}$ ]] || return 1
  printf '%s\n' "${sum}"
}
# built <program> records the digest of a program this run has just built, and
# built_is_unchanged fails unless each still has the one it was built with.
programs=()
digests=()
built() {
  local digest
  digest="$(digest_of "$1")" || die "$1 cannot be hashed"
  programs+=("$1")
  digests+=("${digest}")
}
built_is_unchanged() {
  local i now
  for i in "${!programs[@]}"; do
    now="$(digest_of "${programs[i]}")" || die "${programs[i]} cannot be hashed"
    [[ "${now}" == "${digests[i]}" ]] ||
      die "$(basename "${programs[i]}") is not the program this run built: sha256 ${now}, built as ${digests[i]}"
  done
}
src="${root}"
if [[ -n "${out}" ]]; then
  say "exporting ${commit}"
  src="${work}/src"
  mkdir "${src}"
  git -C "${root}" archive --format=tar -o "${work}/src.tar" "${commit}" || die "the commit cannot be exported"
  tar -xf "${work}/src.tar" -C "${src}" || die "the export cannot be unpacked"
  export_is_commit
  for name in check-mcp-client.sh tool-versions.env lib/python-env.sh; do
    cmp -s "${_CHECK_MCP_DIR}/${name}" "${src}/scripts/${name}" || die "scripts/${name} is not the commit's"
  done
  (cd "${src}" && go mod verify) || die "the module cache is not what go downloaded"
fi
example="${src}/examples/connect-a-filesystem-server"
cases="${src}/${qualification}/cases.json"
upstream="${src}/${qualification}/upstream.txt"

say "building the plane and the client"
go -C "${src}" build -o "${work}/bin/" "./cmd/${control}" "./cmd/${gateway}" || die "the binaries do not build"
built "${work}/bin/${control}"
built "${work}/bin/${gateway}"
PATH="${work}/bin:${PATH}"

python_env "${work}" || die "no scratch directory for bytecode"
venv="${work}/venv"
"${clean[@]}" "UV_PROJECT_ENVIRONMENT=${venv}" uv sync --quiet --project "${example}/client" \
  --python "${CLIENT_PYTHON_VERSION}" --locked --no-build --no-install-project ||
  die "the locked client could not be installed; is CPython ${CLIENT_PYTHON_VERSION} there (make bootstrap)?"
py=("${clean[@]}" "${venv}/bin/python" -I)

# free_port prints a loopback port nothing listens on now, so two trees can
# run the check at once.
free_port() {
  "${py[@]}" -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}
listen="127.0.0.1:$(free_port)"
health="127.0.0.1:$(free_port)"

say "step 1: the profile, the policy and the server"
cp -R "${example}" "${work}/plane"
chmod 700 "${work}/plane"
cp "${src}/examples/starter-packs/approval-for-writes/policy.json" "${work}/plane/"
go -C "${src}/examples/evidence-report" build -o "${work}/plane/bin/" . || die "the report program does not build"
built "${work}/plane/bin/evidence-report"
cd "${work}/plane"
npm ci --ignore-scripts --no-audit --no-fund --silent || die "npm ci refused the lockfile"
mkdir -m 700 spool approvals holds

# pinned <key> prints a value of upstream.txt.
pinned() { sed -n "s/^$1=//p" "${upstream}"; }
# drifted prints what the run installed or locks that upstream.txt does not pin.
drifted() {
  local have
  have="$("${py[@]}" -c 'import importlib.metadata, sys; print(importlib.metadata.version(sys.argv[1]))' "$(pinned client_name)")"
  [[ "${have}" == "$(pinned client_version)" ]] || echo "the client is version ${have}"
  have="$(node -p 'require(process.argv[1]).version' "${work}/plane/node_modules/$(pinned server_name)/package.json")"
  [[ "${have}" == "$(pinned server_version)" ]] || echo "the server is version ${have}"
  grep -qF "/$(pinned client_asset)\", hash = \"sha256:$(pinned client_asset_sha256)\"" "${src}/$(pinned client_lock)" ||
    echo "$(pinned client_lock) locks another client"
  grep -A1 -F "/$(pinned server_asset)\"" "${src}/$(pinned server_lock)" | grep -qF "\"$(pinned server_asset_integrity)\"" ||
    echo "$(pinned server_lock) locks another server"
}
drift="$(drifted)"
if [[ -n "${drift}" ]]; then
  [[ -z "${out}" ]] || die "upstream.txt does not pin what would run: ${drift}"
  say "upstream.txt does not pin what runs, so --out would be refused: ${drift}"
fi

say "step 2: keys, a signed policy and its statement"
bundle_key="$("${control}" policy keygen --out keys)"
freshness_key="$("${control}" policy keygen --out freshness)"
"${control}" policy sign --key keys/signing.key --out policy.bundle policy.json
"${control}" policy state init --kind signer --bundle-id starter-approval-for-writes signer-floors
"${control}" policy renew --key freshness/signing.key --bundle policy.bundle \
  --bundle-public-key keys/signing.pub --floor signer-floors --out policy.statement
"${control}" policy state init --kind plane --bundle-id starter-approval-for-writes floors

say "step 3: the profile filled in"
share="${work}/share"
mkdir -m 700 "${share}"
for name in http stdio; do
  mkdir "${share}/${name}"
  printf 'read through the plane\n' >"${share}/${name}/hello.txt"
done
printf 'outside the share\n' >"${work}/outside.txt"
line_of() { sed -n "s/^$1: //p" <<<"$2"; }
(umask 077 && od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >collector.credential)
GUARDANA_CONTROL_EXPORT_HEADERS_AUTHORIZATION="Bearer $(<collector.credential)"
export GUARDANA_CONTROL_EXPORT_HEADERS_AUTHORIZATION
sed \
  -e "s|BUNDLE_KEY_ID_FROM_KEYGEN|$(line_of key_id "${bundle_key}")|" \
  -e "s|BUNDLE_PUBLIC_KEY_FROM_KEYGEN|$(line_of public_key "${bundle_key}")|" \
  -e "s|FRESHNESS_KEY_ID_FROM_KEYGEN|$(line_of key_id "${freshness_key}")|" \
  -e "s|FRESHNESS_PUBLIC_KEY_FROM_KEYGEN|$(line_of public_key "${freshness_key}")|" \
  -e "s|/absolute/path/to/the/directory/to/share|${share}|" \
  -e "s|address: 127.0.0.1:8080|address: ${listen}|" \
  -e "s|unix:///absolute/path/to/collect.sock|unix://${work}/plane/collect.sock|" \
  -e "s|COLLECTOR_UID_FROM_ID|$(id -u)|" \
  plane.yaml >plane.yaml.filled
printf '\nhealth:\n  address: %s\n' "${health}" >>plane.yaml.filled
mv plane.yaml.filled plane.yaml
if grep -q 'FROM_KEYGEN\|FROM_FILE\|FROM_ID\|/absolute/path' plane.yaml; then
  die "a placeholder is left in plane.yaml"
fi
if grep -qiE '^[[:space:]]*(headers|authorization)[[:space:]]*:' plane.yaml; then
  die "plane.yaml names an export header; the credential belongs in the environment"
fi
[[ -n "$(find . -maxdepth 0 -perm 700)" ]] || die "the plane's directory is not mode 0700"

say "step 4: a collector"
"${gateway}" collect --listen "unix://${work}/plane/collect.sock" --dir trail --tenant local --project files \
  --credential-file collector.credential &
collect_pid=$!
pids+=("${collect_pid}")

say "step 5: the classification"
doctor="$("${gateway}" doctor --config plane.yaml)" || die "doctor failed: ${doctor}"
grep -qE '(^|[^0-9])14 tool\(s\) listed, 14 classified, 0 unclassified' <<<"${doctor}" ||
  die "doctor did not classify all 14 tools: ${doctor}"

say "step 6: the plane"
"${gateway}" run --config plane.yaml >plane.log 2>&1 &
plane_pid=$!
pids+=("${plane_pid}")
for _ in $(seq 1 60); do
  if curl -fsS "http://${health}/healthz" >/dev/null 2>&1; then break; fi
  kill -0 "${plane_pid}" 2>/dev/null || die "the plane exited: $(cat plane.log)"
  sleep 0.5
done
curl -fsS "http://${health}/healthz" >/dev/null || die "the plane never answered /healthz: $(cat plane.log)"

drive() { "${py[@]}" "${example}/client/drive.py" "$@"; }
# field <name> <json> prints one member of an answer drive.py printed.
field() { "${py[@]}" -c 'import json, sys; print(json.loads(sys.argv[2]).get(sys.argv[1], ""))' "$1" "$2"; }
# ask <request> sends one request line through the client and prints the
# answer: over HTTP in a session of its own, on stdio in the one session the
# plane lives for.
ask() {
  local answer
  if [[ "${transport}" == http ]]; then
    printf '%s\n' "$1" | drive ask "${reach[@]}" --ns "${ns}"
    return
  fi
  printf '%s\n' "$1" >&3 || return 1
  IFS= read -r -t 90 answer <&4 || return 1
  printf '%s\n' "${answer}"
}
# state_of <approval> prints the state approvals list shows for it.
state_of() {
  "${control}" approvals list approvals |
    awk -v id="$1" '$1 == "approval" { this = ($2 == id) } this && $1 == "state" { print $2 }'
}
# run_case <id> takes every step of a case and appends what each observed to
# observed.jsonl, with this run's directory and approvals under fixed names. A
# step that could not be taken ends the case with nothing appended.
want_rows=""
run_case() {
  local plan kind argument seen named own="${share}/${transport}" approval="" observed=""
  plan="$(drive steps --cases "${cases}" "$1")" || return 1
  while IFS=$'\t' read -r kind argument <&5; do
    argument="${argument//@SHARE@/${own}}"
    case "${kind}" in
      list | call)
        seen="$(ask "${argument//@WORK@/${work}}")" || return 1
        named="$(field approval_id "${seen}")" || return 1
        if [[ -n "${named}" ]]; then
          approval="${named}"
          seen="${seen//"${approval}"/@APPROVAL@}"
        fi
        seen="${seen//"${own}"/@SHARE@}"
        seen="${seen//"${work}"/@WORK@}"
        ;;
      approve)
        seen="$(state_of "${approval:-none}")" || return 1
        seen="\"${seen}\""
        "${control}" approvals approve --approver-id check approvals "${approval:-none}" >/dev/null || seen='"not answered"'
        ;;
      reject)
        seen="$(state_of "${approval:-none}")" || return 1
        seen="\"${seen}\""
        "${control}" approvals reject --approver-id check approvals "${approval:-none}" >/dev/null || seen='"not answered"'
        ;;
      file)
        seen=null
        if [[ -e "${own}/${argument}" ]]; then
          seen="$("${py[@]}" -c 'import json, sys; print(json.dumps(open(sys.argv[1]).read()))' "${own}/${argument}")" || return 1
        fi
        ;;
      replace)
        printf 'replaced by hand' >"${own}/${argument}" || return 1
        continue
        ;;
      trail)
        want_rows+="${argument}"$'\n'
        continue
        ;;
      *) return 1 ;;
    esac
    observed+="${observed:+, }${seen}"
  done 5<<<"${plan}"
  printf '{"id": "%s", "transport": "%s", "observed": [%s]}\n' "$1" "${transport}" "${observed}" >>"${work}/observed.jsonl"
}
run_cases() {
  local id
  for id in "${run_list[@]}"; do
    run_case "${id}" || say "case ${id} over ${transport} stopped before its end"
  done
}

# report_rows succeeds when the report program reads every request as ended
# and its rows, one per request, are exactly the ones the cases leave.
report_rows() {
  report="$("${gateway}" trail export trail | bin/evidence-report 2>&1)" || return 1
  "${py[@]}" -c '
import sys
lines = [line.split("\t") for line in sys.argv[1].splitlines()]
head = lines[0]
cols = ["action", "verdict", "block", "held", "approval", "end"]
rows = sorted(" ".join(dict(zip(head, line))[c] for c in cols) for line in lines[1:] if len(line) == len(head))
sys.exit(rows != sorted(sys.argv[2].splitlines()))
' "${report}" "${want_rows}"
}
# problem is the first thing outside the cases that was not as it should be. It
# fails the check after the verdicts are printed, since a failed case is its
# likely cause.
problem=""
note() { problem="${problem:-$1}"; }
# read_trail waits for those rows. The exporter ships while the plane runs; a
# plane that stops leaves what it did not ship in its spool for its next start,
# so the report is read before the plane stops.
read_trail() {
  for _ in $(seq 1 60); do
    if report_rows; then return; fi
    sleep 0.5
  done
  note "the report never held exactly the rows the cases over ${transport} leave: ${report}"
}

: >"${work}/observed.jsonl"
transport=http
say "step 7: setup points the client's configuration file at the plane"
project="${work}/project"
client_file="${project}/.mcp.json"
mkdir "${project}" "${work}/home"
mkdir -m 700 "${work}/setup"
(umask 077 && cat >"${client_file}") <<JSON
{
  "mcpServers": {
    "other": {"command": "false"},
    "files": {"command": "${PWD}/node_modules/.bin/mcp-server-filesystem", "args": ["${share}"], "env": {}}
  }
}
JSON
cp "${client_file}" "${work}/original.json"
# follow_client_file has the client reach its server as its file says now: at
# a URL, or by starting a command.
follow_client_file() {
  local at
  at="$("${py[@]}" -c '
import json, sys
entry = json.load(open(sys.argv[1]))["mcpServers"]["files"]
json.dump(entry, open(sys.argv[2], "w"))
print(entry.get("url", ""))
' "${client_file}" "${work}/entry.json")" || die "the client's file does not say where its server is"
  reach=(--launch "${work}/entry.json")
  [[ -z "${at}" ]] || reach=(--url "${at}")
}
# A call past the plane leaves no row in the trail, which read_trail holds to
# the rows of the cases alone.
follow_client_file
[[ "${reach[0]}" == --launch ]] || die "the client's file names a URL before setup changes it"
direct="$(ask "{\"do\": \"call\", \"tool\": \"read_text_file\", \"arguments\": {\"path\": \"${share}/http/hello.txt\"}}")" ||
  die "the client did not reach the server its file starts"
[[ "$(field text "${direct}")" == "read through the plane" ]] || die "the server its file starts answered the client: ${direct}"
# Where a variable that moves a client's files is set, no plan is applicable,
# so the setup commands run in the emptied environment.
found="$("${clean[@]}" "${control}" setup discover --home "${work}/home" --project "${project}" --format json)" ||
  die "setup discover failed"
client_id="$("${py[@]}" -c '
import json, sys
print(*(f["file_kind"] for f in json.loads(sys.argv[1])["files"] if f["state"] == "read"))
' "${found}")" || die "setup discover printed no inventory: ${found}"
(
  umask 077
  "${clean[@]}" "${control}" setup plan --client "${client_id}" --project "${project}" --server files \
    --plane plane.yaml --home "${work}/home" --same-server --format json >setup.plan
) || die "setup plan made no plan that can be applied"
"${clean[@]}" "${control}" setup apply --plan setup.plan --state "${work}/setup" || die "setup apply failed"
follow_client_file

say "step 8: the client connects, reads and writes over HTTP"
run_cases
read_trail

say "step 9: setup verify, and the client's file put back"
"${gateway}" trail export trail >setup.export || note "the trail was not exported for setup verify"
"${clean[@]}" "${control}" setup verify --plan setup.plan --state "${work}/setup" --evidence setup.export >setup.report ||
  note "setup verify does not show the client's calls: $(cat setup.report)"
grep '^result: ' setup.report || note "setup verify made no report"
kill -TERM "${plane_pid}"
wait "${plane_pid}" || die "the plane did not stop cleanly: $(cat plane.log)"
pids=("${collect_pid}")
"${clean[@]}" "${control}" setup undo --plan setup.plan --state "${work}/setup" ||
  note "setup undo refused to put the client's file back: ${client_file}"
cmp -s "${client_file}" "${work}/original.json" ||
  note "the client's file is not, byte for byte, the one before setup: ${client_file}"

say "step 10: the client starts the plane itself, on stdio"
answers_health() { curl -fsS "http://${health}/healthz" >/dev/null 2>&1; }
sed -e 's/^  kind: stateful_http .*/  kind: stdio/' -e "/^  address: ${listen}\$/d" plane.yaml >plane.stdio.yaml
grep -qx '  kind: stdio' plane.stdio.yaml || die "the stdio profile names another listener"
if grep -qF "${listen}" plane.stdio.yaml; then die "the stdio profile still binds ${listen}"; fi
(umask 077 && printf '{"command": "%s", "args": ["run", "--config", "%s"], "env": {"%s": "Bearer %s"}}\n' \
  "${work}/bin/${gateway}" "${work}/plane/plane.stdio.yaml" \
  GUARDANA_CONTROL_EXPORT_HEADERS_AUTHORIZATION "$(<collector.credential)" >client.json)
if answers_health; then die "something answers at ${health} before the client starts a plane"; fi
mkfifo "${work}/asked" "${work}/answered"
drive ask --launch client.json --ns "${ns}" <"${work}/asked" >"${work}/answered" 2>plane.stdio.log &
client_pid=$!
pids+=("${client_pid}")
exec 3>"${work}/asked" 4<"${work}/answered"
transport=stdio
run_cases
read_trail
answers_health || note "no plane answered at ${health} while the client's session was open"
exec 3>&-
wait "${client_pid}" || note "the client did not end its session cleanly: $(tail -20 plane.stdio.log)"
exec 4<&-
pids=("${collect_pid}")
if answers_health; then die "the plane the client started outlived the client"; fi

say "step 11: the trail and the verdicts"
"${gateway}" trail trail >/dev/null || note "the trail is not one unbroken chain per request"
kill -TERM "${collect_pid}"
wait "${collect_pid}" || note "the collector did not stop cleanly"
pids=()

# Before anything else is said of the run: another program in the place of one
# of these is a likelier cause of a failed case than the plane.
[[ -z "${out}" ]] || built_is_unchanged
judged=(--cases "${cases}" --observed "${work}/observed.jsonl")
if [[ -n "${out}" && -z "${problem}" ]]; then
  ended="$(clean_commit)" || exit 1
  [[ "${ended}" == "${commit}" ]] || die "the tree moved from ${commit} to ${ended} during the run"
  export_is_commit
  judged+=(--out "${out}" --cases-name "${qualification}/cases.json" --upstream "${upstream}" --tree "${commit}"
    --ran "os=$(uname -sr)" --ran "go=$(go -C "${src}" env GOVERSION)" --ran "node=${NODE_VERSION}"
    --ran "python=${CLIENT_PYTHON_VERSION}" --ran "date=$(date -u +%Y-%m-%dT%H:%M:%SZ)")
fi
status=0
drive judge "${judged[@]}" || status=$?
[[ -z "${problem}" ]] || die "${problem}"
((status == 0 || status == 3)) || die "the cases were not judged"
[[ -z "${out}" ]] || say "result ${out}"
((status == 0)) || die "a case failed or did not run"
say "ok: 14 tools classified; every case passed over HTTP and on stdio; setup applied, shown and undone; trail and report read"
}
main "$@"; exit
