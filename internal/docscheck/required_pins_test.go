package docscheck

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// qualityGateCheck is the check the gate job reports.
const qualityGateCheck = "Quality gate"

// The checkouts a pinned step reads. Another ref or path hands it another tree,
// and a shallow history leaves commits unread without an error.
var (
	checkoutTree    = pinnedStep{uses: "actions/checkout", with: []string{"persist-credentials: false"}}
	checkoutHistory = pinnedStep{uses: "actions/checkout", with: []string{"persist-credentials: false", "fetch-depth: 0"}}
)

// requiredPins is the steps that do each required job's work, by the check the
// job reports, with the checkout they read; Dependency review has none here,
// since its action asks GitHub for the difference. What the job's other steps
// do is not judged: an earlier one that writes $GITHUB_ENV or a file a pinned
// step reads can still change its result.
var requiredPins = map[string][]pinnedStep{
	"Quality gate":                {checkoutTree, {run: ciGateCommand}},
	"Wire contract compatibility": {checkoutHistory, {run: "scripts/proto-breaking.sh"}},
	"External MCP client":         {checkoutTree, {run: "env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS make -f Makefile check-mcp-client GO=go"}},
	"Two accounts": {checkoutTree, {run: `|
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin twoacct-other
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin twoacct-third
GUARDANA_TEST_OTHER_UID="$(id -u twoacct-other)"
GUARDANA_TEST_THIRD_UID="$(id -u twoacct-third)"
export GUARDANA_TEST_OTHER_UID GUARDANA_TEST_THIRD_UID
scripts/two-accounts.sh`}},
	"Offline archive": {checkoutTree, {run: `>-
env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS
make -f Makefile check-offline-archive check-offline-archive-probe GO=go`}},
	"CodeQL": {
		checkoutTree,
		{uses: "github/codeql-action/init", with: []string{"languages: go", "build-mode: autobuild"}},
		{uses: "github/codeql-action/analyze"},
	},
	"Known Go vulnerabilities": {checkoutTree, {env: []string{`GOWORK: "off"`}, run: `|
. scripts/lib/go-modules.sh
modules="$(go_modules)"
n=0
# Line by line from fd 3, so no glob in a name is expanded and no
# command reading its standard input swallows the modules after it.
while IFS= read -r dir <&3; do
  [ -n "${dir}" ] || continue
  echo "govulncheck: module ${dir}"
  go tool govulncheck -C "${dir}" ./...
  n=$((n + 1))
done 3<<<"${modules}"
if [ "${n}" -eq 0 ]; then
  echo "govulncheck: no Go module listed; refusing to report a pass" >&2
  exit 1
fi
echo "govulncheck: ${n} module(s)"`}},
	"Dependency advisories": {checkoutTree, {run: "osv-scanner scan source -r --no-ignore --config /dev/null ."}},
	"Secret scan": {checkoutHistory, {run: `|
if [ -e .gitleaksignore ]; then
  echo "Secret scan: the repository holds .gitleaksignore, and the scan takes no ignore list from the tree it scans; except a finding that is not a secret in scripts/gitleaks.toml" >&2
  exit 1
fi
no_ignore_list="${RUNNER_TEMP}/gitleaks-no-ignore-list"
mkdir -p "${no_ignore_list}"
gitleaks git --no-banner --redact --config scripts/gitleaks.toml \
  --ignore-gitleaks-allow --gitleaks-ignore-path "${no_ignore_list}" .`}},
	"Dependency review": {{uses: "actions/dependency-review-action"}},
	"Conventional title": {{env: []string{
		"TITLE: ${{ github.event.pull_request.title }}",
		"NUMBER: ${{ github.event.pull_request.number }}",
	}, run: `|
# Length is counted in characters, not bytes.
export LC_ALL=C.UTF-8
[[ "${NUMBER}" =~ ^[0-9]+$ ]] || { echo "not a pull request number: ${NUMBER}" >&2; exit 1; }
suffix=" (#${NUMBER})"
limit=$((72 - ${#suffix}))
rule="type(scope)!: description, where type is one of feat, fix, docs, test, refactor, perf, build, ci, chore, revert; the scope is optional, lower case, and may list several separated by commas; \"!\" marks a breaking change; at most ${limit} characters, so the subject with \"${suffix}\" fits in 72; no trailing period"
re='^(feat|fix|docs|test|refactor|perf|build|ci|chore|revert)(\([a-z0-9][a-z0-9-]*(,[a-z0-9][a-z0-9-]*)*\))?!?: [^[:space:]].*$'
problem=""
if [[ ! "${TITLE}" =~ ${re} ]]; then
  problem="it does not have the form"
elif (( ${#TITLE} > limit )); then
  problem="it is ${#TITLE} characters long"
elif [[ "${TITLE}" == *. ]]; then
  problem="it ends with a period"
elif [[ "${TITLE}" =~ [[:space:]]$ ]]; then
  problem="it ends with white space"
fi
if [[ -n "${problem}" ]]; then
  printf 'The pull request title does not follow the rule: %s.\n' "${problem}" >&2
  printf 'Rule:  %s\n' "${rule}" >&2
  printf 'Title: %s\n' "${TITLE}" >&2
  exit 1
fi
printf 'Title ok: %s\n' "${TITLE}"`}},
	"Sign-off": {checkoutHistory, {env: []string{
		"BASE_SHA: ${{ github.event.pull_request.base.sha }}",
		"HEAD_SHA: ${{ github.event.pull_request.head.sha }}",
		"PR_AUTHOR: ${{ github.event.pull_request.user.login }}",
	}, run: `|
for sha in "${BASE_SHA}" "${HEAD_SHA}"; do
  [[ "${sha}" =~ ^[0-9a-f]{40}$ ]] || { echo "not a commit SHA: ${sha}" >&2; exit 1; }
done
dependabot_email='49699333+dependabot[bot]@users.noreply.github.com'
lower() { printf '%s' "$1" | tr '[:upper:]' '[:lower:]'; }
# Kept in a variable: written inline, an escaped angle bracket would be
# read as a word boundary.
email_re='<([^>]+)>[[:space:]]*$'

commits="$(git rev-list --reverse "${BASE_SHA}..${HEAD_SHA}")"
checked=0
exempt=0
failed=0
while IFS= read -r sha; do
  [[ -n "${sha}" ]] || continue
  author_email="$(git log -1 --format='%ae' "${sha}")"
  if [[ "${PR_AUTHOR}" == 'dependabot[bot]' && "${author_email}" == "${dependabot_email}" ]]; then
    printf 'exempt  %s  authored by dependabot[bot]\n' "${sha}"
    exempt=$((exempt + 1))
    continue
  fi
  if [[ -n "$(git rev-parse --verify --quiet "${sha}^2")" ]]; then
    # A merge with no content of its own is the tree git builds from
    # its two parents with no conflict; an empty combined diff is no
    # proof, since a conflict resolved by taking one side whole
    # leaves one too. The attributes come from the base: the
    # branch's own could name a merge driver that hides a conflict.
    joined=""
    if [[ -z "$(git rev-parse --verify --quiet "${sha}^3")" ]]; then
      joined="$(git --attr-source="${BASE_SHA}" merge-tree --write-tree "${sha}^1" "${sha}^2" 2>/dev/null)" ||
        joined=""
    fi
    if [[ -n "${joined}" && "${joined%%$'\n'*}" == "$(git rev-parse "${sha}^{tree}")" ]]; then
      printf 'exempt  %s  a merge git makes from its parents alone\n' "${sha}"
      exempt=$((exempt + 1))
      continue
    fi
  fi
  checked=$((checked + 1))
  signed=0
  while IFS= read -r trailer; do
    [[ "${trailer}" =~ ${email_re} ]] || continue
    if [[ "$(lower "${BASH_REMATCH[1]}")" == "$(lower "${author_email}")" ]]; then
      signed=1
    fi
  done < <(git log -1 --format='%(trailers:key=Signed-off-by,valueonly,unfold)' "${sha}")
  if [[ "${signed}" -eq 1 ]]; then
    printf 'ok      %s\n' "${sha}"
  else
    printf 'FAIL    %s  %s: no Signed-off-by with the author email %s\n' \
      "${sha}" "$(git log -1 --format='%s' "${sha}")" "${author_email}" >&2
    failed=$((failed + 1))
  fi
done <<<"${commits}"

printf '%d commit(s) checked, %d exempt, %d without the sign-off\n' "${checked}" "${exempt}" "${failed}"
if (( checked + exempt == 0 )); then
  echo "no commit in ${BASE_SHA}..${HEAD_SHA} to check; refusing to report a pass" >&2
  exit 1
fi
if (( failed > 0 )); then
  echo "Sign off with the email you commit as: 'git commit --amend -s' for the last commit, or 'git rebase --signoff ${BASE_SHA}' for every commit, then force-push the branch." >&2
  exit 1
fi`}},
}

// gateCheckProblems refuses a gate check that another job reports: only the
// gate job of ci.yml is held to the gate's command and its other steps.
func gateCheckProblems(jobs map[string][]workflowJob) []string {
	var problems []string
	for _, job := range jobs[qualityGateCheck] {
		if job.file != filepath.Base(ciWorkflowPath) || job.node.key != ciGateJob {
			problems = append(problems, fmt.Sprintf("%s: the job %s reports %q, which is the %s job's of %s",
				job.file, job.node.key, qualityGateCheck, ciGateJob, ciWorkflowPath))
		}
	}
	return problems
}

func TestTheQualityGateIsTheGateJobsCheck(t *testing.T) {
	jobs := repositoryJobs(t)
	if len(jobs[qualityGateCheck]) != 1 {
		t.Errorf("%d jobs report %q, want 1", len(jobs[qualityGateCheck]), qualityGateCheck)
	}
	for _, p := range gateCheckProblems(jobs) {
		t.Error(p)
	}
}

// TestADroppedOrUnpinnedRequiredCheckIsCaught: the list and the pins are one
// set, so neither can lose or gain a name alone.
func TestADroppedOrUnpinnedRequiredCheckIsCaught(t *testing.T) {
	checks, jobs := requiredChecks(t), repositoryJobs(t)
	for i, check := range checks {
		t.Run(check, func(t *testing.T) {
			dropped := slices.Delete(slices.Clone(checks), i, i+1)
			wantOneProblem(t, requiredPinProblems(requiredPins, dropped, jobs), fmt.Sprintf("%q is not a required check", check))

			unpinned := map[string][]pinnedStep{}
			for name, pins := range requiredPins {
				if name != check {
					unpinned[name] = pins
				}
			}
			wantOneProblem(t, requiredPinProblems(unpinned, checks, jobs), fmt.Sprintf("the required check %q has no pinned step", check))
		})
	}
	t.Run("a name no job reports", func(t *testing.T) {
		more := append(slices.Clone(checks), "Planted")
		wantOneProblem(t, requiredPinProblems(requiredPins, more, jobs), `the required check "Planted" has no pinned step`)
		wantOneProblem(t, requiredCheckProblems(more, jobs), `0 jobs report the required check "Planted"`)
	})
}

func wantOneProblem(t *testing.T, got []string, want string) {
	t.Helper()
	if len(got) != 1 || !strings.Contains(got[0], want) {
		t.Errorf("%q, want one problem holding %q", got, want)
		return
	}
	t.Logf("caught: %s", got[0])
}

// workflowProblems is what the checks of the required jobs say of workflows.
func workflowProblems(t *testing.T, checks []string, workflows map[string]string) []string {
	t.Helper()
	jobs := jobsIn(t, workflows)
	return slices.Concat(requiredCheckProblems(checks, jobs), requiredPinProblems(requiredPins, checks, jobs), gateCheckProblems(jobs))
}

// plantedChange is one edit of a workflow's text: insert takes the place of
// the drop lines after line after.
type plantedChange struct {
	after, drop int
	insert      string
	want        string
}

func (c plantedChange) apply(text string) string {
	lines := strings.Split(text, "\n")
	return strings.Join(slices.Concat(lines[:c.after], strings.Split(c.insert, "\n"), lines[c.after+c.drop:]), "\n")
}

// lastLine is the last line written under n, blank lines after a block
// included.
func lastLine(n *yamlNode) int {
	last := n.line + len(n.block)
	for _, kid := range n.kids {
		last = max(last, lastLine(kid))
	}
	return last
}

func plantedJobChanges(job *yamlNode) map[string]plantedChange {
	return map[string]plantedChange{
		"a job it waits on":         {job.line, 0, "    needs: planted", "carries needs"},
		"a job condition":           {job.line, 0, "    if: github.event_name == 'push'", "runs only if github.event_name == 'push'"},
		"a job failure that passes": {job.line, 0, "    continue-on-error: true", "carries continue-on-error"},
		"a matrix with no leg":      {job.line, 0, "    strategy:\n      matrix:\n        leg: []", "carries strategy"},
	}
}

func plantedStepChanges(pin pinnedStep, step *yamlNode) map[string]plantedChange {
	end := lastLine(step)
	changes := map[string]plantedChange{
		"a step condition":           {end, 0, "        if: false", "carries if"},
		"a step failure that passes": {end, 0, "        continue-on-error: true", "carries continue-on-error"},
		"an extra env":               {end, 0, "        env:\n          PLANTED: x", "carries env"},
	}
	if envs := step.children("env"); len(envs) == 1 {
		changes["an extra env"] = plantedChange{envs[0].line, 0, "          PLANTED: x", `"PLANTED: x"`}
	}
	if pin.uses == "" {
		run := step.children("run")[0]
		changes["the command replaced by true"] = plantedChange{run.line - 1, 1 + len(run.block), "        run: true", "has 0 steps that run"}
		return changes
	}
	changes["another action"] = plantedChange{step.children("uses")[0].line - 1, 1, "        uses: planted/action@0123", "has 0 steps that use"}
	changes["an extra with"] = plantedChange{end, 0, "        with:\n          planted: x", "carries with"}
	if withs := step.children("with"); len(withs) == 1 {
		changes["an extra with"] = plantedChange{withs[0].line, 0, "          planted: x", `"planted: x"`}
	}
	return changes
}

// movedToAMatrix is text with step taken out of its job and put in one of its
// own whose matrix leaves out its only leg.
func movedToAMatrix(text string, step *yamlNode) string {
	lines := strings.Split(text, "\n")
	first, last := step.line-1, lastLine(step)
	moved := strings.Join(lines[first:last], "\n")
	left := strings.Join(slices.Concat(lines[:first], lines[last:]), "\n")
	return left + "\n  planted:\n    strategy:\n      matrix:\n        leg: [a]\n        exclude:\n          - leg: a\n" +
		"    runs-on: ubuntu-24.04\n    steps:\n" + moved + "\n"
}

// TestAPlantedChangeToARequiredJobIsCaught plants each change in the text of
// every required job and of every step its pins name.
func TestAPlantedChangeToARequiredJobIsCaught(t *testing.T) {
	checks, workflows := requiredChecks(t), repositoryWorkflows(t)
	jobs := jobsIn(t, workflows)
	for check, pins := range requiredPins {
		if len(jobs[check]) != 1 {
			t.Errorf("%d jobs report %q, want 1", len(jobs[check]), check)
			continue
		}
		job := jobs[check][0]
		plant := func(name, text, want string) {
			t.Run(check+"/"+name, func(t *testing.T) {
				planted := maps.Clone(workflows)
				planted[job.file] = text
				wantAProblem(t, workflowProblems(t, checks, planted), want)
			})
		}
		for name, change := range plantedJobChanges(job.node) {
			plant(name, change.apply(workflows[job.file]), change.want)
		}
		for i, pin := range pins {
			steps := stepsOf(job.node)
			found := pin.in(steps)
			if len(found) != 1 {
				t.Errorf("%q has %d steps that %s, want 1", check, len(found), pin)
				continue
			}
			step := steps[found[0]]
			for name, change := range plantedStepChanges(pin, step) {
				plant(fmt.Sprintf("step %d/%s", i+1, name), change.apply(workflows[job.file]), change.want)
			}
			plant(fmt.Sprintf("step %d/moved under a leg that never runs", i+1), movedToAMatrix(workflows[job.file], step), "has 0 steps that")
		}
	}
}

func wantAProblem(t *testing.T, got []string, want string) {
	t.Helper()
	at := slices.IndexFunc(got, func(problem string) bool { return strings.Contains(problem, want) })
	if at < 0 {
		t.Errorf("%q, want a problem holding %q", got, want)
		return
	}
	t.Logf("caught: %s", got[at])
}

func TestAPlantedChangeToAWorkflowOfRequiredJobsIsCaught(t *testing.T) {
	const (
		security = "security.yml"
		jobsKey  = "\njobs:\n"
		cleanRun = "    shell: " + ciShell + "\n"
		gateName = "    name: Quality gate\n"
		otherJob = "\n  planted:\n    name: Quality gate\n    runs-on: ubuntu-24.04\n    steps:\n      - run: "
	)
	checks, workflows := requiredChecks(t), repositoryWorkflows(t)
	plant := func(name, file, text, want string) {
		t.Run(name, func(t *testing.T) {
			planted := maps.Clone(workflows)
			planted[file] = text
			wantAProblem(t, workflowProblems(t, checks, planted), want)
		})
	}
	for _, file := range []string{"ci.yml", security, "pull-request.yml"} {
		text := workflows[file]
		plant(file+"/env", file, replaceOnce(t, text, jobsKey, "\nenv:\n  PATH: /tmp"+jobsKey), "the workflow sets env")
		plant(file+"/quoted env", file, replaceOnce(t, text, jobsKey, "\n\"env\":\n  PATH: /tmp"+jobsKey), `the workflow carries "env"`)
		plant(file+"/default shell", file, replaceOnce(t, text, cleanRun, "    shell: true {0}\n"), "the workflow default run.shell")
		plant(file+"/default directory", file, replaceOnce(t, text, cleanRun, cleanRun+"    working-directory: docs\n"), "the workflow default run.working-directory")
	}
	for name, c := range map[string]struct{ old, replacement, want string }{
		"another language":   {"languages: go\n", "languages: python\n", `"languages: python"`},
		"another build mode": {"build-mode: autobuild\n", "build-mode: none\n", `"build-mode: none"`},
		"a with less":        {"          build-mode: autobuild\n", "", "has with"},
		"another pinned env": {`GOWORK: "off"`, "GOWORK: auto", `"GOWORK: auto"`},
		"an env less":        {"        env:\n          GOWORK: \"off\"\n", "", "has env []"},
		"an env expression":  {"        env:\n          GOWORK: \"off\"\n", "        env: ${{ fromJSON('{}') }}\n", "has env [\"${{ fromJSON('{}') }}\"]"},
	} {
		plant(name, security, replaceOnce(t, workflows[security], c.old, c.replacement), c.want)
	}
	const depth = "          fetch-depth: 0\n"
	for check, file := range map[string]string{
		"Wire contract compatibility": "ci.yml",
		"Secret scan":                 security,
		"Sign-off":                    "pull-request.yml",
	} {
		want := fmt.Sprintf(`the job of %q: the step that must use exactly "actions/checkout" has with ["persist-credentials: false"]`, check)
		plant("fetch-depth dropped from "+check, file, replaceOnce(t, workflows[file], depth, ""), want)
	}
	plant("a shallow history for Sign-off", "pull-request.yml", replaceOnce(t, workflows["pull-request.yml"], depth, "          fetch-depth: 2\n"), `"fetch-depth: 2"`)
	renamed := replaceOnce(t, workflows["ci.yml"], gateName, "    name: Planted\n")
	plant("the gate's name on an empty job", "ci.yml", renamed+otherJob+"true\n", "has 0 steps that run")
	plant("the gate's name on another job", "ci.yml", renamed+otherJob+ciGateCommand+"\n", "the job planted reports")
}

func TestPinnedStepsOutOfOrderAreCaught(t *testing.T) {
	const first, second = "      - uses: planted/start@0123\n", "      - uses: planted/finish@0123\n"
	pins := map[string][]pinnedStep{"Gate": {{uses: "planted/start"}, {uses: "planted/finish"}}}
	planted := func(steps string) []string {
		doc := strings.Replace(plantedWorkflow, "      - run: make check\n", steps, 1)
		return requiredPinProblems(pins, []string{"Gate"}, plantedJobs(t, doc))
	}
	if got := planted(first + second); len(got) != 0 {
		t.Errorf("the steps as pinned: %q, want none", got)
	}
	wantOneProblem(t, planted(second+first), "before the one pinned ahead of it")
	wantOneProblem(t, planted(first+first+second), `has 2 steps that use exactly "planted/start"`)
	wantOneProblem(t, planted(first+strings.ReplaceAll(second, "finish", "finish/other")), `has 0 steps that use exactly "planted/finish"`)
}
