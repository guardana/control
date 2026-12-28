//go:build unix

package observelog

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/observe"
	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// log024 is an observation log 0.24.0's import wrote, laid out with the modes
// a log has: one import in a sealed segment, and in the live one its report
// again and a second import.
func log024(t *testing.T) string {
	t.Helper()
	dir := logDir(t)
	from := filepath.Join("testdata", "upgrade-0.24", "observations")
	entries, err := os.ReadDir(from)
	mustDo(t, err)
	mustDo(t, os.MkdirAll(dir, 0o700))
	for _, e := range entries {
		writeFile(t, filepath.Join(dir, e.Name()), string(contents(t, filepath.Join(from, e.Name()))))
	}
	return dir
}

// said024 is what each record of the log says, in order: the span, the kind,
// the name and the outcome of an observation, and what a report counted.
var said024 = []string{
	"4bf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90001 SUBJECT_KIND_TOOL read_file STATUS_OK 2026-10-04T10:00:00.25Z",
	"4bf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90002 SUBJECT_KIND_MODEL model-a STATUS_UNSET 2026-10-04T10:00:01.5Z",
	"4bf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90003 SUBJECT_KIND_AGENT support STATUS_ERROR 2026-10-04T10:00:02Z",
	"5bf92f3577b34da6a3ce929d0e0e4737/00f067aa0ba9000a SUBJECT_KIND_AGENT planner STATUS_UNSET 2026-10-04T10:00:03Z",
	"report of agent-runtime: 10 read, 4 observed, 3 of another resource",
	"report of agent-runtime: 10 read, 4 observed, 3 of another resource",
	"4cf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90001 SUBJECT_KIND_TOOL read_file STATUS_OK 2026-10-04T10:00:00.25Z",
	"4cf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90002 SUBJECT_KIND_MODEL model-a STATUS_UNSET 2026-10-04T10:00:01.5Z",
	"4cf92f3577b34da6a3ce929d0e0e4736/00f067aa0ba90003 SUBJECT_KIND_AGENT support STATUS_ERROR 2026-10-04T10:00:02Z",
	"5cf92f3577b34da6a3ce929d0e0e4737/00f067aa0ba9000a SUBJECT_KIND_AGENT planner STATUS_UNSET 2026-10-04T10:00:03Z",
	"report of agent-runtime: 10 read, 4 observed, 3 of another resource",
}

// TestALog024WroteIsRead: the directory is judged as a writer's own, the
// manifest names the log, its kind, the segment sealed and the live one, the
// records read back are those the two imports wrote, and a writer opens it.
func TestALog024WroteIsRead(t *testing.T) {
	dir := log024(t)
	mustDo(t, segmentlog.JudgeDir(dir, observe.MaxLineBytes))
	v, err := segmentlog.Inspect(recordConfig(dir))
	mustDo(t, err)
	if got, want := v.Manifest(), manifest024(t, dir); !reflect.DeepEqual(got, want) {
		t.Errorf("the manifest reads as\n%+v\nwant\n%+v", got, want)
	}
	c, err := ReadDir(dir)
	mustDo(t, err)
	if c.Unclosed || c.Pruned != 0 || c.Newer != 0 {
		t.Errorf("read unclosed %v, %d pruned, %d newer; want a whole log", c.Unclosed, c.Pruned, c.Newer)
	}
	var said []string
	for _, r := range c.Records {
		if o := r.GetObservation(); o != nil {
			said = append(said, fmt.Sprintf("%s/%s %s %s %s %s", o.GetCorrelation().GetTraceId(), o.GetCorrelation().GetSpanId(), o.GetSubject().GetKind(),
				o.GetSubject().GetName(), o.GetOutcome().GetStatus(), o.GetEventTime().AsTime().Format(time.RFC3339Nano)))
			continue
		}
		n := r.GetImportReport().GetCounts()
		said = append(said, fmt.Sprintf("report of %s: %d read, %d observed, %d of another resource", r.GetImportReport().GetSource().GetSourceId(),
			n.GetRead(), n.GetObserved(), n.GetOtherResource()))
	}
	if !slices.Equal(said, said024) {
		t.Errorf("the log says\n%s\nwant\n%s", strings.Join(said, "\n"), strings.Join(said024, "\n"))
	}
	l, err := Open(cfg(dir))
	mustDo(t, err)
	mustDo(t, l.Close())
}

// manifest024 is the log log024 lays out, its digests and sizes taken from
// the lines of its two files.
func manifest024(t *testing.T, dir string) recordlog.Manifest {
	t.Helper()
	first, live := contents(t, filepath.Join(dir, "segment-00000001.jsonl")), contents(t, filepath.Join(dir, "live.jsonl"))
	segment := func(raw []byte, seq int, state recordlog.State, file string) recordlog.Segment {
		lines := strings.SplitAfter(strings.TrimSuffix(string(raw), "\n"), "\n")
		return recordlog.Segment{Seq: seq, State: state, Lines: int64(len(lines)), Bytes: int64(len(raw)), File: file,
			First: sha256.Sum256([]byte(lines[0])), Last: sha256.Sum256([]byte(lines[len(lines)-1] + "\n"))}
	}
	sealed := segment(first, 1, recordlog.StateSealed, "segment-00000001.jsonl")
	sealed.SealedAt = time.Date(2026, time.December, 28, 18, 56, 43, 0, time.UTC)
	return recordlog.Manifest{Tenant: "tenant-a", Project: "project-a", LogID: "log-e63b742aa9d99a9f168992ab21f947ac", LogKind: "observations",
		Segments: []recordlog.Segment{sealed}, Live: segment(live, 2, recordlog.StateLive, "live.jsonl"), Retained: int64(len(first) + len(live))}
}
