package trust_test

import (
	"bytes"
	"os"
	"slices"
	"testing"

	"github.com/guardana/control/internal/trust"
)

// TestTheFileKindReadsAFileUpToItsBound: a roster in a file of 98304 bytes is
// taken, and a newer one, as well signed, in a file a byte longer is not
// read, so the one held still answers.
func TestTheFileKindReadsAFileUpToItsBound(t *testing.T) {
	r := newRig(t, signed(t, doc(1, "alice")))
	padTo := func(env trust.Envelope, n int) {
		t.Helper()
		raw, err := trust.MarshalFile(env)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(r.path, slices.Concat(raw, bytes.Repeat([]byte(" "), n-len(raw))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	padTo(signed(t, doc(2, "alice", "bob")), statedFileBytes)
	wantKey(t, "bob, named in a file at the bound", r.lookup(t, "bob"), "bob")
	if s := r.roster.Status(t.Context()); s.Serial != 2 || s.Last != trust.CauseNone {
		t.Errorf("Status after a file at the bound = %+v, want serial 2 taken", s)
	}
	padTo(signed(t, doc(3, "alice", "carol")), statedFileBytes+1)
	wantNoKey(t, "carol, named in a file a byte past it", r.lookup(t, "carol"), trust.StateUnknownKey, trust.CauseUnknownKey)
	wantKey(t, "bob, whom the roster held still names", r.lookup(t, "bob"), "bob")
	if s := r.roster.Status(t.Context()); s.Serial != 2 || s.Last != trust.CauseUnreadable {
		t.Errorf("Status after a file past the bound = %+v, want serial 2 held and roster_unreadable last", s)
	}
}
