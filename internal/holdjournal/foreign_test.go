package holdjournal_test

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// recordOf files one held entry of tenant and project under requestID.
func recordOf(t *testing.T, j *holdjournal.Journal, tenant, project, requestID string) {
	t.Helper()
	e := heldEntry(requestID)
	e.IDs.TenantID, e.IDs.ProjectID = tenant, project
	if err := j.Record(context.Background(), e); err != nil {
		t.Fatalf("recording %q of %s/%s: %v", requestID, tenant, project, err)
	}
}

// entriesOf is the bytes of every entry file under dir, by name.
func entriesOf(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := make(map[string][]byte)
	for _, name := range entryFiles(t, dir) {
		out[name] = readFile(t, filepath.Join(dir, name))
	}
	return out
}

// heldIDs is the request ids a listing handed back as held, in its order.
func heldIDs(l holdjournal.Listing) string {
	ids := ""
	for _, e := range l.Held {
		ids += e.IDs.RequestID + " "
	}
	return ids
}

// reopened closes j and opens dir again with opts.
func reopened(t *testing.T, j *holdjournal.Journal, dir string, opts ...holdjournal.Option) *holdjournal.Journal {
	t.Helper()
	if err := j.Close(); err != nil {
		t.Fatalf("closing the journal: %v", err)
	}
	return openJournal(t, dir, opts...)
}

// TestAListingHandsBackOnlyItsOwnersEntries: over one directory holding three
// planes' holds, each owner reads its own, whatever state the others' stand
// in, and an owner missing a tenant or a project reads none. An entry that
// lacks either is nobody's, an owner that lacks it too included.
func TestAListingHandsBackOnlyItsOwnersEntries(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	recordOf(t, j, "tenant-1", "proj-1", "req-own")
	recordOf(t, j, "tenant-1", "proj-2", "req-project")
	recordOf(t, j, "tenant-1", "proj-2", "req-project-closing")
	mark(t, j, "req-project-closing", holdjournal.StateClosing)
	recordOf(t, j, "tenant-2", "proj-1", "req-tenant")
	recordOf(t, j, "tenant-1", "", "req-no-project")
	recordOf(t, j, "", "proj-1", "req-no-tenant")
	before := entriesOf(t, dir)
	outer := t // a journal is closed at the next case, not at the end of the one that opened it
	for _, tc := range []struct {
		tenant, project      string
		held                 string
		interrupted, foreign int
	}{
		{"tenant-1", "proj-1", "req-own ", 0, 5},
		{"tenant-1", "proj-2", "req-project ", 1, 4},
		{"tenant-2", "proj-1", "req-tenant ", 0, 5},
		{"tenant-1", "", "", 0, 6},
		{"", "proj-1", "", 0, 6},
		{"", "", "", 0, 6},
	} {
		t.Run(fmt.Sprintf("%q of %q", tc.project, tc.tenant), func(t *testing.T) {
			j = reopened(outer, j, dir, holdjournal.WithOwner(tc.tenant, tc.project))
			l, err := j.List(context.Background(), 16)
			if err != nil {
				t.Fatalf("listing: %v", err)
			}
			if heldIDs(l) != tc.held || l.Interrupted != tc.interrupted || l.Foreign != tc.foreign ||
				l.Unreadable != 0 || !l.Complete || l.ForeignBound {
				t.Errorf("the pass reported %+v; want held %q, %d interrupted, %d foreign and complete", l, tc.held, tc.interrupted, tc.foreign)
			}
		})
	}
	if !maps.EqualFunc(entriesOf(t, dir), before, bytes.Equal) {
		t.Error("the entry files changed across the listings")
	}
}

// TestForeignEntriesTakeNoPartOfTheBound: another project's entries fill the
// bound and sort first, and the owner's hold is still handed back. A bound the
// owner's own entries pass still stops the pass, and one they fit in does not,
// whatever foreign entries follow them.
func TestForeignEntriesTakeNoPartOfTheBound(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	for _, id := range []string{"a-1", "a-2", "a-3", "z-1"} {
		recordOf(t, j, "tenant-1", "proj-2", id)
	}
	for _, id := range []string{"m-1", "m-2"} {
		recordOf(t, j, "tenant-1", "proj-1", id)
	}
	if l, err := j.List(context.Background(), 3); err != nil || heldIDs(l) != "a-1 a-2 a-3 " || l.Complete {
		t.Fatalf("a journal opened for no owner reported %+v, %v; the foreign entries have to sort first", l, err)
	}
	j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"))
	for _, tc := range []struct {
		bound    int
		held     string
		foreign  int
		complete bool
	}{
		{1, "m-1 ", 3, false},
		{2, "m-1 m-2 ", 4, true},
		{3, "m-1 m-2 ", 4, true},
	} {
		l, err := j.List(context.Background(), tc.bound)
		if err != nil {
			t.Fatalf("listing under a bound of %d: %v", tc.bound, err)
		}
		if heldIDs(l) != tc.held || l.Foreign != tc.foreign || l.Complete != tc.complete || l.ForeignBound {
			t.Errorf("under a bound of %d the pass reported %+v; want held %q, %d foreign, complete %t", tc.bound, l, tc.held, tc.foreign, tc.complete)
		}
	}
}

// TestTooManyForeignEntriesStopThePassAndSaySo: a directory filled past what
// it may hold with another project's entries stops the pass before the
// owner's, which is reported as that and never as a journal with no holds. At
// exactly what it may hold the pass goes on.
func TestTooManyForeignEntriesStopThePassAndSaySo(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	for _, id := range []string{"a-1", "a-2", "a-3"} {
		recordOf(t, j, "tenant-1", "proj-2", id)
	}
	recordOf(t, j, "tenant-1", "proj-1", "m-1")
	for _, tc := range []struct {
		maxEntries int
		held       string
		foreign    int
		stopped    bool
	}{{2, "", 2, true}, {3, "m-1 ", 3, false}} {
		j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"), holdjournal.WithMaxEntries(tc.maxEntries))
		l, err := j.List(context.Background(), 8)
		if err != nil {
			t.Fatalf("listing under %d entries: %v", tc.maxEntries, err)
		}
		if heldIDs(l) != tc.held || l.Foreign != tc.foreign || l.ForeignBound != tc.stopped || l.Complete == tc.stopped {
			t.Errorf("under %d entries the pass reported %+v; want held %q, %d foreign, stopped %t", tc.maxEntries, l, tc.held, tc.foreign, tc.stopped)
		}
	}
}

// TestAnEntryNobodyCanReadIsNotForeign: an entry that will not decode names no
// owner, so it stays unreadable and leaves the pass incomplete, though every
// readable entry around it is another project's.
func TestAnEntryNobodyCanReadIsNotForeign(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	recordOf(t, j, "tenant-1", "proj-2", "req-foreign")
	recordOf(t, j, "tenant-1", "proj-2", "req-broken")
	broken := entryFileOf(t, dir, "req-broken")
	whole := readFile(t, broken)
	writeFile(t, broken, whole[:len(whole)-1])
	j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"))
	l, err := j.List(context.Background(), 8)
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	if len(l.Held) != 0 || l.Unreadable != 1 || l.Foreign != 1 || l.Complete || l.ForeignBound {
		t.Errorf("the pass reported %+v; want one unreadable, one foreign and incomplete", l)
	}
}

// breakEntry cuts the last byte off requestID's entry file, so it will not
// decode and names no owner.
func breakEntry(t *testing.T, dir, requestID string) {
	t.Helper()
	path := entryFileOf(t, dir, requestID)
	whole := readFile(t, path)
	writeFile(t, path, whole[:len(whole)-1])
}

// TestInterruptedEntriesCountAgainstThePlanesOwnBound: three of the plane's
// own entries left mid-close stop a pass bounded at two, though none of them
// is held.
func TestInterruptedEntriesCountAgainstThePlanesOwnBound(t *testing.T) {
	j := openJournal(t, newDir(t), holdjournal.WithOwner("tenant-1", "proj-1"))
	for _, id := range []string{"m-1", "m-2", "m-3"} {
		recordOf(t, j, "tenant-1", "proj-1", id)
		mark(t, j, id, holdjournal.StateClosing)
	}
	for _, tc := range []struct {
		bound, interrupted int
		complete           bool
	}{{2, 2, false}, {3, 3, true}} {
		l, err := j.List(context.Background(), tc.bound)
		if err != nil {
			t.Fatalf("listing under a bound of %d: %v", tc.bound, err)
		}
		if l.Interrupted != tc.interrupted || l.Complete != tc.complete || len(l.Held) != 0 {
			t.Errorf("under a bound of %d the pass reported %+v; want %d interrupted, complete %t", tc.bound, l, tc.interrupted, tc.complete)
		}
	}
}

// TestUndecodableEntriesTakeNoPartOfTheBound: two entries nobody can read sort
// first and fill the bound, and the plane's own hold is still handed back by a
// pass that says it did not read everything.
func TestUndecodableEntriesTakeNoPartOfTheBound(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	for _, id := range []string{"a-1", "a-2"} {
		recordOf(t, j, "tenant-1", "proj-2", id)
		breakEntry(t, dir, id)
	}
	recordOf(t, j, "tenant-1", "proj-1", "m-1")
	j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"))
	for _, bound := range []int{1, 2} {
		l, err := j.List(context.Background(), bound)
		if err != nil {
			t.Fatalf("listing under a bound of %d: %v", bound, err)
		}
		if heldIDs(l) != "m-1 " || l.Unreadable != 2 || l.Foreign != 0 || l.Complete || l.ForeignBound {
			t.Errorf("under a bound of %d the pass reported %+v; want m-1 held, 2 unreadable and incomplete", bound, l)
		}
	}
}

// TestTooManyUndecodableEntriesStopThePass: entries nobody can read stop the
// pass past what the directory may hold, and at exactly that many it goes on.
// Foreign entries around them have a bound of their own: neither kind fills
// the other's, whichever of the two is read as their sum meets it.
func TestTooManyUndecodableEntriesStopThePass(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	for _, id := range []string{"a-1", "b-1", "b-2", "b-3", "c-1"} {
		recordOf(t, j, "tenant-1", "proj-2", id)
	}
	for _, id := range []string{"b-1", "b-2", "b-3"} {
		breakEntry(t, dir, id)
	}
	recordOf(t, j, "tenant-1", "proj-1", "m-1")
	for _, tc := range []struct {
		maxEntries, unreadable, foreign int
		held                            string
	}{{2, 2, 1, ""}, {3, 3, 2, "m-1 "}, {4, 3, 2, "m-1 "}} {
		j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"), holdjournal.WithMaxEntries(tc.maxEntries))
		l, err := j.List(context.Background(), 8)
		if err != nil {
			t.Fatalf("listing under %d entries: %v", tc.maxEntries, err)
		}
		if heldIDs(l) != tc.held || l.Unreadable != tc.unreadable || l.Foreign != tc.foreign || l.Complete || l.ForeignBound {
			t.Errorf("under %d entries the pass reported %+v; want held %q, %d unreadable, %d foreign and incomplete",
				tc.maxEntries, l, tc.held, tc.unreadable, tc.foreign)
		}
	}
}

// TestThePlanesOwnEntriesTakeNoPartOfTheUndecodableBound: a hold and an
// entry mid-close, both the plane's own, are read before entries nobody can
// read. The pass still counts as many of those as the directory may hold, and
// reads the plane's own hold behind them.
func TestThePlanesOwnEntriesTakeNoPartOfTheUndecodableBound(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir, holdjournal.WithOwner("tenant-1", "proj-1"))
	for _, id := range []string{"a-1", "a-2", "b-1", "b-2", "b-3", "m-1"} {
		recordOf(t, j, "tenant-1", "proj-1", id)
	}
	mark(t, j, "a-2", holdjournal.StateClosing)
	for _, id := range []string{"b-1", "b-2", "b-3"} {
		breakEntry(t, dir, id)
	}
	for _, tc := range []struct {
		maxEntries, unreadable int
		held                   string
	}{{2, 2, "a-1 "}, {3, 3, "a-1 m-1 "}} {
		j = reopened(t, j, dir, holdjournal.WithOwner("tenant-1", "proj-1"), holdjournal.WithMaxEntries(tc.maxEntries))
		l, err := j.List(context.Background(), 8)
		if err != nil {
			t.Fatalf("listing under %d entries: %v", tc.maxEntries, err)
		}
		if heldIDs(l) != tc.held || l.Interrupted != 1 || l.Unreadable != tc.unreadable || l.Complete {
			t.Errorf("under %d entries the pass reported %+v; want held %q, 1 interrupted, %d unreadable and incomplete",
				tc.maxEntries, l, tc.held, tc.unreadable)
		}
	}
}

// TestThePlanesOwnBoundStopsThePassAmongUndecodableEntries: the pass hands
// back two holds under a bound of two and stops at the third, so the
// undecodable entry before it is counted and the one after it is never read.
func TestThePlanesOwnBoundStopsThePassAmongUndecodableEntries(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir, holdjournal.WithOwner("tenant-1", "proj-1"))
	for _, id := range []string{"m-1", "m-2", "m-3", "m-4", "m-5"} {
		recordOf(t, j, "tenant-1", "proj-1", id)
	}
	breakEntry(t, dir, "m-2")
	breakEntry(t, dir, "m-5")
	l, err := j.List(context.Background(), 2)
	if err != nil {
		t.Fatalf("listing: %v", err)
	}
	if heldIDs(l) != "m-1 m-3 " || l.Unreadable != 1 || l.Complete {
		t.Errorf("the pass reported %+v; want m-1 and m-3 held, 1 unreadable and incomplete", l)
	}
}
