package docscheck

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// releaseScan is a named step that judges what goreleaser built.
type releaseScan struct {
	name string
	step pinnedStep
}

var releaseScans = map[string][]releaseScan{
	"snapshot": {
		{"Scan the archives' binaries", pinnedStep{run: "scripts/scan-binaries.sh archives dist"}},
		{"Run the demo from its archive", pinnedStep{run: "scripts/check-demo-archive.sh dist"}},
	},
	"release": {
		{"Scan the archives' binaries", pinnedStep{run: "scripts/scan-binaries.sh archives dist"}},
		{"Scan the image's binaries", pinnedStep{
			run: `scripts/scan-binaries.sh image "${IMAGE}@${DIGEST}" linux/amd64 linux/arm64`,
			env: []string{"DIGEST: ${{ steps.image.outputs.digest }}"},
		}},
		{"Run the demo from its archive", pinnedStep{run: "scripts/check-demo-archive.sh dist"}},
	},
}

var (
	goreleaserBuild = regexp.MustCompile(`\bgoreleaser (release|build)\b`)
	// The ways a script signs, attests or publishes: a tool that does it, or a
	// request that writes.
	handsOnCall = regexp.MustCompile(`\bcosign (sign|attest|attach|upload|copy)|\bdocker (image )?push\b|--push\b|\bimagetools create\b|` +
		`\bgh release\b|\b(gh api|curl)\b.* (-X|--request|--method)[ =]?"?(POST|PUT|PATCH)\b|\b(npm|uv) publish\b|\bscripts/publish-`)
	handsOnActions = []string{"actions/attest", "actions/upload-artifact@"}
)

// handsOn reports a step that attests, signs, publishes or uploads.
func handsOn(step *yamlNode) bool {
	return slices.ContainsFunc(handsOnActions, func(action string) bool { return stepWith("uses", action)(step) }) ||
		slices.ContainsFunc(commands(runScript(step)), handsOnCall.MatchString)
}

// workflowJobNamed is the one job of that name below root.
func workflowJobNamed(root *yamlNode, name string) (*yamlNode, error) {
	var found []*yamlNode
	for _, jobs := range root.children("jobs") {
		found = append(found, jobs.children(name)...)
	}
	if len(found) != 1 {
		return nil, fmt.Errorf("%d jobs are named %s, want 1", len(found), name)
	}
	return found[0], nil
}

// releaseScanProblems holds each job that builds the archives to its scans:
// each once, under its name, after goreleaser's one build and before the first
// step after it that hands on what it built.
func releaseScanProblems(lines []string) []string {
	root, err := parseBlockYAML(lines)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(releaseScans)) {
		job, err := workflowJobNamed(root, name)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		problems = append(problems, scanProblems("the "+name+" job", job, releaseScans[name])...)
	}
	return problems
}

func scanProblems(where string, job *yamlNode, scans []releaseScan) []string {
	steps := stepsOf(job)
	builds := stepsThat(steps, func(step *yamlNode) bool {
		return slices.ContainsFunc(commands(runScript(step)), goreleaserBuild.MatchString) || stepWith("uses", "goreleaser/")(step)
	})
	if len(builds) != 1 {
		return []string{fmt.Sprintf("%s has %d steps in which goreleaser builds, want 1", where, len(builds))}
	}
	built := builds[0]
	handed := slices.IndexFunc(steps[built+1:], handsOn)
	if handed < 0 {
		return []string{where + " has no step after goreleaser's that attests or publishes, so nothing says what its scans come before"}
	}
	handed += built + 1
	var problems []string
	for _, scan := range scans {
		at := fmt.Sprintf("%s: %q", where, scan.name)
		if wrong := pinnedStepProblems(at, job, []pinnedStep{scan.step}); len(wrong) != 0 {
			problems = append(problems, wrong...)
			continue
		}
		i := scan.step.in(steps)[0]
		switch {
		case nodeValue(steps[i], "name") != scan.name:
			problems = append(problems, fmt.Sprintf("%s is named %q", at, nodeValue(steps[i], "name")))
		case i < built:
			problems = append(problems, at+" runs before goreleaser builds")
		case i > handed:
			problems = append(problems, fmt.Sprintf("%s runs after %q hands on what goreleaser built", at, nodeValue(steps[handed], "name")))
		}
	}
	return problems
}

func TestTheReleaseScansWhatItBuilt(t *testing.T) {
	for _, p := range releaseScanProblems(readLines(t, repoFS(t), releaseWorkflowPath)) {
		t.Errorf("%s: %s", releaseWorkflowPath, p)
	}
}

// releaseText is the release workflow, cut around one job's own lines.
func releaseText(t *testing.T, job string) (before, own, after string) {
	t.Helper()
	text := strings.Join(readLines(t, repoFS(t), releaseWorkflowPath), "\n") + "\n"
	heading := "\n  " + job + ":\n"
	if strings.Count(text, heading) != 1 {
		t.Fatalf("%s holds %q %d times, want once", releaseWorkflowPath, heading, strings.Count(text, heading))
	}
	at := strings.Index(text, heading) + len(heading)
	end := len(text)
	if next := regexp.MustCompile(`(?m)^  [a-z-]+:$`).FindStringIndex(text[at:]); next != nil {
		end = at + next[0]
	}
	return text[:at], text[at:end], text[end:]
}

// stepText is the text of the job's one step of that name, to the next step.
func stepText(t *testing.T, job, name string) string {
	t.Helper()
	const item = "      - name: "
	start := strings.Index(job, item+name+"\n")
	if start < 0 || strings.Count(job, item+name+"\n") != 1 {
		t.Fatalf("want one step named %q", name)
	}
	if next := strings.Index(job[start+len(item):], item); next >= 0 {
		return job[start : start+len(item)+next]
	}
	return job[start:]
}

func TestAReleaseThatSkipsAScanIsCaught(t *testing.T) {
	builds := map[string]string{"snapshot": "Build the snapshot", "release": "Build and upload"}
	handed := map[string]string{"snapshot": "Keep the snapshot", "release": "Attest the assets"}
	for job, scans := range releaseScans {
		before, own, after := releaseText(t, job)
		build, last := stepText(t, own, builds[job]), stepText(t, own, handed[job])
		for _, scan := range scans {
			step := stepText(t, own, scan.name)
			gone := replaceOnce(t, own, step, "")
			run := "        run: " + scan.step.run + "\n"
			for name, c := range map[string]struct{ job, want string }{
				"a command that always passes": {replaceOnce(t, own, step, strings.Replace(step, run, "        run: \"true\"\n", 1)), "has 0 steps"},
				"a dropped status":             {replaceOnce(t, own, step, strings.Replace(step, run, strings.TrimSuffix(run, "\n")+" || true\n", 1)), "has 0 steps"},
				"no step":                      {gone, "has 0 steps"},
				"the step twice":               {replaceOnce(t, own, step, step+step), "has 2 steps"},
				"another name":                 {replaceOnce(t, own, step, strings.Replace(step, scan.name, "Look", 1)), `is named "Look"`},
				"before the build":             {replaceOnce(t, gone, build, step+build), "before goreleaser builds"},
				"after what it guards":         {replaceOnce(t, gone, last, last+step), fmt.Sprintf("runs after %q", handed[job])},
				"an ignored failure":           {replaceOnce(t, own, step, strings.Replace(step, run, run+"        continue-on-error: true\n", 1)), "carries continue-on-error"},
				"a condition":                  {replaceOnce(t, own, step, strings.Replace(step, run, run+"        if: github.actor == 'a'\n", 1)), "carries if"},
				"a shell of its own":           {replaceOnce(t, own, step, strings.Replace(step, run, run+"        shell: true {0}\n", 1)), "carries shell"},
			} {
				got := releaseScanProblems(strings.Split(before+c.job+after, "\n"))
				if len(got) != 1 || !strings.Contains(got[0], c.want) || !strings.Contains(got[0], fmt.Sprintf("the %s job: %q", job, scan.name)) {
					t.Errorf("%s, %s, %s: %q, want one problem holding %q", job, scan.name, name, got, c.want)
				}
			}
		}
	}
}

// TestAScanWithNothingToStandBetweenIsCaught: a job whose build or whose first
// attestation is not found has no place its scans could be held to.
func TestAScanWithNothingToStandBetweenIsCaught(t *testing.T) {
	before, own, after := releaseText(t, "snapshot")
	build, keep := stepText(t, own, "Build the snapshot"), stepText(t, own, "Keep the snapshot")
	digest := "        env:\n          DIGEST: ${{ steps.image.outputs.digest }}\n"
	releaseBefore, release, releaseAfter := releaseText(t, "release")
	for name, c := range map[string]struct{ text, want string }{
		"no build":               {before + replaceOnce(t, own, build, "") + after, "has 0 steps in which goreleaser builds"},
		"a second build":         {before + replaceOnce(t, own, keep, build+keep) + after, "has 2 steps in which goreleaser builds"},
		"nothing handed on":      {before + replaceOnce(t, own, keep, "") + after, "no step after goreleaser's that attests or publishes"},
		"no such job":            {strings.TrimSuffix(before, "  snapshot:\n") + "  snap:\n" + own + after, "0 jobs are named snapshot"},
		"another digest scanned": {releaseBefore + changedStep(t, release, "Scan the image's binaries", digest, strings.Replace(digest, "image.outputs", "client.outputs", 1)) + releaseAfter, `"Scan the image's binaries"`},
	} {
		got := releaseScanProblems(strings.Split(c.text, "\n"))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}

// changedStep is the job with one edit made in one of its steps.
func changedStep(t *testing.T, job, name, old, replacement string) string {
	t.Helper()
	step := stepText(t, job, name)
	return replaceOnce(t, job, step, replaceOnce(t, step, old, replacement))
}

func TestStepsThatHandOnAreSeen(t *testing.T) {
	step := func(body string) *yamlNode {
		root, err := parseBlockYAML(strings.Split("steps:\n  - "+body, "\n"))
		if err != nil {
			t.Fatal(err)
		}
		return stepsOf(root)[0]
	}
	for _, body := range []string{
		"uses: actions/attest-build-provenance@0123",
		"uses: actions/attest@0123",
		"uses: actions/upload-artifact@0123",
		`run: cosign sign --yes "${IMAGE}@${DIGEST}"`,
		"run: cosign sign-blob a",
		"run: docker push a",
		"run: docker buildx build --push .",
		"run: gh release edit v1 --draft=false",
		"run: |\n      gh api --method PATCH \\\n        \"repos/a/b/releases/1\" -F draft=false",
		"run: |\n      curl -fsS -X PUT \\\n        --data-binary @a https://example.org/v2/a",
		"run: scripts/publish-python-dist.sh a pypi",
	} {
		if !handsOn(step(body)) {
			t.Errorf("%q is not seen to hand anything on", body)
		}
	}
	for _, body := range []string{
		"run: scripts/scan-binaries.sh archives dist",
		"run: cosign verify a",
		"run: gh api repos/a/b/releases",
		"run: |\n      # cosign sign a\n      true",
		"uses: actions/checkout@0123",
	} {
		if handsOn(step(body)) {
			t.Errorf("%q is taken for a step that hands something on", body)
		}
	}
}
