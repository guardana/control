package findinglog

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/fieldmaskpb"
	"google.golang.org/protobuf/types/known/timestamppb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const otherSpelling = "not spelled as the writer spells it"

// respelled is one record spelled two ways: line as the writer writes it for
// a log of kind, and the same line with old replaced by with.
type respelled struct {
	kind      logKind
	line      string
	old, with string
}

// wholeSecondReport is egress03Record with its one connection at a whole
// second of an hour of one digit.
func wholeSecondReport() *findingv1.SuperviseReport {
	r := egress03Record()
	r.Egress[0].Connections[0].EventTime = &timestamppb.Timestamp{Seconds: 1791104400}
	return r
}

// detectorImport is the report of one batch of a detector outside the
// product.
func detectorImport() *findingv1.Record {
	return &findingv1.Record{Record: &findingv1.Record_ImportReport{ImportReport: &findingv1.ImportReport{
		SchemaVersion: "0.4", TenantId: "tenant-a", ProjectId: "project-a", DetectorId: "acme-scan",
		DescriptorDigest: descriptorDigest, DescriptorSerial: 3, BatchSequence: 1,
		BatchDigest: "sha256:4444444444444444444444444444444444444444444444444444444444444444",
		ImportedAt:  &timestamppb.Timestamp{Seconds: 1796212800}, FindingsWritten: 1}}}
}

func lineIn(t *testing.T, k logKind, r *findingv1.Record) string {
	t.Helper()
	b, err := marshalLineIn(k, r)
	mustDo(t, err)
	return string(b)
}

// TestARecordSpelledOtherwiseThanTheWriterSpellsItIsRefused: the JSON
// mapping reads a number, an enum, a timestamp and the order of members in
// several spellings and writes one of each. Each line here is one the
// mapping reads as the record of a line the writer wrote, so only its
// spelling can refuse it, and the reader names that.
func TestARecordSpelledOtherwiseThanTheWriterSpellsItIsRefused(t *testing.T) {
	egress := lineIn(t, kindFindings, reportRecord(egress03Record()))
	whole := lineIn(t, kindFindings, reportRecord(wholeSecondReport()))
	found := lineIn(t, kindFindings, findingRecord(finding(idA, confirmed, "repeated_denial")))
	imported := lineIn(t, kindDetector, detectorImport())
	number := func(e protoreflect.Enum) string { return strconv.Itoa(int(e.Number())) }
	const outOfOrder = "spelled out of the writer's order"
	for name, c := range map[string]struct {
		respelled
		want string
	}{
		"a time at offset zero":          {respelled{kindFindings, egress, `00.250Z"`, `00.250+00:00"`}, otherSpelling},
		"a time at another offset":       {respelled{kindFindings, egress, `T10:00:00.250Z"`, `T11:00:00.250+01:00"`}, otherSpelling},
		"a fraction of two digits":       {respelled{kindFindings, egress, `00.250Z"`, `00.25Z"`}, otherSpelling},
		"a fraction of six digits":       {respelled{kindFindings, egress, `00.250Z"`, `00.250000Z"`}, otherSpelling},
		"a fraction of nine digits":      {respelled{kindFindings, egress, `00.250Z"`, `00.250000000Z"`}, otherSpelling},
		"a fraction after a comma":       {respelled{kindFindings, egress, `00.250Z"`, `00,250Z"`}, otherSpelling},
		"an hour of one digit":           {respelled{kindFindings, whole, `T09:00:00Z"`, `T9:00:00Z"`}, otherSpelling},
		"a whole second with a fraction": {respelled{kindFindings, whole, `T09:00:00Z"`, `T09:00:00.000Z"`}, otherSpelling},
		"an import's time at an offset":  {respelled{kindDetector, imported, `:00Z"`, `:00+00:00"`}, otherSpelling},
		"a port as a string":             {respelled{kindFindings, egress, `"port":443`, `"port":"443"`}, otherSpelling},
		"a port with a fraction":         {respelled{kindFindings, egress, `"port":443`, `"port":443.0`}, otherSpelling},
		"a port with an exponent":        {respelled{kindFindings, egress, `"port":443`, `"port":4.43e2`}, otherSpelling},
		"a heartbeat as a string": {respelled{kindFindings, egress, `"state":"SOURCE_STATE_NEVER_HEARD","heartbeatSeconds":300`,
			`"state":"SOURCE_STATE_NEVER_HEARD","heartbeatSeconds":"300"`}, otherSpelling},
		"a count as a number":              {respelled{kindFindings, egress, `"attributed":"1"`, `"attributed":1`}, otherSpelling},
		"a count with a fraction":          {respelled{kindFindings, egress, `"attributed":"1"`, `"attributed":"1.0"`}, otherSpelling},
		"a count with an exponent":         {respelled{kindFindings, egress, `"attributed":"1"`, `"attributed":"1e0"`}, otherSpelling},
		"a map's count as a number":        {respelled{kindFindings, egress, `{"another run":"2"}`, `{"another run":2}`}, otherSpelling},
		"a map's count with a fraction":    {respelled{kindFindings, egress, `{"another run":"2"}`, `{"another run":"2.0"}`}, otherSpelling},
		"a serial as a number":             {respelled{kindDetector, imported, `"descriptorSerial":"3"`, `"descriptorSerial":3`}, otherSpelling},
		"a batch sequence with a fraction": {respelled{kindDetector, imported, `"batchSequence":"1"`, `"batchSequence":"1.0"`}, otherSpelling},
		"a source's state by its number": {respelled{kindFindings, egress, `"state":"SOURCE_STATE_NEVER_HEARD"`,
			`"state":` + number(findingv1.SourceState_SOURCE_STATE_NEVER_HEARD)}, otherSpelling},
		"an escalation by its number": {respelled{kindFindings, found, `"escalation":"ESCALATION_ALERT"`,
			`"escalation":` + number(findingv1.Escalation_ESCALATION_ALERT)}, otherSpelling},
		"the project before the tenant": {respelled{kindFindings, found, `"tenantId":"tenant-a","projectId":"project-a"`,
			`"projectId":"project-a","tenantId":"tenant-a"`}, outOfOrder},
		"a rule's version before its id": {respelled{kindFindings, egress, `"ruleId":"repeated_denial","ruleVersion":"1"`,
			`"ruleVersion":"1","ruleId":"repeated_denial"`}, outOfOrder},
		"a connection's host before its id": {respelled{kindFindings, egress, `"observationId":"obs-0123456789abcdef0123456789abcdef","host":"api.example.com"`,
			`"host":"api.example.com","observationId":"obs-0123456789abcdef0123456789abcdef"`}, outOfOrder},
	} {
		if strings.Count(c.line, c.old) != 1 {
			t.Fatalf("%s: the line holds %q %d times, want once", name, c.old, strings.Count(c.line, c.old))
		}
		other := strings.Replace(c.line, c.old, c.with, 1)
		as, same := &findingv1.Record{}, &findingv1.Record{}
		mustDo(t, protojson.Unmarshal([]byte(c.line), as))
		if err := protojson.Unmarshal([]byte(other), same); err != nil || !proto.Equal(as, same) {
			t.Fatalf("%s: the mapping reads another record, or none: %v", name, err)
		}
		if _, err := unmarshalLineIn(c.kind, []byte(c.line)); err != nil {
			t.Fatalf("%s: the writer's line: %v", name, err)
		}
		if got, err := unmarshalLineIn(c.kind, []byte(other)); err == nil || got != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: unmarshalLineIn = %v, %v; want a refusal saying %q", name, got, err, c.want)
		}
	}
}

// TestAMapsEntriesAreHeldToTheOrderOfTheirKeys: the writer writes a map's
// entries by key, so the same entries in another order are no line it wrote.
func TestAMapsEntriesAreHeldToTheOrderOfTheirKeys(t *testing.T) {
	r := report()
	r.Read.EventsLeftOut = map[string]uint64{"another run": 2, "before the run": 1, "Z": 3}
	l := line(t, reportRecord(r))
	const written = `{"Z":"3","another run":"2","before the run":"1"}`
	if strings.Count(l, written) != 1 {
		t.Fatalf("the writer's line %s does not hold %s once", l, written)
	}
	if _, err := unmarshalLine([]byte(l)); err != nil {
		t.Fatalf("the writer's line: %v", err)
	}
	for _, other := range []string{
		`{"another run":"2","Z":"3","before the run":"1"}`,
		`{"Z":"3","before the run":"1","another run":"2"}`,
	} {
		got, err := unmarshalLine([]byte(strings.Replace(l, written, other, 1)))
		if err == nil || got != nil || !strings.Contains(err.Error(), "entries spelled out of the writer's order") {
			t.Errorf("%s: unmarshalLine = %v, %v; want a refusal naming the order", other, got, err)
		}
	}
}

// TestTheReaderKnowsTheNumbersTheMappingWrites: for each kind of number a
// record holds, at the ends of its range, the spelling the reader holds a
// line to is the one the JSON mapping writes. A release of the mapping that
// spelled a value otherwise would fail here and in the two tests below, not
// on a log.
func TestTheReaderKnowsTheNumbersTheMappingWrites(t *testing.T) {
	value := func(m proto.Message) protoreflect.FieldDescriptor {
		return m.ProtoReflect().Descriptor().Fields().ByName("value")
	}
	for name, c := range map[string]struct {
		wrapper proto.Message
		v       protoreflect.Value
	}{
		"uint64 zero": {wrapperspb.UInt64(0), protoreflect.ValueOfUint64(0)},
		"uint64 max":  {wrapperspb.UInt64(math.MaxUint64), protoreflect.ValueOfUint64(math.MaxUint64)},
		"int64 min":   {wrapperspb.Int64(math.MinInt64), protoreflect.ValueOfInt64(math.MinInt64)},
		"int64 max":   {wrapperspb.Int64(math.MaxInt64), protoreflect.ValueOfInt64(math.MaxInt64)},
		"int64 minus": {wrapperspb.Int64(-1), protoreflect.ValueOfInt64(-1)},
		"uint32 zero": {wrapperspb.UInt32(0), protoreflect.ValueOfUint32(0)},
		"uint32 max":  {wrapperspb.UInt32(math.MaxUint32), protoreflect.ValueOfUint32(math.MaxUint32)},
		"true":        {wrapperspb.Bool(true), protoreflect.ValueOfBool(true)},
		"false":       {wrapperspb.Bool(false), protoreflect.ValueOfBool(false)},
	} {
		want, err := protojson.Marshal(c.wrapper)
		mustDo(t, err)
		if got, judged := writerSpelling(value(c.wrapper), c.v); !judged || got != string(want) {
			t.Errorf("%s: the reader holds %q (judged %v), the mapping writes %s", name, got, judged, want)
		}
	}
}

// TestTheReaderKnowsTheEnumsTheMappingWrites: a value with a name by its
// name, one without by its number.
func TestTheReaderKnowsTheEnumsTheMappingWrites(t *testing.T) {
	state := (&findingv1.SourceInDoubt{}).ProtoReflect().Descriptor().Fields().ByName("state")
	for name, n := range map[string]findingv1.SourceState{"a named state": findingv1.SourceState_SOURCE_STATE_SILENT, "a state with no name": 9999} {
		raw, err := protojson.Marshal(&findingv1.SourceInDoubt{State: n})
		mustDo(t, err)
		var members map[string]json.RawMessage
		mustDo(t, json.Unmarshal(raw, &members))
		if got, judged := writerSpelling(state, protoreflect.ValueOfEnum(n.Number())); !judged || got != string(members["state"]) {
			t.Errorf("%s: the reader holds %q (judged %v), the mapping writes %s", name, got, judged, members["state"])
		}
	}
}

// TestTheReaderKnowsTheTimesTheMappingWrites: at the ends of the range the
// mapping writes, before 1970, and with each length of fraction.
func TestTheReaderKnowsTheTimesTheMappingWrites(t *testing.T) {
	const day = 86400
	for _, at := range []*timestamppb.Timestamp{
		{Seconds: -62135596800}, {Seconds: 253402300799, Nanos: 999999999},
		{}, {Seconds: -1, Nanos: 500000000}, {Seconds: 951782400}, {Seconds: 951782400 + day - 1},
		{Seconds: 1791108000, Nanos: 1}, {Seconds: 1791108000, Nanos: 1000}, {Seconds: 1791108000, Nanos: 1000000},
		{Seconds: 1791108000, Nanos: 120000000}, {Seconds: 1791108000, Nanos: 123456000}, {Seconds: 1791108000, Nanos: 100000},
		{Seconds: 1791104400}, {Seconds: 1791108000, Nanos: 999999999},
	} {
		want, err := protojson.Marshal(at)
		mustDo(t, err)
		if got := timestampSpelling(at.ProtoReflect()); got != string(want) {
			t.Errorf("%d s %d ns: the reader holds %s, the mapping writes %s", at.GetSeconds(), at.GetNanos(), got, want)
		}
	}
}

// valueWalk visits every field a message reaches, counts by kind the values
// it met, and keeps what the reader would refuse in every line.
type valueWalk struct {
	seen    map[string]int
	done    map[protoreflect.FullName]bool
	refused []string
}

func newValueWalk() *valueWalk {
	return &valueWalk{seen: map[string]int{}, done: map[protoreflect.FullName]bool{}}
}

func (w *valueWalk) refuse(format string, a ...any) {
	w.refused = append(w.refused, fmt.Sprintf(format, a...))
}

func (w *valueWalk) message(md protoreflect.MessageDescriptor, path string) {
	if w.done[md.FullName()] {
		return
	}
	w.done[md.FullName()] = true
	for i := 0; i < md.Fields().Len(); i++ {
		w.field(md.Fields().Get(i), path)
	}
}

// spelledOwnWay reports whether md is a message the mapping writes as one
// value where it writes any other member by member.
func spelledOwnWay(md protoreflect.MessageDescriptor) bool {
	return md != nil && md.ParentFile().Package() == "google.protobuf"
}

// field descends through a message and judges any other value: a map's by
// the kind of its values, a list's by the kind of its items.
func (w *valueWalk) field(fd protoreflect.FieldDescriptor, path string) {
	at := path + "." + string(fd.Name())
	judge := fd
	timestamp := fd.Message() != nil && fd.Message().FullName() == "google.protobuf.Timestamp"
	switch {
	case fd.IsMap():
		if fd.MapKey().Kind() != protoreflect.StringKind {
			w.refuse("%s: a map keyed by %s, which the reader refuses", at, fd.MapKey().Kind())
		}
		judge = fd.MapValue()
		w.seen["map"]++
	case !timestamp && spelledOwnWay(fd.Message()):
		w.refuse("%s: a %s, which the mapping spells its own way and the reader refuses", at, fd.Message().FullName())
		return
	case fd.Message() != nil && !timestamp:
		w.message(fd.Message(), at)
		return
	case timestamp && fd.IsList():
		w.refuse("%s: a list of timestamps, which the reader refuses", at)
		return
	}
	kind, v := judge.Kind().String(), judge.Default()
	if judge.Message() != nil {
		kind, v = "timestamp", protoreflect.ValueOfMessage((&timestamppb.Timestamp{}).ProtoReflect())
	}
	w.seen[kind]++
	if _, judged := writerSpelling(judge, v); !judged {
		w.refuse("%s: a %s, for which the reader knows no spelling", at, judge.Kind())
	}
}

// TestEveryValueARecordHoldsHasASpellingTheReaderKnows walks every field a
// record reaches. A field of a kind the reader has no spelling for would be
// refused in every line that carries it, so adding one fails here first.
func TestEveryValueARecordHoldsHasASpellingTheReaderKnows(t *testing.T) {
	w := newValueWalk()
	w.message((&findingv1.Record{}).ProtoReflect().Descriptor(), "record")
	for _, refused := range w.refused {
		t.Error(refused)
	}
	for _, kind := range []string{"string", "enum", "uint32", "uint64", "int64", "timestamp", "map"} {
		if w.seen[kind] == 0 {
			t.Errorf("the walk met no %s; it reads the wrong tree", kind)
		}
	}
}

// held is a field w of a message made here, whose type is m's.
func held(t *testing.T, m proto.Message) protoreflect.FieldDescriptor {
	t.Helper()
	md := m.ProtoReflect().Descriptor()
	file, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name: proto.String("holder.proto"), Package: proto.String("holder"), Syntax: proto.String("proto3"),
		Dependency: []string{md.ParentFile().Path()},
		MessageType: []*descriptorpb.DescriptorProto{{Name: proto.String("Holder"), Field: []*descriptorpb.FieldDescriptorProto{{
			Name: proto.String("w"), JsonName: proto.String("w"), Number: proto.Int32(1),
			Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
			Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
			TypeName: proto.String("." + string(md.FullName())),
		}}}},
	}, protoregistry.GlobalFiles)
	if err != nil {
		t.Fatal(err)
	}
	return file.Messages().Get(0).Fields().Get(0)
}

// TestTheWalkRefusesAMessageTheMappingSpellsItsOwnWay: the mapping writes
// these messages as one value, not member by member, and the reader holds
// none of them to a spelling. The walk refuses each, though every member
// of each is of a kind the reader knows.
func TestTheWalkRefusesAMessageTheMappingSpellsItsOwnWay(t *testing.T) {
	for name, c := range map[string]struct {
		m   proto.Message
		raw string
	}{
		"a wrapped string": {wrapperspb.String("a"), `"a"`},
		"a wrapped uint64": {wrapperspb.UInt64(1), `"1"`},
		"a wrapped uint32": {wrapperspb.UInt32(1), `1`},
		"a wrapped bool":   {wrapperspb.Bool(true), `true`},
		"a field mask":     {&fieldmaskpb.FieldMask{Paths: []string{"a"}}, `"a"`},
	} {
		fd := held(t, c.m)
		w := newValueWalk()
		w.field(fd, "holder")
		if len(w.refused) != 1 || !strings.Contains(w.refused[0], "spells its own way") {
			t.Errorf("%s: the walk refuses %q, want it once for the mapping's own spelling", name, w.refused)
		}
		if err := checkWritten(json.RawMessage(c.raw), fd, protoreflect.ValueOfMessage(c.m.ProtoReflect())); err == nil {
			t.Errorf("%s: taken by the reader as %s", name, c.raw)
		}
	}
}

// TestAValueOfAKindNoRecordHoldsIsRefused: the reader knows the spelling of
// the kinds a record holds and of no other, so a value of another kind is
// refused whatever its spelling.
func TestAValueOfAKindNoRecordHoldsIsRefused(t *testing.T) {
	value := func(m proto.Message) protoreflect.FieldDescriptor {
		return m.ProtoReflect().Descriptor().Fields().ByName("value")
	}
	for name, c := range map[string]struct {
		fd  protoreflect.FieldDescriptor
		v   protoreflect.Value
		raw string
	}{
		"a double":  {value(wrapperspb.Double(1.5)), protoreflect.ValueOfFloat64(1.5), `1.5`},
		"a float":   {value(wrapperspb.Float(1.5)), protoreflect.ValueOfFloat32(1.5), `1.5`},
		"bytes":     {value(wrapperspb.Bytes([]byte("a"))), protoreflect.ValueOfBytes([]byte("a")), `"YQ=="`},
		"an int32":  {value(wrapperspb.Int32(1)), protoreflect.ValueOfInt32(1), `1`},
		"a message": {(&findingv1.Record{}).ProtoReflect().Descriptor().Fields().ByName("finding_record"), protoreflect.ValueOfMessage((&findingv1.FindingRecord{}).ProtoReflect()), `"x"`},
	} {
		if err := checkWritten(json.RawMessage(c.raw), c.fd, c.v); err == nil {
			t.Errorf("%s: taken, though the reader knows no spelling for it", name)
		}
	}
}
