package docscheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fakeNightlyGh logs every call and answers the calls the report makes: the
// run's jobs from one file per page, filtered as gh filters each page, or a
// refusal once FAKE_FAIL_PAGE is reached, the open issues from issues.json,
// and a write whose issue, title, label and body it keeps. Anything else is
// refused.
const fakeNightlyGh = `#!/usr/bin/env bash
set -euo pipefail
printf '%s %s\n' "${1:-}" "${2:-}" >>"${FAKE_DIR}/calls"
case "${1:-} ${2:-}" in
  "api --paginate")
    [[ $# -eq 5 && "$3" == "repos/owner/name/actions/runs/42/jobs?per_page=100" && "$4" == --jq ]] ||
      { echo "fake gh: unexpected arguments: $*" >&2; exit 64; }
    n=1
    while [[ -f "${FAKE_DIR}/jobs.${n}" ]]; do
      if [[ "${FAKE_FAIL_PAGE:-0}" == "${n}" ]]; then
        echo "gh: Resource not accessible by integration (HTTP 403)" >&2
        exit 1
      fi
      jq -r "$5" "${FAKE_DIR}/jobs.${n}"
      n=$((n + 1))
    done ;;
  "issue list")
    [[ $# -eq 10 && "$3 $4 $5 $7 $8 $9" == "--state open --search --json number,title --jq" ]] ||
      { echo "fake gh: unexpected arguments: $*" >&2; exit 64; }
    [[ -f "${FAKE_DIR}/issues.json" ]] || { echo "gh: HTTP 502" >&2; exit 1; }
    jq -r "${10}" "${FAKE_DIR}/issues.json" ;;
  "issue comment")
    [[ $# -eq 5 && "$4" == --body ]] || { echo "fake gh: unexpected arguments: $*" >&2; exit 64; }
    printf '%s' "$3" >"${FAKE_DIR}/commented"
    printf '%s' "$5" >"${FAKE_DIR}/body" ;;
  "issue create")
    [[ $# -eq 8 && "$3|$4|$5|$6|$7" == "--title|The nightly run is red|--label|kind:bug|--body" ]] ||
      { echo "fake gh: unexpected arguments: $*" >&2; exit 64; }
    printf '%s' "$8" >"${FAKE_DIR}/body" ;;
  *) echo "fake gh: unexpected call: $*" >&2; exit 64 ;;
esac
`

const (
	nightlyReportJob = "Report a red night"
	nightlySHA       = "1111111111111111111111111111111111111111"
	nightlyRunURL    = "https://example.test/owner/name/actions/runs/42"
	noOpenIssue      = `[{"number":7,"title":"The nightly run is red on another branch"}]`
	openIssue        = `[{"number":7,"title":"The nightly run is red on another branch"},{"number":31,"title":"The nightly run is red"}]`
)

func nightlyJob(name, status, conclusion string) string {
	c := "null"
	if conclusion != "" {
		c = strconv.Quote(conclusion)
	}
	return `{"name":` + strconv.Quote(name) + `,"status":"` + status + `","conclusion":` + c + `}`
}

// nightlyMacJob is a completed macOS leg in the shape of GitHub's answer, with
// members, raw JSON, in the place of its runner and its steps.
func nightlyMacJob(conclusion, members string) string {
	return `{"name":"Race tests under load (macos-15)","status":"completed","conclusion":` + strconv.Quote(conclusion) + members + `}`
}

func nightlyPage(total int, jobs ...string) string {
	return `{"total_count":` + strconv.Itoa(total) + `,"jobs":[` + strings.Join(jobs, ",") + `]}`
}

type nightlyRun struct {
	pages    []string
	issues   string // the open issues; empty makes gh fail to list them
	failPage int
	env      []string
}

type nightlyResult struct {
	out, body, commented string
	code                 int
	calls                []string
}

func runNightlyReport(t *testing.T, run nightlyRun) nightlyResult {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{"bash", "jq"} {
		if err := os.Symlink(settingsTool(t, tool), filepath.Join(bin, tool)); err != nil {
			t.Fatal(err)
		}
	}
	writeExecutable(t, filepath.Join(bin, "gh"), fakeNightlyGh)
	files := map[string]string{}
	for i, page := range run.pages {
		files["jobs."+strconv.Itoa(i+1)] = page
	}
	if run.issues != "" {
		files["issues.json"] = run.issues
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("/bin/bash", filepath.Join(repoRoot(t), "scripts", "nightly-report.sh")) //nolint:gosec // G204: this repository's own script
	cmd.Env = slices.Concat([]string{
		"PATH=" + bin, "HOME=" + dir, "TMPDIR=" + dir, "FAKE_DIR=" + dir, "FAKE_FAIL_PAGE=" + strconv.Itoa(run.failPage),
		"GH_REPO=owner/name", "RUN_ID=42", "RUN_URL=" + nightlyRunURL, "HEAD_SHA=" + nightlySHA, "REPORT_JOB=" + nightlyReportJob,
	}, run.env)
	out, err := fileOutput(t, cmd, true)
	return nightlyResult{
		out: out, code: exitCode(t, err), calls: fakeCalls(t, filepath.Join(dir, "calls")),
		body:      strings.Join(fakeCalls(t, filepath.Join(dir, "body")), "\n"),
		commented: strings.Join(fakeCalls(t, filepath.Join(dir, "commented")), "\n"),
	}
}

var (
	nightlySelf  = nightlyJob(nightlyReportJob, "in_progress", "")
	nightlyLinux = nightlyJob("Race tests under load (ubuntu-24.04)", "completed", "success")
	nightlyMac   = nightlyJob("Race tests under load (macos-15)", "completed", "success")
	nightlyFuzz  = nightlyJob("Fuzz every target", "completed", "success")
)

const (
	readsJobs = "api --paginate"
	listsOpen = "issue list"
	comments  = "issue comment"
	creates   = "issue create"
)

func TestNightlyReportNamesEachJobThatDidNotSucceed(t *testing.T) {
	macCancelled := nightlyJob("Race tests under load (macos-15)", "completed", "cancelled")
	const macLine = "- Race tests under load (macos-15): cancelled\n"
	for name, c := range map[string]struct {
		run       nightlyRun
		calls     []string
		commented string
		red       string // the body's list of jobs, exactly
	}{
		"every job succeeded": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyMac, nightlyFuzz, nightlySelf)}, issues: openIssue},
			calls: []string{readsJobs},
		},
		"one cancelled": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, macCancelled, nightlyFuzz, nightlySelf)}, issues: noOpenIssue},
			calls: []string{readsJobs, listsOpen, creates}, red: macLine,
		},
		"one failed": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyMac, nightlyJob("Fuzz every target", "completed", "failure"), nightlySelf)}, issues: noOpenIssue},
			calls: []string{readsJobs, listsOpen, creates}, red: "- Fuzz every target: failure\n",
		},
		"one skipped": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyMac, nightlyJob("Fuzz every target", "completed", "skipped"), nightlySelf)}, issues: noOpenIssue},
			calls: []string{readsJobs, listsOpen, creates}, red: "- Fuzz every target: skipped\n",
		},
		"one without a conclusion": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyJob("Race tests under load (macos-15)", "queued", ""), nightlyFuzz, nightlySelf)}, issues: noOpenIssue},
			calls: []string{readsJobs, listsOpen, creates}, red: "- Race tests under load (macos-15): no conclusion (status queued)\n",
		},
		"the red job on the second page": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlySelf), nightlyPage(4, nightlyFuzz, macCancelled)}, issues: noOpenIssue},
			calls: []string{readsJobs, listsOpen, creates}, red: macLine,
		},
		"two red jobs and the issue already open": {
			run:   nightlyRun{pages: []string{nightlyPage(4, nightlyJob("Race tests under load (ubuntu-24.04)", "completed", "timed_out"), macCancelled, nightlyFuzz, nightlySelf)}, issues: openIssue},
			calls: []string{readsJobs, listsOpen, comments}, commented: "31",
			red: "- Race tests under load (ubuntu-24.04): timed_out\n" + macLine,
		},
	} {
		t.Run(name, func(t *testing.T) {
			got := runNightlyReport(t, c.run)
			if got.code != 0 || !slices.Equal(got.calls, c.calls) || got.commented != c.commented {
				t.Fatalf("exit %d, gh calls %q, commented on %q; want 0, %q, %q\n%s", got.code, got.calls, got.commented, c.calls, c.commented, got.out)
			}
			if c.red == "" {
				if got.body != "" {
					t.Errorf("a green night wrote %q", got.body)
				}
				return
			}
			want := "On " + nightlySHA + " these jobs of the nightly run did not succeed: " + nightlyRunURL + "\n\n" + c.red + "\nA failure here"
			if !strings.HasPrefix(got.body, want) {
				t.Errorf("the issue's text is\n%s\nwant it to start with\n%s", got.body, want)
			}
		})
	}
}

// TestNightlyReportTellsAJobWithoutARunnerFromACancelledOne: a cancelled job
// is told apart only by members GitHub answered, no other conclusion is
// reworded, and the closing sentence calls neither night a measured one.
func TestNightlyReportTellsAJobWithoutARunnerFromACancelledOne(t *testing.T) {
	const oneStep = `[{"name":"Set up job","status":"completed","conclusion":"success","number":1}]`
	for name, c := range map[string]struct {
		conclusion, members, want string
	}{
		"no runner and no steps":            {"cancelled", `,"steps":[],"labels":["macos-15"],"runner_id":0,"runner_name":"","runner_group_id":0,"runner_group_name":""`, "never got a runner: not measured"},
		"no runner named but a step":        {"cancelled", `,"steps":` + oneStep + `,"runner_id":0,"runner_name":""`, "cancelled after it started"},
		"a runner and a step":               {"cancelled", `,"steps":` + oneStep + `,"runner_id":1000024946,"runner_name":"GitHub Actions 1000024946"`, "cancelled after it started"},
		"a runner and no steps":             {"cancelled", `,"steps":[],"runner_id":1000024946,"runner_name":"GitHub Actions 1000024946"`, "cancelled after it started"},
		"neither member":                    {"cancelled", ``, "cancelled"},
		"no runner id":                      {"cancelled", `,"steps":[]`, "cancelled"},
		"no steps member":                   {"cancelled", `,"runner_id":0`, "cancelled"},
		"null members":                      {"cancelled", `,"steps":null,"runner_id":null`, "cancelled"},
		"members of another type":           {"cancelled", `,"steps":"","runner_id":"0"`, "cancelled"},
		"a failure with no runner or steps": {"failure", `,"steps":[],"runner_id":0`, "failure"},
	} {
		t.Run(name, func(t *testing.T) {
			got := runNightlyReport(t, nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyMacJob(c.conclusion, c.members), nightlyFuzz, nightlySelf)}, issues: noOpenIssue})
			line := "- Race tests under load (macos-15): " + c.want + "\n"
			if got.code != 0 || !slices.Equal(got.calls, []string{readsJobs, listsOpen, creates}) || !strings.HasSuffix(got.out, "reported run 42:\n"+line) {
				t.Errorf("exit %d after %q, want 0, an issue and %q:\n%s", got.code, got.calls, line, got.out)
			}
			want := "On " + nightlySHA + " these jobs of the nightly run did not succeed: " + nightlyRunURL + "\n\n" + line +
				"\nA failure here is reproduced and fixed like any defect; it is not rerun until it passes." +
				" A cancelled job did not finish, and a job that never got a runner tested nothing: neither makes this a measured night."
			if got.body != want {
				t.Errorf("the issue's text is\n%s\nwant\n%s", got.body, want)
			}
		})
	}
}

// TestNightlyReportPrintsAHostileJobOnOneLine: a character that ends a line or
// drives a terminal is shown as a question mark, so no name or conclusion adds
// a job to the list or becomes a success.
func TestNightlyReportPrintsAHostileJobOnOneLine(t *testing.T) {
	for name, c := range map[string]struct{ job, want string }{
		"a newline in the name":         {`{"name":"Race\n- Fuzz every target: success","status":"completed","conclusion":"failure"}`, "Race?- Fuzz every target: success: failure"},
		"a tab and a pipe in the name":  {`{"name":"Race\tsuccess | success","status":"completed","conclusion":"failure"}`, "Race?success | success: failure"},
		"an escape sequence":            {`{"name":"Race\u001b[2K\u009b2K","status":"completed","conclusion":"failure"}`, "Race?[2K?2K: failure"},
		"line and direction characters": {`{"name":"Race\u2028a\u2029b\u0085c\u202ed","status":"completed","conclusion":"failure"}`, "Race?a?b?c?d: failure"},
		"a newline in the conclusion":   {`{"name":"Race","status":"completed","conclusion":"failure\r\n- Fuzz: success"}`, "Race: failure??- Fuzz: success"},
		"a success and a newline":       {`{"name":"Race","status":"completed","conclusion":"success\n"}`, "Race: success?"},
		"a success and a zero byte":     {`{"name":"Race","status":"completed","conclusion":"success\u0000"}`, "Race: success?"},
		"this job's name and a zero":    {`{"name":"Report a red night\u0000","status":"completed","conclusion":"failure"}`, "Report a red night?: failure"},
		"an escape in the status":       {`{"name":"Race","status":"queued\u001b[2K\n","conclusion":null}`, "Race: no conclusion (status queued?[2K?)"},
	} {
		t.Run(name, func(t *testing.T) {
			got := runNightlyReport(t, nightlyRun{pages: []string{nightlyPage(3, c.job, nightlyFuzz, nightlySelf)}, issues: noOpenIssue})
			if got.code != 0 || !strings.HasSuffix(got.out, "reported run 42:\n- "+c.want+"\n") {
				t.Errorf("exit %d, want 0 and the one job %q:\n%q", got.code, c.want, got.out)
			}
			if !strings.Contains(got.body, nightlyRunURL+"\n\n- "+c.want+"\n\nA failure here") {
				t.Errorf("the issue's text is %q, want its one job to be %q", got.body, c.want)
			}
		})
	}
}

// TestNightlyReportFailsOnANightItCannotSee: none of these answers shows
// every job, so the script fails and says why, and writes nothing.
func TestNightlyReportFailsOnANightItCannotSee(t *testing.T) {
	full := nightlyPage(4, nightlyLinux, nightlyMac, nightlyFuzz, nightlySelf)
	for name, c := range map[string]struct {
		run  nightlyRun
		want string
	}{
		"GitHub refuses":                  {nightlyRun{pages: []string{full}, failPage: 1}, "could not read the jobs of run 42"},
		"GitHub refuses the second page":  {nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyMac, nightlyFuzz, nightlySelf), full}, failPage: 2}, "could not read the jobs of run 42"},
		"an answer cut short":             {nightlyRun{pages: []string{`{"total_count":4,"jobs":[`}}, "could not read the jobs of run 42"},
		"an answer that is not JSON":      {nightlyRun{pages: []string{"<html>502 Bad Gateway</html>"}}, "could not read the jobs of run 42"},
		"an answer cut after its jobs":    {nightlyRun{pages: []string{strings.TrimSuffix(full, "]}")}}, "could not read the jobs of run 42"},
		"no jobs array":                   {nightlyRun{pages: []string{`{"message":"Not Found"}`}}, "could not read the jobs of run 42"},
		"no total":                        {nightlyRun{pages: []string{`{"jobs":[` + nightlyFuzz + `,` + nightlySelf + `]}`}}, "could not read the jobs of run 42"},
		"a job without a name":            {nightlyRun{pages: []string{nightlyPage(2, `{"conclusion":"success"}`, nightlySelf)}}, "could not read the jobs of run 42"},
		"nothing at all":                  {nightlyRun{}, "GitHub answered '' where a page or a job"},
		"fewer jobs than GitHub counts":   {nightlyRun{pages: []string{nightlyPage(4, nightlyLinux, nightlyFuzz, nightlySelf)}}, "GitHub counts 4 job(s) of run 42 and answered 3"},
		"two counts":                      {nightlyRun{pages: []string{nightlyPage(3, nightlyLinux, nightlySelf), nightlyPage(4, nightlyFuzz, nightlyMac)}}, "3 job(s) of run 42 on one page and 4 on another"},
		"an answer without this job":      {nightlyRun{pages: []string{nightlyPage(3, nightlyLinux, nightlyMac, nightlyFuzz)}}, "lists 0 job(s) named 'Report a red night'"},
		"another job of this job's name":  {nightlyRun{pages: []string{nightlyPage(3, nightlyFuzz, nightlySelf, nightlyJob(nightlyReportJob, "completed", "failure"))}}, "lists 2 job(s) named 'Report a red night'"},
		"no job but this one":             {nightlyRun{pages: []string{nightlyPage(1, nightlySelf)}}, "lists no job but this one"},
		"a run id that is a path":         {nightlyRun{pages: []string{full}, env: []string{"RUN_ID=42/../43"}}, "RUN_ID must be a run's number"},
		"the name of this job left unset": {nightlyRun{pages: []string{full}, env: []string{"REPORT_JOB="}}, "REPORT_JOB is not set"},
	} {
		t.Run(name, func(t *testing.T) {
			c.run.issues = noOpenIssue
			got := runNightlyReport(t, c.run)
			if got.code != 1 || !strings.Contains(got.out, c.want) || strings.Contains(got.out, "succeeded") {
				t.Errorf("exit %d, want 1 and %q:\n%s", got.code, c.want, got.out)
			}
			for _, call := range got.calls {
				if call != readsJobs {
					t.Errorf("the script went on to %q", call)
				}
			}
		})
	}
}

// TestNightlyReportFailsWhenTheOpenIssuesCannotBeRead: a second issue for the
// same red nights is not opened on a guess, and the run says it is unreported.
func TestNightlyReportFailsWhenTheOpenIssuesCannotBeRead(t *testing.T) {
	got := runNightlyReport(t, nightlyRun{pages: []string{nightlyPage(2, nightlyJob("Fuzz every target", "completed", "failure"), nightlySelf)}})
	if got.code != 1 || !slices.Equal(got.calls, []string{readsJobs, listsOpen}) || !strings.Contains(got.out, "unreported: - Fuzz every target: failure") {
		t.Errorf("exit %d after %q:\n%s", got.code, got.calls, got.out)
	}
}

func onlyChild(t *testing.T, n *yamlNode, key string) *yamlNode {
	t.Helper()
	kids := n.children(key)
	if len(kids) != 1 {
		t.Fatalf("line %d: %d %s key(s), want 1", n.line, len(kids), key)
	}
	return kids[0]
}

// nightlyReport returns the nightly workflow's report job and the ids of its
// other jobs.
func nightlyReport(t *testing.T) (*yamlNode, []string) {
	t.Helper()
	root, err := parseBlockYAML(readLines(t, repoFS(t), nightlyWorkflowPath))
	if err != nil {
		t.Fatal(err)
	}
	jobs := onlyChild(t, root, "jobs")
	var others []string
	for _, job := range jobs.kids {
		if job.key != "report" {
			others = append(others, job.key)
		}
	}
	if len(others) == 0 {
		t.Fatal("the nightly workflow has no job but the report")
	}
	return onlyChild(t, jobs, "report"), others
}

// TestNightlyReportJobWaitsAndMayReport: the report job waits for every other
// job, may read the run's jobs and write issues and no more, and does not
// ignore its own failure.
func TestNightlyReportJobWaitsAndMayReport(t *testing.T) {
	report, others := nightlyReport(t)
	if got := flowList(onlyChild(t, report, "needs").value); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(others))) {
		t.Errorf("the report job waits for %q, and the other jobs are %q", got, others)
	}
	var permissions []string
	for _, p := range onlyChild(t, report, "permissions").kids {
		scope, _, _ := strings.Cut(p.value, " ")
		permissions = append(permissions, p.key+": "+scope)
	}
	if want := []string{"contents: read", "actions: read", "issues: write"}; !slices.Equal(permissions, want) {
		t.Errorf("the report job's permissions are %q, want %q", permissions, want)
	}
	if len(report.children("continue-on-error")) != 0 {
		t.Error("the report job ignores its failure")
	}
}

// TestNightlyReportJobRunsTheScript: the report job's one run step is the
// script, told this run's id and the job's own name, and nothing masks it.
func TestNightlyReportJobRunsTheScript(t *testing.T) {
	report, _ := nightlyReport(t)
	var runs []*yamlNode
	for _, step := range onlyChild(t, report, "steps").kids {
		if len(step.children("run")) != 0 {
			runs = append(runs, step)
		}
	}
	if len(runs) != 1 {
		t.Fatalf("%d run step(s) in the report job, want 1", len(runs))
	}
	if got := onlyChild(t, runs[0], "run").value; got != "scripts/nightly-report.sh" {
		t.Errorf("the report job runs %q", got)
	}
	if len(runs[0].children("if")) != 0 || len(runs[0].children("continue-on-error")) != 0 {
		t.Error("the report step can be skipped or its failure ignored")
	}
	env := onlyChild(t, runs[0], "env")
	if name, given := onlyChild(t, report, "name").value, onlyChild(t, env, "REPORT_JOB").value; name != given {
		t.Errorf("the job is named %q and tells the script %q, so it would not find itself", name, given)
	}
	if got := onlyChild(t, env, "RUN_ID").value; got != "${{ github.run_id }}" {
		t.Errorf("the script reads run %q, not this one", got)
	}
}
