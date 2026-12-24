#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
#
# Qualifies the AuthZEN adapter against an independent decision point: the
# Topaz release upstream.txt pins, run from its binaries on 127.0.0.1 only,
# with its database and certificates in a new work directory. It refuses a
# topazd or topaz whose sha256 is not the pinned one as it starts, and runs
# each by its path after that, so <dir> has to be one nothing else writes. It
# loads manifest.yaml and data/ into Topaz's directory, asks every live case of
# cases.json through the adapter's client as the plane does, runs the gateway
# cases as scenarios through the plane under dev, stops Topaz and asks the
# stopped cases, then judges every case into the result file. Client and plane
# both run with pdp.allow_missing_request_id on and over plaintext loopback;
# each live case also records, as a control, what the client reads with that
# setting off. A case that did not run, or whose check could not tell, is
# unknown, never passed.
#
#   qualify.sh --topaz-dir <dir> [--out <result.json>]
#
# <dir> holds topazd and topaz from the pinned asset. The result goes to
# --out, by default topaz-<version>.json beside this script; a file there as
# the run starts is refused. It names the commit that ran: the code it builds
# and the cases it reads come from an export of that commit, made by the git
# and built by the go on PATH, under the caller's environment but for the
# three variables set below and git's own. A tree with uncommitted changes is
# refused before anything runs all the same, and one that changed during the
# run leaves no result, so nobody believes it qualified their edits.
#
# Exit status: 0 every case passed, 1 one failed or the plane the scenarios ran
# through did not exit 0, 3 none failed and some are unknown, 2 the harness
# itself could not run.
set -euo pipefail
# The environment, the user's go configuration and a workspace file can each
# have go build other code than the export's, and git's variables can name
# another repository than this script's.
export GOENV=off GOFLAGS='' GOWORK=off
unset "${!GIT_@}"

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
root="$(cd "${here}/../../.." >/dev/null 2>&1 && pwd)"

die() {
  printf 'qualify: %s\n' "$*" >&2
  exit 2
}
say() { printf 'qualify: %s\n' "$*"; }

usage="usage: qualify.sh --topaz-dir <dir> [--out <result.json>]"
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
[[ -n "${topaz_dir}" ]] || die "${usage}"
topaz_dir="$(cd "${topaz_dir}" >/dev/null 2>&1 && pwd)" || die "no directory ${topaz_dir}"
# vacant refuses a result path something is at: a run that is refused would
# leave an earlier pass standing for it.
vacant() {
  [[ ! -e "$1" && ! -L "$1" ]] || die "$1 already exists; remove it or name another --out"
}
[[ -z "${out}" ]] || vacant "${out}"

# brand <constant> prints a product name from internal/brand, the one place
# that spells it.
brand() {
  local value
  value="$(sed -n -E "s/^[[:space:]]*$1[[:space:]]*=[[:space:]]*\"([^\"]*)\".*\$/\1/p" "${src}/internal/brand/brand.go")"
  [[ -n "${value}" && "${value}" != *$'\n'* ]] || die "cannot read ${1} from internal/brand/brand.go"
  printf '%s\n' "${value}"
}
# pinned <key> prints a value of upstream.txt, which the harness reads again
# strictly for the result.
pinned() {
  local value
  value="$(sed -n "s/^$1=//p" "${exported}/upstream.txt")"
  [[ -n "${value}" && "${value}" != *$'\n'* ]] || die "upstream.txt names no single ${1}"
  printf '%s\n' "${value}"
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
commit="$(clean_commit)" || exit 2

work="$(mktemp -d "${TMPDIR:-/tmp}/qualify.XXXXXX")"
work="$(cd "${work}" && pwd -P)"
src="${work}/src"
topaz_pid=""
# stop <pid> ends a process this script started, by force after five seconds.
stop() {
  kill -TERM "$1" 2>/dev/null || true
  for _ in $(seq 1 50); do
    kill -0 "$1" 2>/dev/null || break
    sleep 0.1
  done
  kill -KILL "$1" 2>/dev/null || true
  wait "$1" 2>/dev/null || true
}
cleanup() {
  [[ -z "${topaz_pid}" ]] || stop "${topaz_pid}"
  rm -rf "${src}" || true
}
trap cleanup EXIT
mkdir -p "${src}" "${work}/bin" "${work}/home" "${work}/db" "${work}/certs" "${work}/decisions" "${work}/gateway"
git -C "${root}" archive --format=tar "${commit}" | tar -xf - -C "${src}" || die "commit ${commit} was not exported"
exported="${src}/adapters/authzen/qualification"
control="$(brand CLI)"
gateway="$(brand Gateway)"

for bin in topazd topaz; do
  [[ -f "${topaz_dir}/${bin}" && -x "${topaz_dir}/${bin}" ]] || die "${topaz_dir}/${bin} is not an executable file"
  got="$(sha256 "${topaz_dir}/${bin}")" || die "cannot hash ${topaz_dir}/${bin}"
  want="$(pinned "${bin}_sha256")"
  [[ "${got}" == "${want}" ]] || die "${bin} has sha256 ${got}, not the pinned ${want}"
done
version="$(pinned version)"
if [[ -z "${out}" ]]; then
  out="${here}/topaz-${version}.json"
  vacant "${out}"
fi
say "Topaz ${version}, both binaries match upstream.txt"
say "work directory ${work}"

say "building the harness, the plane and the example server from ${commit}"
(cd "${src}" && go build -o "${work}/bin/" ./adapters/authzen/qualification/harness \
  "./cmd/${control}" "./cmd/${gateway}" ./examples/vulnerable-mcp-agent) || die "the binaries do not build"
harness() { "${work}/bin/harness" "$@"; }

read -r grpc rest health metrics <<<"$(harness ports -n 4)" || die "no free loopback ports"
[[ -n "${metrics}" ]] || die "fewer than four loopback ports"
sed -e "s/@GRPC@/${grpc}/g" -e "s/@GATEWAY@/${rest}/g" -e "s/@HEALTH@/${health}/g" -e "s/@METRICS@/${metrics}/g" \
  "${exported}/topaz.yaml.tmpl" >"${work}/topaz.yaml"
if grep -q '@[A-Z]*@' "${work}/topaz.yaml"; then die "a placeholder of topaz.yaml.tmpl is left"; fi
if grep -E 'listen_address|address:' "${work}/topaz.yaml" | grep -v -q '"127\.0\.0\.1:[0-9]*"'; then
  die "topaz.yaml names an address off the loopback"
fi
identifier="http://127.0.0.1:${rest}"

# Topaz runs with nothing of this environment: its home, configuration, data
# and certificates are the work directory's.
topaz_env=(env -i "PATH=/usr/bin:/bin" "HOME=${work}/home" "XDG_CONFIG_HOME=${work}/home/.config"
  "XDG_DATA_HOME=${work}/home/.local/share" "TOPAZ_DB_DIR=${work}/db" "TOPAZ_CERTS_DIR=${work}/certs"
  "TOPAZ_DECISIONS_DIR=${work}/decisions" "TOPAZ_NO_CHECK=true" "TOPAZ_NO_COLOR=true")
say "starting topazd, its directory gateway at ${identifier}"
"${topaz_env[@]}" "${topaz_dir}/topazd" run -c "${work}/topaz.yaml" >"${work}/topazd.log" 2>&1 &
topaz_pid=$!
harness wait -url "${identifier}/.well-known/authzen-configuration" -timeout 60s ||
  die "topazd did not answer: $(tail -5 "${work}/topazd.log")"
kill -0 "${topaz_pid}" 2>/dev/null || die "topazd exited: $(tail -5 "${work}/topazd.log")"

"${topaz_env[@]}" "${topaz_dir}/topaz" directory set manifest "${exported}/manifest.yaml" \
  --host "127.0.0.1:${grpc}" --insecure >"${work}/manifest.log" 2>&1 ||
  die "the manifest was not set: $(cat "${work}/manifest.log")"
harness load -directory "${identifier}" -data "${exported}/data" || die "the directory data was not written"

harness ask -cases "${exported}/cases.json" -identifier "${identifier}" -phase live -out "${work}/live.jsonl" ||
  die "the live cases did not run"

harness scenarios -cases "${exported}/cases.json" -dir "${work}/gateway" >"${work}/scenarios.txt" ||
  die "the scenarios were not written"
sed -e "s|@PDP@|${identifier}|g" -e "s|@UPSTREAM@|${work}/bin/vulnerable-mcp-agent|g" \
  "${exported}/gateway.yaml.tmpl" >"${work}/gateway/gateway.yaml"
if grep -q '@[A-Z]*@' "${work}/gateway/gateway.yaml"; then die "a placeholder of gateway.yaml.tmpl is left"; fi
scenario_args=()
while IFS= read -r path; do
  [[ -z "${path}" ]] || scenario_args+=(--scenario "${path}")
done <"${work}/scenarios.txt"
gateway_status=none
if [[ ${#scenario_args[@]} -gt 0 ]]; then
  say "running $((${#scenario_args[@]} / 2)) scenario(s) through the plane under dev"
  gateway_status=0
  # dev refuses any variable of the product's own in its environment.
  env -i "PATH=/usr/bin:/bin" "HOME=${work}/home" "TMPDIR=${TMPDIR:-/tmp}" \
    "${work}/bin/${gateway}" dev --config "${work}/gateway/gateway.yaml" --policy "${work}/gateway/policy.json" \
    --state "${work}/gateway/state" "${scenario_args[@]}" >"${work}/gateway.log" 2>&1 || gateway_status=$?
  say "dev exited ${gateway_status}"
fi
: >"${work}/gateway.jsonl"
harness gateway -cases "${exported}/cases.json" -log "${work}/gateway.log" -out "${work}/gateway.jsonl" ||
  die "the scenario report was not read"

say "stopping topazd"
stop "${topaz_pid}"
topaz_pid=""
harness ask -cases "${exported}/cases.json" -identifier "${identifier}" -phase stopped -out "${work}/stopped.jsonl" ||
  die "the stopped cases did not run"

ended="$(clean_commit)" || exit 2
[[ "${ended}" == "${commit}" ]] || die "the tree moved from ${commit} to ${ended} during the run"
say "logs ${work}/topazd.log and ${work}/gateway.log"
say "results ${out}"
# The report's status is the script's: errexit ends here with it.
harness report -cases "${exported}/cases.json" -cases-name adapters/authzen/qualification/cases.json \
  -observed "${work}/live.jsonl,${work}/gateway.jsonl,${work}/stopped.jsonl" -upstream "${exported}/upstream.txt" \
  -tree "${commit}" -plane-exit "${gateway_status}" -os "$(uname -sr)" -out "${out}"
