package docscheck

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// requiredJobCommands is the script of the step that does a required job's
// work, by the check the job reports, as runText reads it from the workflow.
// The quality job's own command is ciGateCommand.
var requiredJobCommands = map[string]string{
	"External MCP client": "env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS make -f Makefile check-mcp-client GO=go",
	"Two accounts": `|
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin twoacct-other
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin twoacct-third
GUARDANA_TEST_OTHER_UID="$(id -u twoacct-other)"
GUARDANA_TEST_THIRD_UID="$(id -u twoacct-third)"
export GUARDANA_TEST_OTHER_UID GUARDANA_TEST_THIRD_UID
scripts/two-accounts.sh`,
	"Offline archive": `>-
env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS
make -f Makefile check-offline-archive check-offline-archive-probe GO=go`,
}

// runText is a run key's script as the workflow writes it: a plain scalar, or
// a block's indicator and then its lines without their indentation and the
// blank lines after them.
func runText(run *yamlNode) string {
	if len(run.block) == 0 {
		return run.value
	}
	indent := strings.Repeat(" ", indentOf(run.block[0]))
	lines := []string{run.value}
	for _, line := range run.block {
		lines = append(lines, strings.TrimPrefix(line, indent))
	}
	return strings.TrimRight(strings.Join(lines, "\n"), " \n")
}

// stepsRunning returns the place of each of the steps that run exactly command.
func stepsRunning(steps []*yamlNode, command string) []int {
	var found []int
	for i, step := range steps {
		if slices.ContainsFunc(step.children("run"), func(run *yamlNode) bool { return runText(run) == command }) {
			found = append(found, i)
		}
	}
	return found
}

func stepsOf(job *yamlNode) []*yamlNode {
	var steps []*yamlNode
	for _, list := range job.children("steps") {
		steps = append(steps, list.kids...)
	}
	return steps
}

// commandProblems refuses a job that does not run command in exactly one step
// of its own, a step that carries a name beside it and nothing else.
func commandProblems(where string, job *yamlNode, command string) []string {
	steps := stepsOf(job)
	found := stepsRunning(steps, command)
	if len(found) != 1 {
		return []string{fmt.Sprintf("%s has %d steps that run exactly %q, want 1", where, len(found), command)}
	}
	return keyProblems(steps[found[0]], ciStepKeys, fmt.Sprintf("%s: the step that runs %q", where, command))
}

// requiredCommandProblems holds each check commands names to the list of
// required checks, and the one job that reports it to its command.
func requiredCommandProblems(commands map[string]string, checks []string, jobs map[string][]workflowJob) []string {
	var problems []string
	for _, check := range slices.Sorted(maps.Keys(commands)) {
		if !slices.Contains(checks, check) {
			problems = append(problems, fmt.Sprintf("%q is not a required check", check))
		}
		if len(jobs[check]) != 1 {
			problems = append(problems, fmt.Sprintf("%d jobs report %q, want 1", len(jobs[check]), check))
			continue
		}
		job := jobs[check][0]
		problems = append(problems, commandProblems(fmt.Sprintf("%s: the job of %q", job.file, check), job.node, commands[check])...)
	}
	return problems
}

// TestTheRequiredJobsRunTheirCommands: a required check says nothing unless
// its job runs what the check is named for and takes its exit status.
func TestTheRequiredJobsRunTheirCommands(t *testing.T) {
	for _, p := range requiredCommandProblems(requiredJobCommands, requiredChecks(t), repositoryJobs(t)) {
		t.Error(p)
	}
}

func TestAJobThatDropsItsCommandIsCaught(t *testing.T) {
	const (
		plain = "      - run: make check\n"
		block = "      - name: Check\n        run: |\n          prepare\n            deeper\n          check\n\n"
		tail  = "  other:\n    steps:\n      - run: make check\n"
	)
	planted := func(step string) map[string][]workflowJob {
		return plantedJobs(t, strings.Replace(plantedWorkflow, plain, step, 1)+tail)
	}
	commands := map[string]string{plain: "make check", block: "|\nprepare\n  deeper\ncheck"}
	for step, command := range commands {
		if got := requiredCommandProblems(map[string]string{"Gate": command}, []string{"Gate"}, planted(step)); len(got) != 0 {
			t.Errorf("the command as pinned: %q, want none", got)
		}
	}
	for name, c := range map[string]struct{ pinned, step, want string }{
		"a dropped status":            {plain, "      - run: make check || true\n", "has 0 steps"},
		"another target":              {plain, "      - run: make checks\n", "has 0 steps"},
		"no step":                     {plain, "      - run: make other\n", "has 0 steps"},
		"the step twice":              {plain, plain + plain, "has 2 steps"},
		"an environment":              {plain, plain + "        env:\n          PATH: /tmp\n", "carries env"},
		"an ignored failure":          {plain, plain + "        continue-on-error: true\n", "carries continue-on-error"},
		"a second run":                {plain, plain + "        run: make other\n", "carries run twice"},
		"a dropped status in a block": {block, strings.Replace(block, "          check\n", "          check || true\n", 1), "has 0 steps"},
		"a line after the command":    {block, strings.Replace(block, "\n\n", "\n          true\n\n", 1), "has 0 steps"},
		"a line less":                 {block, strings.Replace(block, "          prepare\n", "", 1), "has 0 steps"},
		"another kind of block":       {block, strings.Replace(block, "|", ">", 1), "has 0 steps"},
	} {
		got := requiredCommandProblems(map[string]string{"Gate": commands[c.pinned]}, []string{"Gate"}, planted(c.step))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
	pin := map[string]string{"Gate": "make check"}
	if got := requiredCommandProblems(pin, nil, planted(plain)); len(got) != 1 || !strings.Contains(got[0], "is not a required check") {
		t.Errorf("a check no longer required: %q, want one problem", got)
	}
	if got := requiredCommandProblems(pin, []string{"Gate"}, nil); len(got) != 1 || !strings.Contains(got[0], "0 jobs report") {
		t.Errorf("no job of the name: %q, want one problem", got)
	}
}
