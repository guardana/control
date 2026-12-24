#!/usr/bin/env bash
# shellcheck disable=SC2034,SC2154 # HTTP is read by the caller; work and save_dir are the caller's
# How scripts/github-settings-check.sh reads an answer, compares it with a
# declaration and reports the item. Sourced, not run. The caller defines work
# (its scratch directory) and save_dir, and sets the counters oks, drifted and
# unknowns to 0.

report() {
  local verdict="$1" item="$2" text="${3:-}"
  case "${verdict}" in
    ok)
      printf 'ok %s\n' "${item}"
      oks=$((oks + 1))
      ;;
    drift)
      printf 'drift %s: %s\n' "${item}" "${text}"
      drifted=$((drifted + 1))
      ;;
    *)
      printf 'unknown %s: %s\n' "${item}" "${text:-no reason was given}"
      unknowns=$((unknowns + 1))
      ;;
  esac
}

# fetch <endpoint> [list|pages]; sets LIVE to the answer as one JSON document,
# or WHY to the reason there is none and HTTP to the status gh named, and then
# returns 1. `list` reads every page of a list and joins them; `pages` reads
# every page and keeps each. With --save the answer is saved, or it is none.
fetch() {
  local endpoint="$1" mode="${2:-}" raw rc=0 filter file
  LIVE=""
  WHY=""
  HTTP=""
  if [[ -n "${mode}" ]]; then
    raw="$(gh api --paginate "${endpoint}" 2>"${work}/err" </dev/null)" || rc=$?
  else
    raw="$(gh api "${endpoint}" 2>"${work}/err" </dev/null)" || rc=$?
  fi
  if ((rc != 0)); then
    WHY="$(head -n 1 "${work}/err" || true)"
    HTTP="$(sed -n 's/.*(HTTP \([0-9][0-9][0-9]\)).*/\1/p' "${work}/err" | head -n 1 || true)"
    WHY="GET ${endpoint}: ${WHY:-gh exited ${rc} with no message}"
    return 1
  fi
  if [[ -z "${raw}" ]]; then
    WHY="GET ${endpoint}: the answer has no content"
    return 1
  fi
  case "${mode}" in
    list) filter='if length > 0 and all(.[]; type == "array") then add else error("a page is not a list") end' ;;
    pages) filter='if length > 0 then . else error("no page") end' ;;
    *) filter='if length == 1 then .[0] else error("not one document") end' ;;
  esac
  if ! LIVE="$(jq -cs "${filter}" <<<"${raw}" 2>"${work}/err")"; then
    WHY="GET ${endpoint}: the answer is not the JSON expected: $(head -n 1 "${work}/err" || true)"
    LIVE=""
    return 1
  fi
  if [[ -n "${save_dir}" ]]; then
    file="${save_dir}/$(printf '%s' "${endpoint}" | tr -c 'A-Za-z0-9._-' '_').json"
    # noclobber makes the shell create the file exclusively, so an existing
    # file or a planted link is refused rather than written through.
    if ! (set -C && printf '%s\n' "${LIVE}" >"${file}") 2>"${work}/err"; then
      WHY="GET ${endpoint} was read but not saved to ${file}: $(head -n 1 "${work}/err" || true)"
      LIVE=""
      return 1
    fi
  fi
}

# The comparison. Arrays are compared as sets, since no list GitHub keeps here
# has an order that means anything. A declared key absent from an answer is
# unknown rather than drift, since GitHub leaves out what the token may not see,
# such as the merge settings without admin access; where the answer shows it
# was read in full (`strict`), absent is drift.
read -r -d '' JQ_LIB <<'JQ' || true
def pathname: if length == 0 then "the answer" else map(tostring) | join(".") end;
def diff($d; $l; $p):
  if ($d | type) == "object" and ($l | type) == "object" then
    (($d | keys[]) as $k
      | if ($l | has($k)) then diff($d[$k]; $l[$k]; $p + [$k])
        else {kind: "absent", text: "\($p + [$k] | pathname): declared \($d[$k] | tojson), absent from the answer"} end),
    (($l | keys[]) as $k | select(($d | has($k)) | not)
      | {kind: "drift", text: "\($p + [$k] | pathname): live \($l[$k] | tojson), not declared"})
  elif ($d | type) == "array" and ($l | type) == "array" then
    ($d | map(tojson)) as $ds | ($l | map(tojson)) as $ls
    | (($ds - $ls) | select(length > 0) | {kind: "drift", text: "\($p | pathname): lacks \(join(", "))"}),
      (($ls - $ds) | select(length > 0) | {kind: "drift", text: "\($p | pathname): holds \(join(", ")), not declared"})
  elif $d == $l then empty
  else {kind: "drift", text: "\($p | pathname): declared \($d | tojson), live \($l | tojson)"} end;
def verdict:
  (.strict // false) as $strict
  | [diff(.d; .l; []) | if $strict and .kind == "absent" then .kind = "drift" else . end] as $r
  | if any($r[]; .kind == "drift") then "drift\t\([$r[] | select(.kind == "drift") | .text] | join("; "))"
    elif ($r | length) > 0 then "unknown\t\([$r[] | .text] | join("; "))"
    else "ok\t" end;
def project: .d as $d | .l |= (if type == "object" and ($d | type) == "object" then with_entries(select(.key as $k | $d | has($k))) else . end);
def rule_params:
  (if has("required_status_checks") then .required_status_checks |= map("\(.context) from app \(.integration_id)") else . end)
  | (if has("required_reviewers") then .required_reviewers |= (map({key: "\(.reviewer.type) \(.reviewer.id)", value: del(.reviewer)}) | from_entries) else . end)
  | (if has("code_scanning_tools") then .code_scanning_tools |= map("\(.tool) security \(.security_alerts_threshold) alerts \(.alerts_threshold)") else . end);
def ruleset_shape:
  with_entries(select(.key | IN("name", "target", "enforcement", "conditions", "bypass_actors", "rules")))
  | (if has("bypass_actors") then .bypass_actors |= map("\(.actor_type) \(.actor_id) \(.bypass_mode)") else . end)
  | (if has("rules") then .rules |= (map({key: .type, value: ((.parameters // {}) | rule_params)}) | from_entries) else . end);
def blind_reviewers: if (.rules.pull_request.required_reviewers? | type) == "object" then .rules.pull_request.required_reviewers |= with_entries(.key |= sub(" [0-9]+$"; " (id not read)")) else . end;
# GitHub answers bypass_actors only to a token that may edit the ruleset, so
# its presence marks a full read. GitHub may leave a rule parameter out of its
# answer when it is false, so there, and nowhere else, a declared false matches
# an absent key.
def ruleset:
  (.l | type == "object" and has("bypass_actors")) as $full
  | .d |= ruleset_shape | .l |= ruleset_shape
  | (if $blind then .d |= blind_reviewers | .l |= blind_reviewers else . end)
  | .strict = $full
  | .d as $d
  | .l.rules |= (if type == "object" and ($d.rules | type) == "object" then
      with_entries(.key as $t | if ($d.rules | has($t)) and (.value | type) == "object" then
        .value as $lv
        | .value = (($d.rules[$t] | with_entries(select(.value == false and (.key as $k | $lv | has($k) | not)))) + $lv)
      else . end)
    else . end);
def environment:
  .l |= ((.protection_rules // []) as $rules
    | ([$rules[] | select(.type == "required_reviewers")] | first) as $r
    | {deployment_branch_policy, can_admins_bypass,
       reviewers: (if $r == null then [] else [$r.reviewers[] | {type, id: .reviewer.id}] end)}
    + (if $r == null then {} else {prevent_self_review: $r.prevent_self_review} end))
  | if $blind then .d.reviewers |= map(.id = null) | .l.reviewers |= map(.id = null) else . end;
JQ

# compare <item> <declared JSON> <live JSON> [jq shaping] [what was not compared]
compare() {
  local item="$1" declared="$2" live="$3" shaping="${4:-project}" missing="${5:-}" blind=false out verdict text
  [[ -z "${missing}" ]] || blind=true
  if ! out="$(jq -nr --argjson d "${declared}" --argjson l "${live}" --argjson blind "${blind}" \
    "${JQ_LIB} {d: \$d, l: \$l} | ${shaping} | verdict" 2>&1)"; then
    report unknown "${item}" "the comparison could not run: ${out}"
    return 0
  fi
  verdict="${out%%$'\t'*}"
  text="${out#*$'\t'}"
  if [[ -n "${missing}" ]]; then
    case "${verdict}" in
      ok) verdict=unknown text="${missing}" ;;
      unknown) text="${text}; ${missing}" ;;
    esac
  fi
  report "${verdict}" "${item}" "${text}"
}
