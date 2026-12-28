//go:build unix

package trailfile

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	evidencev1 "github.com/guardana/control/api/gen/go/guardana/control/evidence/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/checkpointlog"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/checkpoint"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/policykey"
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

// sealed024 is the chain a plane's evidence builder sealed and sent last.
const sealed024 = `{"eventId":"evt-5","kind":"EVENT_KIND_ACTION_PROPOSED","requestId":"req-3","projectId":"proj-1","tenantId":"tenant-1","occurredAt":"2026-03-01T12:00:00Z","schemaVersion":"1.0","enforcementMode":"ENFORCEMENT_MODE_OBSERVE"}
{"eventId":"evt-6","kind":"EVENT_KIND_POLICY_DECIDED","requestId":"req-3","projectId":"proj-1","tenantId":"tenant-1","occurredAt":"2026-03-01T12:01:00Z","schemaVersion":"1.0","enforcementMode":"ENFORCEMENT_MODE_OBSERVE","prevEventId":"evt-5","prevEventDigest":"sha256:472f4f10081cca3bb36e2ed775bace003ceb7659bed03a533772d77fae5be864"}
`

// sent024 is the six events the collector was sent, a line each.
func sent024(t *testing.T) [][]byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "otlp", "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.SplitAfter(append(raw, sealed024...), []byte("\n"))
	if len(lines) != 7 || len(lines[6]) != 0 {
		t.Fatalf("the events are %d lines, want 6", len(lines)-1)
	}
	return lines[:6]
}

// manifest024 is the log a collector that sealed each of the first two of
// sent and kept the others live leaves, in the form no log id names.
func manifest024(sent [][]byte) recordlog.Manifest {
	size := func(lines ...[]byte) int64 { return int64(len(bytes.Join(lines, nil))) }
	sealed := time.Date(2026, time.December, 28, 19, 51, 56, 0, time.UTC)
	return recordlog.Manifest{Tenant: "tenant-1", Project: "proj-1", Retained: size(sent...),
		Segments: []recordlog.Segment{
			{Seq: 1, State: recordlog.StateSealed, Lines: 1, Bytes: size(sent[0]), First: sha256.Sum256(sent[0]), Last: sha256.Sum256(sent[0]),
				SealedAt: sealed, File: "segment-00000001.jsonl"},
			{Seq: 2, State: recordlog.StateSealed, Lines: 1, Bytes: size(sent[1]), First: sha256.Sum256(sent[1]), Last: sha256.Sum256(sent[1]),
				SealedAt: sealed, File: "segment-00000002.jsonl"},
		},
		Live: recordlog.Segment{Seq: 3, State: recordlog.StateLive, Lines: 4, Bytes: size(sent[2:]...), First: sha256.Sum256(sent[2]),
			Last: sha256.Sum256(sent[5]), File: "live.jsonl"}}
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
	if m := l.Manifest(); len(m.Segments) != 2 || m.Live.Lines != 5 {
		t.Errorf("the log holds %d sealed segments and %d live lines, want 2 and 5", len(m.Segments), m.Live.Lines)
	}
}

// TestTheCheckpoints024WroteAreRead: the log nested in the trail is judged as
// a writer's own and holds the two checkpoints a plane sent, both verifying
// under its key, and each seals the chain the trail holds as it then stood.
func TestTheCheckpoints024WroteAreRead(t *testing.T) {
	dir, sent := trail024(t), sent024(t)
	if err := segmentlog.JudgeDir(checkpointlog.DirOf(dir), evidence.MaxLineBytes); err != nil {
		t.Errorf("JudgeDir: %v", err)
	}
	page, err := checkpointlog.ReadAfter(dir, 0, 10)
	if err != nil || len(page.Lines) != 2 || page.More {
		t.Fatalf("ReadAfter = %d lines, more %v, %v; want the two sent", len(page.Lines), page.More, err)
	}
	requireSeals024(t, page.Lines, sent)

	public := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x43}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	keys := map[string]checkpoint.Key{"plane-a": {ID: policykey.KeyID(public), Public: public}}
	newest, skipped, err := checkpointlog.ReadNewest(dir, checkpointlog.NewestBounds{Planes: 1, Lines: 1, Bytes: 1 << 20}, keys)
	if err != nil || len(newest) != 1 || newest[0].Sequence != 2 || !slices.EqualFunc(newest[0].Lines, page.Lines[1:], bytes.Equal) {
		t.Errorf("ReadNewest = %+v, %v; want plane-a at 2", newest, err)
	}
	if len(skipped.Unverified) != 0 || skipped.Unnamed != 0 {
		t.Errorf("skipped %+v, want both checkpoints verified", skipped)
	}
}

// requireSeals024 holds each checkpoint of lines to the one before it and to
// as much of the chain at the end of sent as was sent when it was signed.
func requireSeals024(t *testing.T, lines, sent [][]byte) {
	t.Helper()
	digest := func(i int) string { return evidence.LineDigest(bytes.TrimSuffix(sent[i], []byte("\n"))) }
	previous := ""
	for i, line := range lines {
		env, err := checkpointfile.ParseEnvelope(line)
		if err != nil {
			t.Fatal(err)
		}
		got, err := checkpoint.Decode(env.Payload)
		if err != nil {
			t.Fatal(err)
		}
		want := &evidencev1.Checkpoint{PlaneId: "plane-a", TenantId: "tenant-1", ProjectId: "proj-1", Sequence: uint64(i) + 1, PrevCheckpointDigest: previous,
			IssuedAt: timestamppb.New(time.Date(2026, time.March, 1, 12, i, 0, 0, time.UTC)),
			Seals:    []*evidencev1.Seal{{RequestId: "req-3", ChainStartDigest: digest(4), EventCount: uint64(i) + 1, LastLineDigest: digest(4 + i)}}}
		if !proto.Equal(got, want) {
			t.Errorf("checkpoint %d reads as\n%v\nwant\n%v", i+1, got, want)
		}
		previous = checkpoint.Digest(env.Payload)
	}
}
