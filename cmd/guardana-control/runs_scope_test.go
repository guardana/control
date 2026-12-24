package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/runs"
)

// besideWho are the identities of bob, who acts in the scopes beside who's:
// another project of its tenant, and a project of the same name under another
// tenant.
var besideWho = map[string]runs.Identity{
	"another project":                    {ProjectID: "billing", TenantID: "acme", PrincipalType: "user", PrincipalID: "bob", AgentID: "planner"},
	"the same project of another tenant": {ProjectID: "orders", TenantID: "globex", PrincipalType: "user", PrincipalID: "bob", AgentID: "planner"},
}

func ownFlags(w runs.Identity) []string {
	return []string{"--tenant", w.TenantID, "--project", w.ProjectID}
}

func listArgs(dir string, w runs.Identity) []string {
	return append(append([]string{"runs", "list"}, ownFlags(w)...), dir)
}

func pruneArgs(dir, archive string, w runs.Identity) []string {
	cutoff := time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)
	return append(append([]string{"runs", "prune"}, ownFlags(w)...), "--expired-before", cutoff, "--archive", archive, dir)
}

// TestRunsCloseRefusesARunOfAnotherScope: bob closing alice's run by its id
// is refused with nothing printed and her record as it was; she closes it,
// and he closes his own.
func TestRunsCloseRefusesARunOfAnotherScope(t *testing.T) {
	for name, bob := range besideWho {
		dir := runsDir(t)
		hers, his := openRun(t, dir, who, "1h"), openRun(t, dir, bob, "1h")
		before := snapshot(t, dir)
		code, stdout, stderr := invoke(t, closeArgs(dir, hers.runID, bob)...)
		if line := oneStderrLine(t, stderr); code != exitFail || stdout != "" || !strings.Contains(line, runs.ErrOtherScope.Error()) {
			t.Errorf("%s: bob closing alice's run answered %d, %q, %q; want 1 and another tenant or project", name, code, stdout, line)
		}
		if after := snapshot(t, dir); after != before {
			t.Errorf("%s: the refused close changed the directory:\n%s\nwas\n%s", name, after, before)
		}
		for id, w := range map[string]runs.Identity{hers.runID: who, his.runID: bob} {
			if code, stdout, stderr := invoke(t, closeArgs(dir, id, w)...); code != exitOK || stdout != "closed "+id+"\n" {
				t.Errorf("%s: closing a run of one's own answered %d, %q, %q", name, code, stdout, stderr)
			}
		}
	}
}

// TestRunsPruneLeavesAndCountsAnotherScopesTree: alice's prune removes her
// expired tree, leaves bob's, says how many it left and exits 0.
func TestRunsPruneLeavesAndCountsAnotherScopesTree(t *testing.T) {
	for name, bob := range besideWho {
		dir := runsDir(t)
		hers := expiredRun(t, dir)
		his := childID(1)
		copyRecord(t, dir, hers.ID, his, map[string]string{"root": his, "tenant_id": bob.TenantID, "project_id": bob.ProjectID})
		archive := filepath.Join(t.TempDir(), "archive")
		code, stdout, stderr := invoke(t, pruneArgs(dir, archive, who)...)
		want := "pruned " + hers.ID + "\n1 tree(s), 1 run(s), archived in " + archive + "\n1 expired tree(s) of another tenant or project left in place\n"
		if code != exitOK || stdout != want || stderr != "" {
			t.Errorf("%s: alice's prune answered %d, %q, %q; want %q", name, code, stdout, stderr, want)
		}
		if _, err := os.Lstat(filepath.Join(dir, his+".run.json")); err != nil {
			t.Errorf("%s: bob's record after alice's prune: %v", name, err)
		}
		if _, err := os.Lstat(filepath.Join(archive, his+".run.json")); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: alice's archive holds bob's record: %v", name, err)
		}
	}
}

// TestRunsPruneNamesATreeThatMixesScopes: a tree of alice's root and bob's
// child is kept and named, nothing of it goes, and the command exits 1.
func TestRunsPruneNamesATreeThatMixesScopes(t *testing.T) {
	for name, bob := range besideWho {
		dir := runsDir(t)
		hers := expiredRun(t, dir)
		copyRecord(t, dir, hers.ID, childID(1), map[string]string{"parent": hers.ID, "tenant_id": bob.TenantID, "project_id": bob.ProjectID})
		before := snapshot(t, dir)
		code, stdout, stderr := invoke(t, pruneArgs(dir, filepath.Join(t.TempDir(), "archive"), who)...)
		if code != exitFail || !strings.Contains(stderr, hers.ID+" is kept: "+runs.ErrOtherScope.Error()) || !strings.HasPrefix(stdout, "0 tree(s), 0 run(s)") {
			t.Errorf("%s: a prune of a mixed tree answered %d, %q, %q", name, code, stdout, stderr)
		}
		if after := snapshot(t, dir); after != before {
			t.Errorf("%s: a refused prune changed the directory:\n%s\nwas\n%s", name, after, before)
		}
	}
}

// TestRunsWritesNeedBothScopeFlags: runs close and runs prune with neither of
// --tenant and --project, with one of them, or with one given empty are usage
// errors that name both flags and change nothing.
func TestRunsWritesNeedBothScopeFlags(t *testing.T) {
	dir := runsDir(t)
	gone := expiredRun(t, dir)
	archive := filepath.Join(t.TempDir(), "archive")
	before := snapshot(t, dir)
	cutoff := time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)
	for name, given := range map[string][]string{
		"neither":          nil,
		"--tenant alone":   {"--tenant", "acme"},
		"--project alone":  {"--project", "orders"},
		"an empty tenant":  {"--tenant", "", "--project", "orders"},
		"an empty project": {"--tenant", "acme", "--project", ""},
	} {
		for command, rest := range map[string][]string{
			"close": {dir, gone.ID},
			"prune": {"--expired-before", cutoff, "--archive", archive, dir},
		} {
			code, stdout, stderr := invoke(t, append(append([]string{"runs", command}, given...), rest...)...)
			if line := oneStderrLine(t, stderr); code != exitUsage || stdout != "" || !strings.HasPrefix(line, brand.CLI+": runs "+command+": --tenant and --project are both required") {
				t.Errorf("runs %s with %s answered %d, %q, %q; want 2 naming both flags", command, name, code, stdout, line)
			}
		}
	}
	if after := snapshot(t, dir); after != before {
		t.Errorf("a usage error changed the directory:\n%s\nwas\n%s", after, before)
	}
	if _, err := os.Lstat(archive); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a usage error made the archive: %v", err)
	}
}

// TestRunsListFiltersAndCountsWhatItLeftOut: with both flags the list shows
// that scope's runs alone and counts the others on stderr; with neither it
// shows every run and counts none; a scope with no run says so by name.
func TestRunsListFiltersAndCountsWhatItLeftOut(t *testing.T) {
	dir := runsDir(t)
	hers := openRun(t, dir, who, "1h").runID
	ids := []string{hers}
	for _, bob := range besideWho {
		ids = append(ids, openRun(t, dir, bob, "1h").runID)
	}
	expectListed(t, listArgs(dir, who), []string{hers}, 2)
	expectListed(t, []string{"runs", "list", dir}, ids, 0)
	nobody := runs.Identity{TenantID: "globex", ProjectID: "billing"}
	if code, stdout, stderr := invoke(t, listArgs(dir, nobody)...); code != exitOK || stdout != "no runs of tenant_id globex project_id billing\n" || stderr != leftOut(3) {
		t.Errorf("a list of a scope with no run answered %d, %q, %q", code, stdout, stderr)
	}
}

func leftOut(n int) string {
	return fmt.Sprintf("%s: runs list: %d record(s) of another tenant or project left out\n", brand.CLI, n)
}

// expectListed holds a list to one line for each of ids, all open, and left
// records left out.
func expectListed(t *testing.T, args, ids []string, left int) {
	t.Helper()
	code, stdout, stderr := invoke(t, args...)
	if code != exitOK || strings.Count(stdout, "\n") != len(ids) || stderr != leftOut(left) {
		t.Errorf("%q answered %d, %q, %q; want %d runs and %d left out", args, code, stdout, stderr, len(ids), left)
	}
	for _, id := range ids {
		if !strings.Contains(stdout, id+" open root ") {
			t.Errorf("%q printed %q, which lacks %s", args, stdout, id)
		}
	}
}

// TestRunsListTakesBothScopeFlagsOrNone: one flag, or one given empty, as an
// unset variable gives it, is a usage error rather than a wider list.
func TestRunsListTakesBothScopeFlagsOrNone(t *testing.T) {
	dir := runsDir(t)
	openRun(t, dir, who, "1h")
	for _, given := range [][]string{
		{"--tenant", "acme"}, {"--project", "orders"},
		{"--tenant", "", "--project", "orders"}, {"--tenant", "acme", "--project", ""}, {"--tenant", "", "--project", ""},
	} {
		code, stdout, stderr := invoke(t, append(append([]string{"runs", "list"}, given...), dir)...)
		if line := oneStderrLine(t, stderr); code != exitUsage || stdout != "" || !strings.Contains(line, "--tenant and --project") {
			t.Errorf("runs list %q answered %d, %q, %q; want 2 naming both flags", given, code, stdout, line)
		}
	}
}

// TestRunsListRefusesAScopeNoRunCanBeOf: a tenant or project no record may
// hold is refused, before the directory is read, in the words runs close
// refuses it with, rather than listed as a scope with no runs. One at the
// bound is listed.
func TestRunsListRefusesAScopeNoRunCanBeOf(t *testing.T) {
	dir := runsDir(t)
	id := openRun(t, dir, who, "1h").runID
	atBound := strings.Repeat("a", 256)
	for name, v := range map[string]string{
		"a trailing space":        "acme ",
		"one byte over the bound": atBound + "a",
		"5000 bytes":              strings.Repeat("a", 5000),
		"invalid UTF-8":           "ac\xffme",
	} {
		for half, w := range map[string]runs.Identity{
			"tenant_id":  {TenantID: v, ProjectID: who.ProjectID},
			"project_id": {TenantID: who.TenantID, ProjectID: v},
		} {
			_, _, closing := invoke(t, closeArgs(dir, id, w)...)
			want := strings.Replace(closing, ": runs close: ", ": runs list: ", 1)
			if want == closing || !strings.Contains(want, half) {
				t.Fatalf("%s as %s: runs close answered %q, which refuses no scope", name, half, closing)
			}
			for where, at := range map[string]string{"the directory": dir, "no directory": filepath.Join(dir, "absent")} {
				if code, stdout, stderr := invoke(t, listArgs(at, w)...); code != exitFail || stdout != "" || stderr != want {
					t.Errorf("%s as %s over %s answered %d, %q, %q; want 1 and %q", name, half, where, code, stdout, stderr, want)
				}
			}
		}
	}
	longest := runs.Identity{TenantID: atBound, ProjectID: atBound}
	if code, stdout, stderr := invoke(t, listArgs(dir, longest)...); code != exitOK || !strings.HasPrefix(stdout, "no runs of tenant_id ") || stderr != leftOut(1) {
		t.Errorf("a scope at the bound answered %d, %q, %q; want no runs and one left out", code, stdout, stderr)
	}
}

// TestAFilteredListSaysItWasCutBeforeTheFilter: a thousand of bob's records
// stand before alice's one by id, so the bound stops the listing before hers
// is read. Her list shows nothing, never says she has no runs, says the cut
// came before the filter with the record left unread, and exits 1; one record
// fewer, it reads hers.
func TestAFilteredListSaysItWasCutBeforeTheFilter(t *testing.T) {
	dir := runsDir(t)
	hers := openRun(t, dir, who, "1h").runID
	for i := range 1000 {
		copyRecord(t, dir, hers, childID(i), map[string]string{"root": childID(i), "project_id": "billing"})
	}
	code, stdout, stderr := invoke(t, listArgs(dir, who)...)
	line := oneStderrLine(t, stderr)
	if code != exitFail || stdout != "" {
		t.Errorf("a list cut before alice's run answered %d, %q; want 1 and nothing", code, stdout)
	}
	for _, want := range []string{"the listing is incomplete", "cut at 1000 records before --tenant and --project applied", "1000 record(s) of another tenant or project left out", "1 left out unread"} {
		if !strings.Contains(line, want) {
			t.Errorf("stderr %q lacks %q", line, want)
		}
	}
	if err := os.Remove(filepath.Join(dir, childID(0)+".run.json")); err != nil {
		t.Fatal(err)
	}
	if code, stdout, stderr := invoke(t, listArgs(dir, who)...); code != exitOK || !strings.HasPrefix(stdout, hers+" open ") || !strings.Contains(stderr, ": 999 record(s)") {
		t.Errorf("the list at its bound answered %d, %q, %q; want alice's run and 999 left out", code, stdout, stderr)
	}
}
