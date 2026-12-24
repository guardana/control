package policystate_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/policystate"
)

// The bounds docs/status.md states, written out so that moving a constant
// fails the tests below.
const (
	statedIDs         = 32
	statedReasonBytes = 256
)

func TestTheFloorBoundsAreTheNumbersStated(t *testing.T) {
	for _, c := range []struct {
		name      string
		got, want int
	}{
		{"MaxBundleIDs", policystate.MaxBundleIDs, statedIDs},
		{"MaxRosterIDs", policystate.MaxRosterIDs, statedIDs},
		{"MaxRouteIDs", policystate.MaxRouteIDs, statedIDs},
		{"MaxReasonBytes", policystate.MaxReasonBytes, statedReasonBytes},
	} {
		if c.got != c.want {
			t.Errorf("%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

// TestADirectoryListsAtMost32RosterOrRouteIDs: the 32nd id of each is listed
// and the 33rd refused.
func TestADirectoryListsAtMost32RosterOrRouteIDs(t *testing.T) {
	rosters, routes := newDir(t), newDir(t)
	for i := range statedIDs {
		if err := policystate.InitAuthority(t.Context(), rosters, fmt.Sprintf("roster-%02d", i+1)); err != nil {
			t.Fatalf("InitAuthority of id %d: %v", i+1, err)
		}
		if err := policystate.InitRoute(t.Context(), routes, fmt.Sprintf("route-%02d", i+1)); err != nil {
			t.Fatalf("InitRoute of id %d: %v", i+1, err)
		}
	}
	if err := policystate.InitAuthority(t.Context(), rosters, "roster-33"); !errors.Is(err, policystate.ErrTooManyRosterIDs) || errors.Is(err, policystate.ErrUnwritable) {
		t.Errorf("InitAuthority of the 33rd id = %v, want ErrTooManyRosterIDs before any marker is encoded", err)
	}
	if err := policystate.InitRoute(t.Context(), routes, "route-33"); !errors.Is(err, policystate.ErrTooManyRouteIDs) || errors.Is(err, policystate.ErrUnwritable) {
		t.Errorf("InitRoute of the 33rd id = %v, want ErrTooManyRouteIDs before any marker is encoded", err)
	}
}

// TestAResetsReasonIsAtMost256Bytes: a reset records a reason of 256 bytes,
// and refuses one of 257 and leaves the floor as it was.
func TestAResetsReasonIsAtMost256Bytes(t *testing.T) {
	dir, _ := raised(t)
	before := readFile(t, filepath.Join(dir, fileA))
	for _, c := range []struct {
		bytes int
		want  error
	}{{statedReasonBytes + 1, policystate.ErrReason}, {statedReasonBytes, nil}} {
		reason := strings.Repeat("r", c.bytes)
		_, err := policystate.Reset(t.Context(), dir, policystate.KindPlane, floorAt3(t, "09:00:00"), reason)
		if !errors.Is(err, c.want) {
			t.Errorf("Reset with a reason of %d bytes = %v, want %v", c.bytes, err, c.want)
		}
		after := readFile(t, filepath.Join(dir, fileA))
		if c.want != nil && after != before || c.want == nil && !strings.Contains(after, `"reset_reason":"`+reason+`"`) {
			t.Errorf("after a reason of %d bytes the floor file holds %s", c.bytes, after)
		}
	}
}
