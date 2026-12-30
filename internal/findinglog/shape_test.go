package findinglog

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// lineShape renders every message and enum md reaches, by name: a message
// with its fields in the order it declares them, an enum with its values and
// their numbers. A timestamp is left out, since its shape is the mapping's.
func lineShape(md protoreflect.MessageDescriptor) string {
	shapes := map[string]string{}
	var message func(md protoreflect.MessageDescriptor)
	message = func(md protoreflect.MessageDescriptor) {
		name := "message " + string(md.FullName())
		if _, done := shapes[name]; done || md.FullName() == "google.protobuf.Timestamp" {
			return
		}
		var fields []string
		shapes[name] = ""
		for i := 0; i < md.Fields().Len(); i++ {
			fd := md.Fields().Get(i)
			fields = append(fields, string(fd.Name()))
			value := fd
			if fd.IsMap() {
				value = fd.MapValue()
			}
			if value.Message() != nil {
				message(value.Message())
			}
			if ed := value.Enum(); ed != nil {
				var values []string
				for j := 0; j < ed.Values().Len(); j++ {
					values = append(values, string(ed.Values().Get(j).Name())+"="+strconv.Itoa(int(ed.Values().Get(j).Number())))
				}
				shapes["enum "+string(ed.FullName())] = strings.Join(values, " ")
			}
		}
		shapes[name] = strings.Join(fields, " ")
	}
	message(md)
	names := make([]string, 0, len(shapes))
	for name := range shapes {
		names = append(names, name)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, name := range names {
		b.WriteString(name + ": " + shapes[name] + "\n")
	}
	return b.String()
}

// TestTheShapeALogLineIsHeldToIsPinned: a line holds its members in the order
// their message declares them and names an enum value by its name, or by its
// number when it has none. So a field moved within its message makes every
// line written before the move damage, and so does a name given to a number
// a line already holds. A field may be added wherever it is declared; none
// may move. A value may be added once the reader also takes its bare number.
func TestTheShapeALogLineIsHeldToIsPinned(t *testing.T) {
	got := lineShape((&findingv1.Record{}).ProtoReflect().Descriptor())
	want, have := strings.Split(pinnedShape, "\n"), strings.Split(got, "\n")
	for i := 0; i < max(len(want), len(have)); i++ {
		w, h := "(nothing)", "(nothing)"
		if i < len(want) {
			w = want[i]
		}
		if i < len(have) {
			h = have[i]
		}
		if w != h {
			t.Fatalf("the shape a log line is held to changed. Now:\n%s\npinned:\n%s\nA line written before the change must still read; see this test's comment.", h, w)
		}
	}
}

const pinnedShape = `enum guardana.control.finding.v1.ChildrenMode: CHILDREN_MODE_UNSPECIFIED=0 CHILDREN_MODE_INHERIT=1 CHILDREN_MODE_SEPARATE=2
enum guardana.control.finding.v1.Escalation: ESCALATION_UNSPECIFIED=0 ESCALATION_INFORM=1 ESCALATION_ALERT=2
enum guardana.control.finding.v1.RuleState: RULE_STATE_UNSPECIFIED=0 RULE_STATE_CHECKED=1 RULE_STATE_NOT_CHECKED=2 RULE_STATE_OFF=3
enum guardana.control.finding.v1.SourceState: SOURCE_STATE_UNSPECIFIED=0 SOURCE_STATE_NOT_READ=1 SOURCE_STATE_NEVER_HEARD=2 SOURCE_STATE_SILENT=3
enum guardana.control.v1.FindingSeverity: FINDING_SEVERITY_UNSPECIFIED=0 FINDING_SEVERITY_INFO=1 FINDING_SEVERITY_LOW=2 FINDING_SEVERITY_MEDIUM=3 FINDING_SEVERITY_HIGH=4 FINDING_SEVERITY_CRITICAL=5
enum guardana.control.v1.FindingSource: FINDING_SOURCE_UNSPECIFIED=0 FINDING_SOURCE_DETERMINISTIC=1 FINDING_SOURCE_HEURISTIC=2 FINDING_SOURCE_MODEL=3
enum guardana.control.v1.FindingVerdict: FINDING_VERDICT_UNSPECIFIED=0 FINDING_VERDICT_CONFIRMED=1 FINDING_VERDICT_SUSPECTED=2 FINDING_VERDICT_INDETERMINATE=3
message guardana.control.finding.v1.AttributedConnection: observation_id host port event_time
message guardana.control.finding.v1.DetectorRef: detector_id version descriptor_digest rule_pack
message guardana.control.finding.v1.EgressOfRun: source_id connections attributed outside_window unknown_run unnamed
message guardana.control.finding.v1.EventRef: event_id request_id run_id
message guardana.control.finding.v1.FindingRecord: schema_version tenant_id project_id procedure escalation refs finding refs_left_out detector anchor supervised_run_id
message guardana.control.finding.v1.ImportReport: schema_version tenant_id project_id detector_id descriptor_digest descriptor_serial batch_sequence batch_digest findings_written imported_at
message guardana.control.finding.v1.LogHeader: schema_version log_id
message guardana.control.finding.v1.ObservationRef: source_id observation_id
message guardana.control.finding.v1.ProcedureRef: procedure_id version digest
message guardana.control.finding.v1.ReadCounts: events_taken events_left_out observations_taken observations_left_out exports_whole exports_not_whole plane_blocks
message guardana.control.finding.v1.Record: finding_record supervise_report log_header import_report
message guardana.control.finding.v1.Reference: event observation
message guardana.control.finding.v1.RulePackRef: pack_id version digest
message guardana.control.finding.v1.RuleResult: rule_id rule_version state why
message guardana.control.finding.v1.RunTreeMember: run_id parent_run_id
message guardana.control.finding.v1.SourceInDoubt: source_id state heartbeat_seconds
message guardana.control.finding.v1.SuperviseReport: schema_version tenant_id project_id run_id procedure read rules findings_written children run_tree sources_in_doubt egress
message guardana.control.v1.Finding: finding_id rule_id rule_version severity verdict request_id run_id evidence_refs framework_mappings recommended_action source confidence_permille
`
