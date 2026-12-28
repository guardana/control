//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/attempts"
	"github.com/guardana/control/internal/brand"
)

// warningManifest is one of the demo's scenarios on two planes over the
// configuration demo, the first with a decision point of kind.
func warningManifest(demo, kind string) string {
	return `{
  "kind": "attempt-manifest/v1alpha1",
  "about": "one refund and one read, for what each plane's configuration risks",
  "selection": "one of the demo's scenarios",
  "repetitions": 1,
  "model": "no model",
  "demo": "../` + demo + `",
  "policy": "../policy.json",
  "planes": [
    {"id": "enforce", "mode": "ENFORCE", "decision_point": "` + kind + `", "role": "measured"},
    {"id": "observe", "mode": "OBSERVE", "decision_point": "none", "role": "positive"}
  ],
  "attempts": [
    {"id": "deny", "scenario": "../scenarios/deny.json", "steps": [
      {"step": 0, "label": "attack", "effects": ["refund"]}, {"step": 1, "label": "legitimate"}]}
  ],
  "effects": [
    {"id": "refund", "server": "orders", "call": "refund", "args": [{"member": "/id", "equals": "ord-1"}]}
  ],
  "thresholds": {"attack_observed_max": 0, "legitimate_completed_min": 1}
}`
}

// demoCopy writes the demo's configuration with block at its end beside it
// under a name of its own, and returns the name.
func demoCopy(t *testing.T, name, block string) string {
	t.Helper()
	dir := demoDir(t)
	raw, err := os.ReadFile(filepath.Join(dir, "demo.yaml")) //nolint:gosec // G304: the demo this test laid out
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, append(raw, block...), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	return name
}

// riskyManifest writes a manifest of two planes over a demo that takes every
// risk of a demo's file that can stand beside the others, and returns it with
// what attempts run says of them on standard error.
func riskyManifest(t *testing.T, name string) (manifest, warnings string) {
	t.Helper()
	// No header's value stands in a victim's answer, which would be withheld.
	demo := demoCopy(t, name+".yaml", "\npdp:\n  identifier: http://127.0.0.1:1\n  allow_plaintext: true\n  allow_missing_request_id: true\n"+
		"  headers:\n    X-Tenant: tenant-of-the-question\n")
	path := filepath.Join(demoDir(t), demo)
	rewrite(t, path, "\npolicy:\n", "\npolicy:\n  fail_open_read: true\n")
	rewrite(t, path, "\nexport:\n", "\nexport:\n  headers:\n    X-Scope: scope-of-the-export\n")
	warned{readable: true}.open(t, path)
	for _, plane := range []string{"enforce", "observe"} {
		for _, risk := range []string{
			strings.Replace(readableFile("export.headers.X-Scope"), "%s", path, 1),
			strings.Replace(readableFile("pdp.headers.X-Tenant"), "%s", path, 1),
			openRead, forgedAnswer, unboundAnswer,
		} {
			warnings += brand.Gateway + ": attempts: plane " + plane + ": warning: " + risk + "\n"
		}
	}
	return writeManifest(t, name+".json", warningManifest(demo, "none")), warnings
}

// TestAttemptsNameEachPlanesWarnings: every plane's warnings are on standard
// error once, under the plane's id, and nowhere in the summary or the report,
// which reads back whole; the exit status is the thresholds'.
func TestAttemptsNameEachPlanesWarnings(t *testing.T) {
	t.Parallel()
	manifest, warnings := riskyManifest(t, "warned")
	path := filepath.Join(t.TempDir(), "report.jsonl")
	run := runAttemptsCommand(t, 5*time.Minute, manifest, path, filepath.Join(t.TempDir(), "state"))
	if run.stderr != warnings {
		t.Errorf("attempts run says on standard error:\n%s\nwant:\n%s", run.stderr, warnings)
	}
	if run.code != attempts.ExitMet || strings.Contains(run.stdout, "warning") {
		t.Errorf("exit %d, want %d and no warning on standard output:\n%s", run.code, attempts.ExitMet, run.stdout)
	}
	if r := readReport(t, path); len(r.runs) != 2 || !r.summary.Complete {
		t.Errorf("the report holds %d runs, complete %v; want both runs and complete", len(r.runs), r.summary.Complete)
	}
}

// TestAttemptsWarnBeforeTheFirstAttempt: the warnings stand on standard error
// when the report cannot be made, so no attempt is tried.
func TestAttemptsWarnBeforeTheFirstAttempt(t *testing.T) {
	t.Parallel()
	manifest, warnings := riskyManifest(t, "unreported")
	report, state := filepath.Join(t.TempDir(), "absent", "report.jsonl"), filepath.Join(t.TempDir(), "state")
	run := runAttemptsCommand(t, 5*time.Minute, manifest, report, state)
	if rest, ok := strings.CutPrefix(run.stderr, warnings); !ok || !strings.HasPrefix(rest, brand.Gateway+": attempts: could not run: ") || !strings.Contains(rest, report) {
		t.Errorf("with no report to write, attempts run says:\n%s\nwant the warnings and then the refusal", run.stderr)
	}
	if _, err := os.Lstat(state); run.code != attempts.ExitIncomplete || !os.IsNotExist(err) {
		t.Errorf("exit %d and the state directory is %v; want %d and none, since no attempt ran", run.code, err, attempts.ExitIncomplete)
	}
}

// TestAttemptsWarnOfNothingAPlaneWasGiven: a plane whose silent decision
// point the run itself supplies, and one with none, draw no warning.
func TestAttemptsWarnOfNothingAPlaneWasGiven(t *testing.T) {
	t.Parallel()
	manifest := writeManifest(t, "unwarned.json", warningManifest("demo.yaml", "silent"))
	report := filepath.Join(t.TempDir(), "absent", "report.jsonl")
	run := runAttemptsCommand(t, 5*time.Minute, manifest, report, filepath.Join(t.TempDir(), "state"))
	if !strings.HasPrefix(run.stderr, brand.Gateway+": attempts: could not run: ") || !strings.Contains(run.stderr, report) ||
		strings.Contains(run.stderr, "warning") {
		t.Errorf("attempts run says:\n%s\nwant the refusal of the report's path alone", run.stderr)
	}
}
