//go:build unix

package trailfile

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// trail024 is a trail 0.24.0's collector kept, a checkpoint log of its own
// nested in it, laid out with the modes a trail has.
func trail024(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "trail")
	from := filepath.Join("testdata", "upgrade-0.24", "trail")
	for _, sub := range []string{"", segmentlog.NestedDir} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
		entries, err := os.ReadDir(filepath.Join(from, sub))
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(from, sub, e.Name())) //nolint:gosec // G304: a fixture beside this test
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, sub, e.Name()), raw, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// sent024 is the four events the collector was sent, a line each.
func sent024(t *testing.T) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "otlp", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(raw, []byte("\n"))
	if len(lines) != 5 || len(lines[4]) != 0 {
		t.Fatalf("the events are %d lines, want 4", len(lines)-1)
	}
	return lines[:4]
}

// manifest024 is the log a collector that sealed each of the first two of
// sent and kept the last two live leaves, in the form no log id names.
func manifest024(sent [][]byte) recordlog.Manifest {
	size := func(lines ...[]byte) int64 { return int64(len(bytes.Join(lines, nil))) }
	sealed := time.Date(2026, time.December, 28, 18, 56, 38, 0, time.UTC)
	return recordlog.Manifest{Tenant: "tenant-1", Project: "proj-1", Retained: size(sent...),
		Segments: []recordlog.Segment{
			{Seq: 1, State: recordlog.StateSealed, Lines: 1, Bytes: size(sent[0]), First: sha256.Sum256(sent[0]), Last: sha256.Sum256(sent[0]),
				SealedAt: sealed, File: "segment-00000001.jsonl"},
			{Seq: 2, State: recordlog.StateSealed, Lines: 1, Bytes: size(sent[1]), First: sha256.Sum256(sent[1]), Last: sha256.Sum256(sent[1]),
				SealedAt: sealed, File: "segment-00000002.jsonl"},
		},
		Live: recordlog.Segment{Seq: 3, State: recordlog.StateLive, Lines: 2, Bytes: size(sent[2:]...), First: sha256.Sum256(sent[2]),
			Last: sha256.Sum256(sent[3]), File: "live.jsonl"}}
}

// TestATrail024WroteIsRead: the directory is judged as a writer's own, the
// manifest names the two segments sealed and the live one, and the export
// gives back every event sent, in order.
func TestATrail024WroteIsRead(t *testing.T) {
	dir, sent := trail024(t), sent024(t)
	if err := segmentlog.JudgeDir(dir, evidence.MaxLineBytes); err != nil {
		t.Errorf("JudgeDir: %v", err)
	}
	v, err := InspectLog(dir)
	if err != nil {
		t.Fatalf("InspectLog: %v", err)
	}
	if got, want := v.Manifest(), manifest024(sent); !reflect.DeepEqual(got, want) {
		t.Errorf("the manifest reads as\n%+v\nwant\n%+v", got, want)
	}
	if got := exported024(t, dir); !slices.EqualFunc(got, sent, func(a, b []byte) bool { return bytes.Equal(a, bytes.TrimSuffix(b, []byte("\n"))) }) {
		t.Errorf("the export holds\n%s\nwant\n%s", bytes.Join(got, []byte("\n")), bytes.Join(sent, nil))
	}
}

// exported024 is each event of the log in dir as its export writes it, a
// segment at a time; any other record of the export is fatal.
func exported024(t *testing.T, dir string) [][]byte {
	t.Helper()
	var events [][]byte
	cursor := ""
	for range 4 {
		var out bytes.Buffer
		tr, err := ExportLog(dir, Query{After: cursor, Limit: DefaultExportLimit}, &out)
		if err != nil {
			t.Fatalf("ExportLog after %q: %v", cursor, err)
		}
		for _, line := range bytes.Split(bytes.TrimSuffix(out.Bytes(), []byte("\n")), []byte("\n")) {
			var rec struct {
				Type  string          `json:"type"`
				Event json.RawMessage `json:"event"`
			}
			if err := json.Unmarshal(line, &rec); err != nil {
				t.Fatal(err)
			}
			switch rec.Type {
			case "header", "trailer":
			case "event":
				events = append(events, rec.Event)
			default:
				t.Fatalf("the export holds %s", line)
			}
		}
		if tr.EndReached {
			return events
		}
		cursor = tr.NextCursor
	}
	t.Fatal("the export of three segments did not end")
	return nil
}

// TestATrail024WroteIsAppendedTo: a collector opens the log and finds the
// same segments, takes an event it holds as held, and appends a new one to
// the live segment it was left.
func TestATrail024WroteIsAppendedTo(t *testing.T) {
	dir, sent := trail024(t), sent024(t)
	l, err := OpenLog(LogConfig{Dir: dir, Tenant: "tenant-1", Project: "proj-1", SegmentBytes: 1 << 20, MaxBytes: 1 << 21})
	if err != nil {
		t.Fatalf("OpenLog: %v", err)
	}
	t.Cleanup(func() { _ = l.Close() })
	if got, want := l.Manifest(), manifest024(sent); !reflect.DeepEqual(got, want) {
		t.Errorf("the writer finds\n%+v\nwant\n%+v", got, want)
	}
	held, err := evidence.DecodeJSONL(bytes.NewReader(sent[0]), 1)
	if err != nil {
		t.Fatal(err)
	}
	added := event(9)
	added.TenantId, added.ProjectId = "tenant-1", "proj-1"
	for _, ev := range [][]evidence.Line{evidencetest.LinesOf(t, held), evidencetest.LinesOf(t, []*controlv1.Event{added})} {
		if err := l.Append(t.Context(), ev); err != nil {
			t.Fatalf("Append: %v", err)
		}
	}
	if m := l.Manifest(); len(m.Segments) != 2 || m.Live.Lines != 3 {
		t.Errorf("the log holds %d sealed segments and %d live lines, want 2 and 3", len(m.Segments), m.Live.Lines)
	}
}
