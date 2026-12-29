//go:build unix

package findinglog

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// manifestCuts are values a manifest may hold and what a refusal prints of
// each: 128 bytes whole, and one more cut to 128 with the count left out.
func manifestCuts() map[string]string {
	a := strings.Repeat("n", 128)
	return map[string]string{
		a:                             `"` + a + `"`,
		a + "n":                       `"` + a + `" (truncated, 1 more byte(s))`,
		strings.Repeat("n", 60000):    `"` + a + `" (truncated, 59872 more byte(s))`,
		a[1:] + "\u00e9":              `"` + a[1:] + `" (truncated, 2 more byte(s))`,
		strings.Repeat("\u0378", 100): `"` + strings.Repeat(`\u0378`, 64) + `" (truncated, 72 more byte(s))`,
	}
}

// renamed is a log holding one report whose manifest names to where it named
// from.
func renamed(t *testing.T, from, to string) string {
	t.Helper()
	dir := logDir(t)
	rawLive(t, dir, line(t, reportRecord(report())))
	at := filepath.Join(dir, segmentlog.ManifestName)
	held := string(contents(t, at))
	if strings.Count(held, from) != 1 {
		t.Fatalf("the manifest does not hold %s once: %s", from, held)
	}
	writeFile(t, at, strings.Replace(held, from, to, 1))
	return dir
}

// TestARefusalCutsTheKindALogNames: a log of a kind that is no findings
// log's is refused by the reader and the export that take either kind.
func TestARefusalCutsTheKindALogNames(t *testing.T) {
	for kind, cut := range manifestCuts() {
		dir := renamed(t, `"kind":"findings"`, `"kind":"`+kind+`"`)
		_, readErr := ReadAnyDir(dir)
		var out bytes.Buffer
		_, exportErr := ExportDir(dir, exportQuery("", 1), &out)
		if out.Len() != 0 {
			t.Errorf("a kind of %d bytes: the export wrote %d bytes", len(kind), out.Len())
		}
		for what, err := range map[string]error{"ReadAnyDir": readErr, "ExportDir": exportErr} {
			if !errors.Is(err, recordlog.ErrLogKind) {
				t.Errorf("%s, a kind of %d bytes: %.300v, want ErrLogKind", what, len(kind), err)
				continue
			}
			if text := err.Error(); !strings.HasSuffix(text, "reads a log of "+cut) || len(text) >= 1<<10 {
				t.Errorf("%s, a kind of %d bytes: %d bytes: %.400s; want it to end in %s", what, len(kind), len(text), text, cut)
			}
		}
	}
}

// TestAnExportCutsWhatItsLogIsBoundTo: an export stopped by a record of
// another tenant or project says which the log's are, each cut.
func TestAnExportCutsWhatItsLogIsBoundTo(t *testing.T) {
	for id, cut := range manifestCuts() {
		for name, c := range map[string]struct{ from, to, says string }{
			"tenant":  {`"tenant_id":"tenant-a"`, `"tenant_id":"` + id + `"`, `bound to tenant ` + cut + ` and project "project-a"`},
			"project": {`"project_id":"project-a"`, `"project_id":"` + id + `"`, `bound to tenant "tenant-a" and project ` + cut},
		} {
			var out bytes.Buffer
			_, err := ExportDir(renamed(t, c.from, c.to), exportQuery("", 1), &out)
			if !errors.Is(err, ErrDamaged) || !errors.Is(err, ErrBinding) {
				t.Errorf("a %s of %d bytes: %.300v, want ErrDamaged for ErrBinding", name, len(id), err)
				continue
			}
			if text := err.Error(); !strings.HasSuffix(text, c.says) || len(text) >= 1<<10 {
				t.Errorf("a %s of %d bytes: %d bytes: %.500s; want it to end in %s", name, len(id), len(text), text, c.says)
			}
		}
	}
}
