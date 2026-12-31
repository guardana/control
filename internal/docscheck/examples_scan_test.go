package docscheck

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	examplesWorkflowPath = ".github/workflows/examples.yml"
	examplesScanCommand  = "scripts/scan-repo-files.sh --advisories examples"
	// examplesScanRule is the Makefile's whole rule for people: a releaser
	// reads its result, so it runs what the two jobs run.
	examplesScanRule = "\nsecurity-examples:\n\t$(CD) " + examplesScanCommand + "\n\n"
)

// examplesPaths are the changes that start the examples workflow: a lockfile,
// the workflow, the scan and the pin of its scanner.
var examplesPaths = []string{
	"examples/**", examplesWorkflowPath,
	"scripts/scan-repo-files.sh", "scripts/lib/repo-files.sh", "scripts/tool-versions.env",
}

// examplesScanProblems names every way the workflow's one job of that id stops
// reading the lockfiles under examples/, which make security leaves out: no
// such job, a job that can be skipped or masked, one that does not run exactly
// the scan over its own checkout, or a workflow that hands its steps an
// environment, another shell or directory, or a token that may write.
func examplesScanProblems(file, text, id string) []string {
	root, err := parseBlockYAML(strings.Split(text, "\n"))
	if err != nil {
		return []string{err.Error()}
	}
	problems := append(requiredWorkflowProblems(file, root),
		permissionProblems("the workflow", root, map[string]string{"contents": "read"})...)
	var jobs []*yamlNode
	for _, all := range root.children("jobs") {
		jobs = append(jobs, all.children(id)...)
	}
	if len(jobs) != 1 {
		return append(problems, fmt.Sprintf("found %d %s job(s), want 1", len(jobs), id))
	}
	where := "the job " + id
	problems = append(problems, keyProblems(jobs[0], []string{"name", "runs-on", "timeout-minutes", "steps"}, where)...)
	problems = append(problems, stepProblems(where, jobs[0])...)
	return append(problems, pinnedStepProblems(where, jobs[0], []pinnedStep{checkoutTree, {run: examplesScanCommand}})...)
}

// examplesTriggerProblems refuses a workflow that does not run on every pull
// request that changes one of examplesPaths: its one pull_request trigger
// carries those paths and no other filter.
func examplesTriggerProblems(text string) []string {
	root, err := parseBlockYAML(strings.Split(text, "\n"))
	if err != nil {
		return []string{err.Error()}
	}
	var triggers []*yamlNode
	for _, on := range root.children("on") {
		triggers = append(triggers, on.children("pull_request")...)
	}
	if len(triggers) != 1 {
		return []string{fmt.Sprintf("found %d pull_request trigger(s), want 1", len(triggers))}
	}
	problems := keyProblems(triggers[0], []string{"paths"}, "the pull_request trigger")
	var paths []string
	for _, list := range triggers[0].children("paths") {
		paths = append(paths, sequence(list)...)
	}
	if !slices.Equal(paths, examplesPaths) {
		problems = append(problems, fmt.Sprintf("the pull_request trigger's paths are %q, want %q", paths, examplesPaths))
	}
	return problems
}

func examplesRuleProblems(makefile string) []string {
	if strings.Count(makefile, "\nsecurity-examples:") != 1 || !strings.Contains(makefile, examplesScanRule) {
		return []string{fmt.Sprintf("the rule of security-examples is not exactly %q", examplesScanRule)}
	}
	return nil
}

func textOf(t *testing.T, path string) string {
	t.Helper()
	return strings.Join(readLines(t, repoFS(t), path), "\n")
}

// TestTheExamplesAreScannedOutsideTheGate holds the two jobs that read the
// lockfiles the gate leaves out (ADR-0115), and that each check can fail.
func TestTheExamplesAreScannedOutsideTheGate(t *testing.T) {
	const (
		step     = "        run: " + examplesScanCommand
		shell    = "    shell: " + ciShell + "\n"
		readOnly = "\npermissions:\n  contents: read\n"
	)
	for path, id := range map[string]string{nightlyWorkflowPath: "examples", examplesWorkflowPath: "advisories"} {
		text := textOf(t, path)
		for _, problem := range examplesScanProblems(path, text, id) {
			t.Errorf("%s: %s", path, problem)
		}
		job := "\n  " + id + ":\n"
		for name, c := range map[string]struct{ old, replacement, want string }{
			"no job":                 {job, "\n  planted:\n", "found 0 " + id + " job(s)"},
			"a job condition":        {job, job + "    if: false\n", "carries if"},
			"a masked job":           {job, job + "    continue-on-error: true\n", "carries continue-on-error"},
			"another command":        {step, "        run: make security", "has 0 steps that run"},
			"the scan through make":  {step, "        run: make security-examples", "has 0 steps that run"},
			"the product scope":      {step, "        run: scripts/scan-repo-files.sh --advisories product", "has 0 steps that run"},
			"a masked command":       {step, step + " || true", "has 0 steps that run"},
			"a step's own answer":    {step, step + "\n        continue-on-error: true", "carries continue-on-error"},
			"a workflow env":         {"\njobs:\n", "\nenv:\n  PATH: /tmp\njobs:\n", "the workflow sets env"},
			"a default directory":    {shell, shell + "    working-directory: docs\n", "the workflow default run.working-directory"},
			"another default shell":  {shell, "    shell: true {0}\n", "the workflow default run.shell"},
			"every permission":       {readOnly, "\npermissions: write-all\n", "no one block mapping of permissions"},
			"one permission more":    {readOnly, readOnly + "  issues: write\n", "has the permission issues: write"},
			"no permissions written": {readOnly, "\n", "no one block mapping of permissions"},
		} {
			t.Run(path+"/"+name, func(t *testing.T) {
				wantAProblem(t, examplesScanProblems(path, replaceOnce(t, text, c.old, c.replacement), id), c.want)
			})
		}
	}
}

func TestAChangeToTheExamplesOrTheirScanStartsIt(t *testing.T) {
	text := textOf(t, examplesWorkflowPath)
	for _, problem := range examplesTriggerProblems(text) {
		t.Errorf("%s: %s", examplesWorkflowPath, problem)
	}
	const trigger = "\n  pull_request:\n"
	cases := map[string]struct{ old, replacement, want string }{
		"no trigger":      {trigger, "\n  workflow_call:\n", "found 0 pull_request trigger(s)"},
		"a closed one":    {trigger, trigger + "    types: [closed]\n", "carries types"},
		"another branch":  {trigger, trigger + "    branches: [nowhere]\n", "carries branches"},
		"ignored paths":   {trigger, trigger + "    paths-ignore: [examples/**]\n", "carries paths-ignore"},
		"an excluded one": {"      - examples/**\n", "      - examples/**\n      - \"!examples/**\"\n", "trigger's paths are"},
	}
	for _, path := range examplesPaths {
		cases["without "+path] = struct{ old, replacement, want string }{"      - " + path + "\n", "", "trigger's paths are"}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			wantAProblem(t, examplesTriggerProblems(replaceOnce(t, text, c.old, c.replacement)), c.want)
		})
	}
}

// TestTheExamplesTargetRunsTheScan: the scan a releaser runs is the jobs' own.
func TestTheExamplesTargetRunsTheScan(t *testing.T) {
	text := textOf(t, "Makefile")
	for _, problem := range examplesRuleProblems(text) {
		t.Error(problem)
	}
	const recipe = "\t$(CD) " + examplesScanCommand + "\n"
	for name, replacement := range map[string]string{
		"nothing run":       "\t@true\n",
		"the product scope": "\t$(CD) scripts/scan-repo-files.sh --advisories product\n",
		"an ignored status": "\t-$(CD) " + examplesScanCommand + "\n",
		"a second line":     recipe + "\t@true\n",
	} {
		t.Run(name, func(t *testing.T) {
			wantAProblem(t, examplesRuleProblems(replaceOnce(t, text, recipe, replacement)), "the rule of security-examples")
		})
	}
	wantAProblem(t, examplesRuleProblems(text+"\nsecurity-examples:\n\t@true\n"), "the rule of security-examples")
}
