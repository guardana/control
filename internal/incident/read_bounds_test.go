package incident_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/guardana/control/internal/incident"
)

// TestTheReaderTakesAPackageAtItsBoundsAndNoMore: a package of exactly
// MaxBytes bytes is read and the same package one byte longer is refused,
// and so are a package of exactly MaxRecords lines and the same package
// with one more checkpoint its trailer counts.
func TestTheReaderTakesAPackageAtItsBoundsAndNoMore(t *testing.T) {
	in := fullInput()
	short := mustExport(t, in)
	in.Trail.File = strings.Repeat("x", len(in.Trail.File)+incident.MaxBytes-len(short))
	atBytes := mustExport(t, in)
	if len(atBytes) != incident.MaxBytes {
		t.Fatalf("the padded package is %d bytes, want %d", len(atBytes), incident.MaxBytes)
	}
	if _, err := incident.Read(atBytes); err != nil {
		t.Errorf("a package of exactly %d bytes: %v", incident.MaxBytes, err)
	}
	pastBytes := bytes.Replace(atBytes, []byte(`"file":"x`), []byte(`"file":"xx`), 1)
	if _, err := incident.Read(pastBytes); len(pastBytes) != incident.MaxBytes+1 || !errors.Is(err, incident.ErrPackage) {
		t.Errorf("a package of %d bytes: %v, want the package refused", len(pastBytes), err)
	}

	others := bytes.Count(short, []byte("\n")) - 1
	n := incident.MaxRecords - others
	atLines := mustExport(t, manyCheckpoints(n))
	if got := bytes.Count(atLines, []byte("\n")); got != incident.MaxRecords {
		t.Fatalf("the package of %d checkpoints is %d lines, want %d", n, got, incident.MaxRecords)
	}
	if _, err := incident.Read(atLines); err != nil {
		t.Errorf("a package of exactly %d lines: %v", incident.MaxRecords, err)
	}
	lines := strings.SplitAfter(string(atLines), "\n")
	trailer, checkpoint := lines[len(lines)-2], lines[len(lines)-3]
	if !strings.Contains(checkpoint, `"type":"checkpoint"`) || !strings.Contains(trailer, fmt.Sprintf(`"checkpoints":%d,`, n)) {
		t.Fatalf("the last records are %q and %q, want a checkpoint and a trailer counting %d", checkpoint, trailer, n)
	}
	more := strings.Replace(trailer, fmt.Sprintf(`"checkpoints":%d,`, n), fmt.Sprintf(`"checkpoints":%d,`, n+1), 1)
	pastLines := strings.Join(lines[:len(lines)-2], "") + checkpoint + more
	if _, err := incident.Read([]byte(pastLines)); strings.Count(pastLines, "\n") != incident.MaxRecords+1 || !errors.Is(err, incident.ErrPackage) {
		t.Errorf("a package of %d lines its trailer counts: %v, want the package refused", strings.Count(pastLines, "\n"), err)
	}
}

// TestAPresetRefusalIsCutAtItsBounds: the decoder's text is whole up to 512
// bytes, and a name the format does not spell, a kind and a record kind up to
// 64; one byte more and the first loses its middle and the others their end,
// each marking the cut.
func TestAPresetRefusalIsCutAtItsBounds(t *testing.T) {
	n := func(times int) string { return strings.Repeat("n", times) }
	upper := func(times int) string { return strings.Repeat("N", times) }
	const id, kind, record = `"preset_id":"p",`, `"incident-preset/v1alpha1"`, `"decision"`
	for name, c := range map[string]struct{ old, new, says string }{
		"a text of 512 bytes":       {id, id + `"` + n(490) + `":1,`, `json: unknown field "` + n(490) + `";`},
		"a text of 513 bytes":       {id, id + `"` + n(491) + `":1,`, `json: unknown field "` + n(233) + "..." + n(253) + `";`},
		"a name of 64 bytes":        {id, id + `"` + upper(64) + `":1,`, `the member "` + upper(64) + `" is not one`},
		"a name of 65 bytes":        {id, id + `"` + upper(65) + `":1,`, `the member "` + upper(64) + `..." is not one`},
		"a kind of 64 bytes":        {kind, `"` + n(64) + `"`, `kind "` + n(64) + `", want`},
		"a kind of 65 bytes":        {kind, `"` + n(65) + `"`, `kind "` + n(64) + `...", want`},
		"a record kind of 64 bytes": {record, `"` + n(64) + `"`, `record kind "` + n(64) + `" is not one`},
		"a record kind of 65 bytes": {record, `"` + n(65) + `"`, `record kind "` + n(64) + `..." is not one`},
	} {
		doc := strings.Replace(smallPreset, c.old, c.new, 1)
		if _, err := incident.ReadPreset([]byte(doc)); !errors.Is(err, incident.ErrPreset) || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: ReadPreset = %v, want ErrPreset saying %q", name, err, c.says)
		}
	}
}

// TestAPackageRefusalIsCutAtItsBounds: a kind, a record type, an input's id
// and the input a record names are each quoted whole up to 64 bytes and lose
// their end past them.
func TestAPackageRefusalIsCutAtItsBounds(t *testing.T) {
	good := string(mustExport(t, fullInput()))
	for name, c := range map[string]struct{ old, before, after, says, then string }{
		"a kind":           {`"kind":"` + incident.Kind + `"`, `"kind":"`, `"`, `kind "`, `", want`},
		"a record type":    {`"type":"lift"`, `"type":"`, `"`, `record type "`, `" is not one`},
		"an input's id":    {`"id":"trail","input":"trail","file":"trail.jsonl","state":"complete"`, `"id":"`, `","input":"trail","file":"trail.jsonl","state":"whole"`, `input "`, `" is named twice`},
		"a record's input": {`"from":"stops"`, `"from":"`, `"`, `from input "`, `", which`},
	} {
		if !strings.Contains(good, c.old) {
			t.Fatalf("%s: the package holds no %s", name, c.old)
		}
		whole := strings.Repeat("n", 64)
		for value, printed := range map[string]string{whole: whole, whole + "n": whole + "..."} {
			_, err := incident.Read([]byte(strings.Replace(good, c.old, c.before+value+c.after, 1)))
			if want := c.says + printed + c.then; err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s of %d bytes: Read = %v, want it refused saying %q", name, len(value), err, want)
			}
		}
	}
}
