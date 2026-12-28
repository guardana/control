package docscheck

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const releaseOfflineCommand = "scripts/check-offline-archive.sh dist"

// releaseOfflineProblems holds both jobs of the release workflow that build
// archives to running them offline: once, after goreleaser wrote them and
// before anything built with them is attested.
func releaseOfflineProblems(lines []string) []string {
	root, err := parseBlockYAML(lines)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, name := range []string{"snapshot", "release"} {
		var found []*yamlNode
		for _, jobs := range root.children("jobs") {
			found = append(found, jobs.children(name)...)
		}
		if len(found) != 1 {
			problems = append(problems, fmt.Sprintf("%d jobs are named %s, want 1", len(found), name))
			continue
		}
		where := "the " + name + " job"
		if wrong := commandProblems(where, found[0], releaseOfflineCommand); len(wrong) != 0 {
			problems = append(problems, wrong...)
			continue
		}
		steps := stepsOf(found[0])
		at := stepsRunning(steps, releaseOfflineCommand)[0]
		built := slices.IndexFunc(steps, stepWith("run", "goreleaser release "))
		if built < 0 || built > at {
			problems = append(problems, where+" runs the archives offline before goreleaser builds them")
			continue
		}
		if slices.ContainsFunc(steps[built:at], stepWith("uses", "actions/attest-build-provenance@")) {
			problems = append(problems, where+" attests what goreleaser built before it runs the archives offline")
		}
	}
	return problems
}

func stepWith(key, prefix string) func(*yamlNode) bool {
	return func(step *yamlNode) bool {
		return slices.ContainsFunc(step.children(key), func(n *yamlNode) bool { return strings.HasPrefix(n.value, prefix) })
	}
}

func TestTheReleaseRunsItsArchivesOffline(t *testing.T) {
	for _, p := range releaseOfflineProblems(readLines(t, repoFS(t), releaseWorkflowPath)) {
		t.Errorf("%s: %s", releaseWorkflowPath, p)
	}
}

func TestAReleaseThatSkipsTheOfflineRunIsCaught(t *testing.T) {
	const (
		build    = "      - run: goreleaser release --clean\n"
		dryBuild = "      - run: goreleaser release --snapshot\n"
		check    = "      - name: Offline\n        run: scripts/check-offline-archive.sh dist\n"
		attest   = "      - uses: actions/attest-build-provenance@0123 # v1\n"
		dry      = "  snapshot:\n    steps:\n" + dryBuild + check
		release  = "  release:\n    steps:\n" + attest + build + check + attest
		good     = "jobs:\n" + dry + release
	)
	if got := releaseOfflineProblems(strings.Split(good, "\n")); len(got) != 0 {
		t.Fatalf("the matching fixture: %q, want none", got)
	}
	for name, c := range map[string]struct{ old, replacement, want string }{
		"none in the dry run":     {dryBuild + check, dryBuild, "the snapshot job has 0 steps"},
		"none in the release":     {build + check, build, "the release job has 0 steps"},
		"a dropped status":        {build + check, build + strings.Replace(check, " dist", " dist || true", 1), "the release job has 0 steps"},
		"a condition on the step": {build + check, build + check + "        if: false\n", "carries if"},
		"before the build":        {build + check, check + build, "before goreleaser builds them"},
		"after the attestation":   {build + check + attest, build + attest + check, "attests what goreleaser built before"},
		"no release job":          {"  release:\n", "  releases:\n", "0 jobs are named release"},
	} {
		got := releaseOfflineProblems(strings.Split(replaceOnce(t, good, c.old, c.replacement), "\n"))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}

const offlineCheckPath = "scripts/check-offline-archive.sh"

// offlineFailures are the services whose failure the offline check has to
// show, as listed_steps names them.
var offlineFailures = []string{
	"failure: an unreachable https decision point blocks the call with PDP_UNAVAILABLE",
	"failure: an unreachable pdp.proxy blocks the call with PDP_UNAVAILABLE and nothing dials the decision point past it; a working proxy is not tried",
	"failure: an unreachable https collector leaves calls running and its retries counted",
	"failure: an unreachable HTTP upstream refuses the start, and doctor names it",
	"failure: an unreachable webhook fails notify, and the finding stays undelivered",
	"failure: an unreachable chat service ends the notifier with status 1, and the finding stays undelivered",
}

// offlineFailureProblems holds listed_steps to those failures: the script
// itself fails a run whose steps differ from that list, and nothing in it
// notices a step dropped from both.
func offlineFailureProblems(lines []string) []string {
	start := slices.Index(lines, "listed_steps() {")
	if start < 0 {
		return []string{"there is no function listed_steps"}
	}
	length := slices.Index(lines[start:], "}")
	if length < 0 {
		return []string{"listed_steps has no end"}
	}
	var listed, problems []string
	for _, line := range lines[start : start+length] {
		if strings.HasPrefix(line, "failure: ") {
			listed = append(listed, line)
		}
	}
	for _, want := range offlineFailures {
		if !slices.Contains(listed, want) {
			problems = append(problems, fmt.Sprintf("listed_steps does not name %q", want))
		}
	}
	for i, line := range listed {
		if !slices.Contains(offlineFailures, line) || slices.Contains(listed[:i], line) {
			problems = append(problems, fmt.Sprintf("listed_steps names %q, which is not pinned or named twice", line))
		}
	}
	return problems
}

func TestTheOfflineCheckShowsEachFailure(t *testing.T) {
	for _, p := range offlineFailureProblems(readLines(t, repoFS(t), offlineCheckPath)) {
		t.Errorf("%s: %s", offlineCheckPath, p)
	}
}

func TestAnOfflineFailureThatIsNotListedIsCaught(t *testing.T) {
	const proxy = "failure: an unreachable pdp.proxy blocks the call with PDP_UNAVAILABLE and nothing dials the decision point past it; a working proxy is not tried\n"
	const chat = "failure: an unreachable chat service ends the notifier with status 1, and the finding stays undelivered\n"
	good := strings.Join(readLines(t, repoFS(t), offlineCheckPath), "\n")
	if got := offlineFailureProblems(strings.Split(good, "\n")); len(got) != 0 {
		t.Fatalf("the script as it stands: %q, want none", got)
	}
	for name, c := range map[string]struct{ old, replacement, want string }{
		"no proxy step":             {proxy, "", "does not name \"failure: an unreachable pdp.proxy"},
		"a proxy step in a comment": {proxy, "# " + proxy, "does not name \"failure: an unreachable pdp.proxy"},
		"a proxy step named twice":  {proxy, proxy + proxy, "named twice"},
		"a failure nobody pinned":   {proxy, proxy + "failure: another\n", "names \"failure: another\""},
		"no chat step":              {chat, "", "does not name \"failure: an unreachable chat service"},
		"no list":                   {"listed_steps() {\n", "list_steps() {\n", "no function listed_steps"},
	} {
		got := offlineFailureProblems(strings.Split(replaceOnce(t, good, c.old, c.replacement), "\n"))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}

// requiredJobRecipes is the recipe of each make target a required job other
// than the quality gate runs, its lines joined and its spaces folded. The
// offline check's status 3 passes off Linux alone, where no run is isolated.
var requiredJobRecipes = map[string]string{
	"check-mcp-client": `$(CD) scripts/check-mcp-client.sh`,
	"check-offline-archive": `@$(RUN) tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; $(OFFLINE_BUILD); rc=0; ` +
		`scripts/check-offline-archive.sh "$$tmp" || rc=$$?; ` +
		`if [[ $$rc -eq 3 && "$$(uname -s)" != Linux ]]; then ` +
		`echo "check-offline-archive: ran, not isolated; only a run on Linux shows the archives work offline"; exit 0; fi; ` +
		`exit $$rc`,
	"check-offline-archive-probe": `@$(RUN) tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; $(OFFLINE_BUILD); ` +
		`scripts/check-offline-archive.sh --control "$$tmp"`,
}

// TestTheRequiredJobsTargetsKeepTheirStatus: a job that runs a make target
// sees only the status its recipe ends with.
func TestTheRequiredJobsTargetsKeepTheirStatus(t *testing.T) {
	makefile := readLines(t, repoFS(t), "Makefile")
	for target, want := range requiredJobRecipes {
		recipe, err := makeRecipe(makefile, target)
		if err != nil {
			t.Errorf("Makefile: %v", err)
			continue
		}
		if got := strings.Join(strings.Fields(strings.Join(recipe, "\n")), " "); got != want {
			t.Errorf("Makefile: %s's recipe is\n%s\nwant\n%s", target, got, want)
		}
	}
}
