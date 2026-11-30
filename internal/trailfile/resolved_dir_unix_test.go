//go:build unix

package trailfile

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/segmentlog"
)

// TestATrailPastALinkAsksTheLogItReadsWhetherItIsHeld: a trail log in a/log
// whose live segment ends in a partial line no writer holds, named
// <base>/b/link/../log while b/log, which the text cleans to, holds only an
// empty manifest, reads and exports that tail as no writer's: whether a
// writer holds the log is asked of the log read, never of a path.
func TestATrailPastALinkAsksTheLogItReadsWhetherItIsHeld(t *testing.T) {
	past := trailPastLink(t)
	rep, err := ReadPath(past, DefaultMaxLines)
	if err != nil || rep.Held || rep.Unread != int64(len(partialTail)) {
		t.Errorf("ReadPath past b/link = %+v, %v; want %d bytes no writer holds", rep, err, len(partialTail))
	}
	var out bytes.Buffer
	tr, err := ExportPath(past, Query{Limit: 10}, &out)
	if err != nil || tr.WriterHeld || tr.TailBytes != int64(len(partialTail)) || tr.Gaps != 1 ||
		!bytes.Contains(out.Bytes(), []byte(gapPartialTail)) {
		t.Errorf("ExportPath past b/link = %+v, %v\n%s\nwant the tail a partial-tail gap", tr, err, out.String())
	}
}

// trailPastLink is <base>/b/link/../log, reaching a/log, a trail log whose
// live segment ends in partialTail, while its text cleans to b/log, holding
// only an empty manifest.
func trailPastLink(t *testing.T) string {
	t.Helper()
	base := t.TempDir()
	for _, d := range []string{"a", "b", filepath.Join("b", "log")} {
		if err := os.Mkdir(filepath.Join(base, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	log := filepath.Join(base, "a", "log")
	l := openTestLog(t, logConfig(log))
	appendTo(t, l, event(1))
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	appendLive(t, log, partialTail)
	writeFile(t, filepath.Join(base, "b", "log", segmentlog.ManifestName), "")
	if err := os.Symlink(log, filepath.Join(base, "b", "link")); err != nil {
		t.Fatal(err)
	}
	return base + "/b/link/../log"
}
