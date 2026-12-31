package docscheck

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const (
	examplesWorkflowPath = ".github/workflows/examples.yml"
	examplesScanCommand  = "/usr/bin/env -u MAKEFLAGS -u GNUMAKEFLAGS -u MFLAGS -u MAKEFILES make -f Makefile security-examples"
)

// examplesScanProblems names every way the workflow's one job of that id stops
// reading the lockfiles under examples/, which make security leaves out: no
// such job, a job that can be skipped or masked, or one that does not run
// exactly the scan over its own checkout.
func examplesScanProblems(text, id string) []string {
	root, err := parseBlockYAML(strings.Split(text, "\n"))
	if err != nil {
		return []string{err.Error()}
	}
	var jobs []*yamlNode
	for _, all := range root.children("jobs") {
		jobs = append(jobs, all.children(id)...)
	}
	if len(jobs) != 1 {
		return []string{fmt.Sprintf("found %d %s job(s), want 1", len(jobs), id)}
	}
	where := "the job " + id
	problems := keyProblems(jobs[0], []string{"name", "runs-on", "timeout-minutes", "steps"}, where)
	return append(problems, pinnedStepProblems(where, jobs[0], []pinnedStep{checkoutTree, {run: examplesScanCommand}})...)
}

// examplesTriggerProblems refuses a workflow that no longer runs on a pull
// request that changes a file under examples/.
func examplesTriggerProblems(text string) []string {
	root, err := parseBlockYAML(strings.Split(text, "\n"))
	if err != nil {
		return []string{err.Error()}
	}
	for _, on := range root.children("on") {
		for _, trigger := range on.children("pull_request") {
			for _, paths := range trigger.children("paths") {
				if slices.Equal(sequence(paths), []string{"examples/**", examplesWorkflowPath, "scripts/scan-repo-files.sh", "scripts/lib/repo-files.sh"}) {
					return nil
				}
			}
		}
	}
	return []string{"no pull_request trigger runs on examples/**, this workflow and the scan's scripts"}
}

// TestTheExamplesAreScannedOutsideTheGate holds the two places that read the
// lockfiles the gate leaves out (ADR-0115), and that each check can fail.
func TestTheExamplesAreScannedOutsideTheGate(t *testing.T) {
	const step = "        run: " + examplesScanCommand
	for path, id := range map[string]string{nightlyWorkflowPath: "examples", examplesWorkflowPath: "advisories"} {
		text := strings.Join(readLines(t, repoFS(t), path), "\n")
		for _, problem := range examplesScanProblems(text, id) {
			t.Errorf("%s: %s", path, problem)
		}
		job := "\n  " + id + ":\n"
		for name, c := range map[string]struct{ old, replacement, want string }{
			"no job":              {job, "\n  planted:\n", "found 0 " + id + " job(s)"},
			"a job condition":     {job, job + "    if: false\n", "carries if"},
			"a masked job":        {job, job + "    continue-on-error: true\n", "carries continue-on-error"},
			"another target":      {step, "        run: make security", "has 0 steps that run"},
			"a step's own answer": {step, step + "\n        continue-on-error: true", "carries continue-on-error"},
		} {
			t.Run(path+"/"+name, func(t *testing.T) {
				wantAProblem(t, examplesScanProblems(replaceOnce(t, text, c.old, c.replacement), id), c.want)
			})
		}
	}

	text := strings.Join(readLines(t, repoFS(t), examplesWorkflowPath), "\n")
	for _, problem := range examplesTriggerProblems(text) {
		t.Errorf("%s: %s", examplesWorkflowPath, problem)
	}
	wantAProblem(t, examplesTriggerProblems(replaceOnce(t, text, "      - examples/**\n", "")), "no pull_request trigger")
}
