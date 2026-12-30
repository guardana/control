package observe_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1"
	"github.com/guardana/control/internal/observe"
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

const (
	otherSpelling = "not spelled as the writer spells it"
	outOfOrder    = "spelled out of the writer's order"
)

func writtenLine(t *testing.T, r *observev1.Record) string {
	t.Helper()
	b, err := observe.MarshalLine(r)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// TestARecordSpelledOtherwiseThanTheWriterSpellsItIsRefused: the JSON
// mapping reads a number, an enum, a timestamp and the order of members in
// several spellings and writes one of each. Each line here passes the form
// check and reads, for an importer, as the record of a line the writer
// wrote, so only its spelling can refuse it as a line of a log.
func TestARecordSpelledOtherwiseThanTheWriterSpellsItIsRefused(t *testing.T) {
	lines := fixtureLines(t)
	obs := strings.TrimSuffix(string(lines[0]), "\n")
	rep := strings.TrimSuffix(string(lines[1]), "\n")
	conn, _, _ := strings.Cut(string(readTestdata(t, "connection.jsonl")), "\n")
	morning := fixtureObservation()
	morning.EventTime = ts("2026-10-04T09:00:00Z")
	early := writtenLine(t, obsRecord(morning))
	number := func(e protoreflect.Enum) string { return strconv.Itoa(int(e.Number())) }
	for name, c := range map[string]struct{ line, old, with, want string }{
		"a time at offset zero":           {obs, `10:00:00.250Z"`, `10:00:00.250+00:00"`, otherSpelling},
		"a time at another offset":        {obs, `T10:00:00.250Z"`, `T12:00:00.250+02:00"`, otherSpelling},
		"a fraction of two digits":        {obs, `10:00:00.250Z"`, `10:00:00.25Z"`, otherSpelling},
		"a fraction of six digits":        {obs, `10:00:00.250Z"`, `10:00:00.250000Z"`, otherSpelling},
		"a fraction after a comma":        {obs, `10:00:00.250Z"`, `10:00:00,250Z"`, otherSpelling},
		"a whole second with a fraction":  {obs, `10:05:00Z"`, `10:05:00.000Z"`, otherSpelling},
		"an hour of one digit":            {early, `T09:00:00Z"`, `T9:00:00Z"`, otherSpelling},
		"a 32-bit count as a string":      {obs, `"contentAttributesDropped":2`, `"contentAttributesDropped":"2"`, otherSpelling},
		"a 32-bit count with a fraction":  {obs, `"contentAttributesDropped":2`, `"contentAttributesDropped":2.0`, otherSpelling},
		"a 32-bit count with an exponent": {obs, `"contentAttributesDropped":2`, `"contentAttributesDropped":2e0`, otherSpelling},
		"a stage by its number":           {obs, `"stage":"STAGE_COMPLETED"`, `"stage":` + number(observev1.Stage_STAGE_COMPLETED), otherSpelling},
		"a count as a number":             {rep, `"inputBytes":"4096"`, `"inputBytes":4096`, otherSpelling},
		"a count with a fraction":         {rep, `"inputBytes":"4096"`, `"inputBytes":"4096.0"`, otherSpelling},
		"a count with an exponent":        {rep, `"inputBytes":"4096"`, `"inputBytes":"4.096e3"`, otherSpelling},
		"a map's count as a number":       {rep, `{"unmapped_operation":"1"}`, `{"unmapped_operation":1}`, otherSpelling},
		"a port as a string":              {conn, `"port":443`, `"port":"443"`, otherSpelling},
		"bytes sent as a number":          {conn, `"bytesSent":"1834"`, `"bytesSent":1834`, otherSpelling},
		"the project before the tenant":   {obs, `"tenantId":"tenant-a","projectId":"project-a"`, `"projectId":"project-a","tenantId":"tenant-a"`, outOfOrder},
		"a convention's version before its name": {obs, `"name":"opentelemetry.gen_ai","version":"1.41.0"`,
			`"version":"1.41.0","name":"opentelemetry.gen_ai"`, outOfOrder},
		"lines observed before lines read": {rep, `"read":"3","observed":"1"`, `"observed":"1","read":"3"`, outOfOrder},
	} {
		if strings.Count(c.line, c.old) != 1 {
			t.Fatalf("%s: the line holds %q %d times, want once", name, c.old, strings.Count(c.line, c.old))
		}
		other := []byte(strings.Replace(c.line, c.old, c.with, 1))
		as, err := observe.UnmarshalLine([]byte(c.line))
		if err != nil {
			t.Fatalf("%s: the writer's line: %v", name, err)
		}
		if same, err := observe.DecodeRecord(other); err != nil || !proto.Equal(as, same) {
			t.Fatalf("%s: an importer reads another record, or none: %v", name, err)
		}
		if err := observe.CheckLineForm(other); err != nil {
			t.Fatalf("%s: the form check alone refuses it: %v", name, err)
		}
		if got, err := observe.UnmarshalLine(other); !errors.Is(err, observe.ErrLine) || got != nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: UnmarshalLine = %v, %v; want ErrLine saying %q", name, got, err, c.want)
		}
	}
}

// TestAMapsEntriesAreHeldToTheOrderOfTheirKeys: the writer writes a map's
// entries by key, so the same entries in another order are no line it wrote.
func TestAMapsEntriesAreHeldToTheOrderOfTheirKeys(t *testing.T) {
	r := fixtureReport()
	r.Counts.Read, r.Counts.Skipped = 5, map[string]uint64{"unmapped_operation": 1, "Z": 1, "another_reason": 1}
	l := writtenLine(t, reportRecord(r))
	const written = `{"Z":"1","another_reason":"1","unmapped_operation":"1"}`
	if strings.Count(l, written) != 1 {
		t.Fatalf("the writer's line %s does not hold %s once", l, written)
	}
	if _, err := observe.UnmarshalLine([]byte(l)); err != nil {
		t.Fatalf("the writer's line: %v", err)
	}
	for _, other := range []string{
		`{"another_reason":"1","Z":"1","unmapped_operation":"1"}`,
		`{"Z":"1","unmapped_operation":"1","another_reason":"1"}`,
	} {
		got, err := observe.UnmarshalLine([]byte(strings.Replace(l, written, other, 1)))
		if !errors.Is(err, observe.ErrLine) || got != nil || !strings.Contains(err.Error(), "entries spelled out of the writer's order") {
			t.Errorf("%s: UnmarshalLine = %v, %v; want ErrLine naming the order", other, got, err)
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
		"uint32 zero": {wrapperspb.UInt32(0), protoreflect.ValueOfUint32(0)},
		"uint32 max":  {wrapperspb.UInt32(math.MaxUint32), protoreflect.ValueOfUint32(math.MaxUint32)},
		"true":        {wrapperspb.Bool(true), protoreflect.ValueOfBool(true)},
		"false":       {wrapperspb.Bool(false), protoreflect.ValueOfBool(false)},
	} {
		want, err := protojson.Marshal(c.wrapper)
		if err != nil {
			t.Fatal(err)
		}
		if got, judged := observe.WriterSpelling(value(c.wrapper), c.v); !judged || got != string(want) {
			t.Errorf("%s: the reader holds %q (judged %v), the mapping writes %s", name, got, judged, want)
		}
	}
}

// TestTheReaderKnowsTheEnumsTheMappingWrites: a value with a name by its
// name, one without by its number.
func TestTheReaderKnowsTheEnumsTheMappingWrites(t *testing.T) {
	stage := (&observev1.Observation{}).ProtoReflect().Descriptor().Fields().ByName("stage")
	for name, n := range map[string]observev1.Stage{"a named stage": observev1.Stage_STAGE_COMPLETED, "a stage with no name": 9999} {
		raw, err := protojson.Marshal(&observev1.Observation{Stage: n})
		if err != nil {
			t.Fatal(err)
		}
		var members map[string]json.RawMessage
		if err := json.Unmarshal(raw, &members); err != nil {
			t.Fatal(err)
		}
		if got, judged := observe.WriterSpelling(stage, protoreflect.ValueOfEnum(n.Number())); !judged || got != string(members["stage"]) {
			t.Errorf("%s: the reader holds %q (judged %v), the mapping writes %s", name, got, judged, members["stage"])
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
		if err != nil {
			t.Fatal(err)
		}
		if got := observe.TimestampSpelling(at.ProtoReflect()); got != string(want) {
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
	case fd.Message() != nil && fd.IsList():
		w.refuse("%s: a list of messages, which the reader refuses", at)
		return
	case !timestamp && spelledOwnWay(fd.Message()):
		w.refuse("%s: a %s, which the mapping spells its own way and the reader refuses", at, fd.Message().FullName())
		return
	case fd.Message() != nil && !timestamp:
		w.message(fd.Message(), at)
		return
	}
	kind, v := judge.Kind().String(), judge.Default()
	if judge.Message() != nil {
		kind, v = "timestamp", protoreflect.ValueOfMessage((&timestamppb.Timestamp{}).ProtoReflect())
	}
	w.seen[kind]++
	if _, judged := observe.WriterSpelling(judge, v); !judged {
		w.refuse("%s: a %s, for which the reader knows no spelling", at, judge.Kind())
	}
}

// TestEveryValueARecordHoldsHasASpellingTheReaderKnows walks every field a
// record reaches. A field of a kind the reader has no spelling for would be
// refused in every line that carries it, so adding one fails here first.
func TestEveryValueARecordHoldsHasASpellingTheReaderKnows(t *testing.T) {
	w := newValueWalk()
	w.message((&observev1.Record{}).ProtoReflect().Descriptor(), "record")
	for _, refused := range w.refused {
		t.Error(refused)
	}
	for _, kind := range []string{"string", "enum", "uint32", "uint64", "bool", "timestamp", "map"} {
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
		if err := observe.CheckWritten(json.RawMessage(c.raw), fd, protoreflect.ValueOfMessage(c.m.ProtoReflect())); err == nil {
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
		"an int64":  {value(wrapperspb.Int64(1)), protoreflect.ValueOfInt64(1), `"1"`},
		"a message": {(&observev1.Record{}).ProtoReflect().Descriptor().Fields().ByName("observation"), protoreflect.ValueOfMessage((&observev1.Observation{}).ProtoReflect()), `"x"`},
	} {
		if err := observe.CheckWritten(json.RawMessage(c.raw), c.fd, c.v); err == nil {
			t.Errorf("%s: taken, though the reader knows no spelling for it", name)
		}
	}
}

// TestALaterMinorsLineIsHeldToTheWritersSpelling: a later minor's writer
// spells what this build can name as this build's does, so a line of one
// spelled otherwise is damage, not a later line.
func TestALaterMinorsLineIsHeldToTheWritersSpelling(t *testing.T) {
	l11 := lineAt(t, "1.1", false)
	if u, ok := observe.UnreadLine([]byte(l11)); !ok || u.Version != "1.1" {
		t.Fatalf("the later line itself: %q, %t", u.Version, ok)
	}
	for name, c := range map[string]struct{ old, with string }{
		"a time at an offset":           {`10:05:00Z"`, `10:05:00+00:00"`},
		"a 32-bit count as a string":    {`"contentAttributesDropped":2`, `"contentAttributesDropped":"2"`},
		"a stage by its number":         {`"stage":"STAGE_COMPLETED"`, `"stage":` + strconv.Itoa(int(observev1.Stage_STAGE_COMPLETED))},
		"the project before the tenant": {`"tenantId":"tenant-a","projectId":"project-a"`, `"projectId":"project-a","tenantId":"tenant-a"`},
	} {
		if strings.Count(l11, c.old) != 1 {
			t.Fatalf("%s: the line holds %q %d times, want once", name, c.old, strings.Count(l11, c.old))
		}
		other := bytes.Replace([]byte(l11), []byte(c.old), []byte(c.with), 1)
		if u, ok := observe.UnreadLine(other); ok {
			t.Errorf("%s: read as a line of %q, want damage", name, u.Version)
		}
	}
}
