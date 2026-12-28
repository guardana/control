#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Runs what a user runs from the archives with no network but the loopback:
# the demo's workflows, a plane's own, and then one failure for each of six
# services, the decision point, the proxy to one, the collector, an HTTP
# upstream, the webhook and a chat service, which has to be seen and not
# passed over. The steps that pass have to be exactly the ones listed_steps
# names.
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
# machine are extracted, or one holding the four binaries, itself or in bin/,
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
# shellcheck source=lib/offline-archive.sh
. "${_OFFLINE_DIR}/lib/offline-archive.sh"

self="${_OFFLINE_DIR}/$(basename "${BASH_SOURCE[0]}")"
root="$(cd "${_OFFLINE_DIR}/.." >/dev/null 2>&1 && pwd)"
# The product's names, as scripts/rename-product.sh rewrites them.
control=guardana-control
gateway=guardana-gateway
notifier=guardana-notifier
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
# product/ with the product's three binaries, and path/, the commands of the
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
  for name in "${control}" "${gateway}" "${notifier}"; do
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

# listed_steps prints each step a run has to pass, as passed records it: the
# demo's, with one for each scenario file of the checkout, the product's and
# the visible failures.
listed_steps() {
  local s name
  for s in "${root}/${demo}"/scenarios/*.json; do
    name="${s##*/}"
    printf 'demo: scenario %s\n' "${name%.json}"
  done
  cat <<'STEPS'
demo: a held call, approved, ran
demo: trail
demo: /metrics
product: policy test
product: policy sign, renew and state init
product: runs open
product: doctor
product: run with a stdio upstream
product: pause and unpause
product: runs close
product: trail export and verify
product: supervise
product: state backup and restore
failure: an unreachable https decision point blocks the call with PDP_UNAVAILABLE
failure: an unreachable pdp.proxy blocks the call with PDP_UNAVAILABLE and nothing dials the decision point past it; a working proxy is not tried
failure: an unreachable https collector leaves calls running and its retries counted
failure: an unreachable HTTP upstream refuses the start, and doctor names it
failure: an unreachable webhook fails notify, and the finding stays undelivered
failure: an unreachable chat service ends the notifier with status 1, and the finding stays undelivered
STEPS
}

# hold_steps dies unless each listed step passed exactly once and no other did.
hold_steps() {
  local listed step
  listed="$(listed_steps)"
  while IFS= read -r step; do
    [[ "$(printf '%s\n' ${steps[@]+"${steps[@]}"} | grep -Fxc -- "${step}" || true)" == 1 ]] ||
      die "the listed step '${step}' did not pass exactly once"
  done <<<"${listed}"
  for step in ${steps[@]+"${steps[@]}"}; do
    grep -Fxq -- "${step}" <<<"${listed}" || die "the step '${step}' passed and is not listed"
  done
}

steps=()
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
  steps+=("$1: $2")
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

inside() {
  local name isolated=false away i
  work="$1"
  [[ -x "${work}/product/${control}" && -d "${work}/demo" ]] || die "--inside is for this script's own use"
  trap stop_all EXIT
  gateway_bin="${work}/product/${gateway}"
  control_bin="${work}/product/${control}"
  notifier_bin="${work}/product/${notifier}"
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

  hold_steps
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
