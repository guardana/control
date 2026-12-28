//go:build unix

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeCollector lays down a stand-in that has defects and returns its path
// and digest.
func writeCollector(t *testing.T, defects ...string) (path, digest string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "otelcol-contrib")
	text := fmt.Sprintf("#!/bin/bash\n%s='%s' exec '%s' \"$@\"\n", asCollector, strings.Join(defects, ","), self)
	if err := os.WriteFile(path, []byte(text), 0o700); err != nil { //nolint:gosec // G306: a stub the harness executes
		t.Fatal(err)
	}
	if digest, err = hashFile(path); err != nil {
		t.Fatal(err)
	}
	return path, digest
}

// trackedCases is the case set the script runs, kept to ids when any is given.
// Its waits are the tracked ones but for the step's, which a failing case
// would spend whole.
func trackedCases(t *testing.T, step duration, ids ...string) *caseSet {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	set, err := loadCases(raw)
	if err != nil {
		t.Fatal(err)
	}
	if step > 0 {
		set.StepTimeout = step
	}
	if len(ids) == 0 {
		return set
	}
	set.Cases = slices.DeleteFunc(set.Cases, func(c qualCase) bool { return !slices.Contains(ids, c.ID) })
	if len(set.Cases) != len(ids) {
		t.Fatalf("the set holds %d of %q", len(set.Cases), ids)
	}
	return set
}

// runSet runs set against the binary and returns each case's result.
func runSet(t *testing.T, set *caseSet, binary, pinned string) (map[string]caseResult, int) {
	t.Helper()
	template, err := os.ReadFile(filepath.Join("..", "collector.yaml.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := newRunner(set, binary, pinned, string(template), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	seen, err := r.runCases(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	res, status, err := report(set, nil, seen, result{Tree: strings.Repeat("ab", 20), Ran: digests{AssetSHA256: digestOf("asset"), BinarySHA256: pinned}})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]caseResult{}
	for _, c := range res.Results {
		byID[c.ID] = c
	}
	return byID, status
}

// TestEveryTrackedCasePassesAgainstTheStandIn: the harness can pass every
// case, it records the live answer as it came, and the collector is given
// nothing of the harness's environment.
func TestEveryTrackedCasePassesAgainstTheStandIn(t *testing.T) {
	t.Setenv(planted, "1")
	binary, digest := writeCollector(t)
	got, status := runSet(t, trackedCases(t, 0), binary, digest)
	for id, c := range got {
		if c.Verdict != verdictPass {
			t.Errorf("%s is %s: %q", id, c.Verdict, c.Why)
		}
	}
	if len(got) != 8 || status != 0 {
		t.Fatalf("%d cases, status %d; want the 8 tracked ones and 0", len(got), status)
	}
	want := exchange{Status: 200, Bytes: 21, SHA256: "f56b35823a693646bf987ca07c9cbc4ff72a83b79b34595b20546b539795fdf0", Text: `{"partialSuccess":{}}`, Protocol: "HTTP/2.0", TLS: "TLS 1.3", Times: 1}
	if x := got["accept"].Observed.Steps[0].Exchanges; !slices.Equal(x, []exchange{want}) {
		t.Errorf("accept recorded %+v, want %+v", x, want)
	}
}

// TestADefectOfTheCollectorFailsItsCase: each way a collector can keep other
// than what it was sent, or take what it should not, fails the case that is
// about it.
func TestADefectOfTheCollectorFailsItsCase(t *testing.T) {
	for _, c := range []struct{ defect, id, says string }{
		{"changes-a-byte", "accept", "equals no line the spool held"},
		{"adds-a-byte", "accept", "equals no line the spool held"},
		{"changes-an-attribute", "accept", "record 1 is stored with other attributes"},
		{"drops-an-attribute", "accept", "record 1 is stored with other attributes"},
		{"adds-an-attribute", "accept", "record 1 is stored with other attributes"},
		{"drops-a-record", "accept", "stored records [2 3], want [1 2 3]"},
		{"stores-twice", "accept", "stored records [1 2 3 1 2 3], want [1 2 3]"},
		{"changes-a-byte", "checkpoints", "equals no line the spool held"},
		{"changes-an-attribute", "checkpoints", "record 1 is stored with other attributes"},
		{"no-auth", "no-credential-then-credential", "step 1: 2 records acknowledged, want 0"},
		{"no-size-bound", "too-large-batch", "0 requests refused, want 1"},
		{"no-size-bound", "too-large-record", "the quarantine holds records [], want [2]"},
		{"no-memory-limit", "overloaded", "2 records acknowledged, want 0"},
		{"loses-the-first", "gone-and-back", "stored records [], want [1 2 3 4 5 6]"},
		{"drops-a-record", "gone-and-back", "stored records [2 3 5 6], want [1 2 3 4 5 6]"},
	} {
		t.Run(c.defect+"/"+c.id, func(t *testing.T) {
			binary, digest := writeCollector(t, c.defect)
			got, status := runSet(t, trackedCases(t, 3e9, c.id), binary, digest)
			if r := got[c.id]; r.Verdict != verdictFail || !strings.Contains(strings.Join(r.Why, "\n"), c.says) || status != 1 {
				t.Errorf("%s, status %d, why %q; want a failure saying %q", r.Verdict, status, r.Why, c.says)
			}
		})
	}
}

// TestAStoredRepeatPassesOnlyWhereTheCaseAllowsIt: the collector keeps every
// request twice, and the case about an outage counts what came again.
func TestAStoredRepeatPassesOnlyWhereTheCaseAllowsIt(t *testing.T) {
	binary, digest := writeCollector(t, "stores-twice")
	got, _ := runSet(t, trackedCases(t, 0, "gone-and-back"), binary, digest)
	if r := got["gone-and-back"]; r.Verdict != verdictPass || r.Observed == nil || r.Observed.Repeated != 6 {
		t.Errorf("%s %q, observed %+v; want a pass that counts 6 repeats", r.Verdict, r.Why, r.Observed)
	}
}

// TestACaseThatCouldNotBeRunIsUnknown: the collector did not run as the case
// needs, or its file cannot be read, so nothing is known of the exporter. A
// case that was not run is never passed, not even one that expects nothing
// stored.
func TestACaseThatCouldNotBeRunIsUnknown(t *testing.T) {
	for _, c := range []struct{ defect, id, says string }{
		{"never-starts", "accept", "exited before it answered"},
		{"dies", "accept", "exited during the case"},
		{"stops-badly", "accept", "did not stop cleanly"},
		{"stores-nothing-parsable", "accept", "line 1 of the collector's file"},
		{"cuts-its-last-line", "accept", "does not end"},
		{"no-file", "untrusted-certificate", "no such file"},
	} {
		t.Run(c.defect, func(t *testing.T) {
			binary, digest := writeCollector(t, c.defect)
			got, status := runSet(t, trackedCases(t, 3e9, c.id), binary, digest)
			if r := got[c.id]; r.Verdict != verdictUnknown || !strings.Contains(strings.Join(r.Why, "\n"), c.says) || status != 3 {
				t.Errorf("%s, status %d, why %q; want unknown saying %q", r.Verdict, status, r.Why, c.says)
			}
		})
	}
}

// TestOnlyAFirstStartIsTriedAgain: a port taken by another program costs a
// case nothing when its first collector finds it, three times at most. A
// collector that has to come back where the exporter looks for it is started
// once.
func TestOnlyAFirstStartIsTriedAgain(t *testing.T) {
	for _, c := range []struct {
		defects []string
		id      string
		verdict string
	}{
		{[]string{"fails-collector-1", "fails-collector-2"}, "accept", verdictPass},
		{[]string{"fails-collector-1", "fails-collector-2", "fails-collector-3"}, "accept", verdictUnknown},
		{[]string{"fails-collector-2"}, "gone-and-back", verdictUnknown},
	} {
		binary, digest := writeCollector(t, c.defects...)
		got, _ := runSet(t, trackedCases(t, 0, c.id), binary, digest)
		if r := got[c.id]; r.Verdict != c.verdict {
			t.Errorf("%s with %q is %s %q, want %s", c.id, c.defects, r.Verdict, r.Why, c.verdict)
		}
	}
}

// TestACollectorThatIsNotThePinnedOneIsNotStarted: the digest is taken again
// before each start.
func TestACollectorThatIsNotThePinnedOneIsNotStarted(t *testing.T) {
	binary, _ := writeCollector(t)
	got, status := runSet(t, trackedCases(t, 0, "accept"), binary, strings.Repeat("ab", 32))
	if r := got["accept"]; r.Verdict != verdictUnknown || !strings.Contains(strings.Join(r.Why, "\n"), "not the pinned") || status != 3 {
		t.Errorf("%s, status %d, why %q; want unknown", r.Verdict, status, r.Why)
	}
}

// TestARunThatIsStoppedLeavesNoCollector: the end of the context ends the run
// with an error, and the collector with it.
func TestARunThatIsStoppedLeavesNoCollector(t *testing.T) {
	binary, digest := writeCollector(t)
	set := trackedCases(t, 0, "overloaded")
	set.Cases[0].Steps[0].Expect.MinRetries = 1 << 20
	template, err := os.ReadFile(filepath.Join("..", "collector.yaml.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	r, err := newRunner(set, binary, digest, string(template), work)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log := filepath.Join(work, "overloaded", "exporter.log")
	config := filepath.Join(work, "overloaded", "collector-1", "collector.yaml")
	running := make(chan string, 1)
	go func() {
		defer cancel()
		waitFor(func() bool { info, err := os.Stat(log); return err == nil && info.Size() > 0 })
		running <- processesNaming(t, config)
	}()
	if seen, err := r.runCases(ctx); err == nil {
		t.Fatalf("a stopped run observed %+v", seen)
	}
	if <-running == "" {
		t.Error("no collector was seen running, so its end shows nothing")
	}
	if left := processesNaming(t, config); left != "" {
		t.Errorf("a collector is left running:\n%s", left)
	}
}

// waitFor polls cond for thirty seconds at most.
func waitFor(cond func() bool) {
	for end := time.Now().Add(30 * time.Second); !cond() && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
}

// processesNaming is every process whose command line holds text.
func processesNaming(t *testing.T, text string) string {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-ww", "-o", "pid=,command=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, text) {
			found = append(found, line)
		}
	}
	return strings.Join(found, "\n")
}
