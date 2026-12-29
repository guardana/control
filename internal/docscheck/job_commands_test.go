package docscheck

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// pinnedStep is a step a required job must hold: its script as runText reads
// it, or its action without the commit it is pinned to, and every line its env
// and its with hold, as the workflow writes them.
type pinnedStep struct {
	run  string
	uses string
	env  []string
	with []string
}

func (p pinnedStep) String() string {
	if p.uses != "" {
		return fmt.Sprintf("use exactly %q", p.uses)
	}
	if lines := strings.Split(p.run, "\n"); len(lines) > 1 {
		return fmt.Sprintf("run exactly the pinned script of %d lines from %q", len(lines)-1, lines[1])
	}
	return fmt.Sprintf("run exactly %q", p.run)
}

// in returns the place of each of the steps that do the pinned work, whatever
// else they carry.
func (p pinnedStep) in(steps []*yamlNode) []int {
	if p.uses == "" {
		return stepsRunning(steps, p.run)
	}
	var found []int
	for i, step := range steps {
		if slices.ContainsFunc(step.children("uses"), func(uses *yamlNode) bool {
			action, _, _ := strings.Cut(uses.value, "@")
			return action == p.uses
		}) {
			found = append(found, i)
		}
	}
	return found
}

// problems refuses a key of step the pin does not name, and an env or a with
// that is not the pinned one.
func (p pinnedStep) problems(step *yamlNode, where string) []string {
	allowed := slices.Clone(ciStepKeys)
	if p.uses != "" {
		allowed = []string{"name", "uses"}
	}
	var problems []string
	for _, mapping := range []struct {
		key  string
		want []string
	}{{"env", p.env}, {"with", p.with}} {
		if len(mapping.want) == 0 {
			continue
		}
		allowed = append(allowed, mapping.key)
		if got := mappingLines(step, mapping.key); !slices.Equal(got, slices.Sorted(slices.Values(mapping.want))) {
			problems = append(problems, fmt.Sprintf("%s has %s %q, want exactly %q", where, mapping.key, got, mapping.want))
		}
	}
	return append(keyProblems(step, allowed, where), problems...)
}

// mappingLines is what step holds under key, sorted: each entry as the
// workflow writes it, and a value beside the key itself, which only a flow
// mapping, an expression or an alias has.
func mappingLines(step *yamlNode, key string) []string {
	var lines []string
	for _, mapping := range step.children(key) {
		if mapping.value != "" {
			lines = append(lines, mapping.value)
		}
		for _, entry := range mapping.kids {
			lines = append(lines, strings.TrimSuffix(entry.text(), "\n"))
		}
	}
	slices.Sort(lines)
	return lines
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
	return pinnedStepProblems(where, job, []pinnedStep{{run: command}})
}

// pinnedStepProblems refuses a job that does not hold each pinned step once,
// as pinned and in the pins' order.
func pinnedStepProblems(where string, job *yamlNode, pins []pinnedStep) []string {
	var problems []string
	steps := stepsOf(job)
	last := -1
	for _, pin := range pins {
		found := pin.in(steps)
		if len(found) != 1 {
			problems = append(problems, fmt.Sprintf("%s has %d steps that %s, want 1", where, len(found), pin))
			continue
		}
		if found[0] < last {
			problems = append(problems, fmt.Sprintf("%s has the step that must %s before the one pinned ahead of it", where, pin))
		}
		last = found[0]
		problems = append(problems, pin.problems(steps[found[0]], fmt.Sprintf("%s: the step that must %s", where, pin))...)
	}
	return problems
}

// requiredPinProblems holds the pinned checks and the required ones to be the
// same set, and the one job that reports each to its pinned steps.
func requiredPinProblems(pins map[string][]pinnedStep, checks []string, jobs map[string][]workflowJob) []string {
	var problems []string
	for _, check := range checks {
		if len(pins[check]) == 0 {
			problems = append(problems, fmt.Sprintf("the required check %q has no pinned step", check))
		}
	}
	for _, check := range slices.Sorted(maps.Keys(pins)) {
		if !slices.Contains(checks, check) {
			problems = append(problems, fmt.Sprintf("%q is not a required check", check))
		}
		if len(jobs[check]) != 1 {
			problems = append(problems, fmt.Sprintf("%d jobs report %q, want 1", len(jobs[check]), check))
			continue
		}
		job := jobs[check][0]
		problems = append(problems, pinnedStepProblems(fmt.Sprintf("%s: the job of %q", job.file, check), job.node, pins[check])...)
	}
	return problems
}

// TestTheRequiredJobsRunTheirCommands: a required check says nothing unless
// its job runs what the check is named for and takes its exit status.
func TestTheRequiredJobsRunTheirCommands(t *testing.T) {
	for _, p := range requiredPinProblems(requiredPins, requiredChecks(t), repositoryJobs(t)) {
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
	pinned := func(command string) map[string][]pinnedStep {
		return map[string][]pinnedStep{"Gate": {{run: command}}}
	}
	for step, command := range commands {
		if got := requiredPinProblems(pinned(command), []string{"Gate"}, planted(step)); len(got) != 0 {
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
		got := requiredPinProblems(pinned(commands[c.pinned]), []string{"Gate"}, planted(c.step))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
	pin := pinned("make check")
	if got := requiredPinProblems(pin, nil, planted(plain)); len(got) != 1 || !strings.Contains(got[0], "is not a required check") {
		t.Errorf("a check no longer required: %q, want one problem", got)
	}
	if got := requiredPinProblems(pin, []string{"Gate"}, nil); len(got) != 1 || !strings.Contains(got[0], "0 jobs report") {
		t.Errorf("no job of the name: %q, want one problem", got)
	}
}
