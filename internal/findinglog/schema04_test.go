package findinglog

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/detector"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

const (
	packDigest       = "sha256:2222222222222222222222222222222222222222222222222222222222222222"
	descriptorDigest = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
	supervisedRun    = "run-ffeeddccbbaa99887766554433221100"
)

// builtin04 is a record of "0.4" as supervision writes it: the built-in
// detector, its anchor and the run it supervised, under the id of those.
func builtin04() *findingv1alpha1.FindingRecord {
	f := finding("", confirmed, "REPEATED_DENIAL")
	f.SchemaVersion = "0.4"
	f.Detector = &findingv1alpha1.DetectorRef{DetectorId: "supervise", Version: "1",
		RulePack: &findingv1alpha1.RulePackRef{PackId: "supervise", Version: "1", Digest: packDigest}}
	f.Anchor = []string{"issue_refund", "pay"}
	f.SupervisedRunId = supervisedRun
	f.Finding.FindingId = detector.BuiltinID("tenant-a", "project-a", supervisedRun, "refund", "1", "REPEATED_DENIAL", "1", f.Anchor)
	return f
}

// outside04 is a record of "0.4" of a detector outside the product at
// source, under its domain's id.
func outside04(source controlv1.FindingSource) *findingv1alpha1.FindingRecord {
	f := finding("", suspected, "SECRET_IN_ARGS")
	f.SchemaVersion = "0.4"
	f.Procedure = nil
	f.Detector = &findingv1alpha1.DetectorRef{DetectorId: "acme-scan", Version: "4.2", DescriptorDigest: descriptorDigest,
		RulePack: &findingv1alpha1.RulePackRef{PackId: "acme-rules", Version: "7", Digest: packDigest}}
	f.Anchor = []string{"req-1"}
	f.Finding.Source = source
	f.Finding.FindingId = detector.ID("acme-scan", "tenant-a", "project-a", runID, "SECRET_IN_ARGS", "1", f.Anchor)
	return f
}

func change04(f *findingv1alpha1.FindingRecord, edit func(*findingv1alpha1.FindingRecord)) *findingv1alpha1.FindingRecord {
	out := proto.CloneOf(f)
	edit(out)
	return out
}

// TestARecordOf04ReadsAndKeepsItsMembers: a built-in record round-trips
// through the log, and the checker takes an outside detector's at each
// source but the unspecified one.
func TestARecordOf04ReadsAndKeepsItsMembers(t *testing.T) {
	for name, f := range map[string]*findingv1alpha1.FindingRecord{
		"built-in":  builtin04(),
		"no anchor": change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Anchor = nil; f.Finding.FindingId = builtinIDOf(f) }),
	} {
		line, err := Line(findingRecord(f))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		back, err := unmarshalLine(line)
		if err != nil || !proto.Equal(back.GetFindingRecord(), f) {
			t.Errorf("%s: read back %v, %v", name, back, err)
		}
	}
	for name, f := range map[string]*findingv1alpha1.FindingRecord{
		"built-in":      builtin04(),
		"deterministic": outside04(controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC),
		"heuristic":     outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC),
		"model":         outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL),
	} {
		if err := CheckFinding(f); err != nil {
			t.Errorf("%s: CheckFinding: %v", name, err)
		}
	}
}

// rawLine is r spelled as the writer spells a line, without the writer's
// judgement of it.
func rawLine(t testing.TB, r *findingv1alpha1.Record) string {
	t.Helper()
	raw, err := protojson.Marshal(r)
	mustDo(t, err)
	var compact, out bytes.Buffer
	mustDo(t, json.Compact(&compact, raw))
	escapeLine(&out, compact.Bytes())
	return out.String() + "\n"
}

// TestTheLogHoldsTheBuiltinDetectorsFindingsAlone: a finding the checker
// takes of a detector outside the product is refused by the log's writer
// and by its reader; the built-in detector's, and one that names no
// detector, are the controls.
func TestTheLogHoldsTheBuiltinDetectorsFindingsAlone(t *testing.T) {
	outside := outside04(controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC)
	if err := CheckFinding(outside); err != nil {
		t.Fatalf("the outside finding: %v", err)
	}
	if _, err := marshalLine(findingRecord(outside)); err == nil || !strings.HasPrefix(err.Error(), "detector.detector_id") {
		t.Errorf("the writer's line of an outside finding: %v", err)
	}
	if _, err := unmarshalLine([]byte(rawLine(t, findingRecord(outside)))); err == nil || !strings.HasPrefix(err.Error(), "detector.detector_id") {
		t.Errorf("the reader of an outside finding's line: %v", err)
	}
	for name, f := range map[string]*findingv1alpha1.FindingRecord{"built-in": builtin04(), "no detector": finding(idA, confirmed, "R")} {
		if _, err := unmarshalLine([]byte(rawLine(t, findingRecord(f)))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestAnOutsideDetectorIDHasOneSpelling: the built-in id folded by case, a
// long s or a fullwidth s, and an id out of form, each under its own id, are
// refused; an id of the form is the control.
func TestAnOutsideDetectorIDHasOneSpelling(t *testing.T) {
	named := func(id string) *findingv1alpha1.FindingRecord {
		return change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) {
			f.Detector.DetectorId = id
			f.Finding.FindingId = detector.ID(id, f.GetTenantId(), f.GetProjectId(), f.GetFinding().GetRunId(),
				f.GetFinding().GetRuleId(), f.GetFinding().GetRuleVersion(), f.GetAnchor())
		})
	}
	for _, id := range []string{"Supervise", "SUPERVISE", "\u017fupervise", "\uff53upervise", "-acme", "acme scan", strings.Repeat("a", 65)} {
		if err := CheckFinding(named(id)); err == nil || !strings.HasPrefix(err.Error(), "detector.detector_id") {
			t.Errorf("detector id %q: %v", id, err)
		}
	}
	for _, id := range []string{"acme-scan.v2_x", strings.Repeat("a", 64)} {
		if err := CheckFinding(named(id)); err != nil {
			t.Errorf("detector id %q: %v", id, err)
		}
	}
}

func builtinIDOf(f *findingv1alpha1.FindingRecord) string {
	return detector.BuiltinID(f.GetTenantId(), f.GetProjectId(), f.GetSupervisedRunId(), f.GetProcedure().GetProcedureId(),
		f.GetProcedure().GetVersion(), f.GetFinding().GetRuleId(), f.GetFinding().GetRuleVersion(), f.GetAnchor())
}

// TestTheIDOfA04RecordIsItsMembers: one member changed after the id was
// taken, in either domain, and the id of the other domain, are refused.
func TestTheIDOfA04RecordIsItsMembers(t *testing.T) {
	edits := map[string]struct {
		base *findingv1alpha1.FindingRecord
		edit func(*findingv1alpha1.FindingRecord)
	}{
		"built-in anchor":            {builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Anchor[1] = "ops" }},
		"built-in supervised run":    {builtin04(), func(f *findingv1alpha1.FindingRecord) { f.SupervisedRunId = runID }},
		"built-in procedure version": {builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Procedure.Version = "2" }},
		"built-in rule version":      {builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Finding.RuleVersion = "2" }},
		"built-in tenant":            {builtin04(), func(f *findingv1alpha1.FindingRecord) { f.TenantId = "tenant-b" }},
		"built-in under the other domain": {builtin04(), func(f *findingv1alpha1.FindingRecord) {
			f.Finding.FindingId = detector.ID("supervise", "tenant-a", "project-a", supervisedRun, "REPEATED_DENIAL", "1", f.Anchor)
		}},
		"outside anchor":  {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) { f.Anchor = append(f.Anchor, "x") }},
		"outside run":     {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) { f.Finding.RunId = supervisedRun }},
		"outside rule":    {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) { f.Finding.RuleId = "OTHER" }},
		"outside project": {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) { f.ProjectId = "project-b" }},
		"outside detector id": {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) {
			f.Detector.DetectorId = "acme-scan-2"
		}},
		"outside under the built-in domain": {outside04(controlv1.FindingSource_FINDING_SOURCE_HEURISTIC), func(f *findingv1alpha1.FindingRecord) {
			f.Finding.FindingId = detector.BuiltinID("tenant-a", "project-a", runID, "refund", "1", "SECRET_IN_ARGS", "1", f.Anchor)
		}},
	}
	for name, c := range edits {
		err := CheckFinding(change04(c.base, c.edit))
		if err == nil || !strings.Contains(err.Error(), "finding.finding_id") {
			t.Errorf("%s: %v, want a refused finding_id", name, err)
		}
	}
}

// TestASourceIsJudgedByItsDetector: the built-in detector, and every record
// before "0.4", writes deterministic findings alone; a detector outside the
// product writes any named source, and never the unspecified one or a number
// the enum does not name.
func TestASourceIsJudgedByItsDetector(t *testing.T) {
	setSource := func(base *findingv1alpha1.FindingRecord, s controlv1.FindingSource) *findingv1alpha1.FindingRecord {
		return change04(base, func(f *findingv1alpha1.FindingRecord) { f.Finding.Source = s })
	}
	refused := map[string]*findingv1alpha1.FindingRecord{
		"a heuristic built-in finding":   setSource(builtin04(), controlv1.FindingSource_FINDING_SOURCE_HEURISTIC),
		"a model built-in finding":       setSource(builtin04(), controlv1.FindingSource_FINDING_SOURCE_MODEL),
		"a heuristic 0.1 finding":        setSource(finding(idA, confirmed, "R"), controlv1.FindingSource_FINDING_SOURCE_HEURISTIC),
		"an unspecified outside finding": outside04(controlv1.FindingSource_FINDING_SOURCE_UNSPECIFIED),
		"an unknown outside source":      outside04(controlv1.FindingSource(4)),
	}
	for name, f := range refused {
		if err := CheckFinding(f); err == nil || !strings.Contains(err.Error(), "finding.source") {
			t.Errorf("%s: %v, want a refused source", name, err)
		}
	}
}

// TestAConfirmedFindingOnAnObservationIsRefusedOfEitherDetector.
func TestAConfirmedFindingOnAnObservationIsRefusedOfEitherDetector(t *testing.T) {
	observed := func(base *findingv1alpha1.FindingRecord) *findingv1alpha1.FindingRecord {
		return change04(base, func(f *findingv1alpha1.FindingRecord) {
			f.Finding.Verdict = confirmed
			f.Refs = []*findingv1alpha1.Reference{{Ref: &findingv1alpha1.Reference_Observation{
				Observation: &findingv1alpha1.ObservationRef{SourceId: "s", ObservationId: "obs-0123456789abcdef0123456789abcdef"}}}}
		})
	}
	for name, f := range map[string]*findingv1alpha1.FindingRecord{
		"built-in": observed(builtin04()),
		"outside":  observed(outside04(controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC)),
	} {
		if err := CheckFinding(f); err == nil || !strings.Contains(err.Error(), "confirmed on an observation") {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestA04RecordNamesItsDetectorWhole: each member a "0.4" record must
// carry, or must not, refused one at a time, with the member named.
func TestA04RecordNamesItsDetectorWhole(t *testing.T) {
	cases := map[string]struct {
		f      *findingv1alpha1.FindingRecord
		member string
	}{
		"an anchor without a detector": {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector = nil; f.SupervisedRunId = "" }), "detector"},
		"a detector on a 0.2 record":   {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.SchemaVersion = "0.2" }), "detector"},
		"a 0.4 record with no member": {change04(finding(idA, confirmed, "R"), func(f *findingv1alpha1.FindingRecord) { f.SchemaVersion = "0.4" }),
			"schema_version"},
		"no detector id":                    {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_DETERMINISTIC), func(f *findingv1alpha1.FindingRecord) { f.Detector.DetectorId = "" }), "detector.detector_id"},
		"no detector version":               {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) { f.Detector.Version = "" }), "detector.version"},
		"no rule pack":                      {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) { f.Detector.RulePack = nil }), "detector.rule_pack"},
		"a pack digest without sha256":      {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector.RulePack.Digest = packDigest[7:] }), "detector.rule_pack"},
		"no pack version":                   {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector.RulePack.Version = "" }), "detector.rule_pack"},
		"a built-in version not its pack's": {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector.Version = "2" }), "detector.version"},
		"a built-in descriptor digest":      {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector.DescriptorDigest = descriptorDigest }), "detector.descriptor_digest"},
		"a built-in without its run":        {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.SupervisedRunId = "" }), "supervised_run_id"},
		"a built-in run out of form":        {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.SupervisedRunId = "run-1" }), "supervised_run_id"},
		"a built-in without a procedure":    {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Procedure = nil }), "procedure"},
		"a built-in of another pack":        {change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.Detector.RulePack.PackId = "acme-rules" }), "detector.rule_pack.pack_id"},
		"an outside procedure":              {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) { f.Procedure = procedure() }), "procedure"},
		"an outside supervised run":         {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) { f.SupervisedRunId = supervisedRun }), "supervised_run_id"},
		"an outside descriptor digest out of form": {change04(outside04(controlv1.FindingSource_FINDING_SOURCE_MODEL), func(f *findingv1alpha1.FindingRecord) {
			f.Detector.DescriptorDigest = ""
		}), "detector.descriptor_digest"},
	}
	for name, c := range cases {
		err := CheckFinding(c.f)
		if err == nil || !strings.HasPrefix(err.Error(), c.member) {
			t.Errorf("%s: %v, want a refusal of %s", name, err, c.member)
		}
	}
	if err := CheckFinding(nil); err == nil {
		t.Errorf("CheckFinding took no record")
	}
}

// TestA04RecordOfA01ProcedureCitesEventsWithoutRuns: the run ids of events
// stay as a "0.1" record wrote them, required only beside references left
// out.
func TestA04RecordOfA01ProcedureCitesEventsWithoutRuns(t *testing.T) {
	if err := checkRecord(findingRecord(builtin04())); err != nil {
		t.Fatalf("events without runs: %v", err)
	}
	cut := change04(builtin04(), func(f *findingv1alpha1.FindingRecord) { f.RefsLeftOut = 3 })
	if err := checkRecord(findingRecord(cut)); err == nil || !strings.HasPrefix(err.Error(), "refs.event.run_id") {
		t.Fatalf("events without runs beside references left out: %v", err)
	}
}
