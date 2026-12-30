package findinglog

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/reflect/protoreflect"
)

const timestampName protoreflect.FullName = "google.protobuf.Timestamp"

var errNotObject = errors.New("not a JSON object")

// spelled is one member of a JSON object: its name and its value's bytes.
type spelled struct {
	name string
	raw  json.RawMessage
}

// membersOf reads the members of the JSON object b in the order b spells
// them.
func membersOf(b []byte) ([]spelled, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if tok, err := dec.Token(); err != nil {
		return nil, err
	} else if tok != json.Delim('{') {
		return nil, errNotObject
	}
	var out []spelled
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		name, ok := tok.(string)
		if !ok {
			return nil, errNotObject
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return nil, err
		}
		out = append(out, spelled{name: name, raw: raw})
	}
	return out, nil
}

// checkWrittenMember holds raw, the spelling of m's member fd, to
// checkWritten's rule, each item of a list and each value of a map with it.
func checkWrittenMember(raw json.RawMessage, m protoreflect.Message, fd protoreflect.FieldDescriptor) error {
	switch {
	case fd.IsMap():
		return checkWrittenMap(raw, m.Get(fd).Map(), fd)
	case fd.IsList():
		return checkWrittenList(raw, m.Get(fd).List(), fd)
	}
	return checkWritten(raw, fd, m.Get(fd))
}

// checkWrittenMap holds each value of the map raw spells to checkWritten's
// rule, and its entries to the order of their keys, in which the writer
// writes them. The keys are strings, which checkLineForm judges.
func checkWrittenMap(raw json.RawMessage, held protoreflect.Map, fd protoreflect.FieldDescriptor) error {
	if fd.MapKey().Kind() != protoreflect.StringKind {
		return fieldError(fd.JSONName() + ": keyed by a kind this reader cannot hold to the writer's spelling")
	}
	entries, err := membersOf(raw)
	if err != nil {
		return err
	}
	for i, entry := range entries {
		if i > 0 && entry.name <= entries[i-1].name {
			return fieldError(fd.JSONName() + ": entries spelled out of the writer's order")
		}
		v := held.Get(protoreflect.ValueOfString(entry.name).MapKey())
		if !v.IsValid() {
			return fieldError(fd.JSONName() + ": an entry spelled that the record does not hold")
		}
		if err := checkWritten(entry.raw, fd.MapValue(), v); err != nil {
			return err
		}
	}
	return nil
}

// checkWrittenList holds each item of the list raw spells to checkWritten's
// rule.
func checkWrittenList(raw json.RawMessage, held protoreflect.List, fd protoreflect.FieldDescriptor) error {
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return err
	}
	if len(items) != held.Len() {
		return fieldError(fd.JSONName() + ": items spelled that the record does not hold")
	}
	for i, item := range items {
		if err := checkWritten(item, fd, held.Get(i)); err != nil {
			return err
		}
	}
	return nil
}

// checkWritten refuses raw, the spelling of a value v of fd, unless it is the
// one the writer has for v. protojson reads a number in several spellings, an
// enum by name or by number and a timestamp with any offset and fraction; it
// writes one of each. A value of a kind no record holds is refused, since
// nothing here knows its spelling.
func checkWritten(raw json.RawMessage, fd protoreflect.FieldDescriptor, v protoreflect.Value) error {
	want, judged := writerSpelling(fd, v)
	switch {
	case !judged:
		return fieldError(fd.JSONName() + ": of a kind this reader cannot hold to the writer's spelling")
	case want != "" && string(raw) != want:
		return fieldError(fd.JSONName() + ": not spelled as the writer spells it")
	}
	return nil
}

// writerSpelling is the writer's spelling of v, a value of fd; an empty one
// is a string, whose spelling checkLineForm judges. judged is false for a
// kind whose spelling this function does not know.
func writerSpelling(fd protoreflect.FieldDescriptor, v protoreflect.Value) (spelling string, judged bool) {
	switch fd.Kind() {
	case protoreflect.StringKind:
		return "", true
	case protoreflect.BoolKind:
		return strconv.FormatBool(v.Bool()), true
	case protoreflect.EnumKind:
		if named := fd.Enum().Values().ByNumber(v.Enum()); named != nil {
			return `"` + string(named.Name()) + `"`, true
		}
		return strconv.FormatInt(int64(v.Enum()), 10), true
	case protoreflect.Uint32Kind:
		return strconv.FormatUint(v.Uint(), 10), true
	case protoreflect.Int64Kind:
		return `"` + strconv.FormatInt(v.Int(), 10) + `"`, true
	case protoreflect.Uint64Kind:
		return `"` + strconv.FormatUint(v.Uint(), 10) + `"`, true
	case protoreflect.MessageKind:
		if fd.Message().FullName() == timestampName {
			return timestampSpelling(v.Message()), true
		}
	}
	return "", false
}

// timestampSpelling is the writer's spelling of a timestamp: UTC with a Z,
// and a fraction of no, three, six or nine digits, the fewest that hold it.
func timestampSpelling(m protoreflect.Message) string {
	fields := m.Descriptor().Fields()
	seconds, nanos := m.Get(fields.ByName("seconds")).Int(), m.Get(fields.ByName("nanos")).Int()
	s := time.Unix(seconds, nanos).UTC().Format("2006-01-02T15:04:05.000000000")
	s = strings.TrimSuffix(s, "000")
	s = strings.TrimSuffix(s, "000")
	s = strings.TrimSuffix(s, ".000")
	return `"` + s + `Z"`
}
