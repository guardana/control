package approvalid

import (
	"strings"
	"testing"
)

// TestCheckTakesAnIDOf128BytesAndRefuses129: the bound is on bytes, and an
// empty id is refused beside it.
func TestCheckTakesAnIDOf128BytesAndRefuses129(t *testing.T) {
	if err := Check(strings.Repeat("a", 128)); err != nil {
		t.Errorf("an id of 128 bytes: %v", err)
	}
	for id, want := range map[string]string{
		strings.Repeat("a", 129): "129 bytes, limit 128",
		"":                       "0 bytes, limit 128",
	} {
		if err := Check(id); err == nil || err.Error() != want {
			t.Errorf("an id of %d bytes: %v, want %q", len(id), err, want)
		}
	}
}

// TestCheckTakesOnlyWhatNamesAFileSafely: each end of each range of letters
// and digits is taken and each neighbour of one refused; "_" and "-" are
// taken after the first byte only.
func TestCheckTakesOnlyWhatNamesAFileSafely(t *testing.T) {
	for _, id := range []string{"a", "z", "A", "Z", "0", "9", "A_", "A-", "0a-Z_9"} {
		if err := Check(id); err != nil {
			t.Errorf("Check(%q) = %v", id, err)
		}
	}
	for id, want := range map[string]string{
		"_A": `byte 0 is '_'`, "-A": `byte 0 is '-'`, ".A": `byte 0 is '.'`,
		"A/": `byte 1 is '/'`, "A:": `byte 1 is ':'`, "A@": `byte 1 is '@'`, "A[": `byte 1 is '['`,
		"A`": "byte 1 is '`'", "A{": `byte 1 is '{'`, "A.": `byte 1 is '.'`, `A\`: `byte 1 is '\\'`,
		"A\x00": `byte 1 is '\x00'`, "A\n": `byte 1 is '\n'`, "A ": `byte 1 is ' '`, "A\u017c": `byte 1 is 'Å'`,
	} {
		if err := Check(id); err == nil || err.Error() != want {
			t.Errorf("Check(%q) = %v, want %q", id, err, want)
		}
	}
}
