package main

import (
	"fmt"
	"slices"
	"time"

	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/trust"
)

// signedRefusal is what is wrong with the flags of a signed layout: the
// four are given together, each once, or none is.
func (a *checkTokenArgs) signedRefusal() string {
	signed := []valueList{a.roster, a.rootKey, a.rosterID, a.floorDir}
	switch {
	case !slices.ContainsFunc(signed, func(l valueList) bool { return len(l) != 0 }):
		return ""
	case slices.ContainsFunc(signed, func(l valueList) bool { return !givenOnce(l) }):
		return "--roster, --root-key, --roster-id and --floor-dir are given together, each once, or none of them"
	case !trust.ValidRosterID(a.rosterID[0]):
		return "--roster-id is not an id a roster may carry"
	}
	return ""
}

// takenRoster is the serial and digest of the last roster a helper took.
type takenRoster struct {
	serial int64
	digest string
}

// takeRoster reads the roster usable at now and takes it only where the
// plane's file roster would: of --roster-id, at or above the serial the
// floor in --floor-dir holds for that id and the serial this helper took
// last, and at either serial only with its digest. The floor is read as
// doctor reads it, under no lock and never written, so the plane's refresh
// alone raises it; a floor that cannot be read refuses the roster.
func (h *tokenHelper) takeRoster(now time.Time) (trust.Document, error) {
	doc, err := readRosterAt(h.a.roster[0], h.a.rootKey[0], nil, now)
	if err != nil {
		return trust.Document{}, err
	}
	id := h.a.rosterID[0]
	if doc.ID() != id {
		return trust.Document{}, fmt.Errorf("--roster: roster %s is not --roster-id %s", oneLine(doc.ID()), id)
	}
	floor, err := policystate.ReadAuthority(h.a.floorDir[0], id)
	if err != nil {
		return trust.Document{}, fmt.Errorf("--floor-dir: %w", err)
	}
	if floor.HasSerial() {
		if err := notBelow(doc, floor.Serial, floor.Digest, "the floor's"); err != nil {
			return trust.Document{}, err
		}
	}
	if h.taken.serial != 0 {
		if err := notBelow(doc, h.taken.serial, h.taken.digest, "this helper's last"); err != nil {
			return trust.Document{}, err
		}
	}
	h.taken = takenRoster{serial: doc.Serial(), digest: doc.Digest()}
	h.note.judged(doc)
	return doc, nil
}

// notBelow refuses doc below serial, and at serial with another digest
// than digest; whose says whose serial it is.
func notBelow(doc trust.Document, serial int64, digest, whose string) error {
	switch {
	case doc.Serial() < serial:
		return fmt.Errorf("--roster: serial %d is below %s serial %d", doc.Serial(), whose, serial)
	case doc.Serial() == serial && doc.Digest() != digest:
		return fmt.Errorf("--roster: serial %d is %s serial %d with another digest", doc.Serial(), whose, serial)
	}
	return nil
}
