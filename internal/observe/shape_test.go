package observe_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1"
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
	got := lineShape((&observev1.Record{}).ProtoReflect().Descriptor())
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

const pinnedShape = `enum guardana.control.observe.v1.Basis: BASIS_UNSPECIFIED=0 BASIS_NONE=1 BASIS_CLAIMED=2 BASIS_JOINED=3 BASIS_BOUND=4
enum guardana.control.observe.v1.CallerBasis: CALLER_BASIS_UNSPECIFIED=0 CALLER_BASIS_NONE=1 CALLER_BASIS_ADDRESS=2 CALLER_BASIS_AUTHENTICATED=3
enum guardana.control.observe.v1.Stage: STAGE_UNSPECIFIED=0 STAGE_PROPOSED=1 STAGE_STARTED=2 STAGE_COMPLETED=3 STAGE_FAILED=4 STAGE_INDIRECT=5
enum guardana.control.observe.v1.Status: STATUS_UNSPECIFIED=0 STATUS_UNSET=1 STATUS_OK=2 STATUS_ERROR=3
enum guardana.control.observe.v1.SubjectKind: SUBJECT_KIND_UNSPECIFIED=0 SUBJECT_KIND_TOOL=1 SUBJECT_KIND_MODEL=2 SUBJECT_KIND_AGENT=3 SUBJECT_KIND_CONNECTION=4 SUBJECT_KIND_PROCESS=5
enum guardana.control.observe.v1.Trust: TRUST_UNSPECIFIED=0 TRUST_SELF_REPORTED=1 TRUST_PLATFORM=2 TRUST_INDEPENDENT=3
message guardana.control.observe.v1.Connection: port method http_status bytes_sent bytes_received caller caller_basis
message guardana.control.observe.v1.Convention: name version
message guardana.control.observe.v1.Correlation: basis run_id trace_id span_id parent_span_id
message guardana.control.observe.v1.ImportCounts: read observed skipped duplicate conflict other_resource refused content_attributes_dropped reasoning_parts_dropped content_unparsed run_ids_dropped strings_dropped refused_by callers_dropped
message guardana.control.observe.v1.ImportReport: schema_version tenant_id project_id source received_time input_first_line_sha256 input_bytes counts earliest_event_time latest_event_time doubted_run_ids every_run_doubted
message guardana.control.observe.v1.Observation: schema_version observation_id tenant_id project_id source event_time received_time stage subject outcome correlation content_attributes_dropped connection process
message guardana.control.observe.v1.Outcome: status error_type
message guardana.control.observe.v1.Process: pid ppid user
message guardana.control.observe.v1.Record: observation import_report
message guardana.control.observe.v1.SourceRef: source_id descriptor_sha256 trust convention kind
message guardana.control.observe.v1.Subject: kind name operation provider server_address
`
