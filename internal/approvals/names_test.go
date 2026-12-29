package approvals

import (
	"errors"
	"strings"
	"testing"
)

// TestCheckApprovalIDRefusesWithErrRecordNameAndTheCause: the refusal is
// ErrRecordName one step down, however a caller looks for it, and says what
// breaks the rule; an id of 128 bytes is taken and one of 129 is not.
func TestCheckApprovalIDRefusesWithErrRecordNameAndTheCause(t *testing.T) {
	if err := CheckApprovalID(strings.Repeat("a", 128)); err != nil {
		t.Errorf("an id of 128 bytes: %v", err)
	}
	for id, want := range map[string]string{
		"":                       "approvals: the approval id cannot name a file: 0 bytes, limit 128",
		strings.Repeat("a", 129): "approvals: the approval id cannot name a file: 129 bytes, limit 128",
		"../x":                   "approvals: the approval id cannot name a file: byte 0 is '.'",
		"A1/x":                   "approvals: the approval id cannot name a file: byte 2 is '/'",
	} {
		err := CheckApprovalID(id)
		if !errors.Is(err, ErrRecordName) || !errors.Is(errors.Unwrap(err), ErrRecordName) || err.Error() != want {
			t.Errorf("CheckApprovalID(%q) = %v, want %q wrapping ErrRecordName", id, err, want)
		}
	}
}
