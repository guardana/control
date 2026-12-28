package main

import (
	"strings"
	"testing"
)

// TestAHeadersVersionIsTwoPlainDecimals: a header's version is refused in its
// place, in either mode, unless each part is a plain decimal of at most 9
// digits with no leading zero. A refused one is never named as another major.
func TestAHeadersVersionIsTwoPlainDecimals(t *testing.T) {
	const noVersion = "the header's version is not MAJOR.MINOR"
	for _, tc := range []struct{ version, refusal string }{
		{"1.0", ""}, {"1.1", ""}, {"1.9", ""}, {"1.10", ""}, {"1.100", ""}, {"1.123456789", ""},
		{"1.09", noVersion}, {"1.00", noVersion}, {"1.01", noVersion}, {"01.0", noVersion}, {"01.09", noVersion},
		{"1.", noVersion}, {"1", noVersion}, {"", noVersion}, {".", noVersion}, {".0", noVersion}, {"1.0.0", noVersion},
		{"1.+9", noVersion}, {"1.x", noVersion}, {"1.\u0661", noVersion}, {"7.03", noVersion}, {"07.3", noVersion},
		{"1.1234567890", noVersion}, {"1234567890.0", noVersion},
		{"0.1", "major 0"}, {"2.0", "major 2"}, {"987654321.0", "major 987654321"},
	} {
		in := newExport(tc.version).event(chain("r1", allowed...)...).whole()
		for mode, got := range map[string]outcome{"report": report(t, in), "state": consume(t, newState(t), in)} {
			if tc.refusal == "" {
				if got.code != 0 || got.stderr != "" || !strings.Contains(got.stdout, rowAllowed) {
					t.Errorf("version %q, %s mode: exit %d, stdout %q, stderr %q; want it read", tc.version, mode, got.code, got.stdout, got.stderr)
				}
				continue
			}
			if got.code == 0 || got.stdout != "" || !strings.Contains(got.stderr, tc.refusal) {
				t.Errorf("version %q, %s mode: exit %d, stdout %q, stderr %q; want a refusal saying %q",
					tc.version, mode, got.code, got.stdout, got.stderr, tc.refusal)
			}
		}
	}
}

// TestAnEventsMinorMayHaveALeadingZero: an event's schema_version follows the
// wire contract's rule and not the header's, so an event of 1.01 is read.
func TestAnEventsMinorMayHaveALeadingZero(t *testing.T) {
	r1 := chain("r1", allowed...)
	last := strings.Replace(r1[3], `"schemaVersion":"1.0"`, `"schemaVersion":"1.01"`, 1)
	if last == r1[3] {
		t.Fatal("the event names no schema version to change")
	}
	check(t, reportCase{in: newExport("1.1").event(r1[:3]...).event(last).whole(),
		rows: []string{rowAllowed}, totals: oneCompleted + "gaps 0, duplicates 0, conflicting 0, refused 0" + endReached})
}
