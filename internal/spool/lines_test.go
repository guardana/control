package spool_test

import (
	"bytes"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
)

// lineFailer is the part of a test, a benchmark or a property run the line
// helpers stop.
type lineFailer interface {
	Helper()
	Fatalf(format string, args ...any)
}

// lineOf is ev as the line a plane hands its sink, with no link: the bytes
// EncodeJSONL writes, without the line end. A nil ev is the zero Line, which
// holds no event.
func lineOf(t lineFailer, ev *controlv1.Event) evidence.Line {
	t.Helper()
	if ev == nil {
		return evidence.Line{}
	}
	var b bytes.Buffer
	if err := evidence.EncodeJSONL(&b, []*controlv1.Event{ev}); err != nil {
		t.Fatalf("encoding the event: %v", err)
	}
	line, err := evidence.ParseLine(bytes.TrimSuffix(b.Bytes(), []byte{'\n'}))
	if err != nil {
		t.Fatalf("reading the encoded line: %v", err)
	}
	return line
}

// linesOf is lineOf over events.
func linesOf(t lineFailer, events []*controlv1.Event) []evidence.Line {
	t.Helper()
	out := make([]evidence.Line, 0, len(events))
	for _, ev := range events {
		out = append(out, lineOf(t, ev))
	}
	return out
}
