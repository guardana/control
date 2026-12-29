package docscheck

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"testing"
)

const releaseWorkflowPath = ".github/workflows/release.yml"

// Each index's publisher trusts one environment alone, so a job of
// release.yml that gains an environment gains whatever trusts it.
var releaseEnvironments = map[string]string{"release": "release", "index": "pypi", "npm": "npm", "test-index": "testpypi"}

// releaseJobEnvironments maps each job of a workflow that names an
// environment to it; a mapping without a name maps to "?". What this reader
// would take for something else is refused: a quoted or decorated key, a flow
// mapping, a tag, an anchor, an alias or a merge key, any of which could
// carry an environment past it.
func releaseJobEnvironments(lines []string) (map[string]string, error) {
	root, err := parseBlockYAML(lines)
	if err != nil {
		return nil, err
	}
	if n := unread(root); n != nil {
		return nil, fmt.Errorf("line %d: %q: %q is more YAML than this reader reads", n.line+1, n.key, n.value)
	}
	got := map[string]string{}
	jobs := root.children("jobs")
	if len(jobs) != 1 || len(jobs[0].kids) == 0 {
		return nil, fmt.Errorf("want one jobs mapping with jobs in it, found %d", len(jobs))
	}
	for _, job := range jobs[0].kids {
		for _, env := range job.children("environment") {
			name := env.value
			if name == "" {
				name = "?"
				for _, n := range env.children("name") {
					name = n.value
				}
			}
			got[job.key] = name
		}
	}
	return got, nil
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func unread(n *yamlNode) *yamlNode {
	if (n.key != "" && n.key != "-" && !plainKey.MatchString(n.key)) || strings.ContainsAny(n.value[:min(len(n.value), 1)], "{!&*") {
		return n
	}
	for _, kid := range n.kids {
		if found := unread(kid); found != nil {
			return found
		}
	}
	return nil
}

func TestReleaseJobsDeployToTheirOwnEnvironments(t *testing.T) {
	got, err := releaseJobEnvironments(readLines(t, repoFS(t), releaseWorkflowPath))
	if err != nil {
		t.Fatalf("%s: %v", releaseWorkflowPath, err)
	}
	if !maps.Equal(got, releaseEnvironments) {
		t.Errorf("%s: jobs deploy to %v, want %v", releaseWorkflowPath, got, releaseEnvironments)
	}
}

func TestReleaseJobEnvironmentsAreRead(t *testing.T) {
	const workflow = `name: Release
jobs:
  snapshot:
    runs-on: ubuntu-24.04
  release:
    environment: release
  index:
    environment: pypi
  npm:
    environment: npm
  test-index:
    environment: testpypi
`
	if got, err := releaseJobEnvironments(strings.Split(workflow, "\n")); err != nil || !maps.Equal(got, releaseEnvironments) {
		t.Fatalf("the matching fixture reads %v, %v", got, err)
	}
	for name, change := range map[string][2]string{
		"the snapshot in the test environment":   {"    runs-on: ubuntu-24.04\n", "    runs-on: ubuntu-24.04\n    environment: testpypi\n"},
		"the upload in the release environment":  {"    environment: pypi\n", "    environment: release\n"},
		"the npm job in the index's environment": {"    environment: npm\n", "    environment: pypi\n"},
		"the test upload with none":              {"    environment: testpypi\n", ""},
		"an environment as a mapping":            {"    environment: pypi\n", "    environment:\n      url: https://example.org\n"},
		"a job copied by an alias":               {"  index:\n", "  copy: *upload\n  index:\n"},
		"a job that anchors itself":              {"  index:\n", "  index: &upload\n"},
		"a merge key":                            {"    runs-on: ubuntu-24.04\n", "    <<: *upload\n"},
		"a flow mapping":                         {"  snapshot:\n    runs-on: ubuntu-24.04\n", "  snapshot: {environment: pypi}\n"},
		"a quoted key":                           {"    runs-on: ubuntu-24.04\n", "    \"environment\": pypi\n"},
		"an anchor on a key":                     {"    runs-on: ubuntu-24.04\n", "    &e environment: pypi\n"},
		"a tagged anchor":                        {"  index:\n", "  index: !!map &upload\n"},
	} {
		t.Run(name, func(t *testing.T) {
			changed := strings.Replace(workflow, change[0], change[1], 1)
			if changed == workflow {
				t.Fatalf("the fixture holds no %q", change[0])
			}
			if got, err := releaseJobEnvironments(strings.Split(changed, "\n")); err == nil && maps.Equal(got, releaseEnvironments) {
				t.Fatalf("%v passed", got)
			}
		})
	}
}

// releaseJob is the one job of that name in the release workflow.
func releaseJob(t *testing.T, name string) *yamlNode {
	t.Helper()
	root, err := parseBlockYAML(readLines(t, repoFS(t), releaseWorkflowPath))
	if err != nil {
		t.Fatalf("%s: %v", releaseWorkflowPath, err)
	}
	var found []*yamlNode
	for _, jobs := range root.children("jobs") {
		found = append(found, jobs.children(name)...)
	}
	if len(found) != 1 {
		t.Fatalf("%s: %d job(s) named %s, want one", releaseWorkflowPath, len(found), name)
	}
	return found[0]
}

func releaseSteps(t *testing.T, job string) []*yamlNode {
	t.Helper()
	lists := releaseJob(t, job).children("steps")
	if len(lists) != 1 || len(lists[0].kids) == 0 {
		t.Fatalf("%s: the %s job holds no one list of steps", releaseWorkflowPath, job)
	}
	return lists[0].kids
}

// runScript is what a step runs, named or not, its block without indentation.
func runScript(step *yamlNode) string {
	var b strings.Builder
	for _, run := range step.children("run") {
		if len(run.block) != 0 {
			b.WriteString(dedent(run.block))
			continue
		}
		b.WriteString(run.value + "\n")
	}
	return b.String()
}

// scalars is the one mapping of scalars under key, whole.
func scalars(t *testing.T, n *yamlNode, key string) map[string]string {
	t.Helper()
	found := n.children(key)
	if len(found) != 1 || found[0].value != "" {
		t.Fatalf("%s: line %d: %d %s mapping(s), want one", releaseWorkflowPath, n.line, len(found), key)
	}
	got := map[string]string{}
	for _, kid := range found[0].kids {
		if _, twice := got[kid.key]; twice || len(kid.kids) != 0 {
			t.Fatalf("%s: line %d: %s is there twice or is no scalar", releaseWorkflowPath, kid.line, kid.key)
		}
		got[kid.key] = kid.value
	}
	return got
}

// uploadPin is what one upload job sends and where it learns what to send:
// its Upload step's command and environment, the outputs of the job that built
// the files, and the last lines of the step those outputs name.
type uploadPin struct {
	run        string
	env        map[string]string
	from, step string
	outputs    map[string]string
	tail       []string
}

var uploadPins = map[string]uploadPin{
	"npm": {
		run:     `scripts/publish-typescript-dist.sh "${RUNNER_TEMP}/npm" npm "${VERSION}" "${FILE}"`,
		env:     map[string]string{"VERSION": "${{ needs.release.outputs.npm-version }}", "FILE": "${{ needs.release.outputs.npm-file }}"},
		from:    "release",
		step:    "package",
		outputs: map[string]string{"npm-version": "${{ steps.package.outputs.version }}", "npm-file": "${{ steps.package.outputs.file }}"},
		tail: []string{
			`scripts/build-typescript-dist.sh "${RUNNER_TEMP}/npm"`,
			`file="$(scripts/publish-typescript-dist.sh --list "${RUNNER_TEMP}/npm")"`,
			`echo "version=${GITHUB_REF_NAME#v}" >>"${GITHUB_OUTPUT}"`,
			`echo "file=${file}" >>"${GITHUB_OUTPUT}"`,
		},
	},
	"index": {
		run:     `scripts/publish-python-dist.sh "${RUNNER_TEMP}/python" pypi "${VERSION}" "${FILES}"`,
		env:     map[string]string{"VERSION": "${{ needs.release.outputs.client-version }}", "FILES": "${{ needs.release.outputs.client-files }}"},
		from:    "release",
		step:    "client",
		outputs: map[string]string{"client-version": "${{ steps.client.outputs.version }}", "client-files": "${{ steps.client.outputs.files }}"},
		tail: []string{
			`scripts/build-python-dist.sh "${RUNNER_TEMP}/python"`,
			`files="$(scripts/publish-python-dist.sh --list "${RUNNER_TEMP}/python")"`,
			`echo "version=${version}" >>"${GITHUB_OUTPUT}"`,
			`echo "files=${files}" >>"${GITHUB_OUTPUT}"`,
		},
	},
	"test-index": {
		run:     `scripts/publish-python-dist.sh "${RUNNER_TEMP}/python" testpypi "${VERSION}" "${FILES}"`,
		env:     map[string]string{"VERSION": "${{ needs.snapshot.outputs.client-version }}", "FILES": "${{ needs.snapshot.outputs.client-files }}"},
		from:    "snapshot",
		step:    "client",
		outputs: map[string]string{"client-version": "${{ steps.client.outputs.version }}", "client-files": "${{ steps.client.outputs.files }}"},
		tail: []string{
			`scripts/build-python-dist.sh "${RUNNER_TEMP}/python" "${version}"`,
			`files="$(scripts/publish-python-dist.sh --list "${RUNNER_TEMP}/python")"`,
			`echo "version=${version}" >>"${GITHUB_OUTPUT}"`,
			`echo "files=${files}" >>"${GITHUB_OUTPUT}"`,
		},
	},
}

// TestEveryUploadIsPinnedWhole: the last step of each upload job is the only
// one that names a publication, and is the publishing script with these
// arguments and nothing else set.
func TestEveryUploadIsPinnedWhole(t *testing.T) {
	for job, want := range uploadPins {
		steps := releaseSteps(t, job)
		upload := steps[len(steps)-1]
		for _, step := range steps[:len(steps)-1] {
			if strings.Contains(runScript(step)+nodeValue(step, "uses"), "publish") {
				t.Errorf("%s: line %d: a step of the %s job before the last names a publication", releaseWorkflowPath, step.line, job)
			}
		}
		var keys []string
		for _, kid := range upload.kids {
			keys = append(keys, kid.key)
		}
		if slices.Sort(keys); !slices.Equal(keys, []string{"env", "name", "run"}) || nodeValue(upload, "name") != "Upload" {
			t.Fatalf("%s: the %s job's last step is %q with the keys %v, want Upload with a name, an env and a run", releaseWorkflowPath, job, nodeValue(upload, "name"), keys)
		}
		if got := runScript(upload); got != want.run+"\n" {
			t.Errorf("%s: the %s job's Upload runs %q, want %q", releaseWorkflowPath, job, got, want.run)
		}
		if got := scalars(t, upload, "env"); !maps.Equal(got, want.env) {
			t.Errorf("%s: the %s job's Upload has the env %v, want %v", releaseWorkflowPath, job, got, want.env)
		}
	}
}

// TestEveryUploadIsHandedTheBuildsOwnListing: the version and the digests an
// upload compares its files with are the building step's, listed straight after
// the build, since a later tool of that job could change the files and have
// them attested.
func TestEveryUploadIsHandedTheBuildsOwnListing(t *testing.T) {
	for job, want := range uploadPins {
		if got := nodeValue(releaseJob(t, job), "needs"); got != want.from {
			t.Errorf("%s: the %s job needs %q, want %q", releaseWorkflowPath, job, got, want.from)
		}
		outputs := scalars(t, releaseJob(t, want.from), "outputs")
		for name, value := range want.outputs {
			if outputs[name] != value {
				t.Errorf("%s: the %s job's output %s is %q, want %q", releaseWorkflowPath, want.from, name, outputs[name], value)
			}
		}
		var built []string
		for _, step := range releaseSteps(t, want.from) {
			if nodeValue(step, "id") == want.step {
				built = strings.Split(strings.TrimSpace(runScript(step)), "\n")
			}
		}
		if got := built[max(0, len(built)-len(want.tail)):]; !slices.Equal(got, want.tail) {
			t.Errorf("%s: the %s job's step %s ends in %q, want %q", releaseWorkflowPath, want.from, want.step, got, want.tail)
		}
	}
}

// TestTheUploadJobsHoldTheirPermissionsAlone compares the whole mapping: a
// registry's identity is in these jobs, so nothing else may be.
func TestTheUploadJobsHoldTheirPermissionsAlone(t *testing.T) {
	for job, want := range map[string]map[string]string{
		"npm":        {"contents": "read", "attestations": "read", "id-token": "write", "actions": "read"},
		"index":      {"contents": "read", "attestations": "read", "id-token": "write", "actions": "read"},
		"test-index": {"contents": "read", "attestations": "read", "id-token": "write"},
	} {
		if got := scalars(t, releaseJob(t, job), "permissions"); !maps.Equal(got, want) {
			t.Errorf("%s: the %s job's permissions are %v, want %v", releaseWorkflowPath, job, got, want)
		}
	}
}
