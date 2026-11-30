//go:build unix

package observelog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/lineexport"
	"github.com/guardana/control/internal/segmentlog"
)

// partialLine is the bytes a writer left after the live segment's last
// newline before it went away.
const partialLine = `{"observat`

// plantedPastLink is linkedBase with a log of one write in a/log, its live
// segment ending in partialLine no writer holds, and b/log holding only an
// empty manifest, so <base>/b/link/../log reaches a/log while its text,
// cleaned, names a directory whose live segment does not exist.
func plantedPastLink(t *testing.T) string {
	t.Helper()
	base := linkedBase(t)
	log := filepath.Join(base, "a", "log")
	l := openLog(t, log)
	write(t, l, report("2026-10-04T10:05:00Z"), observation(spanA, "read_file", "2026-10-04T10:05:00Z"))
	mustDo(t, l.Close())
	appendTo(t, livePath(log), partialLine)
	planted := filepath.Join(base, "b", "log")
	mustDo(t, os.Mkdir(planted, 0o700))
	writeFile(t, filepath.Join(planted, segmentlog.ManifestName), "")
	return base
}

// headerFile is the file the header, the first line of an export, names.
func headerFile(t *testing.T, export []byte) string {
	t.Helper()
	first, _, _ := bytes.Cut(export, []byte("\n"))
	var h struct {
		File string `json:"file"`
	}
	mustDo(t, json.Unmarshal(first, &h))
	return h.File
}

// TestAnExportPastALinkReadsTheDirectoryItJudges: an export of
// <base>/b/link/../log reads a/log, so its header names a/log's live segment
// and the partial line no writer holds is a gap, as when a/log is named,
// whatever b/log, which the text cleans to, holds or lacks.
func TestAnExportPastALinkReadsTheDirectoryItJudges(t *testing.T) {
	base := plantedPastLink(t)
	read := filepath.Join(base, "a", "log")
	exports := map[string]func(string, io.Writer) (lineexport.Trailer, error){
		"ExportPath": func(dir string, w io.Writer) (lineexport.Trailer, error) { return ExportPath(dir, Query{Limit: 10}, w) },
		"ExportLog":  func(dir string, w io.Writer) (lineexport.Trailer, error) { return ExportLog(dir, Query{Limit: 10}, w) },
	}
	for name, export := range exports {
		var direct, past bytes.Buffer
		if _, err := export(read, &direct); err != nil {
			t.Fatalf("%s of a/log = %v", name, err)
		}
		tr, err := export(base+"/b/link/../log", &past)
		if err != nil || tr.TailBytes != int64(len(partialLine)) || tr.WriterHeld || tr.Counts[lineexport.Gap] != 1 {
			t.Errorf("%s past b/link = %+v, %v; want %d tail bytes no writer holds, one gap", name, tr, err, len(partialLine))
		}
		if got := headerFile(t, past.Bytes()); got != livePath(read) {
			t.Errorf("%s past b/link: the header names %q, want %q", name, got, livePath(read))
		}
		if !bytes.Equal(past.Bytes(), direct.Bytes()) {
			t.Errorf("%s past b/link wrote\n%s\nwant what an export of a/log writes:\n%s", name, past.Bytes(), direct.Bytes())
		}
	}
}

// TestAReadPastALinkJudgesTheDirectoryItReads: ReadDir of
// <base>/b/link/../log judges a/log, a log of segments beside the single
// file, as damage, though b/log holds a manifest alone.
func TestAReadPastALinkJudgesTheDirectoryItReads(t *testing.T) {
	base := plantedPastLink(t)
	writeFile(t, filepath.Join(base, "a", "log", FileName), "")
	c, err := ReadDir(base + "/b/link/../log")
	if !errors.Is(err, ErrDamaged) || !strings.Contains(fmt.Sprint(err), "holds the single-file log and a log of segments") {
		t.Errorf("ReadDir past b/link = %d records, %v; want ErrDamaged naming both forms", len(c.Records), err)
	}
}

// TestAReadPastALinkCountsThePartialLine: ReadDir and ReadLog of
// <base>/b/link/../log read a/log, whose partial line leaves its last write
// unclosed; ReadLog takes every answer from the log it opened, never from a
// path.
func TestAReadPastALinkCountsThePartialLine(t *testing.T) {
	base := plantedPastLink(t)
	for name, read := range map[string]func(string) (Committed, error){"ReadDir": ReadDir, "ReadLog": ReadLog} {
		for _, dir := range []string{filepath.Join(base, "a", "log"), base + "/b/link/../log"} {
			c, err := read(dir)
			if err != nil || len(c.Records) != 2 || !c.Unclosed || c.Pruned != 0 {
				t.Errorf("%s of %s = %d records, unclosed %v, pruned %d, %v; want 2 records, unclosed",
					name, dir, len(c.Records), c.Unclosed, c.Pruned, err)
			}
		}
	}
}

// TestAMissingDirectoryHoldsNoLog: a directory that does not exist, and one
// a dangling link names, hold no log to a reader.
func TestAMissingDirectoryHoldsNoLog(t *testing.T) {
	base := t.TempDir()
	dangling := filepath.Join(base, "dangling")
	mustDo(t, os.Symlink(filepath.Join(base, "gone"), dangling))
	for _, dir := range []string{filepath.Join(base, "absent"), dangling} {
		if _, err := ReadDir(dir); !errors.Is(err, ErrNoLog) {
			t.Errorf("ReadDir of %s = %v, want ErrNoLog", dir, err)
		}
	}
}
