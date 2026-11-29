package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/segmentlog"
)

// singleFindingsLine is the header a single-file log made by an earlier
// build starts with.
const singleFindingsLine = `{"logHeader":{"schemaVersion":"0.2","logId":"log-0123456789abcdef0123456789abcdef"}}` + "\n"

// TestSuperviseRefusesTheSingleFindingsFile: a --findings directory holding
// findings.jsonl is refused and left byte for byte as it was, naming the
// option that replaces it.
func TestSuperviseRefusesTheSingleFindingsFile(t *testing.T) {
	tr := newSupTree(t)
	x := tr.export(t, tr.run, supBase, conformingCalls()...)
	tr.closeRun(t, tr.run)
	single := filepath.Join(tr.findings, "findings.jsonl")
	writeFixture(t, single, singleFindingsLine)
	supRefused(t, tr.args("--evidence", x), "--findings", "a new directory")
	if b, err := os.ReadFile(single); err != nil || string(b) != singleFindingsLine { //nolint:gosec // G304: a path in this test's own directory
		t.Errorf("the refusal changed the single file: %q, %v", b, err)
	}
	if names, err := os.ReadDir(tr.findings); err != nil || len(names) != 1 {
		t.Errorf("the refused supervise left %v, %v in the findings directory", names, err)
	}
}

// TestFindingsExportReadsTheLog: the log supervise writes is exported at
// version 0.2, its header naming pruned_before and a segment of the log.
func TestFindingsExportReadsTheLog(t *testing.T) {
	tr := newSupTree(t)
	x := tr.export(t, tr.run, supBase, conformingCalls()...)
	tr.closeRun(t, tr.run)
	if code, stdout, stderr := invoke(t, tr.args("--evidence", x)...); code != exitOK {
		t.Fatalf("supervise: exit %d, stderr %q, stdout %q", code, stderr, stdout)
	}
	code, stdout, stderr := invoke(t, "findings", "export", "--findings", tr.findings)
	if code != exitOK {
		t.Fatalf("findings export: exit %d, stderr %q", code, stderr)
	}
	lines := bytes.Split(bytes.TrimSuffix([]byte(stdout), []byte("\n")), []byte("\n"))
	var header map[string]any
	if err := json.Unmarshal(lines[0], &header); err != nil {
		t.Fatal(err)
	}
	if header["version"] != "0.2" || header["pruned_before"] != float64(0) || header["file"] != filepath.Join(tr.findings, segmentlog.LiveName) {
		t.Errorf("the export's header = %v, want version 0.2, pruned_before 0 and the log's live segment", header)
	}
	if len(lines) != 3 || !bytes.Contains(lines[1], []byte(`"type":"supervise_report"`)) {
		t.Errorf("the export wrote %d lines, want the header, the report and the trailer:\n%s", len(lines), stdout)
	}
}

// TestSuperviseRefusesAFindingsLogOfAnotherProject: a log made for another
// project of the tenant is refused, naming the run's project, and takes no
// line.
func TestSuperviseRefusesAFindingsLogOfAnotherProject(t *testing.T) {
	tr := newSupTree(t)
	x := tr.export(t, tr.run, supBase, conformingCalls()...)
	tr.closeRun(t, tr.run)
	l, err := findinglog.Open(findinglog.Config{Dir: tr.findings, Tenant: "acme", Project: "billing"})
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	supRefused(t, tr.args("--evidence", x), "--findings", "another tenant or project", `project "orders"`, "a findings log of its own")
	if c, err := findinglog.ReadDir(tr.findings); err != nil || len(c.Records) != 0 {
		t.Errorf("the refused supervise left %d records, %v", len(c.Records), err)
	}
}

// sealedFindings is a findings log in dir of one write per finding, each in
// a segment of its own, and a last write of no finding in the live segment.
func sealedFindings(t *testing.T, dir string, findings ...*findingv1alpha1.FindingRecord) {
	t.Helper()
	log, err := findinglog.Open(findinglog.Config{Dir: dir, Tenant: "acme", Project: "orders", SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = log.Close() }()
	report := &findingv1alpha1.SuperviseReport{SchemaVersion: "0.1", TenantId: "acme", ProjectId: "orders",
		RunId: "run-" + strings.Repeat("0", 32), Procedure: &findingv1alpha1.ProcedureRef{
			ProcedureId: "refund", Version: "1", Digest: stopProcDigest},
		Read: &findingv1alpha1.ReadCounts{EventsTaken: 1}}
	for _, f := range append(findings, nil) {
		var write []*findingv1alpha1.FindingRecord
		if f != nil {
			write = append(write, f)
		}
		if _, err := log.Write(context.Background(), write, report); err != nil {
			t.Fatal(err)
		}
	}
}

// TestReactReadsALogOfSegmentsAndSaysWhatWasPruned: the first segment, a
// finding of the open run, was pruned; react stops the second run, whose
// finding is in the segment left, and says one segment was not read.
func TestReactReadsALogOfSegmentsAndSaysWhatWasPruned(t *testing.T) {
	tr := newStopTree(t)
	now := time.Now()
	log := ownerDir(t, filepath.Join(tr.dir, "log"))
	sealedFindings(t, log, finding(1, tr.open, denial, confirmed), finding(4, tr.second, outside, confirmed))
	if _, err := segmentlog.Prune(log, 1, findinglog.MaxLineBytes, time.Now); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := tr.react(t, log, now)
	reacted(t, code, stdout, stderr,
		"stop line 2 run "+tr.second+" finding "+fid(4)+" rule STEP_OUTSIDE_PROCEDURE expires_at "+runEnd(tr.runExpiry(t, tr.second)),
		"findings log: 1 segment(s) pruned, their findings not read",
		"stops 1, covered 0, already named 0, not stopping 0, not written 0")
}

// TestNotifySaysWhatWasPruned: an alert in a pruned segment is not read,
// and the run says how many segments are gone.
func TestNotifySaysWhatWasPruned(t *testing.T) {
	r := notifyRig{findings: ntOwnerDir(t), state: ntOwnerDir(t), record: ntOwnerDir(t)}
	log, err := findinglog.Open(findinglog.Config{Dir: r.findings, Tenant: "tenant-a", Project: "project-a", SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{ntAlertID, ntInformID} {
		if _, err := log.Write(context.Background(), []*findingv1alpha1.FindingRecord{
			ntFinding(id, findingv1alpha1.Escalation_ESCALATION_ALERT)}, ntReport()); err != nil {
			t.Fatal(err)
		}
	}
	if err := log.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := segmentlog.Prune(r.findings, 1, findinglog.MaxLineBytes, time.Now); err != nil {
		t.Fatal(err)
	}
	status, stdout, stderr := r.notify(t, "ok", "--init")
	wantNotify(t, "a log with a pruned segment", status, stdout, stderr, exitOK,
		"helper-stdout\npruned: 1 segment(s) of the log, whose alerts were not read\n1 delivered, 0 already delivered, 0 failed, 0 inform left\n")
}
