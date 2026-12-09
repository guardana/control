package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/detector"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"google.golang.org/protobuf/proto"
)

// floorOf is the detector floor in the tree's state directory.
func (tr importTree) floorOf(t *testing.T) policystate.DetectorFloor {
	t.Helper()
	f, err := policystate.ReadDetectorOf(t.Context(), tr.state)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestAnImportAppendsTheBatchThenItsReportThenRaisesTheFloors: every
// finding is in the log in batch order, then the import report naming the
// batch, its sequence, the descriptor and the time of the import; the
// floors stand at the descriptor's serial and the batch's sequence; the
// command prints the sequence and the time.
func TestAnImportAppendsTheBatchThenItsReportThenRaisesTheFloors(t *testing.T) {
	tr := newImportTree(t, nil)
	first, second := tr.heuristic("R1"), tr.heuristic("R2")
	path := tr.batch(t, 1, first, second)
	before := time.Now().UTC().Truncate(time.Second)
	code, stdout, stderr := tr.importBatch(t, path)
	if code != exitOK {
		t.Fatalf("findings import: %d %q", code, stderr)
	}
	c, err := findinglog.ReadDetectorLog(tr.findings)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Records) != 3 || !proto.Equal(c.Records[0].GetFindingRecord(), first) || !proto.Equal(c.Records[1].GetFindingRecord(), second) {
		t.Fatalf("the log holds %v", c.Records)
	}
	rep := c.Records[2].GetImportReport()
	at := rep.GetImportedAt().AsTime()
	tr.wantReport(t, rep, path, before)
	if f := tr.floorOf(t); f.Serial != 3 || f.Digest != tr.descriptorDigest || f.Sequence != 1 {
		t.Errorf("the floor = %+v", f)
	}
	for _, want := range []string{"imported batch 1 of detector acme-scan: 2 finding(s) appended", "batch_sequence: 1, the floor before 0",
		"imported_at: " + at.Format(time.RFC3339)} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout %q lacks %q", stdout, want)
		}
	}
}

// wantReport fails unless rep is the report of the first batch, the one at
// path, of two findings under the tree's descriptor, made at or after before.
func (tr importTree) wantReport(t *testing.T, rep *findingv1alpha1.ImportReport, path string, before time.Time) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	at := rep.GetImportedAt().AsTime()
	if rep.GetBatchSequence() != 1 || rep.GetFindingsWritten() != 2 || rep.GetDetectorId() != "acme-scan" || rep.GetDescriptorSerial() != 3 ||
		rep.GetDescriptorDigest() != tr.descriptorDigest || rep.GetBatchDigest() != "sha256:"+hex.EncodeToString(sum[:]) || at.Before(before) || at.After(time.Now()) {
		t.Errorf("the import report = %v", rep)
	}
}

// refusedImport runs the import of batch and fails unless it exits 1 with
// one line naming stage and cause, beside the note of the roster a signed
// layout judged with, leaving the findings and state directories as they
// were.
func refusedImport(t *testing.T, tr importTree, name string, args []string, want string) {
	t.Helper()
	before := tr.snapshot(t)
	code, _, stderr := invoke(t, args...)
	var lines []string
	for line := range strings.Lines(stderr) {
		if !strings.Contains(line, ": judged with roster ") {
			lines = append(lines, line)
		}
	}
	if code != exitFail || len(lines) != 1 || !strings.Contains(lines[0], "refused "+want+", nothing written") {
		t.Errorf("%s: exit %d, %q; want 1 and one line naming %q", name, code, stderr, want)
	}
	if after := tr.snapshot(t); !maps.Equal(after, before) {
		t.Errorf("%s: the refused import changed the findings or state directory", name)
	}
}

// TestAnImportIsRefusedWholeForEachCause: each refusal of the descriptor, the
// batch, a finding of it and the log writes nothing, prints one line naming
// the stage and cause and exits 1. The accepted first batch is the control
// of each, and the second batch's acceptance at the end the control of the
// refusals before it.
func TestAnImportIsRefusedWholeForEachCause(t *testing.T) {
	tr := newImportTree(t, map[string]any{"highest_source": "FINDING_SOURCE_HEURISTIC"})
	if code, _, stderr := tr.importBatch(t, tr.batch(t, 1, tr.heuristic("R1"))); code != exitOK {
		t.Fatalf("the first batch: %d %q", code, stderr)
	}
	stranger := seeded(0x73)
	deterministic := outsideRecord(tr.descriptorDigest, "R2", controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC, controlv1.FindingVerdict_FINDING_VERDICT_CONFIRMED)
	wrongID := tr.heuristic("R2")
	wrongID.Finding.FindingId = detector.ID("acme-scan", "acme", "orders", importRun, "R3", "1", wrongID.GetAnchor())
	cases := map[string]struct {
		raw  []byte
		want string
	}{
		"a replayed sequence":        {signedBatch(t, tr.batchBody(t, 1, []*findingv1alpha1.FindingRecord{tr.heuristic("R2")}, nil), detectorKey()), "batch replay"},
		"a lower sequence":           {signedBatch(t, tr.batchBody(t, 1, []*findingv1alpha1.FindingRecord{tr.heuristic("R1")}, nil), detectorKey()), "batch replay"},
		"another key's batch":        {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{tr.heuristic("R2")}, nil), stranger), "batch bad_signature"},
		"another project's batch":    {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{tr.heuristic("R2")}, map[string]any{"project_id": "billing"}), detectorKey()), "batch wrong_scope"},
		"another descriptor's batch": {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{tr.heuristic("R2")}, map[string]any{"descriptor_digest": importPackDigest}), detectorKey()), "batch wrong_descriptor"},
		"a class above the cap":      {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{deterministic}, nil), detectorKey()), "batch finding_refused.above_cap"},
		"a supplied id of another":   {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{wrongID}, nil), detectorKey()), "batch finding_refused.id_mismatch"},
		"a finding twice":            {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{tr.heuristic("R2"), tr.heuristic("R2")}, nil), detectorKey()), "batch finding_refused.duplicate_id"},
		"a finding the log holds":    {signedBatch(t, tr.batchBody(t, 2, []*findingv1alpha1.FindingRecord{tr.heuristic("R2"), tr.heuristic("R1")}, nil), detectorKey()), "log held"},
		"no envelope":                {[]byte("{}"), "batch malformed"},
	}
	for name, c := range cases {
		refusedImport(t, tr, name, tr.importArgs(tr.batchFile(t, "case", c.raw)), c.want)
	}
	if code, _, stderr := tr.importBatch(t, tr.batch(t, 2, tr.heuristic("R2"))); code != exitOK {
		t.Errorf("the second batch after the refusals: %d %q", code, stderr)
	}
}

// TestADescriptorIsRefusedForEachState: an expired descriptor, one not yet
// valid, one of another project, one of another detector than the floor
// counts, one signed by a key other than the route key, one whose
// signature does not verify and one below the floor's serial each refuse
// the import naming the descriptor's state.
func TestADescriptorIsRefusedForEachState(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for name, c := range map[string]struct {
		changes map[string]any
		want    string
	}{
		"expired":           {map[string]any{"not_before": now.Add(-2 * time.Hour).Format(time.RFC3339), "expires_at": now.Add(-time.Hour).Format(time.RFC3339)}, "descriptor expired"},
		"not yet valid":     {map[string]any{"not_before": now.Add(time.Hour).Format(time.RFC3339)}, "descriptor not_yet_valid"},
		"another project":   {map[string]any{"project_id": "billing"}, "descriptor wrong_scope"},
		"another detector":  {map[string]any{"detector_id": "beta-scan"}, "descriptor other_detector"},
		"below the floor":   {map[string]any{"serial": 2}, "descriptor below_floor"},
		"the floor, reused": {map[string]any{"serial": 4, "highest_source": "FINDING_SOURCE_MODEL"}, "descriptor serial_reused"},
	} {
		tr := newImportTree(t, nil)
		if name == "below the floor" || name == "the floor, reused" {
			raiseFloor(t, tr, 4)
		}
		tr.writeDoc(t, c.changes)
		if code, _, stderr := invoke(t, "detector", "sign", "--key", tr.routeKey, "--out", tr.descriptor, tr.doc); code != exitOK {
			t.Fatalf("%s: detector sign: %d %q", name, code, stderr)
		}
		tr.descriptorDigest = digestOfDescriptor(t, tr.descriptor)
		refusedImport(t, tr, name, tr.importArgs(tr.batch(t, 1, tr.heuristic("R1"))), c.want)
	}
	tr := newImportTree(t, nil)
	other := filepath.Join(tr.dir, "other-key", policykey.PrivateFile)
	if err := policykey.WriteKeyPair(filepath.Dir(other), seeded(0x6f)); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := invoke(t, "detector", "sign", "--key", other, "--out", tr.descriptor, tr.doc); code != exitOK {
		t.Fatalf("detector sign: %d %q", code, stderr)
	}
	refusedImport(t, tr, "another key", tr.importArgs(tr.batch(t, 1, tr.heuristic("R1"))), "descriptor unknown_key")
	signed := func(changes map[string]any) []byte {
		tr.writeDoc(t, changes)
		if code, _, stderr := invoke(t, "detector", "sign", "--key", tr.routeKey, "--out", tr.descriptor, tr.doc); code != exitOK {
			t.Fatalf("detector sign: %d %q", code, stderr)
		}
		raw, err := os.ReadFile(tr.descriptor)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	other9 := signed(map[string]any{"serial": 9})
	good := signed(nil)
	if bytes.Equal(payloadOf(t, good), payloadOf(t, other9)) {
		t.Fatal("the two descriptors have one body")
	}
	writeFixture(t, tr.descriptor, string(bytes.Replace(good, payloadOf(t, good), payloadOf(t, other9), 1)))
	refusedImport(t, tr, "a signature over another body", tr.importArgs(tr.batch(t, 1, tr.heuristic("R1"))), "descriptor bad_signature")
	writeFixture(t, tr.descriptor, string(good))
	if code, _, stderr := tr.importBatch(t, tr.batch(t, 1, tr.heuristic("R1"))); code != exitOK {
		t.Errorf("the descriptor as signed, the control: %d %q", code, stderr)
	}
}

// raiseFloor raises the tree's descriptor floor to serial with a digest no
// descriptor has.
func raiseFloor(t *testing.T, tr importTree, serial int64) {
	t.Helper()
	f := tr.floorOf(t)
	f.Serial, f.Digest, f.Sequence = serial, importPackDigest, 1
	if _, err := policystate.RaiseDetector(t.Context(), tr.state, f); err != nil {
		t.Fatal(err)
	}
}

// payloadOf is the base64 payload member of the envelope raw as it is
// spelled there.
func payloadOf(t *testing.T, raw []byte) []byte {
	t.Helper()
	const member = `"payload":"`
	i := bytes.Index(raw, []byte(member))
	if i < 0 {
		t.Fatalf("no payload member in %s", raw)
	}
	rest := raw[i+len(member):]
	return rest[:bytes.IndexByte(rest, '"')]
}

// TestAnImportHoldsABatchToItsBounds: an envelope of the bound's bytes is
// judged and one byte more is refused as over the bound; a batch of the
// most findings is imported and one more refused; a finding whose line is
// of the log's line bound is imported and one byte more refused.
func TestAnImportHoldsABatchToItsBounds(t *testing.T) {
	tr := newImportTree(t, nil)
	atBound := tr.batchFile(t, "at-bound", bytes.Repeat([]byte{' '}, importMaxBatchBytes))
	refusedImport(t, tr, "an envelope of the bound", tr.importArgs(atBound), "batch malformed")
	over := tr.batchFile(t, "over", bytes.Repeat([]byte{' '}, importMaxBatchBytes+1))
	refusedImport(t, tr, "an envelope over the bound", tr.importArgs(over), "bound envelope_size")
	descriptor := tr.descriptor
	tr.descriptor = tr.batchFile(t, "big-descriptor", bytes.Repeat([]byte{' '}, detector.MaxDescriptorFileBytes+1))
	refusedImport(t, tr, "a descriptor over its bound", tr.importArgs(tr.batch(t, 1, tr.heuristic("R1"))), "bound envelope_size")
	tr.descriptor = descriptor

	many := func(n int, seq int64) string {
		fs := make([]*findingv1alpha1.FindingRecord, n)
		for i := range fs {
			fs[i] = tr.heuristic("R" + strconv.Itoa(i))
		}
		return tr.batch(t, seq, fs...)
	}
	refusedImport(t, tr, "one finding past the most", tr.importArgs(many(importMaxFindings+1, 1)), "bound findings")
	if code, stdout, stderr := tr.importBatch(t, many(importMaxFindings, 1)); code != exitOK || !strings.Contains(stdout, "512 finding(s) appended") {
		t.Fatalf("the most findings: %d %q %q", code, stdout, stderr)
	}

	long := func(extra int, seq int64, rule string) string {
		f := tr.heuristic(rule)
		event := f.GetRefs()[0].GetEvent()
		short, err := lineOf(f)
		if err != nil {
			t.Fatal(err)
		}
		event.EventId += strings.Repeat("e", importMaxLineBytes-len(short)+extra)
		line, err := lineOf(f)
		switch {
		case extra == 0 && (err != nil || len(line) != importMaxLineBytes):
			t.Fatalf("a line of %d bytes, want %d: %v", len(line), importMaxLineBytes, err)
		case extra > 0 && !errors.Is(err, findinglog.ErrLineTooLong):
			t.Fatalf("a line past the bound: %v", err)
		}
		return tr.batch(t, seq, f)
	}
	refusedImport(t, tr, "a line past the bound", tr.importArgs(long(1, 2, "LONG1")), "bound line_size")
	if code, _, stderr := tr.importBatch(t, long(0, 2, "LONG0")); code != exitOK {
		t.Errorf("a line of the bound: %d %q", code, stderr)
	}
}

// lineOf is the log line of f, its newline left out, or the error of a
// finding no log line holds.
func lineOf(f *findingv1alpha1.FindingRecord) ([]byte, error) {
	return findinglog.Line(&findingv1alpha1.Record{Record: &findingv1alpha1.Record_FindingRecord{FindingRecord: f}})
}

// wantStopped fails unless an import stopped before its raise exited 1
// saying the batch is in the log, and left the floor where it was once the
// floor directory is writable again.
func (tr importTree) wantStopped(t *testing.T, code int, stderr string) {
	t.Helper()
	if code != exitFail || !strings.Contains(stderr, "the batch is in the log") {
		t.Fatalf("the stopped import: %d %q", code, stderr)
	}
	if err := os.Chmod(tr.state, 0o700); err != nil { //nolint:gosec // G302: the owner-only floor directory, back as it was made
		t.Fatal(err)
	}
	if f := tr.floorOf(t); f.Sequence != 0 {
		t.Fatalf("the floor after the stopped import = %+v", f)
	}
}

// TestAnImportStoppedBeforeItsRaiseIsCaughtUp: an import whose floor raise
// fails leaves the batch in the log and exits 1 saying so; the same batch
// again is a replay, not a second append; the next batch raises the floor
// to the log's first, says so, and is imported.
func TestAnImportStoppedBeforeItsRaiseIsCaughtUp(t *testing.T) {
	tr := newImportTree(t, nil)
	saved := beforeFloorRaised
	t.Cleanup(func() { beforeFloorRaised = saved })
	beforeFloorRaised = func() {
		if err := os.Chmod(tr.state, 0o500); err != nil { //nolint:gosec // G302: the floor directory made unwritable, so the raise fails
			t.Error(err)
		}
	}
	first := tr.batch(t, 1, tr.heuristic("R1"))
	code, _, stderr := tr.importBatch(t, first)
	beforeFloorRaised = saved
	tr.wantStopped(t, code, stderr)
	code, _, stderr = tr.importBatch(t, first)
	if code != exitFail || !strings.Contains(stderr, "floor was behind the log: batch 1") || !strings.Contains(stderr, "refused batch replay") {
		t.Errorf("the batch again: %d %q", code, stderr)
	}
	c, err := findinglog.ReadDetectorLog(tr.findings)
	if err != nil || len(c.Records) != 2 {
		t.Fatalf("the log after the batch again: %d records, %v", len(c.Records), err)
	}
	if f := tr.floorOf(t); f.Sequence != 1 || f.Serial != 3 {
		t.Errorf("the floor after the catch-up = %+v", f)
	}
	if code, _, stderr := tr.importBatch(t, tr.batch(t, 2, tr.heuristic("R2"))); code != exitOK || strings.Contains(stderr, "behind") {
		t.Errorf("the next batch: %d %q", code, stderr)
	}
}
