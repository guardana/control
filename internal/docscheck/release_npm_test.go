package docscheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// npmStep runs one step of the release job with files for its outputs and its
// summary, and returns the run, both files and the version the staged
// manifest names, which is releaseStandIns' own.
func npmStep(t *testing.T, step string, env ...string) (run releaseRun, outputs, summary string) {
	t.Helper()
	dir := t.TempDir()
	out, sum := filepath.Join(dir, "output"), filepath.Join(dir, "summary")
	for _, f := range []string{out, sum} {
		if err := os.WriteFile(f, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	run = runReleaseStep(t, "release", step, append([]string{"GITHUB_OUTPUT=" + out, "GITHUB_STEP_SUMMARY=" + sum}, env...)...)
	return run, readMaybe(t, out), readMaybe(t, sum)
}

// TestAReleaseSaysWhenItDoesNotPublishToNpm: until the variable says the
// registry trusts this workflow, the release goes on, says in its summary
// that the client is not published, and leaves the npm job out. A value that
// is neither stops the release before anything is built.
func TestAReleaseSaysWhenItDoesNotPublishToNpm(t *testing.T) {
	const step = "Read whether npm trusts this workflow"
	const notPublished = "not published: the registry side is not set up"
	r, outputs, summary := npmStep(t, step, "NPM_TRUSTED_PUBLISHER=")
	if r.err != nil || outputs != "publish=false\n" || !strings.Contains(summary, notPublished) || !strings.Contains(r.out, "::notice") {
		t.Errorf("with the variable unset: %v, outputs %q, summary %q, want a release that says %q:\n%s", r.err, outputs, summary, notPublished, r.out)
	}
	r, outputs, summary = npmStep(t, step, "NPM_TRUSTED_PUBLISHER=ready")
	if r.err != nil || outputs != "publish=true\n" || strings.Contains(summary+r.out, "not published") {
		t.Errorf("with the variable set: %v, outputs %q, summary %q, want the npm job to run:\n%s", r.err, outputs, summary, r.out)
	}
	for _, value := range []string{"Ready", "true", "ready ", "no"} {
		if r, outputs, _ = npmStep(t, step, "NPM_TRUSTED_PUBLISHER="+value); r.err == nil || outputs != "" {
			t.Errorf("NPM_TRUSTED_PUBLISHER=%q passes with outputs %q:\n%s", value, outputs, r.out)
		}
	}
}

// TestARefusedNpmSettingIsNotPrinted: the variable's value is not repeated,
// since a line of it could be a command to the runner.
func TestARefusedNpmSettingIsNotPrinted(t *testing.T) {
	for _, value := range []string{"x\n::add-mask::a", "ready\n::add-mask::a"} {
		r, outputs, summary := npmStep(t, "Read whether npm trusts this workflow", "NPM_TRUSTED_PUBLISHER="+value)
		if r.err == nil || outputs+summary != "" || strings.Contains("\n"+r.out, "\n::") {
			t.Errorf("NPM_TRUSTED_PUBLISHER=%q = %v, outputs %q, summary %q, want a refusal that prints no command:\n%s", value, r.err, outputs, summary, r.out)
		}
		if !strings.Contains(r.out, "NPM_TRUSTED_PUBLISHER is neither ready nor empty") {
			t.Errorf("NPM_TRUSTED_PUBLISHER=%q is refused without naming the variable:\n%s", value, r.out)
		}
	}
}

// TestTheTagNamesTheNpmPackagesVersion: the package is built only for a tag
// that is v and the version its manifest carries.
func TestTheTagNamesTheNpmPackagesVersion(t *testing.T) {
	for tag, passes := range map[string]bool{"v1.0.0": true, "v1.0.1": false, "v1.0.0-rc.1": false, "1.0.0": false} {
		r, _, _ := npmStep(t, "Check the npm package's version", "GITHUB_REF_NAME="+tag)
		if (r.err == nil) != passes {
			t.Errorf("tag %s with the manifest at 1.0.0 = %v, want passes %v:\n%s", tag, r.err, passes, r.out)
		}
	}
}

// TestTheNpmJobIsWiredToTheReleaseJob: the npm job runs after the release job
// and only on its word, which is the variable's, takes the identity, and no
// line of the workflow names a stored secret. What its upload is handed is
// held by the tests of uploadPins.
func TestTheNpmJobIsWiredToTheReleaseJob(t *testing.T) {
	root, err := parseBlockYAML(readLines(t, repoFS(t), releaseWorkflowPath))
	if err != nil {
		t.Fatalf("%s: %v", releaseWorkflowPath, err)
	}
	jobs := root.children("jobs")[0]
	npm, release := jobs.children("npm"), jobs.children("release")
	if len(npm) != 1 || len(release) != 1 {
		t.Fatalf("%s: %d npm job(s) and %d release job(s), want one each", releaseWorkflowPath, len(npm), len(release))
	}
	for _, want := range []struct{ got, want, what string }{
		{nodeValue(npm[0], "needs"), "release", "the npm job's needs"},
		{nodeValue(npm[0], "if"), "needs.release.outputs.npm == 'true'", "the npm job's if"},
		{nodeValue(npm[0], "permissions", "id-token"), "write", "the npm job's id-token"},
		{nodeValue(npm[0], "permissions", "contents"), "read", "the npm job's contents"},
		{nodeValue(release[0], "outputs", "npm"), "${{ steps.npm.outputs.publish }}", "the release job's npm output"},
		{nodeValue(release[0], "outputs", "npm-version"), "${{ steps.package.outputs.version }}", "the release job's npm-version output"},
		{nodeValue(release[0], "outputs", "npm-file"), "${{ steps.package.outputs.file }}", "the release job's npm-file output"},
	} {
		if want.got != want.want {
			t.Errorf("%s: %s is %q, want %q", releaseWorkflowPath, want.what, want.got, want.want)
		}
	}
	for _, line := range readLines(t, repoFS(t), releaseWorkflowPath) {
		if strings.Contains(line, "secrets.") || strings.Contains(line, "NODE_AUTH_TOKEN") {
			t.Errorf("%s: %q names a stored secret", releaseWorkflowPath, strings.TrimSpace(line))
		}
	}
}

// nodeValue is the value at a path of keys below a node, empty when a key is
// absent or there twice.
func nodeValue(n *yamlNode, path ...string) string {
	for _, key := range path {
		kids := n.children(key)
		if len(kids) != 1 {
			return ""
		}
		n = kids[0]
	}
	return n.value
}

// TestTheNpmPackageIsAttestedAsItWasBuilt: the version is checked before the
// first build, and no step runs between the package's build and its
// attestation, which come before the draft.
func TestTheNpmPackageIsAttestedAsItWasBuilt(t *testing.T) {
	root, err := parseBlockYAML(readLines(t, repoFS(t), releaseWorkflowPath))
	if err != nil {
		t.Fatalf("%s: %v", releaseWorkflowPath, err)
	}
	at := map[string]int{}
	for _, release := range root.children("jobs")[0].children("release") {
		for _, list := range release.children("steps") {
			for i, step := range list.kids {
				at[nodeValue(step, "name")] = i + 1
			}
		}
	}
	last, order := 0, []string{"Check the npm package's version", "Build the client's release files", "Build the npm package", "Attest the npm package", "Keep the npm package", "Draft the release"}
	for _, name := range order {
		if at[name] <= last {
			t.Errorf("%s: the release job's step %q is missing or not in the order %q", releaseWorkflowPath, name, order)
		}
		last = at[name]
	}
	if at["Attest the npm package"] != at["Build the npm package"]+1 {
		t.Errorf("%s: a step runs between the npm package's build and its attestation", releaseWorkflowPath)
	}
}

// loginWord is login as a word of its own, so any tool's form of it counts, and
// a line that only prints the word does too.
var loginWord = regexp.MustCompile(`(^|[^\w-])login($|[^\w-])`)

// logsIn reports a step that logs in to a registry: a command of any tool, or
// an action whose name says so.
func logsIn(step *yamlNode) bool {
	return slices.ContainsFunc(commands(runScript(step)), loginWord.MatchString) ||
		slices.ContainsFunc(step.children("uses"), func(uses *yamlNode) bool {
			action, _, _ := strings.Cut(uses.value, "@")
			return strings.Contains(strings.ToLower(action), "login")
		})
}

// registryLoginProblems: a login leaves the job's token in a file under HOME,
// which the clients' builds, running installed compilers and build backends,
// are passed. So the one login comes after the last of them, and before the
// first step that pushes to the registry.
func registryLoginProblems(lines []string) []string {
	root, err := parseBlockYAML(lines)
	if err != nil {
		return []string{err.Error()}
	}
	release, err := workflowJobNamed(root, "release")
	if err != nil {
		return []string{err.Error()}
	}
	steps := stepsOf(release)
	logins := stepsThat(steps, logsIn)
	builds := stepsThat(steps, func(s *yamlNode) bool { return strings.Contains(runScript(s), "scripts/build-") })
	pushes := stepsThat(steps, pushesToTheRegistry)
	if len(builds) != 2 || len(pushes) != 3 {
		return []string{fmt.Sprintf("the release job has client builds %v and pushes %v, want two and three", builds, pushes)}
	}
	var problems []string
	for _, i := range logins {
		if i < slices.Max(builds) || i > slices.Min(pushes) {
			problems = append(problems, fmt.Sprintf("the release job's step %q logs in to a registry, want that after the client builds %v and before the pushes %v",
				nodeValue(steps[i], "name"), builds, pushes))
		}
	}
	if len(logins) != 1 && len(problems) == 0 {
		problems = append(problems, fmt.Sprintf("the release job logs in to a registry in the steps %v, want one", logins))
	}
	return problems
}

func TestTheRegistryLoginFollowsTheClientsBuilds(t *testing.T) {
	for _, p := range registryLoginProblems(readLines(t, repoFS(t), releaseWorkflowPath)) {
		t.Errorf("%s: %s", releaseWorkflowPath, p)
	}
}

func TestALoginBeforeTheClientsBuildsIsCaught(t *testing.T) {
	before, own, after := releaseText(t, "release")
	python, npm := stepText(t, own, "Build the client's release files"), stepText(t, own, "Build the npm package")
	login, push := stepText(t, own, "Log in to the container registry"), stepText(t, own, "Build and upload")
	for name, body := range map[string]string{
		"docker":             "run: docker login ghcr.io --username a --password-stdin <t",
		"cosign":             "run: cosign login ghcr.io --username a --password-stdin <t",
		"ko":                 "run: ko login ghcr.io --username a --password-stdin <t",
		"a pipe to a tool":   `run: echo "${GITHUB_TOKEN}" | crane auth login ghcr.io -u a --password-stdin`,
		"a tool by its path": `run: "${RUNNER_TEMP}/bin/oras" login ghcr.io`,
		"a continued line":   "run: |\n          docker \\\n            login ghcr.io",
		"a folded script":    "run: >-\n          cosign\n          login ghcr.io",
		"a quoted word":      `run: docker "login" ghcr.io`,
		"in a substitution":  `run: out="$(helm registry login)"`,
		"a redirection":      "run: docker login<t",
		"docker's action":    "uses: docker/login-action@0123 # v3",
		"another's action":   "uses: aws-actions/amazon-ecr-login@0123 # v2",
	} {
		early := "      - name: Early\n        " + body + "\n\n"
		for place, build := range map[string]string{"both builds": python, "the second build": npm} {
			got := registryLoginProblems(strings.Split(before+replaceOnce(t, own, build, early+build)+after, "\n"))
			if len(got) != 1 || !strings.Contains(got[0], `step "Early" logs in`) {
				t.Errorf("%s, before %s: %q, want one problem naming the step", name, place, got)
			}
		}
	}
	gone := replaceOnce(t, own, login, "")
	for name, c := range map[string]struct{ job, want string }{
		"no login":              {gone, "in the steps [], want one"},
		"two logins":            {replaceOnce(t, own, login, login+login), "want one"},
		"a login after a push":  {replaceOnce(t, gone, push, push+login), `step "Log in to the container registry" logs in`},
		"a login in a comment":  {replaceOnce(t, gone, push, "      - name: Look\n        run: |\n          # docker login\n          true\n\n"+push), "in the steps [], want one"},
		"a client build gone":   {replaceOnce(t, own, npm, ""), "want two and three"},
		"a shell's login alone": {replaceOnce(t, gone, push, "      - name: Look\n        run: bash --login -c true\n\n"+push), "in the steps [], want one"},
	} {
		got := registryLoginProblems(strings.Split(before+c.job+after, "\n"))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}

// stepsThat returns the place of each of the steps for which is holds.
func stepsThat(steps []*yamlNode, is func(*yamlNode) bool) []int {
	var found []int
	for i, step := range steps {
		if is(step) {
			found = append(found, i)
		}
	}
	return found
}

func pushesToTheRegistry(step *yamlNode) bool {
	run := runScript(step)
	return strings.Contains(run, "goreleaser release") || strings.Contains(run, "cosign sign ") || nodeValue(step, "with", "push-to-registry") == "true"
}
