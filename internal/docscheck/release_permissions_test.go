package docscheck

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// releasePermissions is what the release workflow's token may do: under "" for
// a job that says nothing, and in the two jobs that build. The upload jobs'
// sets are held by TestTheUploadJobsHoldTheirPermissionsAlone.
var releasePermissions = map[string]map[string]string{
	"": {"contents": "read"},
	"snapshot": {
		"contents": "read", "actions": "read", "security-events": "read",
		"id-token": "write", "attestations": "write",
	},
	"release": {
		"contents": "write", "id-token": "write", "attestations": "write", "packages": "write",
		"artifact-metadata": "write", "actions": "read", "security-events": "read",
	},
}

func releasePermissionProblems(lines []string) []string {
	root, err := parseBlockYAML(lines)
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	for _, name := range slices.Sorted(maps.Keys(releasePermissions)) {
		node, where := root, "the workflow"
		if name != "" {
			where = "the " + name + " job"
			if node, err = workflowJobNamed(root, name); err != nil {
				problems = append(problems, err.Error())
				continue
			}
		}
		problems = append(problems, permissionProblems(where, node, releasePermissions[name])...)
	}
	return problems
}

// permissionProblems compares the one permissions mapping of n whole. A scope
// is compared as written, so one behind an alias or in quotes is refused.
func permissionProblems(where string, n *yamlNode, want map[string]string) []string {
	found := n.children("permissions")
	if len(found) != 1 || found[0].value != "" {
		return []string{fmt.Sprintf("%s has no one block mapping of permissions", where)}
	}
	var problems []string
	seen := map[string]bool{}
	for _, scope := range found[0].kids {
		switch access, known := want[scope.key]; {
		case seen[scope.key]:
			problems = append(problems, fmt.Sprintf("%s names the permission %s twice", where, scope.key))
		case !known:
			problems = append(problems, fmt.Sprintf("%s has the permission %s: %s, want none", where, scope.key, scope.value))
		case scope.value != access:
			problems = append(problems, fmt.Sprintf("%s has the permission %s: %s, want %s", where, scope.key, scope.value, access))
		}
		seen[scope.key] = true
	}
	for _, scope := range slices.Sorted(maps.Keys(want)) {
		if !seen[scope] {
			problems = append(problems, fmt.Sprintf("%s lacks the permission %s: %s", where, scope, want[scope]))
		}
	}
	return problems
}

func TestTheReleaseHoldsItsPermissionsAlone(t *testing.T) {
	for _, p := range releasePermissionProblems(readLines(t, repoFS(t), releaseWorkflowPath)) {
		t.Errorf("%s: %s", releaseWorkflowPath, p)
	}
}

func TestAChangedReleasePermissionIsCaught(t *testing.T) {
	const (
		top      = "permissions:\n  contents: read\n\n"
		snapshot = "  snapshot:\n    permissions:\n      contents: read\n      actions: read # Check the gate\n" +
			"      security-events: read\n      id-token: write\n      attestations: write\n"
		release = "  release:\n    permissions:\n      contents: write\n      id-token: write\n      attestations: write\n" +
			"      packages: write\n      artifact-metadata: write\n      actions: read # Check the gate\n      security-events: read\n"
		good = top + "jobs:\n" + snapshot + release
	)
	if got := releasePermissionProblems(strings.Split(good, "\n")); len(got) != 0 {
		t.Fatalf("the matching fixture: %q, want none", got)
	}
	in := func(part, old, replacement string) string {
		return replaceOnce(t, good, part, replaceOnce(t, part, old, replacement))
	}
	for name, c := range map[string]struct{ doc, want string }{
		"the release's actions raised":         {in(release, "actions: read", "actions: write"), "the release job has the permission actions: write, want read"},
		"the release's security-events raised": {in(release, "security-events: read", "security-events: write"), "the release job has the permission security-events: write, want read"},
		"one more in the release":              {in(release, "      packages:", "      issues: write\n      packages:"), "the release job has the permission issues: write, want none"},
		"one less in the release":              {in(release, "      packages: write\n", ""), "the release job lacks the permission packages: write"},
		"one twice":                            {in(release, "      packages: write\n", "      packages: write\n      packages: write\n"), "names the permission packages twice"},
		"the snapshot's contents raised":       {in(snapshot, "contents: read", "contents: write"), "the snapshot job has the permission contents: write, want read"},
		"one more in the snapshot":             {in(snapshot, "      actions:", "      packages: write\n      actions:"), "the snapshot job has the permission packages: write, want none"},
		"one less in the snapshot":             {in(snapshot, "      attestations: write\n", ""), "the snapshot job lacks the permission attestations: write"},
		"every permission":                     {in(top, "permissions:\n  contents: read\n", "permissions: write-all\n"), "the workflow has no one block mapping"},
		"no default":                           {in(top, "permissions:\n  contents: read\n", ""), "the workflow has no one block mapping"},
		"one more by default":                  {in(top, "contents: read\n", "contents: read\n  packages: write\n"), "the workflow has the permission packages: write, want none"},
		"a merge key":                          {in(release, "      packages:", "      <<: *more\n      packages:"), "the release job has the permission <<"},
		"no release job":                       {in(release, "  release:\n", "  releases:\n"), "0 jobs are named release"},
	} {
		got := releasePermissionProblems(strings.Split(c.doc, "\n"))
		if len(got) != 1 || !strings.Contains(got[0], c.want) {
			t.Errorf("%s: %q, want one problem holding %q", name, got, c.want)
		}
	}
}
