package otel

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/formatseeds"
)

var update = flag.Bool("update", false, "rewrite the fixtures of the logs request from what this tree's exporter writes")

// requestsWritten is the request the exporter sends for the events of
// testdata/otlp and the one it sends for the checkpoint envelope's fixture.
func requestsWritten(t *testing.T, testdata string) (events, checkpoints []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(testdata, "otlp", "events.jsonl")) //nolint:gosec // G304: a fixture of this repository
	if err != nil {
		t.Fatal(err)
	}
	var lines []evidence.Line
	for stored := range bytes.Lines(raw) {
		line, err := evidence.ParseLine(bytes.TrimSuffix(stored, []byte("\n")))
		if err != nil {
			t.Fatal(err)
		}
		lines = append(lines, line)
	}
	events, err = encode(lines)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := os.ReadFile(filepath.Join(testdata, "formats", "checkpoint-envelope", "read.json")) //nolint:gosec // G304: a fixture of this repository
	if err != nil {
		t.Fatal(err)
	}
	checkpoints, err = encodeCheckpoints([][]byte{bytes.TrimSuffix(envelope, []byte("\n"))})
	if err != nil {
		t.Fatal(err)
	}
	return events, checkpoints
}

// The logs request's fixtures are the bytes the exporter sends, and the same
// with a member the receiver does not know in one log record.
// go test ./adapters/otel -run TheExporterWrites -update makes them again.
func TestTheRequestFixturesAreWhatTheExporterWrites(t *testing.T) {
	testdata := filepath.Join("..", "..", "testdata")
	events, checkpoints := requestsWritten(t, testdata)
	const member = `"severityNumber"`
	for name, want := range map[string][]byte{
		"read/evidence.json":               events,
		"read/checkpoints.json":            checkpoints,
		"refuse-key-note/evidence.json":    bytes.Replace(events, []byte(member), []byte(`"note":"x",`+member), 1),
		"refuse-key-note/checkpoints.json": checkpoints,
	} {
		file := filepath.Join(testdata, "formats", "otlp-logs-request", filepath.FromSlash(name))
		if *update {
			if err := os.MkdirAll(filepath.Dir(file), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, want, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, want) { //nolint:gosec // G304: a fixture of this repository
			t.Errorf("%s holds %s, %v; the exporter writes %s", name, got, err, want)
		}
	}
}

// TestTheWorstRecordFitsInOneRequest: a record at the line bound whose
// identifier encoding/json escapes the most, as the exporter sends it alone,
// is under MaxRequestBytes and reads back as itself. A smaller bound would
// refuse it on every attempt and send it to the quarantine.
func TestTheWorstRecordFitsInOneRequest(t *testing.T) {
	ev := &controlv1.Event{EventId: "evt-1", Kind: controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED,
		RequestId: "req-1", ProjectId: "proj-1", TenantId: "tenant-1", SchemaVersion: evidence.SchemaVersion}
	var line bytes.Buffer
	if err := evidence.EncodeJSONL(&line, []*controlv1.Event{ev}); err != nil {
		t.Fatal(err)
	}
	// "runId":"" and the newline are not part of the line's room for the id.
	room := evidence.MaxLineBytes - (line.Len() - 1) - len(`,"runId":""`)
	ev.RunId = strings.Repeat("<", room)
	line.Reset()
	if err := evidence.EncodeJSONL(&line, []*controlv1.Event{ev}); err != nil {
		t.Fatalf("the record is not at the line bound: %v", err)
	}
	if line.Len()-1 != evidence.MaxLineBytes {
		t.Fatalf("the line is %d bytes, want exactly %d", line.Len()-1, evidence.MaxLineBytes)
	}
	body, err := encode(evidencetest.LinesOf(t, []*controlv1.Event{ev}))
	if err != nil {
		t.Fatal(err)
	}
	if len(body) <= 8*evidence.MaxLineBytes {
		t.Fatalf("the request is %d bytes; this case is meant to be the worst one", len(body))
	}
	if len(body) > MaxRequestBytes {
		t.Fatalf("one record at the line bound makes a request of %d bytes, over the bound of %d", len(body), MaxRequestBytes)
	}
	got, err := ReadRequest(body)
	if err != nil || len(got) != 1 || !proto.Equal(got[0].Event(), ev) || !bytes.Equal(got[0].Bytes(), bytes.TrimSuffix(line.Bytes(), []byte{'\n'})) {
		t.Fatalf("the worst record did not read back as itself: %v", err)
	}
}

// FuzzReadRequest: nothing the reader is handed makes it panic, and whatever
// it accepts the exporter's encoder writes back as a request it reads as the
// same lines, byte for byte.
func FuzzReadRequest(f *testing.F) {
	golden, err := os.ReadFile(filepath.Join("..", "..", "testdata", "otlp", "export_logs_request.json"))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(golden)
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"{\"eventId\":\"e\"}"},"severityNumber":9}]}]}]}`))
	f.Add([]byte(`{"resource_logs":[]}`))
	f.Add([]byte(`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"\ud800"}}]}]}]}`))
	for _, b := range formatseeds.Files(f, "otlp-logs-request") {
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		lines, err := ReadRequest(body)
		if err != nil {
			if lines != nil {
				t.Fatalf("a refusal returned %d lines", len(lines))
			}
			return
		}
		again, err := encode(lines)
		if err != nil {
			t.Fatalf("an accepted request's events do not encode: %v", err)
		}
		if len(again) > MaxRequestBytes {
			return
		}
		back, err := ReadRequest(again)
		if err != nil || len(back) != len(lines) {
			t.Fatalf("the encoder's request of accepted lines reads as %d lines, %v", len(back), err)
		}
		for i := range lines {
			if !bytes.Equal(lines[i].Bytes(), back[i].Bytes()) || !proto.Equal(lines[i].Event(), back[i].Event()) {
				t.Fatalf("line %d changed on the way round", i)
			}
		}
	})
}
