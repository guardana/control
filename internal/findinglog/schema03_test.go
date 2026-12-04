package findinglog

import (
	"errors"
	"slices"
	"strings"
	"testing"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/timestamppb"
)

// report02File is report.proto as a build that reads "0.2" declared it: no
// egress member, and so no import of the timestamp it alone carries.
func report02File(t *testing.T) *descriptorpb.FileDescriptorProto {
	t.Helper()
	report := protodesc.ToFileDescriptorProto(findingv1alpha1.File_guardana_control_finding_v1alpha1_report_proto)
	report.MessageType = dropMessage(dropMessage(report.MessageType, "EgressOfRun"), "AttributedConnection")
	dropFields(t, report.MessageType, "SuperviseReport", "egress")
	report.Dependency = slices.DeleteFunc(report.Dependency, func(d string) bool { return d == "google/protobuf/timestamp.proto" })
	return report
}

// egress03Record is a report of "0.3": sources02Record with one egress
// source that saw two connections of the run and listed one of them.
func egress03Record() *findingv1alpha1.SuperviseReport {
	r := sources02Record()
	r.SchemaVersion = "0.3"
	r.Egress = []*findingv1alpha1.EgressOfRun{
		{SourceId: "egress-proxy", Attributed: 2, OutsideWindow: 1, UnknownRun: 1, Connections: []*findingv1alpha1.AttributedConnection{
			{ObservationId: "obs-0123456789abcdef0123456789abcdef", Host: "api.example.com", Port: 443, EventTime: &timestamppb.Timestamp{Seconds: 1791108000, Nanos: 250000000}},
		}},
		{SourceId: "quiet-proxy"},
	}
	return r
}

// TestAReportOfEgressIsSchema03: a report naming what an egress source saw
// of its run is "0.3", round-trips, and is refused on both sides at any other
// version, as is a "0.3" report or finding with no member of "0.3".
func TestAReportOfEgressIsSchema03(t *testing.T) {
	r := reportRecord(egress03Record())
	back, err := unmarshalLine([]byte(line(t, r)))
	if err != nil || !proto.Equal(back, r) {
		t.Fatalf("the 0.3 report reads back as %v, %v", back, err)
	}
	tree := changeReport(report02Record(), func(r *findingv1alpha1.SuperviseReport) {
		r.SchemaVersion, r.Egress = "0.3", egress03Record().Egress
	})
	if _, err := unmarshalLine([]byte(line(t, reportRecord(tree)))); err != nil {
		t.Fatalf("a 0.3 report of a tree: %v", err)
	}
	cases := map[string]struct {
		r     *findingv1alpha1.Record
		field string
	}{
		"a 0.2 report with egress": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.SchemaVersion = "0.2" })), "egress"},
		"a 0.1 report with egress alone": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) {
			r.SchemaVersion, r.SourcesInDoubt = "0.1", nil
		})), "egress"},
		"a 0.3 report with none":    {reportRecord(changeReport(sources02Record(), func(r *findingv1alpha1.SuperviseReport) { r.SchemaVersion = "0.3" })), "schema_version"},
		"a 0.3 bare report":         {reportRecord(changeReport(report(), func(r *findingv1alpha1.SuperviseReport) { r.SchemaVersion = "0.3" })), "schema_version"},
		"a 0.3 cut":                 {findingRecord(change02(func(f *findingv1alpha1.FindingRecord) { f.SchemaVersion, f.RefsLeftOut = "0.3", 1 })), "schema_version"},
		"a 0.4 report":              {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.SchemaVersion = "0.4" })), "schema_version"},
		"a source of no id":         {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.Egress[1].SourceId = "" })), "egress.source_id"},
		"fewer counted than listed": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.Egress[0].Attributed = 0 })), "egress.attributed"},
		"an id of another form": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) {
			r.Egress[0].Connections[0].ObservationId = "obs-1"
		})), "egress.connections.observation_id"},
		"a connection of no host": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.Egress[0].Connections[0].Host = "" })), "egress.connections.host"},
		"a connection of no time": {reportRecord(changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) {
			r.Egress[0].Connections[0].EventTime = nil
		})), "egress.connections.event_time"},
	}
	for name, c := range cases {
		if _, err := marshalLine(c.r); err == nil || !strings.HasPrefix(err.Error(), c.field+":") {
			t.Errorf("%s: the writer: %v; want a refusal naming %s", name, err, c.field)
		}
		var fe fieldError
		if _, err := unmarshalLine(forge(t, c.r)); !errors.As(err, &fe) || !strings.HasPrefix(err.Error(), c.field+":") {
			t.Errorf("%s: the reader: %v; want a refusal naming %s", name, err, c.field)
		}
	}
	listedAsCounted := changeReport(egress03Record(), func(r *findingv1alpha1.SuperviseReport) { r.Egress[0].Attributed = 1 })
	if _, err := marshalLine(reportRecord(listedAsCounted)); err != nil {
		t.Errorf("as many counted as listed: %v", err)
	}
}

// TestAStrictDecoderOfSchema02RefusesEgress: the strict decoder of a build
// that reads "0.2" refuses a report naming egress and still decodes every
// "0.2" report, so such a build never takes a "0.3" report for one that saw
// no connection.
func TestAStrictDecoderOfSchema02RefusesEgress(t *testing.T) {
	fd, err := protodesc.NewFile(report02File(t), &protoregistry.Files{})
	mustDo(t, err)
	read := func(line string) error {
		m := dynamicpb.NewMessage(fd.Messages().ByName("SuperviseReport"))
		inner := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(line), `{"superviseReport":`), "}")
		return (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal([]byte(inner), m)
	}
	for _, l := range []string{report02, sources02} {
		if err := read(l); err != nil {
			t.Fatalf("the 0.2 decoder refuses %s: %v", l, err)
		}
	}
	if err := read(line(t, reportRecord(egress03Record()))); err == nil || !strings.Contains(err.Error(), `unknown field "egress"`) {
		t.Errorf("the 0.2 decoder on a 0.3 report: %v; want it to refuse egress", err)
	}
}
