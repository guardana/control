#!/usr/bin/env bash
# shellcheck disable=SC2154 # the lower-case variables named below are the caller's
# The workflows scripts/check-offline-archive.sh runs: the demo's, a plane's
# own, and one visible failure for each of six services: the decision point,
# the proxy to one (pdp.proxy), the collector, an HTTP upstream, the webhook
# and a chat service. A working proxy is not tried. Sourced, not run, by a
# caller under `set -euo pipefail`. It only defines functions:
# the script proves its isolation and then calls them. The script defines die,
# passed, after and stop, the product's names, root, work, gateway_bin,
# control_bin, notifier_bin and credential, and the array pids.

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

demo_workflows() {
  local s name args=() names=() out="${work}/scenarios.txt" rc=0 log="${work}/dev.log" dev mcp metrics state answer id text
  cd "${work}/demo" || exit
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

  # shellcheck disable=SC2329 # until_ok calls it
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
  cd "${here}" || exit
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

# start_recorder runs a loopback listener that answers no question and writes
# a line for each connection it takes. It sets recorder and recorder_at.
start_recorder() {
  # shellcheck disable=SC2016 # perl expands these
  perl -MIO::Socket::INET -e '
    $| = 1;
    $SIG{PIPE} = "IGNORE";
    $SIG{TERM} = sub { exit 0 };
    my $at = IO::Socket::INET->new(Listen => 16, LocalAddr => "127.0.0.1", Proto => "tcp") or die "listen: $!\n";
    print "recording on 127.0.0.1:", $at->sockport, "\n";
    while (1) {
      my $connection = $at->accept or die "accept: $!\n";
      print "connection\n";
      print $connection "recorded\n";
      close $connection;
    }' >recorder.log 2>&1 &
  recorder=$!
  pids+=("${recorder}")
  after 'recording on ' recorder.log "${recorder}" || die "the listener that records connections did not start"
  recorder_at="${REPLY}"
}

# recorded_only_this dials the recorder and dies unless that dial is the only
# connection it took. Connections are taken in the order they came, so once
# this one is answered every earlier one is on record, and a recorder that
# records nothing fails here too.
recorded_only_this() {
  local said n
  said="$( (exec 3<>"/dev/tcp/${recorder_at/://}" && IFS= read -r -t 10 line <&3 && printf '%s' "${line}") 2>&1)" || true
  [[ "${said}" == recorded ]] || die "$1: the listener that records connections does not answer: ${said}"
  n="$(grep -Fxc connection recorder.log || true)"
  [[ "${n}" == 1 ]] || die "$1: the listener took ${n} connections, want this check's own and no other"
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

  # The decision point is an address that could be dialled, so a plane that
  # passed the dead proxy by is told from one that was stopped by it.
  make_plane "${work}/proxy" "${work}/veto.json"
  start_recorder
  printf '\npdp:\n  identifier: https://%s\n  timeout: 10s\n' "${recorder_at}" >>plane.yaml
  printf '  proxy: http://%s\n' "${away}" >>plane.yaml
  start_plane
  call read_order '{"id":"ord-1"}'
  holds "${answer}" "a call whose proxy to the decision point is unreachable" PDP_UNAVAILABLE '"isError":true'
  [[ "${answer}" != *'order ord-1: '* ]] || die "a call whose proxy to the decision point is unreachable ran: ${answer}"
  stop "${plane}" || die "the plane did not stop cleanly: $(cat plane.log)"
  recorded_only_this "a call whose proxy to the decision point is unreachable"
  stop "${recorder}" || die "the listener that records connections did not stop cleanly: $(cat recorder.log)"
  passed failure "an unreachable pdp.proxy blocks the call with PDP_UNAVAILABLE and nothing dials the decision point past it; a working proxy is not tried"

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

  mkdir -m 700 "${work}/chat"
  (umask 077 && printf 'https://%s/secret-of-the-url\n' "${away}" >"${work}/chat.url")
  rc=0
  text="$("${control_bin}" notify --findings "${findings}" --state "${work}/chat" --init --format notice -- \
    "${notifier_bin}" teams --url-file "${work}/chat.url" --timeout 5s 2>&1)" || rc=$?
  [[ ${rc} -eq 1 ]] || die "notify exited ${rc}, want 1 with an unreachable chat service: ${text}"
  holds "${text}" "the notifier with an unreachable chat service" "${notifier}: teams: ntc-" ': the post got no answer: ' ': exit status 1'
  [[ "${text}" != *secret-of-the-url* ]] || die "the notifier printed its URL"
  text="$("${control_bin}" notify --findings "${findings}" --state "${work}/chat" --format notice -- tee -a "${work}/chat.taken" 2>&1)" ||
    die "notify could not hand the notice to a program: ${text}"
  grep -q RESOURCE_OUTSIDE_RUN "${work}/chat.taken" || die "a finding the chat service never took was marked delivered"
  passed failure "an unreachable chat service ends the notifier with status 1, and the finding stays undelivered"
}
