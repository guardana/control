package policystate_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/policystate"
)

// TestAnAuthorityMarkerListingPastTheBoundIsRefused: a marker written by other
// hands that lists 32 roster ids is read, and one that lists 33 refuses the
// directory, as too many roster ids and not bundle ids.
func TestAnAuthorityMarkerListingPastTheBoundIsRefused(t *testing.T) {
	for _, listed := range []int{statedIDs, statedIDs + 1} {
		ids := []string{`"` + rosterA + `"`}
		for i := range listed - 1 {
			ids = append(ids, fmt.Sprintf(`"roster-b%02d"`, i))
		}
		dir := authorityAt5Dir(t)
		writeFile(t, filepath.Join(dir, authorityMarker), strings.Replace(authorityMarkerA, `["roster-a"]`, "["+strings.Join(ids, ",")+"]", 1))
		f, err := policystate.ReadAuthority(dir, rosterA)
		if listed == statedIDs {
			if err != nil || f.Serial != 5 {
				t.Errorf("ReadAuthority under a marker listing %d ids: %+v, %v; want serial 5", listed, f, err)
			}
			continue
		}
		if !errors.Is(err, policystate.ErrTooManyRosterIDs) || errors.Is(err, policystate.ErrTooManyBundleIDs) || !errors.Is(err, policystate.ErrNotStateDir) {
			t.Errorf("ReadAuthority under a marker listing %d ids: %v, want ErrNotStateDir and ErrTooManyRosterIDs alone", listed, err)
		}
	}
}
