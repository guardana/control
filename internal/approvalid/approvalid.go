package approvalid

import "fmt"

// MaxBytes bounds an approval id, which is also a file name.
const MaxBytes = 128

// Check holds an approval id to what may name a file of the approvals
// directory: ASCII letters, digits, "_" and "-", beginning with a letter or a
// digit. The rule is deliberately narrower than the contract's identifier
// rule, because this value becomes a path element: no separator, no ".." and
// no leading dot can pass it, so no record can be written outside the
// directory or hide from a listing. The refusal says what breaks the rule,
// for the caller to say of which id.
func Check(id string) error {
	if id == "" || len(id) > MaxBytes {
		return fmt.Errorf("%d bytes, limit %d", len(id), MaxBytes)
	}
	for i := range len(id) {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case (c == '_' || c == '-') && i > 0:
		default:
			return fmt.Errorf("byte %d is %q", i, c)
		}
	}
	return nil
}
