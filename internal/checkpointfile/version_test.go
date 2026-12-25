package checkpointfile_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/guardana/control/internal/checkpointfile"
	"github.com/guardana/control/internal/trailfile"
)

// versioned is one versioned format of this package: its reader, a document
// it reads, the version the document names and the refusal it wraps.
type versioned struct {
	read    func(string) error
	in      string
	version string
	refusal error
	// anyMinor says that a later minor of the major is read.
	anyMinor bool
}

func versionedFormats(t *testing.T) map[string]versioned {
	t.Helper()
	trail, _ := trailOf(t, 2)
	d := newAnchorDoc(t)
	return map[string]versioned{
		"evidence export": {read: func(s string) error {
			_, err := checkpointfile.ReadEvidenceExport(strings.NewReader(s), 10)
			return err
		}, in: exported(t, trail, trailfile.Query{Limit: 10}), version: "1.1", refusal: checkpointfile.ErrEvidence, anyMinor: true},
		"checkpoint export": {read: func(s string) error {
			_, _, _, err := checkpointfile.ReadExport(strings.NewReader(s), 2)
			return err
		}, in: checkpointExport(t), version: "0.1", refusal: checkpointfile.ErrExport, anyMinor: true},
		"checkpoint anchor": {read: func(s string) error { _, err := checkpointfile.ReadAnchor([]byte(s)); return err },
			in: d.doc("1.0", d.good), version: "1.0", refusal: checkpointfile.ErrAnchor},
	}
}

// at is the format's document with version in place of the one it names,
// a JSON value as it stands, and members put before it.
func (f versioned) at(t *testing.T, version, members string) string {
	t.Helper()
	from := `"version":"` + f.version + `"`
	if !strings.Contains(f.in, from) {
		t.Fatalf("the document names no %s", from)
	}
	return strings.Replace(f.in, from, members+`"version":`+version, 1)
}

// TestAnotherMajorIsRefusedByItsVersion: this reader cannot know what another
// major may hold, so it names the version whatever else the document breaks.
// The control is the same departure under the version read, which is refused
// for itself.
func TestAnotherMajorIsRefusedByItsVersion(t *testing.T) {
	for name, f := range versionedFormats(t) {
		format := f.in[strings.Index(f.in, `"format":`):strings.Index(f.in, `,"version"`)]
		for what, depart := range map[string]func(version string) string{
			"an added member":        func(v string) string { return f.at(t, v, `"sealed_by":1,`) },
			"an added null member":   func(v string) string { return f.at(t, v, `"sealed_by":null,`) },
			"a member given twice":   func(v string) string { return f.at(t, v, format+`,`) },
			"no other member at all": func(v string) string { return `{` + format + `,"version":` + v + "}\n" },
		} {
			err := f.read(depart(`"7.3"`))
			if !errors.Is(err, f.refusal) || !strings.Contains(err.Error(), "version 7.3: major 7") {
				t.Errorf("%s of major 7 with %s: %v, want its version named", name, what, err)
			}
			if err := f.read(depart(`"` + f.version + `"`)); !errors.Is(err, f.refusal) || strings.Contains(err.Error(), "version") {
				t.Errorf("%s of %s with %s: %v, want the departure named", name, f.version, what, err)
			}
		}
	}
}

// TestALaterMinorThatAddsAMemberIsRefused: by the member where any minor is
// read, and by the version where one minor alone is.
func TestALaterMinorThatAddsAMemberIsRefused(t *testing.T) {
	for name, f := range versionedFormats(t) {
		major, _, _ := strings.Cut(f.version, ".")
		later := major + ".9"
		want := "version " + later + ": a minor"
		if f.anyMinor {
			want = `"sealed_by"`
			if err := f.read(f.at(t, `"`+later+`"`, "")); err != nil {
				t.Errorf("%s of %s: %v, want it read", name, later, err)
			}
		}
		if err := f.read(f.at(t, `"`+later+`"`, `"sealed_by":1,`)); !errors.Is(err, f.refusal) || !strings.Contains(err.Error(), want) {
			t.Errorf("%s of %s with an added member: %v, want %s named", name, later, err, want)
		}
	}
}

// TestAVersionOfNoMajorAndMinorIsRefused: a version that is not MAJOR.MINOR
// names no major, so it is refused in its place and never printed.
func TestAVersionOfNoMajorAndMinorIsRefused(t *testing.T) {
	for name, f := range versionedFormats(t) {
		major, _, _ := strings.Cut(f.version, ".")
		for _, v := range []string{`""`, `"` + major + `"`, `"` + major + `."`, `"` + major + `.x"`, `"` + major + `.01"`,
			`"x.0"`, `"07.0"`, `"7"`, `"7.\u001b[2J"`, `"7.1234567890"`, `7.3`, `["7.3"]`} {
			err := f.read(f.at(t, v, ""))
			if !errors.Is(err, f.refusal) || !strings.Contains(err.Error(), "version: not") || strings.Contains(err.Error(), "\x1b") {
				t.Errorf("%s of version %s: %v, want version: not ...", name, v, err)
			}
		}
	}
}

// TestAnotherFormatIsNotRefusedByItsVersion: a version says nothing before
// the format it is of is known.
func TestAnotherFormatIsNotRefusedByItsVersion(t *testing.T) {
	for name, f := range versionedFormats(t) {
		other := strings.Replace(f.at(t, `"7.3"`, ""), `"format":"`, `"format":"x`, 1)
		if err := f.read(other); !errors.Is(err, f.refusal) || !strings.Contains(err.Error(), "format: not ") {
			t.Errorf("%s under another format's name: %v, want the format named", name, err)
		}
	}
}

// TestAMemberNameIsPrintedUpToItsBound: 64 bytes of it, and one more is cut.
// A rune the cut splits is printed as the byte left of it.
func TestAMemberNameIsPrintedUpToItsBound(t *testing.T) {
	at := strings.Repeat("n", 64)
	for name, printed := range map[string]string{
		at:                                 at,
		at + "o":                           at + "...",
		strings.Repeat("n", 63) + "\u00e9": strings.Repeat("n", 63) + `\xc3...`,
		strings.Repeat("\u00e9", 100):      strings.Repeat(`\u00e9`, 32) + "...",
	} {
		want := `: "` + printed + `"`
		_, err := checkpointfile.ParseEnvelope(fmt.Appendf(nil, `{%q:1}`, name))
		if !errors.Is(err, checkpointfile.ErrEnvelope) || !strings.HasSuffix(err.Error(), want) {
			t.Errorf("a name of %d bytes: %v, want it to end in %s", len(name), err, want)
		}
	}
}
