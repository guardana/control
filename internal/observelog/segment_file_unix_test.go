//go:build unix

package observelog

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/guardana/control/internal/segmentlog"
)

// wantSegmentFile fails unless an export of the file at path, a segment of
// the log in dir, was refused naming that directory, with nothing written.
func wantSegmentFile(t *testing.T, what, path, dir string) {
	t.Helper()
	var out bytes.Buffer
	tr, err := ExportPath(path, Query{Limit: 10}, &out)
	if !errors.Is(err, ErrSegmentFile) || !strings.Contains(fmt.Sprint(err), strconv.Quote(dir)) || out.Len() != 0 {
		t.Errorf("ExportPath of %s = %+v, %v, %d bytes written; want ErrSegmentFile naming %q and nothing", what, tr, err, out.Len(), dir)
	}
}

// TestASegmentFileIsExportedOnlyAsItsLog: a segment named on its own would
// be exported as a whole single-file log, counting no segment pruned before
// it and judged by no binding of the log, so it is refused naming the log's
// directory; the live one, holding a report of another project after one of
// the log's own, and a sealed one with a later live one alike.
func TestASegmentFileIsExportedOnlyAsItsLog(t *testing.T) {
	other := report("2026-10-04T10:06:00Z")
	other.ProjectId = "project-b"
	live := logDir(t)
	rawLive(t, live, string(importReportLine(t, report("2026-10-04T10:05:00Z")))+string(importReportLine(t, other)))
	wantSegmentFile(t, "the live segment", filepath.Join(live, segmentlog.LiveName), live)

	sealed := logDir(t)
	handSealed(t, sealed, string(importReportLine(t, report("2026-10-04T10:05:00Z"))),
		string(importReportLine(t, report("2026-10-04T10:06:00Z"))))
	wantSegmentFile(t, "a sealed segment", filepath.Join(sealed, "segment-00000001.jsonl"), sealed)
	wantSegmentFile(t, "the live segment after a sealed one", filepath.Join(sealed, segmentlog.LiveName), sealed)
}

// TestAFileBesideOrphanSegmentsIsDamage: a file whose directory holds a
// segment no manifest names is damage whatever its name, the segment itself
// included; a file of any name alone in its directory is exported.
func TestAFileBesideOrphanSegmentsIsDamage(t *testing.T) {
	dir := logDir(t)
	line := string(importReportLine(t, report("2026-10-04T10:05:00Z")))
	writeFile(t, livePath(dir), line)
	writeFile(t, filepath.Join(dir, "copy.jsonl"), line)
	for _, name := range []string{segmentlog.LiveName, "copy.jsonl"} {
		var out bytes.Buffer
		if _, err := ExportPath(filepath.Join(dir, name), Query{Limit: 10}, &out); !errors.Is(err, ErrDamaged) ||
			!strings.Contains(fmt.Sprint(err), "no manifest names them") || out.Len() != 0 {
			t.Errorf("ExportPath of %s beside an orphan segment = %v, %d bytes written; want ErrDamaged naming the segments", name, err, out.Len())
		}
	}
	made := logDir(t)
	write(t, openLog(t, made), report("2026-10-04T10:05:00Z"), observation(spanA, "read_file", "2026-10-04T10:05:00Z"))
	alone := filepath.Join(logDir(t), "copy.jsonl")
	writeFile(t, alone, string(contents(t, livePath(made))))
	exportsTheSingleFile(t, alone)
}

// TestAnotherSpellingOfTheSingleFileIsJudgedByItsDirectory: on a volume
// that folds case, Observations.jsonl is the single file, so beside an
// orphan segment it is damage as observations.jsonl is.
func TestAnotherSpellingOfTheSingleFileIsJudgedByItsDirectory(t *testing.T) {
	dir := logDir(t)
	line := string(importReportLine(t, report("2026-10-04T10:05:00Z")))
	writeFile(t, livePath(dir), line)
	spelled := filepath.Join(dir, "Observations.jsonl")
	writeFile(t, spelled, line)
	if _, err := os.Lstat(filepath.Join(dir, FileName)); errors.Is(err, fs.ErrNotExist) {
		t.Skip("the volume is case-sensitive, so Observations.jsonl is not another spelling of " + FileName)
	}
	var out bytes.Buffer
	if _, err := ExportPath(spelled, Query{Limit: 10}, &out); !errors.Is(err, ErrDamaged) ||
		!strings.Contains(fmt.Sprint(err), "no manifest names them") || out.Len() != 0 {
		t.Errorf("ExportPath of Observations.jsonl beside an orphan segment = %v, %d bytes written; want ErrDamaged naming the segments", err, out.Len())
	}
}

// TestADirectoryHoldingBothFormsIsNotExported: a log of segments beside the
// single file is damage to an export of the directory, as it is to ReadDir.
func TestADirectoryHoldingBothFormsIsNotExported(t *testing.T) {
	dir := logDir(t)
	write(t, openLog(t, dir), report("2026-10-04T10:05:00Z"))
	writeFile(t, filepath.Join(dir, FileName), "")
	var out bytes.Buffer
	_, err := ExportPath(dir, Query{Limit: 10}, &out)
	if !errors.Is(err, ErrDamaged) || !strings.Contains(fmt.Sprint(err), "holds the single-file log and a log of segments") || out.Len() != 0 {
		t.Errorf("ExportPath of a directory holding both forms = %v, %d bytes written; want ErrDamaged naming both forms and nothing", err, out.Len())
	}
}
