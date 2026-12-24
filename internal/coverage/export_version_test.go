package coverage_test

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/guardana/control/internal/coverage"
)

// readHeaded reads a whole export of one event under the header h.
func readHeaded(h string) error {
	ev := proposal{trace: traceA, span: spanA}.line()
	_, err := coverage.ReadExport(bytes.NewReader(lines(h, ev, trailer(1, 0, 0, true))))
	return err
}

// TestAnExportOfAnotherMajorIsRefusedByItsVersion: this reader cannot know
// what another major may hold, so it names the version whatever else the
// header breaks. The control is the same departure under the version read,
// which is refused for itself.
func TestAnExportOfAnotherMajorIsRefusedByItsVersion(t *testing.T) {
	h := header(plainQuery)
	for name, c := range map[string]struct{ header, control string }{
		"an added member":          {swap(h, `{`, `{"sealed_by":1,`), `"sealed_by"`},
		"an added null member":     {swap(h, `{`, `{"sealed_by":null,`), "a null"},
		"a member given twice":     {swap(h, `{`, `{"type":"header",`), "twice"},
		"a null in another member": {swap(h, plainQuery, `{"limit":null}`), "a null"},
		"no type":                  {swap(h, `"type":"header",`, ``), "the first record is not the header"},
		"no query":                 {swap(h, `,"query":`+plainQuery, ``), "query: required"},
	} {
		err := readHeaded(swap(c.header, `"version":"1.0"`, `"version":"7.3"`))
		if !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "version 7.3: major 7") {
			t.Errorf("major 7 with %s: %v, want its version named", name, err)
		}
		if err := readHeaded(c.header); !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), c.control) || strings.Contains(err.Error(), "version") {
			t.Errorf("version 1.0 with %s: %v, want a refusal holding %q", name, err, c.control)
		}
	}
}

// TestALaterMinorIsReadUnlessItAddsAMember: any minor of the major is read,
// and a member the minor adds is refused by its name.
func TestALaterMinorIsReadUnlessItAddsAMember(t *testing.T) {
	later := swap(header(plainQuery), `"version":"1.0"`, `"version":"1.9","pruned_before":0`)
	if err := readHeaded(later); err != nil {
		t.Errorf("version 1.9: %v, want it read", err)
	}
	if err := readHeaded(swap(later, `{`, `{"sealed_by":1,`)); !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), `"sealed_by"`) {
		t.Errorf("version 1.9 with an added member: %v, want the member named", err)
	}
}

// TestAVersionOfNoMajorAndMinorIsRefusedInItsPlace: a version that is not
// MAJOR.MINOR names no major, so nothing prints it, and another format's
// version says nothing of this one.
func TestAVersionOfNoMajorAndMinorIsRefusedInItsPlace(t *testing.T) {
	h := header(plainQuery)
	for _, v := range []string{`""`, `"1"`, `"1."`, `"1.x"`, `"x.0"`, `"7"`, `"7.\u001b[2J"`, `7.3`, `["7.3"]`} {
		err := readHeaded(swap(h, `"version":"1.0"`, `"version":`+v))
		if !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "version: want major 1") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("version %s: %v, want the version refused in its place", v, err)
		}
	}
	other := swap(swap(h, "evidence-export", "observation-export"), `"version":"1.0"`, `"version":"7.3"`)
	if err := readHeaded(other); !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "format: want ") {
		t.Errorf("another format of major 7: %v, want the format named", err)
	}
}
