package findinglog

import (
	"bytes"
	"strings"
	"testing"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"github.com/guardana/control/internal/formatseeds"
	"google.golang.org/protobuf/proto"
)

// FuzzReadLog: whatever a file holds, the reader returns whole writes only,
// each ending with its report, after at most one header, each with the line
// the writer writes for it, and every record it returns the writer writes
// again into a log the reader reads back the same.
func FuzzReadLog(f *testing.F) {
	a := line(f, findingRecord(finding(idA, confirmed, "repeated_denial")))
	b := line(f, findingRecord(finding(idB, suspected, "a\u0085b\u202ec")))
	r := line(f, writtenReport(1))
	f.Add([]byte(header02 + a + r + b + r))
	f.Add([]byte(header02 + a))
	f.Add([]byte(finding02 + report02))
	f.Add([]byte(a + r + b + r))
	f.Add([]byte(a + r + b + r[:30]))
	f.Add([]byte(a + b))
	f.Add([]byte("{}\n\r\n\n"))
	f.Add([]byte(""))
	e := line(f, reportRecord(egress03Record()))
	f.Add([]byte(e))
	f.Add([]byte(strings.Replace(e, `T10:00:00.250Z"`, `T10:00:00.25+00:00"`, 1)))
	f.Add([]byte(strings.Replace(e, `"attributed":"1"`, `"attributed":1`, 1)))
	f.Add([]byte(strings.Replace(e, `"tenantId":"tenant-a","projectId":"project-a"`, `"projectId":"project-a","tenantId":"tenant-a"`, 1)))
	f.Add([]byte(`{"superviseReport":{"schemaVersion":"0.3","tenantId":"0","projectId":"0","runId":"run-00000000000000000000000000000000",` +
		`"egress":[{"sourceId":"0","connections":[{"observationId":"obs-00000000000000000000000000000000","host":"0",` +
		`"eventTime":"0001-10-01T0:00:00Z"}],"attributed":"1"}]}}` + "\n"))
	for _, b := range formatseeds.Files(f, "finding-records-and-log") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		c, committed, err := readCommitted(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			return
		}
		got := c.Records
		if len(c.Lines) != len(got) {
			t.Fatalf("%d lines for %d records", len(c.Lines), len(got))
		}
		if committed < 0 || committed > int64(len(body)) {
			t.Fatalf("the committed writes end at %d of %d bytes", committed, len(body))
		}
		wholeWrites(t, got)
		again := rewritten(t, c)
		read, end, err := readCommitted(bytes.NewReader(again), int64(len(again)))
		back := read.Records
		if err != nil || len(back) != len(got) || end != int64(len(again)) {
			t.Fatalf("the rewritten log reads as %d records ending at %d, %v; want %d ending at %d", len(back), end, err, len(got), len(again))
		}
		for i := range got {
			if !proto.Equal(back[i], got[i]) {
				t.Fatalf("record %d reads back as %v, want %v", i, back[i], got[i])
			}
		}
	})
}

// wholeWrites fails t unless got is at most one header, then whole writes,
// the last of them ending with its report.
func wholeWrites(t *testing.T, got []*findingv1.Record) {
	t.Helper()
	writes := got
	if len(got) > 0 && got[0].GetLogHeader() != nil {
		writes = got[1:]
	}
	if len(writes) > 0 && writes[len(writes)-1].GetSuperviseReport() == nil {
		t.Fatalf("the last record returned is no report: %v", writes[len(writes)-1])
	}
	for _, rec := range writes {
		if rec.GetLogHeader() != nil {
			t.Fatalf("a header after the first record: %v", got)
		}
	}
}

// rewritten is what the writer writes for the records c holds, which must be
// the lines c holds for them.
func rewritten(t *testing.T, c Committed) []byte {
	t.Helper()
	var again []byte
	for _, rec := range c.Records {
		l, err := marshalLine(rec)
		if err != nil {
			t.Fatalf("the writer refuses a record the reader returned: %v", err)
		}
		again = append(again, l...)
	}
	if !bytes.Equal(again, bytes.Join(c.Lines, nil)) {
		t.Fatalf("the lines read are not the lines the writer writes for their records")
	}
	return again
}
