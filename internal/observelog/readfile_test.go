package observelog

import (
	"bytes"
	"testing"

	observev1 "github.com/guardana/control/api/gen/go/guardana/control/observe/v1"
	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/observe"
)

// FuzzReadCommitted: whatever a file holds, the read either refuses it with
// an error that quotes none of it, or returns records the codec writes, kept
// and skipped later-minor lines together no more than the file has newlines,
// the last kept one an import report, and says a write is unclosed whenever
// the file does not end with one, kept or skipped.
func FuzzReadCommitted(f *testing.F) {
	f.Add(readGolden(f, "log.jsonl"))
	f.Add(readGolden(f, "log.resumed.jsonl"))
	f.Add([]byte(`{"importReport":{"schemaVersion":"0.1"}}` + "\n" + `{"obs`))
	f.Add([]byte(""))
	for _, b := range formatseeds.Files(f, "observation-records-and-log") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		read, err := readCommitted(bytes.NewReader(body), int64(len(body)))
		got := read.Records
		if err != nil {
			if bytes.ContainsAny([]byte(err.Error()), `"{`) {
				t.Fatalf("the error quotes the file: %q", err)
			}
			return
		}
		if len(got)+read.Newer > bytes.Count(body, []byte("\n")) {
			t.Fatalf("%d records and %d later-minor lines from %d newlines", len(got), read.Newer, bytes.Count(body, []byte("\n")))
		}
		if len(got) > 0 && got[len(got)-1].GetImportReport() == nil {
			t.Fatalf("the last record is no import report: %v", got[len(got)-1])
		}
		closedAtEnd := len(body) == 0 || body[len(body)-1] == '\n' && len(got)+read.Newer > 0
		if !read.Unclosed && !closedAtEnd {
			t.Fatalf("a body of %d bytes and %d records read as every write closed", len(body), len(got))
		}
		allEncode(t, got)
	})
}

// allEncode fails t unless the codec writes each of got.
func allEncode(t *testing.T, got []*observev1.Record) {
	t.Helper()
	for i, r := range got {
		if _, err := observe.MarshalLine(r); err != nil {
			t.Fatalf("record %d does not encode: %v", i, err)
		}
	}
}
