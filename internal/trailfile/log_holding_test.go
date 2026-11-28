package trailfile

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// TestAHoldingOfUnknownIsNeverReadAsFree: a live segment ending in a line
// part written, in a log whose lock no reader can ask, is neither read nor
// exported as one no writer holds; with the lock there and free, the same
// bytes read as unheld and export as a partial tail.
func TestAHoldingOfUnknownIsNeverReadAsFree(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "log")
	l := openTestLog(t, logConfig(dir))
	appendTo(t, l, event(1))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	appendLive(t, dir, partialTail)
	tailReadAsUnheld(t, dir)

	lock := filepath.Join(dir, segmentlog.LockName)
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	if rep, err := ReadPath(dir, DefaultMaxLines); !errors.Is(err, recordlog.ErrHoldingUnknown) {
		t.Errorf("a read with the holding unknown: %+v, %v; want ErrHoldingUnknown", rep, err)
	}
	var out bytes.Buffer
	if _, err := ExportLog(dir, Query{Limit: 10}, &out); !errors.Is(err, recordlog.ErrHoldingUnknown) {
		t.Errorf("an export with the holding unknown: %v, want ErrHoldingUnknown\n%s", err, out.String())
	}
	if bytes.Contains(out.Bytes(), []byte(gapPartialTail)) {
		t.Errorf("the export reported the tail as a writer's leftovers:\n%s", out.String())
	}
}

// tailReadAsUnheld checks the log in dir, its lock free, reads and exports its
// partial tail as no writer's.
func tailReadAsUnheld(t *testing.T, dir string) {
	t.Helper()
	rep, err := ReadPath(dir, DefaultMaxLines)
	if err != nil || rep.Held || rep.Unread != int64(len(partialTail)) {
		t.Fatalf("with no writer: %+v, %v; want the tail read as unheld", rep, err)
	}
	var out bytes.Buffer
	tr, err := ExportLog(dir, Query{Limit: 10}, &out)
	if err != nil || tr.WriterHeld || tr.TailBytes != int64(len(partialTail)) || tr.Gaps != 1 ||
		!bytes.Contains(out.Bytes(), []byte(gapPartialTail)) {
		t.Fatalf("the export with no writer: %+v, %v\n%s\nwant the tail a partial-tail gap", tr, err, out.String())
	}
}
