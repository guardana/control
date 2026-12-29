package recovery

import "testing"

// TestOtherMajorIsRelativeToTheMajorRead: the major a build reads is never
// another one, 0 is another to a build that reads 1, and what is spelled as
// no version is no major at all.
func TestOtherMajorIsRelativeToTheMajorRead(t *testing.T) {
	for _, c := range []struct {
		v, read string
		want    bool
	}{
		{"0.1", "0", false}, {"0.9", "0", false}, {"1.0", "0", true}, {"10.2", "0", true}, {"4294967295.0", "0", true},
		{"1.0", "1", false}, {"1.7", "1", false}, {"0.2", "1", true}, {"2.0", "1", true}, {"10.0", "1", true},
		{"00.1", "0", false}, {"01.0", "0", false}, {"00.1", "1", false}, {"01.0", "1", false},
		{"1", "0", false}, {"0", "1", false}, {"1.", "0", false}, {".1", "0", false}, {"", "0", false},
		{"1.0.0", "0", false}, {"v1.0", "0", false}, {"-1.0", "0", false}, {"4294967296.0", "0", false},
	} {
		if got := otherMajor(c.v, c.read); got != c.want {
			t.Errorf("otherMajor(%q, %q) = %t, want %t", c.v, c.read, got, c.want)
		}
	}
}
