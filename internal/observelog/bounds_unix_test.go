//go:build unix

package observelog

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/segmentlog"
)

// sparseWrites are the file calls of a log whose appends lengthen the live
// segment by what they were given and store none of it.
func sparseWrites() fileOps {
	ops := osOps
	ops.write = func(f *os.File, b []byte) (int, error) {
		info, err := f.Stat()
		if err != nil {
			return 0, err
		}
		return len(b), f.Truncate(info.Size() + int64(len(b)))
	}
	return ops
}

// TestALogOpenedWithNoBoundsSealsPast64MiB: a write that brings the live
// segment to 64 MiB leaves it live, and one that would bring it a byte past
// seals what it held.
func TestALogOpenedWithNoBoundsSealsPast64MiB(t *testing.T) {
	const segment = 67108864
	size := writeSize(t)
	for _, c := range []struct {
		past   int64
		sealed int
		live   int64
	}{{0, 0, segment}, {1, 1, size}} {
		dir := logDir(t)
		l, err := open(cfg(dir), sparseWrites())
		mustDo(t, err)
		t.Cleanup(func() { _ = l.Close() })
		held := append(bytes.Repeat([]byte("x"), int(segment-size+c.past-1)), '\n')
		mustDo(t, l.rl.Append(bg, held))
		write(t, l, report("2026-10-04T10:05:00Z"), observation(spanA, "read_file", "2026-10-04T10:05:00Z"))
		sealed, _ := l.Manifest().Counts()
		info, err := os.Stat(livePath(dir))
		mustDo(t, err)
		if sealed != c.sealed || info.Size() != c.live {
			t.Errorf("a write ending %d bytes past 64 MiB: %d segments sealed and a live one of %d bytes, want %d and %d",
				c.past, sealed, info.Size(), c.sealed, c.live)
		}
	}
}

// TestAnExportCutsWhatItsLogIsBoundTo: an export stopped by a record of
// another tenant or project says which the log's are, each of 128 bytes
// whole and each longer one cut to 128 with the count left out.
func TestAnExportCutsWhatItsLogIsBoundTo(t *testing.T) {
	a := strings.Repeat("n", 128)
	for id, cut := range map[string]string{
		a:                          `"` + a + `"`,
		a + "n":                    `"` + a + `" (truncated, 1 more byte(s))`,
		strings.Repeat("n", 60000): `"` + a + `" (truncated, 59872 more byte(s))`,
	} {
		for name, c := range map[string]struct{ from, to, says string }{
			"tenant":  {`"tenant_id":"tenant-a"`, `"tenant_id":"` + id + `"`, `bound to tenant ` + cut + ` and project "project-a"`},
			"project": {`"project_id":"project-a"`, `"project_id":"` + id + `"`, `bound to tenant "tenant-a" and project ` + cut},
		} {
			dir := logDir(t)
			rawLive(t, dir, string(importReportLine(t, report("2026-10-04T10:05:00Z"))))
			at := filepath.Join(dir, segmentlog.ManifestName)
			held := string(contents(t, at))
			if strings.Count(held, c.from) != 1 {
				t.Fatalf("the manifest does not hold %s once: %s", c.from, held)
			}
			writeFile(t, at, strings.Replace(held, c.from, c.to, 1))
			var out bytes.Buffer
			_, err := ExportLog(dir, Query{Limit: 1}, &out)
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
