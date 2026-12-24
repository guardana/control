#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Runs what a user runs from the archives with no network but the loopback:
# the demo's workflows, a plane's own, and then one failure per service a
# configuration can name, each of which has to be seen and not passed over.
#
# On Linux the workflows run in an empty network namespace, which takes root
# or a passwordless sudo to make; they run as the caller's own account. Before
# the first of them the check proves the isolation from the inside: an address
# past the loopback is unreachable at once, no route leads off the loopback,
# and a loopback listener answers. If any of the three differs it dies. It
# never runs them with the network up instead.
#
# macOS has no network namespace. There the same steps run with the network up,
# the last line says "not isolated on this system", and the exit status is 3:
# the binaries work, and nothing was shown about running them offline.
#
#   scripts/check-offline-archive.sh <directory>
#   scripts/check-offline-archive.sh --control <directory>
#
# The directory is the dist/ goreleaser wrote, whose two archives for this
# machine are extracted, or one holding the three binaries, itself or in bin/,
# as go build wrote them. The demo's files come from the demo archive; what no
# archive carries, the starter pack and the supervised plane's example, from
# the checkout.
#
# --control is the check's negative control, on Linux: it runs the workflows'
# half without the namespace and passes only if that died at the proof, before
# any workflow. It needs a machine with a network.
#
# Exit status: 0 passed, 1 failed, 3 ran but not isolated (never on Linux).
set -euo pipefail

_OFFLINE_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" >/dev/null 2>&1 && pwd)"
# shellcheck source=lib/demo-archive.sh
. "${_OFFLINE_DIR}/lib/demo-archive.sh"

self="${_OFFLINE_DIR}/$(basename "${BASH_SOURCE[0]}")"
root="$(cd "${_OFFLINE_DIR}/.." >/dev/null 2>&1 && pwd)"
# The product's names, as scripts/rename-product.sh rewrites them.
control=guardana-control
gateway=guardana-gateway
server=vulnerable-mcp-agent
ns=guardana.control/
metric=guardana_control_
auth_var=GUARDANA_CONTROL_EXPORT_HEADERS_AUTHORIZATION
demo=examples/vulnerable-mcp-agent

die() {
  printf 'check-offline-archive: %s\n' "$*" >&2
  exit 1
}

# ---- The outer half: lays the archives out and starts the inner half.

# archive_of <dist> <prefix> prints this machine's one archive of that name.
archive_of() {
  local f found=() goos goarch
  case "$(uname -s)" in
    Linux) goos=linux ;;
    Darwin) goos=darwin ;;
    *) die "no archive is built for $(uname -s)" ;;
  esac
  case "$(uname -m)" in
    x86_64 | amd64) goarch=amd64 ;;
    arm64 | aarch64) goarch=arm64 ;;
    *) die "no archive is built for $(uname -m)" ;;
  esac
  for f in "$1/$2"*_"${goos}_${goarch}".tar.gz; do
    [[ -f "${f}" ]] && found+=("${f}")
  done
  [[ ${#found[@]} -eq 1 ]] || die "want one $2 archive for ${goos}/${goarch} in $1, found ${#found[@]}"
  printf '%s' "${found[0]}"
}

# binary_of <directory> <name> prints where the directory holds a binary.
binary_of() {
  local at
  for at in "$1/bin/$2" "$1/$2"; do
    if [[ -f "${at}" && -x "${at}" ]]; then
      printf '%s' "${at}"
      return
    fi
  done
  die "$1 holds no executable $2, itself or in bin/"
}

# lay_out <directory> fills work: demo/ as the demo archive lays it out,
# product/ with the product's two binaries, and path/, the commands of the
# system but go's, which is the PATH everything below gets.
lay_out() {
  local given="$1" from_demo from_product files archive at cmd name
  from_demo="${given}"
  from_product="${given}"
  files="${root}"
  if [[ -f "${given}/metadata.json" ]]; then
    mkdir "${work}/extracted" "${work}/extracted/product"
    archive="$(archive_of "${given}" "$(demo_archive_prefix)")"
    tar -xpzf "${archive}" -C "${work}/extracted"
    from_demo="${work}/extracted/$(basename "${archive}" .tar.gz)"
    files="${from_demo}"
    archive="$(archive_of "${given}" "${control}_")"
    tar -xpzf "${archive}" -C "${work}/extracted/product"
    from_product="${work}/extracted/product"
  fi
  mkdir -p "${work}/demo/bin" "${work}/demo/${demo}" "${work}/product" "${work}/home" "${work}/path"
  for name in "${control}" "${gateway}" "${server}"; do
    at="$(binary_of "${from_demo}" "${name}")"
    cp "${at}" "${work}/demo/bin/${name}"
  done
  for name in "${control}" "${gateway}"; do
    at="$(binary_of "${from_product}" "${name}")"
    cp "${at}" "${work}/product/${name}"
  done
  cp -R "${files}/${demo}/." "${work}/demo/${demo}/"
  # A runner may keep go in /usr/bin, so the PATH is a directory of links.
  for cmd in /usr/bin/* /bin/*; do
    name="${cmd##*/}"
    case "${name}" in go | gofmt) continue ;; esac
    [[ -x "${cmd}" && ! -e "${work}/path/${name}" ]] && ln -s "${cmd}" "${work}/path/${name}"
  done
  return 0
}

# in_empty_network <command...> runs the command as the caller in a network
# namespace holding only a loopback, raised here since it starts down. The
# caller's groups are kept and no program it starts can regain root.
in_empty_network() {
  local tool become=()
  if [[ "$(id -u)" -ne 0 ]]; then
    command -v sudo >/dev/null || die "making a network namespace takes root or a passwordless sudo, and there is no sudo"
    sudo -n true </dev/null || die "making a network namespace takes root or a passwordless sudo"
    become=(sudo -n --)
  fi
  for tool in unshare setpriv ip; do
    ${become[@]+"${become[@]}"} /bin/sh -c "command -v ${tool}" >/dev/null </dev/null || die "${tool} is not installed"
  done
  # shellcheck disable=SC2016 # the inner shell expands these, as root
  ${become[@]+"${become[@]}"} unshare --net -- /bin/bash -p -c '
    set -euo pipefail
    ip link set lo up
    uid="$1" gid="$2"
    shift 2
    exec setpriv --reuid="${uid}" --regid="${gid}" --init-groups --no-new-privs -- "$@"
  ' namespace "$(id -u)" "$(id -g)" "$@" </dev/null
}

outer() {
  local controlled="$1" given="$2" clean rc=0 out
  [[ -d "${given}" ]] || die "${given} is not a directory"
  given="$(cd "${given}" && pwd)"
  umask 022
  work="$(mktemp -d)"
  trap 'rm -rf "${work}"' EXIT
  lay_out "${given}"
  # Nothing of the caller's environment reaches the workflows, a proxy setting
  # that could carry an upstream call out of an isolated run among it.
  clean=(env -i "PATH=${work}/path" "HOME=${work}/home" "TMPDIR=${TMPDIR:-/tmp}" LC_ALL=C /bin/bash -p "${self}" --inside "${work}")

  if [[ "${controlled}" == true ]]; then
    [[ "$(uname -s)" == Linux ]] || die "the control needs Linux: only there does the check prove its isolation"
    out="${work}/control.txt"
    "${clean[@]}" </dev/null >"${out}" 2>&1 || rc=$?
    if [[ ${rc} -ne 1 ]] || ! grep -q '^check-offline-archive: not isolated: ' "${out}" || grep -q '^ok ' "${out}"; then
      cat "${out}" >&2
      die "without the namespace the workflows' half ended ${rc} and not at its proof; on a machine with no network this says nothing"
    fi
    printf 'check-offline-archive: control passed: without the namespace no workflow ran: %s\n' "$(grep -m1 'not isolated: ' "${out}")"
    return
  fi
  if [[ "$(uname -s)" == Linux ]]; then
    in_empty_network "${clean[@]}" || rc=$?
    [[ ${rc} -eq 0 ]] || die "the workflows did not pass in an empty network namespace (status ${rc})"
    return
  fi
  "${clean[@]}" </dev/null || rc=$?
  [[ ${rc} -eq 3 ]] || die "the workflows did not pass (status ${rc})"
  return 3
}

# ---- The inner half: the proof, then the workflows, in the PATH, the
# environment and, on Linux, the network the outer half made.

pids=()
# stop <pid> ends a process this script started, by force after twenty
# seconds, and returns its exit status.
stop() {
  local pid="$1" left i rc=0
  kill -TERM "${pid}" 2>/dev/null || true
  for ((i = 0; i < 100; i++)); do
    kill -0 "${pid}" 2>/dev/null || break
    sleep 0.2
  done
  kill -KILL "${pid}" 2>/dev/null || true
  wait "${pid}" 2>/dev/null || rc=$?
  left=()
  for i in ${pids[@]+"${pids[@]}"}; do [[ "${i}" == "${pid}" ]] || left+=("${i}"); done
  pids=(${left[@]+"${left[@]}"})
  return "${rc}"
}
stop_all() {
  local pid
  for pid in ${pids[@]+"${pids[@]}"}; do stop "${pid}" || true; done
}

# after <prefix> <log> <pid> sets REPLY to what follows prefix on the line of
# the log that starts with it, once the process has written one.
after() {
  local i line
  for ((i = 0; i < 300; i++)); do
    line="$(grep -m1 "^$1" "$2" || true)"
    if [[ -n "${line}" ]]; then
      REPLY="${line#"$1"}"
      return 0
    fi
    kill -0 "$3" 2>/dev/null || break
    sleep 0.2
  done
  cat "$2" >&2
  return 1
}

# until_ok <seconds> <command...> repeats the command until it succeeds.
until_ok() {
  local i tries=$(($1 * 4))
  shift
  for ((i = 0; i < tries; i++)); do
    if "$@"; then return 0; fi
    sleep 0.25
  done
  return 1
}

# holds <text> <what> <wanted...> dies unless the text holds each wanted one.
holds() {
  local text="$1" what="$2" want
  shift 2
  for want in "$@"; do
    [[ "${text}" == *"${want}"* ]] || die "${what}: no '${want}' in: ${text}"
  done
}

demo_steps=0
product_steps=0
failure_steps=0
passed() {
  case "$1" in
    demo) demo_steps=$((demo_steps + 1)) ;;
    product) product_steps=$((product_steps + 1)) ;;
    failure) failure_steps=$((failure_steps + 1)) ;;
    *) die "no class $1" ;;
  esac
  printf 'ok %s: %s\n' "$1" "$2"
}

# loopback_answers starts the demo's plane as a listener and asks it over the
# loopback. It comes last in the proof, once nothing past the loopback can be
# reached.
loopback_answers() {
  local pid log="${work}/listener.log" status
  (cd "${work}/demo" && exec "bin/${gateway}" dev --decision-point=silent --state "${work}/listener" \
    --config "${demo}/demo.yaml" --policy "${demo}/policy.json") >"${log}" 2>&1 &
  pid=$!
  pids+=("${pid}")
  after 'healthz: ' "${log}" "${pid}" || die "not isolated: the loopback listener did not start"
  status="$(curl -q -sS --max-time 10 -o /dev/null -w '%{http_code}' "${REPLY}")" ||
    die "not isolated: the loopback listener does not answer, so the loopback is not up"
  [[ "${status}" == 200 ]] || die "not isolated: the loopback listener answered ${status}"
  stop "${pid}" || die "the loopback listener did not stop cleanly: $(cat "${log}")"
}

prove_isolated() {
  local said rc=0 routes
  # 192.0.2.0/24 is reserved for documentation, so nothing on a network that
  # leads anywhere refuses it as unreachable at once.
  said="$(timeout 3 /bin/bash -c 'exec 3<>/dev/tcp/192.0.2.1/443' 2>&1)" || rc=$?
  [[ ${rc} -ne 0 ]] || die "not isolated: 192.0.2.1:443 took a connection"
  [[ ${rc} -ne 124 ]] || die "not isolated: a dial to 192.0.2.1:443 was still waiting after 3 seconds"
  [[ "${said}" == *"etwork is unreachable"* ]] || die "not isolated: a dial to 192.0.2.1:443 failed another way: ${said}"

  routes="$(sed 1d /proc/net/route)" || die "not isolated: the routes cannot be read"
  [[ -z "${routes}" ]] || die "not isolated: a route exists: ${routes}"
  if [[ -e /proc/net/ipv6_route ]]; then
    routes="$(awk '$NF != "lo"' /proc/net/ipv6_route)" || die "not isolated: the IPv6 routes cannot be read"
    [[ -z "${routes}" ]] || die "not isolated: an IPv6 route exists: ${routes}"
  fi
  loopback_answers
  printf 'check-offline-archive: isolated: 192.0.2.1:443 is unreachable, no route exists, a loopback listener answers\n'
}

demo_workflows() {
  local s name args=() names=() out="${work}/scenarios.txt" rc=0 log="${work}/dev.log" dev mcp metrics state answer id text
  cd "${work}/demo"
  local gateway_bin="bin/${gateway}" control_bin="bin/${control}"
  for s in "${demo}"/scenarios/*.json; do
    [[ -f "${s}" ]] || continue
    names+=("$(basename "${s}")")
    args+=(--scenario "${s}")
  done
  [[ ${#names[@]} -gt 0 ]] || die "the demo holds no scenario"
  "${gateway_bin}" dev --decision-point=silent --state "${work}/scenarios" \
    --config "${demo}/demo.yaml" --policy "${demo}/policy.json" "${args[@]}" >"${out}" 2>&1 || rc=$?
  for name in "${names[@]}"; do
    if [[ ${rc} -ne 0 || "$(grep -Fxc "${name} passed" "${out}" || true)" != 1 ]]; then
      cat "${out}" >&2
      die "dev exited ${rc}, and ${name} has no one passed line of its own"
    fi
    passed demo "scenario ${name%.json}"
  done

  state="${work}/dev"
  "${gateway_bin}" dev --decision-point=silent --state "${state}" \
    --config "${demo}/demo.yaml" --policy "${demo}/policy.json" >"${log}" 2>&1 &
  dev=$!
  pids+=("${dev}")
  after 'mcp: ' "${log}" "${dev}" || die "dev never printed the address agents call"
  mcp="${REPLY}"
  after 'metrics: ' "${log}" "${dev}" || die "dev never printed the address of its metrics"
  metrics="${REPLY}"
  after 'trail_command: ' "${log}" "${dev}" || die "dev never came up"

  answer="$("${demo}/call.sh" "${mcp}" read_order '{"id":"ord-1"}')"
  holds "${answer}" "the demo's read" 'order ord-1: '
  answer="$("${demo}/call.sh" "${mcp}" update_order '{"id":"ord-1","status":"cancelled"}')"
  holds "${answer}" "the demo's update" '"text":"APPROVAL_PENDING"'
  [[ "${answer}" =~ \"${ns}approval_id\":\"([A-Z0-9]+)\" ]] || die "the held update names no approval: ${answer}"
  id="${BASH_REMATCH[1]}"
  "${control_bin}" approvals approve --key "${state}/operator/signing.key" --inbox "${state}/inbox" -- "${state}/approvals" "${id}" \
    >"${work}/approve.txt" 2>&1 || die "approvals approve failed: $(cat "${work}/approve.txt")"
  answer="$("${demo}/call.sh" "${mcp}" update_order '{"id":"ord-1","status":"cancelled"}')"
  holds "${answer}" "the approved update" 'order ord-1 is now cancelled'
  passed demo "a held call, approved, ran"

  demo_trail() {
    text="$("${gateway_bin}" trail "${state}/trail" 2>&1)" && [[ "${text}" == *"trails 2: ok 2,"* ]]
  }
  until_ok 30 demo_trail || die "the trail never held the two calls: ${text}"
  passed demo "trail"

  text="$(curl -q -fsS --max-time 10 "${metrics}")" || die "/metrics did not answer"
  grep -qx "${metric}pipeline_executed_total 2" <<<"${text}" || die "/metrics does not count two calls run"
  grep -qx "${metric}pipeline_pending_total 1" <<<"${text}" || die "/metrics does not count one call held"
  passed demo "/metrics"
  stop "${dev}" || die "dev did not stop cleanly: $(cat "${log}")"
}

# make_plane <directory> <policy document> lays out a plane beside its server
# as the supervised refund example lays it out: keys, a signed policy with its
# statement, floors, a clear pause file, a checkpoint key and one open run. It
# sets here, run_id and token.
make_plane() {
  local at="$1" policy="$2" bundle freshness opened
  here="${at}/examples/plane"
  mkdir -p "${at}/bin" "${at}/keys" "${at}/examples"
  mkdir -m 700 "${here}" "${here}/state"
  mkdir -m 700 "${here}/state/spool" "${here}/state/runs" "${here}/state/approvals" "${here}/state/holds" "${here}/state/pause"
  cp "${work}/demo/bin/${server}" "${at}/bin/${server}"
  cp "${policy}" "${here}/policy.json"
  cd "${here}"
  bundle="$("${control_bin}" policy keygen --out ../../keys/bundle)"
  freshness="$("${control_bin}" policy keygen --out ../../keys/freshness)"
  "${control_bin}" policy keygen --checkpoint --out ../../keys/checkpoint >/dev/null
  "${control_bin}" policy sign --key ../../keys/bundle/signing.key --out state/policy.bundle policy.json >/dev/null
  "${control_bin}" policy state init --kind signer --bundle-id refund-supervision ../../keys/signer-floors >/dev/null
  "${control_bin}" policy renew --key ../../keys/freshness/signing.key --bundle state/policy.bundle \
    --bundle-public-key ../../keys/bundle/signing.pub --floor ../../keys/signer-floors --out state/policy.statement >/dev/null
  "${control_bin}" policy state init --kind plane --bundle-id refund-supervision state/floors >/dev/null
  "${control_bin}" policy state init --kind checkpoint --plane-id offline-1 --tenant acme --project refunds state/checkpointfloor >/dev/null
  "${control_bin}" pause init --tenant acme --project refunds state/pause/pause.json >/dev/null
  opened="$("${control_bin}" runs open --project refunds --tenant acme --principal-type service --principal agent-runner \
    --agent refund-assistant --ttl 1h state/runs)"
  run_id="$(line_of run_id "${opened}")"
  token="$(line_of token "${opened}")"
  # The example's plane without its route, on ports the system picks.
  sed \
    -e "s|BUNDLE_KEY_ID_FROM_KEYGEN|$(line_of key_id "${bundle}")|" \
    -e "s|BUNDLE_PUBLIC_KEY_FROM_KEYGEN|$(line_of public_key "${bundle}")|" \
    -e "s|FRESHNESS_KEY_ID_FROM_KEYGEN|$(line_of key_id "${freshness}")|" \
    -e "s|FRESHNESS_PUBLIC_KEY_FROM_KEYGEN|$(line_of public_key "${freshness}")|" \
    -e "s|/absolute/path/to/collect.sock|${work}/collect.sock|" \
    -e "s|COLLECTOR_UID_FROM_ID|$(id -u)|" \
    -e 's|^  address: 127.0.0.1:.*|  address: 127.0.0.1:0|' \
    -e '/^reaction:/,/^$/d' \
    -e 's|^  dir: state/spool$|&\
  checkpoint_key: ../../keys/checkpoint/checkpoint.key\
  checkpoint_floor_dir: state/checkpointfloor\
  checkpoint_interval: 1s|' \
    -e 's|^environment: dev$|&\
plane_id: offline-1\
\
pause:\
  file: state/pause/pause.json\
  poll_interval: 500ms|' \
    "${root}/examples/refund-supervision/plane.yaml" >plane.yaml
  if grep -n '_FROM_\|/absolute/path\|^reaction:' plane.yaml >&2; then die "plane.yaml holds a placeholder"; fi
}

line_of() { sed -n "s/^$1: //p" <<<"$2"; }

# start_plane runs the plane of the working directory and sets plane, agents
# and health.
start_plane() {
  : >plane.log
  env "${auth_var}=Bearer ${credential}" "${gateway_bin}" run --config plane.yaml >plane.log 2>&1 &
  plane=$!
  pids+=("${plane}")
  after 'listening for agents on ' plane.log "${plane}" || die "the plane did not start"
  agents="${REPLY}"
  after 'answering /healthz, /metrics and /brand on ' plane.log "${plane}" || die "the plane answers no /healthz"
  health="${REPLY}"
}

# call <tool> <arguments> makes one call in the open run and sets answer to
# the reply and status to its HTTP status.
call() {
  answer="$(curl -q -sS --max-time 60 "http://${agents}" -w '\n%{http_code}' \
    -H "Run-Token: ${token}" -H 'Content-Type: application/json' -H 'Accept: application/json, text/event-stream' \
    -H 'MCP-Protocol-Version: 2026-07-28' -H 'Mcp-Method: tools/call' -H "Mcp-Name: $1" \
    -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"'"$1"'","arguments":'"$2"',"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientCapabilities":{}}}}')" ||
    die "the plane did not answer a call: $(cat plane.log)"
  status="${answer##*$'\n'}"
  answer="${answer%$'\n'*}"
}

# reads <wanted> makes the run's own read and succeeds if its answer holds it.
reads() {
  call read_order '{"id":"ord-1"}'
  [[ "${answer}" == *"$1"* ]]
}

# value_of <metric> prints what the plane counts of it, and fails when the
# plane does not say.
value_of() {
  curl -q -fsS --max-time 10 "http://${health}/metrics" | awk -v name="${metric}$1" '$1 == name { print $2; found = 1 } END { exit !found }'
}
counted() {
  local n
  n="$(value_of "$1")" && [[ "${n}" != 0 ]]
}
drained() {
  local n
  n="$(value_of spool_unacknowledged_bytes)" && [[ "${n}" == 0 ]]
}

# sealed exports the trail and its checkpoints and succeeds once the verifier
# finds every event under a checkpoint.
sealed() {
  "${gateway_bin}" trail export --tenant acme --project refunds trail >export.jsonl &&
    "${gateway_bin}" trail checkpoints trail >checkpoints.jsonl &&
    verified="$("${gateway_bin}" trail verify --export export.jsonl --checkpoints checkpoints.jsonl \
      --plane offline-1=../../keys/checkpoint/checkpoint.pub --tenant acme --project refunds 2>&1)"
}

product_workflows() {
  local text collector entry verified rc before
  text="$("${control_bin}" policy test "${root}/examples/starter-packs/read-only/cases")" || die "policy test failed: ${text}"
  holds "${text}" "policy test" 'ok   '
  passed product "policy test"

  make_plane "${work}/plane" "${root}/examples/refund-supervision/policy.json"
  passed product "policy sign, renew and state init"
  passed product "runs open"

  "${gateway_bin}" collect --listen "unix://${work}/collect.sock" --dir trail --tenant acme --project refunds \
    --credential-file "${work}/collector.credential" >collector.log 2>&1 &
  collector=$!
  pids+=("${collector}")
  until_ok 30 test -S "${work}/collect.sock" || die "the collector did not start: $(cat collector.log)"
  text="$(env "${auth_var}=Bearer ${credential}" "${gateway_bin}" doctor --config plane.yaml 2>&1)" || die "doctor failed: ${text}"
  holds "${text}" "doctor" '4 classified, 0 unclassified'
  passed product "doctor"

  start_plane
  call read_order '{"id":"ord-1"}'
  holds "${answer}" "a read through the plane" 'order ord-1: '
  call refund '{"id":"ord-2","amount":"12.00"}'
  holds "${answer}" "a refund the policy denies" 'RULE_DENY'
  call update_order '{"id":"ord-2","status":"refunded"}'
  holds "${answer}" "an update through the plane" 'order ord-2 is now refunded'
  passed product "run with a stdio upstream"

  entry="$("${control_bin}" pause add --global --reason check state/pause/pause.json)"
  until_ok 30 reads PAUSED || die "a paused plane still answers: ${answer}"
  "${control_bin}" pause remove state/pause/pause.json "${entry}" >/dev/null
  until_ok 30 reads 'order ord-1: ' || die "the plane stayed paused: ${answer}"
  passed product "pause and unpause"

  text="$("${control_bin}" runs close --tenant acme --project refunds state/runs "${run_id}")"
  [[ "${text}" == "closed ${run_id}" ]] || die "runs close said: ${text}"
  call read_order '{"id":"ord-1"}'
  [[ "${status}" == 401 ]] || die "a closed run's call got HTTP ${status}: ${answer}"
  passed product "runs close"

  until_ok 30 drained || die "the collector never took what the plane recorded"
  verified="nothing verified"
  until_ok 30 sealed || die "the exported trail does not verify: ${verified}"
  passed product "trail export and verify"
  stop "${plane}" || die "the plane did not stop cleanly: $(cat plane.log)"
  stop "${collector}" || die "the collector did not stop cleanly: $(cat collector.log)"

  # The refund of another customer's order, retried as an update, is what the
  # example's procedure confirms; findings make supervise exit 1.
  # supervise reads only a procedure its own account or root owns, so it gets
  # a copy whoever owns the checkout.
  mkdir -m 700 findings
  cp "${root}/examples/refund-supervision/refund-0.2.procedure.json" procedure.json
  rc=0
  text="$("${control_bin}" supervise --procedure procedure.json --runs state/runs \
    --run "${run_id}" --findings findings --evidence export.jsonl 2>&1)" || rc=$?
  [[ ${rc} -eq 1 ]] || die "supervise exited ${rc}, want 1 for its findings: ${text}"
  holds "${text}" "supervise" 'finding RESOURCE_OUTSIDE_RUN confirmed'
  findings="${here}/findings"
  passed product "supervise"

  text="$("${control_bin}" state backup plane.yaml "${work}/backup" 2>&1)" || die "state backup failed: ${text}"
  before="$(cat state/pause/pause.json)"
  rm -r state/floors state/pause/pause.json state/runs state/spool state/holds
  mkdir -m 700 state/runs state/spool state/holds
  text="$("${control_bin}" state restore plane.yaml "${work}/backup" 2>&1)" || die "state restore failed: ${text}"
  [[ -d state/floors ]] || die "the restore put no floor back: ${text}"
  [[ "$(cat state/pause/pause.json)" == "${before}" ]] || die "the restore put another pause file back"
  text="$("${control_bin}" runs list state/runs 2>&1)" || die "runs list failed over the restored directory: ${text}"
  holds "${text}" "the restored run" "${run_id} closed"
  passed product "state backup and restore"
}

# visible_failures names one service of each kind at an address nothing
# answers, and requires the failure to be seen where an operator looks.
visible_failures() {
  local away="$1" text rc command

  cat >"${work}/veto.json" <<'JSON'
{
  "apiVersion": "agent-policy/v1alpha1",
  "bundle": {"id": "refund-supervision", "version": "1", "serial": 1, "maxStaleSeconds": 3600},
  "rules": [
    {"id": "reads", "effect": "ALLOW", "when": {"action": {"name": ["read_order"]}}},
    {"id": "reads-vetoed", "effect": "DENY", "when": {"action": {"name": ["read_order"]}, "external": {"denies": true}}}
  ]
}
JSON
  make_plane "${work}/pdp" "${work}/veto.json"
  printf '\npdp:\n  identifier: https://%s\n  timeout: 10s\n' "${away}" >>plane.yaml
  start_plane
  call read_order '{"id":"ord-1"}'
  holds "${answer}" "a call whose decision point is unreachable" PDP_UNAVAILABLE '"isError":true'
  [[ "${answer}" != *'order ord-1: '* ]] || die "a call whose decision point is unreachable ran: ${answer}"
  stop "${plane}" || die "the plane did not stop cleanly: $(cat plane.log)"
  passed failure "an unreachable https decision point blocks the call with PDP_UNAVAILABLE"

  make_plane "${work}/collector" "${root}/examples/refund-supervision/policy.json"
  sed -e "s|^  endpoint: unix://.*|  endpoint: https://${away}|" -e '/^  collector_uid:/d' plane.yaml >plane.new
  mv plane.new plane.yaml
  start_plane
  call read_order '{"id":"ord-1"}'
  holds "${answer}" "a call whose collector is unreachable" 'order ord-1: '
  until_ok 60 counted exporter_retried_transport_total || die "the plane counts no retry to an unreachable collector"
  counted spool_unacknowledged_bytes || die "the plane counts nothing unacknowledged with an unreachable collector"
  call read_order '{"id":"ord-1"}'
  holds "${answer}" "a call after the collector's first failure" 'order ord-1: '
  stop "${plane}" || die "the plane did not stop cleanly: $(cat plane.log)"
  passed failure "an unreachable https collector leaves calls running and its retries counted"

  make_plane "${work}/upstream" "${root}/examples/refund-supervision/policy.json"
  sed -e "s|^    command: .*|    endpoint: http://${away}/mcp|" -e '/^    args:/,/VICTIM_JOURNAL_DIR/d' plane.yaml >plane.new
  mv plane.new plane.yaml
  for command in run doctor; do
    rc=0
    text="$(env "${auth_var}=Bearer ${credential}" "${gateway_bin}" "${command}" --config plane.yaml 2>&1)" || rc=$?
    [[ ${rc} -eq 1 ]] || die "${command} exited ${rc}, want 1 with an unreachable upstream: ${text}"
    holds "${text}" "${command} with an unreachable upstream" 'connect orders: '
    [[ "${text}" != *'listening for agents on '* ]] || die "${command} served agents with an unreachable upstream"
  done
  passed failure "an unreachable HTTP upstream refuses the start, and doctor names it"

  mkdir -m 700 "${work}/notify"
  rc=0
  text="$("${control_bin}" notify --findings "${findings}" --state "${work}/notify" --init --timeout 5s --webhook "https://${away}/hook" 2>&1)" || rc=$?
  [[ ${rc} -eq 1 ]] || die "notify exited ${rc}, want 1 with an unreachable webhook: ${text}"
  # What was not delivered is still owed: a program that takes it gets it.
  text="$("${control_bin}" notify --findings "${findings}" --state "${work}/notify" -- tee -a "${work}/taken" 2>&1)" ||
    die "notify could not hand the finding to a program: ${text}"
  grep -q RESOURCE_OUTSIDE_RUN "${work}/taken" || die "a finding the webhook never took was marked delivered"
  passed failure "an unreachable webhook fails notify, and the finding stays undelivered"
}

inside() {
  local name isolated=false away i
  work="$1"
  [[ -x "${work}/product/${control}" && -d "${work}/demo" ]] || die "--inside is for this script's own use"
  trap stop_all EXIT
  gateway_bin="${work}/product/${gateway}"
  control_bin="${work}/product/${control}"
  if command -v go >/dev/null 2>&1; then die "go is on the PATH, so nothing here would show that a user needs none"; fi
  while IFS= read -r name; do
    case "${name}" in *_proxy | *_PROXY) die "${name} is set" ;; esac
  done < <(compgen -e)

  # Where nothing answers: a reserved address, unreachable at once in an empty
  # network, or a closed port of the loopback where the network is up.
  if [[ "$(uname -s)" == Linux ]]; then
    prove_isolated
    isolated=true
    away=192.0.2.1
  else
    for ((i = 20001; ; i++)); do
      if ! (exec 3<>"/dev/tcp/127.0.0.1/${i}") 2>/dev/null; then break; fi
    done
    away="127.0.0.1:${i}"
  fi
  (umask 077 && od -An -N32 -tx1 /dev/urandom | tr -d ' \n' >"${work}/collector.credential")
  credential="$(cat "${work}/collector.credential")"

  demo_workflows
  product_workflows
  visible_failures "${away}"

  [[ ${demo_steps} -gt 0 ]] || die "no demo workflow ran"
  [[ ${product_steps} -gt 0 ]] || die "no product workflow ran"
  [[ ${failure_steps} -gt 0 ]] || die "no visible failure was tried"
  if [[ "${isolated}" == true ]]; then
    printf 'check-offline-archive: offline: %d demo, %d product and %d visible failure step(s) passed with no network but the loopback and no Go on PATH\n' \
      "${demo_steps}" "${product_steps}" "${failure_steps}"
    return
  fi
  printf 'check-offline-archive: not isolated on this system: %d demo, %d product and %d visible failure step(s) ran with the network up, which says nothing about a machine without one\n' \
    "${demo_steps}" "${product_steps}" "${failure_steps}"
  return 3
}

usage="usage: scripts/check-offline-archive.sh [--control] <directory>"
case "$#:${1:-}" in
  2:--inside) inside "$2" ;;
  2:--control) outer true "$2" ;;
  1:-*) die "${usage}" ;;
  1:?*) outer false "$1" ;;
  *) die "${usage}" ;;
esac
