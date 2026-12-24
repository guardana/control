package coverage_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/coverage"
)

// maxVersionRefusal bounds the whole refusal of a header by its version,
// however long the version the header names.
const maxVersionRefusal = 128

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
// MAJOR.MINOR, each a plain decimal of at most 9 digits, names no major, so
// nothing prints it, and another format's version says nothing of this one.
func TestAVersionOfNoMajorAndMinorIsRefusedInItsPlace(t *testing.T) {
	h, zeros := header(plainQuery), strings.Repeat("0", 200_000)
	for _, v := range []string{`""`, `"1"`, `"1."`, `"1.x"`, `"x.0"`, `"7"`, `"7.\u001b[2J"`, `7.3`, `["7.3"]`,
		`"01.0"`, `"07.0"`, `"07.3"`, `"7.03"`, `"1.09"`, `"7.1234567890"`, `"1234567890.0"`, `"1.1234567890"`,
		`"` + zeros + `7.3"`, `"7.` + zeros + `"`, `"` + zeros + `1.0"`, `"1.` + zeros + `"`} {
		err := readHeaded(swap(h, `"version":"1.0"`, `"version":`+v))
		if !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "version: want major 1") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("version %.40s: %.200v, want the version refused in its place", v, err)
		}
		if err != nil && len(err.Error()) > maxVersionRefusal {
			t.Errorf("version %.40s: a refusal of %d bytes, want at most %d", v, len(err.Error()), maxVersionRefusal)
		}
	}
	other := swap(swap(h, "evidence-export", "observation-export"), `"version":"1.0"`, `"version":"7.3"`)
	if err := readHeaded(other); !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "format: want ") {
		t.Errorf("another format of major 7: %v, want the format named", err)
	}
}

// TestAVersionOfNineDigitsAPartIsOne: the longest major a refusal names, and
// the longest minor read.
func TestAVersionOfNineDigitsAPartIsOne(t *testing.T) {
	h := header(plainQuery)
	err := readHeaded(swap(h, `"version":"1.0"`, `"version":"987654321.123456789"`))
	if !errors.Is(err, coverage.ErrExport) || !strings.Contains(err.Error(), "version 987654321.123456789: major 987654321 ") || len(err.Error()) > maxVersionRefusal {
		t.Errorf("a major of nine digits: %v, want its version named in at most %d bytes", err, maxVersionRefusal)
	}
	if err := readHeaded(swap(h, `"version":"1.0"`, `"version":"1.123456789","pruned_before":0`)); err != nil {
		t.Errorf("a minor of nine digits: %v, want it read", err)
	}
}

// TestAnEventsVersionFollowsTheSharedTable: an event's schema_version is read
// by the wire contract's rule and not the header's, so an export holding an
// event its writer admitted is read.
func TestAnEventsVersionFollowsTheSharedTable(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "contracts", "schema_versions.json"))
	if err != nil {
		t.Fatal(err)
	}
	var table []struct {
		Version  string `json:"version"`
		Admitted bool   `json:"admitted"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	judged := map[bool]int{}
	for _, tc := range table {
		judged[tc.Admitted]++
		if err := coverage.CheckEventVersion(&controlv1.Event{SchemaVersion: tc.Version}); (err == nil) != tc.Admitted {
			t.Errorf("an event of version %q: %v, want admitted %v", tc.Version, err, tc.Admitted)
		}
	}
	if judged[true] < 3 || judged[false] < 10 {
		t.Fatalf("the table holds %d admitted and %d refused versions, too few to pin the rule", judged[true], judged[false])
	}
	ev := swap(proposal{trace: traceA, span: spanA}.line(), `"schemaVersion":"1.0","occurredAt"`, `"schemaVersion":"1.01","occurredAt"`)
	if _, err := coverage.ReadExport(bytes.NewReader(lines(header(plainQuery), ev, trailer(1, 0, 0, true)))); err != nil {
		t.Errorf("an export holding an event of version 1.01: %v, want it read", err)
	}
}

// TestANameIsCutByItsBytes: a refusal prints 64 bytes of a name, a rune the
// cut splits as the byte left of it, and says it cut.
func TestANameIsCutByItsBytes(t *testing.T) {
	at := strings.Repeat("n", 64)
	for name, printed := range map[string]string{
		at:                                 at,
		at + "o":                           at + "...",
		strings.Repeat("n", 63) + "\u00e9": strings.Repeat("n", 63) + `\xc3...`,
		strings.Repeat("\u00e9", 100):      strings.Repeat(`\u00e9`, 32) + "...",
	} {
		err := readHeaded(swap(header(plainQuery), `{`, `{"`+name+`":1,`))
		if want := `: unknown member "` + printed + `"`; !errors.Is(err, coverage.ErrExport) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("a name of %d bytes: %v, want it to end in %s", len(name), err, want)
		}
	}
}
