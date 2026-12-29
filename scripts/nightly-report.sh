#!/usr/bin/env bash
# Reports a red night: reads every job of the nightly run it is part of and,
# when any other job of the run did not succeed, opens the issue that says so,
# or comments on the open one, naming each such job and its conclusion. It asks
# GitHub for the jobs rather than reading the workflow's needs, whose result
# for a matrix can leave out a leg that was cancelled for want of a runner. A
# cancelled job that never got a runner is named as not measured, apart from one
# cancelled after it started. A job without a conclusion did not succeed either.
# Jobs that cannot be read, or read only in part, fail the script: it never
# reports a green night it could not see.
# It needs GH_TOKEN with actions: read and issues: write, and:
#   GH_REPO     owner/name
#   RUN_ID      this run's id
#   RUN_URL     this run's page, for the issue's text
#   HEAD_SHA    the commit the night judged
#   REPORT_JOB  the name of the job that runs this script, the one job left out
set -euo pipefail

die() {
  printf 'nightly-report: %s\n' "$*" >&2
  exit 1
}

[[ $# -eq 0 ]] || die "takes no arguments; it reads GH_REPO, RUN_ID, RUN_URL, HEAD_SHA and REPORT_JOB"
[[ "${GH_REPO:-}" =~ ^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$ ]] || die "GH_REPO must be owner/name, not '${GH_REPO:-}'"
[[ "${RUN_ID:-}" =~ ^[0-9]+$ ]] || die "RUN_ID must be a run's number, not '${RUN_ID:-}'"
[[ "${HEAD_SHA:-}" =~ ^[0-9a-f]{40}$ ]] || die "HEAD_SHA must be a full commit id, not '${HEAD_SHA:-}'"
[[ -n "${RUN_URL:-}" ]] || die "RUN_URL is not set"
[[ -n "${REPORT_JOB:-}" ]] || die "REPORT_JOB is not set"

title="The nightly run is red"

# Per page: one line with the number of jobs GitHub counts and the number on
# the page, then one line per job. An absent field is "none", so that read
# cannot shift the columns; an answer in another shape is an error. A control,
# format or line-separating character, which could end a line or drive a
# terminal, becomes a question mark. GitHub answers runner id 0 and an empty list
# of steps for a job no runner took; without both members the conclusion stands
# as answered.
filter='def shown: if . == null or . == "" then "none"
    else tostring | gsub("[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}]"; "?") end;
  def outcome: if .conclusion != "cancelled" or (.steps | type) != "array" or (.runner_id | type) != "number" then .conclusion
    elif .runner_id == 0 and (.steps | length) == 0 then "never got a runner: not measured"
    else "cancelled after it started" end;
  if (.jobs | type) != "array" then error("the answer holds no jobs array")
  elif (.total_count | type) != "number" then error("the answer holds no total_count")
  else (["page", .total_count, (.jobs | length)] | @tsv),
    (.jobs[] | if (.name | type) != "string" or .name == "" then error("a job without a name") else . end
      | ["job", .name, .status, outcome] | map(shown) | @tsv)
  end'
jobs="$(gh api --paginate "repos/${GH_REPO}/actions/runs/${RUN_ID}/jobs?per_page=100" --jq "${filter}")" ||
  die "could not read the jobs of run ${RUN_ID}; refusing to call the night green"

total=""
listed=0
self=0
others=0
red=""
while IFS=$'\t' read -r kind first second third; do
  case "${kind}" in
    page)
      [[ -z "${total}" || "${total}" == "${first}" ]] ||
        die "GitHub counted ${total} job(s) of run ${RUN_ID} on one page and ${first} on another"
      total="${first}"
      ;;
    job)
      listed=$((listed + 1))
      if [[ "${first}" == "${REPORT_JOB}" ]]; then
        self=$((self + 1))
        continue
      fi
      others=$((others + 1))
      [[ "${third}" != success ]] || continue
      [[ "${third}" != none ]] || third="no conclusion (status ${second})"
      red+="- ${first}: ${third}"$'\n'
      ;;
    *) die "GitHub answered '${kind}' where a page or a job of run ${RUN_ID} belongs" ;;
  esac
done <<<"${jobs}"

[[ "${total}" == "${listed}" ]] ||
  die "GitHub counts ${total:-no} job(s) of run ${RUN_ID} and answered ${listed}; refusing to call the night green"
# This job is running, so an answer without it is of another run or partial.
[[ "${self}" -eq 1 ]] || die "run ${RUN_ID} lists ${self} job(s) named '${REPORT_JOB}', want 1, this one"
[[ "${others}" -gt 0 ]] || die "run ${RUN_ID} lists no job but this one, so nothing was tested"

if [[ -z "${red}" ]]; then
  printf 'nightly-report: all %d other job(s) of run %s succeeded; nothing to report\n' "${others}" "${RUN_ID}"
  exit 0
fi

body="On ${HEAD_SHA} these jobs of the nightly run did not succeed: ${RUN_URL}

${red}
A failure here is reproduced and fixed like any defect; it is not rerun until it passes. A cancelled job did not finish, and a job that never got a runner tested nothing: neither makes this a measured night."

open="$(gh issue list --state open --search "in:title \"${title}\"" --json number,title \
  --jq "[.[] | select(.title == \"${title}\")][0].number // empty")" ||
  die "could not read the open issues, so the red night is unreported: ${red}"
if [[ -n "${open}" ]]; then
  gh issue comment "${open}" --body "${body}" || die "could not comment on issue ${open}, so the red night is unreported: ${red}"
else
  gh issue create --title "${title}" --label "kind:bug" --body "${body}" || die "could not open the issue, so the red night is unreported: ${red}"
fi
printf 'nightly-report: reported run %s:\n%s' "${RUN_ID}" "${red}"
