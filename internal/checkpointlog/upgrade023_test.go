package checkpointlog

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/checkpointfile"
)

// golden023 is a collector's log as the v0.23.0 writer left it, with the
// generator beside it: plane-a's first checkpoint, its second with a key id
// led by the escape of a lone surrogate, and its second as signed.
var golden023 = filepath.Join("testdata", "upgrade-0.23", NestedDir)

// log023 is golden023 beside a trail directory, with the modes a log has.
func log023(t *testing.T) string {
	t.Helper()
	dir := spoolDir(t)
	if err := os.Mkdir(DirOf(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(golden023)
	if err != nil {
		t.Fatal(err)
	}
	lone := 0
	for _, e := range entries {
		raw, err := os.ReadFile(filepath.Join(golden023, e.Name())) //nolint:gosec // G304: a fixture beside this test
		if err != nil {
			t.Fatal(err)
		}
		lone += bytes.Count(raw, []byte(`"keyid":"\ud800`))
		if err := os.WriteFile(filepath.Join(DirOf(dir), e.Name()), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if lone != 1 {
		t.Fatalf("the 0.23 log holds %d key ids with a lone surrogate, want 1", lone)
	}
	return dir
}

// TestTheNewestOfALogOf023CountsALoneSurrogateUnverified: 0.23 took a
// checkpoint whose key id escapes half of a surrogate pair, so a log may hold
// one. It verifies under no key, and the read goes on past it.
func TestTheNewestOfALogOf023CountsALoneSurrogateUnverified(t *testing.T) {
	newest, skipped, err := ReadNewest(log023(t), wide, testKeys())
	if err != nil || len(newest) != 1 || newest[0].Sequence != 2 || len(newest[0].Lines) != 1 {
		t.Fatalf("ReadNewest = %+v, %v; want plane-a at 2 with one line", newest, err)
	}
	if !maps.Equal(skipped.Unverified, map[string]int{"plane-a": 1}) || skipped.Unnamed != 0 {
		t.Errorf("skipped %+v, want the one line unverified", skipped)
	}
}

// TestALogOf023IsExportedWhole: the export carries the line with the lone
// surrogate beside the two others, and reads back.
func TestALogOf023IsExportedWhole(t *testing.T) {
	var out bytes.Buffer
	if next, more, err := Export(&out, log023(t), 0, 10); err != nil || next != 3 || more {
		t.Fatalf("Export = %d, %v, %v; want all three", next, more, err)
	}
	if _, envs, _, err := checkpointfile.ReadExport(&out, 10); err != nil || len(envs) != 3 {
		t.Errorf("the export reads back as %d envelopes, %v; want 3", len(envs), err)
	}
}

// TestALogOf023IsInspectedOpenedAndPruned: an inspection, a writer's open and
// a prune take the log that holds the line.
func TestALogOf023IsInspectedOpenedAndPruned(t *testing.T) {
	dir := log023(t)
	in, err := Inspect(dir, collectorOf(planeA))
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	l := openAt(t, dir, collectorOf(planeA))
	for what, highest := range map[string]func() (Entry, bool){"Inspect": in.Highest, "Open": l.Highest} {
		if h, ok := highest(); !ok || h.Sequence != 2 {
			t.Errorf("%s: highest %+v, %v; want 2", what, h, ok)
		}
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := PruneDir(DirOf(dir), 2, func() time.Time { return t0 }); err != nil {
		t.Errorf("PruneDir over the line: %v", err)
	}
}
