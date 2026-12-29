//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/holdjournal"
)

// spoilText rewrites an entry with old spelled as with.
func spoilText(old, with string) func(*testing.T, string) {
	return func(t *testing.T, path string) {
		t.Helper()
		refile(t, path, func(b string) string { return strings.Replace(b, old, with, 1) })
	}
}

// TestDoctorNeverHasALaterReleasesEntryMovedOut: an entry whose approval holds
// a member, a state's name or a state's number this build does not know is
// given the remedy of a newer version. One whose approval is damaged in fact is
// still to be moved out.
func TestDoctorNeverHasALaterReleasesEntryMovedOut(t *testing.T) {
	const newer = "newer version or unknown member"
	for name, c := range map[string]struct {
		spoil        func(*testing.T, string)
		kind, remedy string
	}{
		"a later member":              {spoilText(`"approvalId"`, `"later":1,"approvalId"`), newer, otherBuild},
		"a later state's name":        {spoilText(`"APPROVAL_STATE_PENDING"`, `"APPROVAL_STATE_LATER"`), newer, otherBuild},
		"a later state's number":      {spoilText(`"APPROVAL_STATE_PENDING"`, `99`), newer, otherBuild},
		"an approval of another type": {spoilText(`"APPROVAL_STATE_PENDING"`, `[]`), "damaged", moveItOut},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			spoiledHold(t, records, holds, "req-1", c.spoil)
			line := doctorLine(t, tr, "unknown approvals ")
			named := "; 1 entry(ies) cannot be read" + marksStand + "; " + filepath.Base(holdFile(holds, "req-1")) + " (" + c.kind + "): "
			if !strings.Contains(line, named) || !strings.HasSuffix(line, c.remedy) || strings.Count(line, "remedy for ") != 1 {
				t.Errorf("the approvals line is %q, want %q and only %q", line, named, c.remedy)
			}
		})
	}
}

// TestDoctorPrintsNoValueOfAnUnreadableEntry: a marker planted in an entry as a
// member's name, a state and a text reaches neither of doctor's streams.
func TestDoctorPrintsNoValueOfAnUnreadableEntry(t *testing.T) {
	const marker = "s3cr3t-value"
	for name, spoil := range map[string]func(*testing.T, string){
		"a member's name": spoilText(`"approvalId"`, `"`+marker+`":1,"approvalId"`),
		"a state":         spoilText(`"APPROVAL_STATE_PENDING"`, `"`+marker+`"`),
		"a text":          spoilText(`"requestedAt":"`, `"requestedAt":"`+marker),
		"the version":     spoilText(`"schema_version":"1.0"`, `"schema_version":"`+marker+`"`),
		"the request":     spoilText(`"request_id":"req-1"`, `"request_id":"`+marker+`"`),
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			spoiledHold(t, records, holds, "req-1", spoil)
			var stdout, stderr bytes.Buffer
			doctor(context.Background(), tr.config, &stdout, &stderr)
			if !strings.Contains(stdout.String(), "; 1 entry(ies) cannot be read"+marksStand) {
				t.Fatalf("doctor names no unreadable entry:\n%s", stdout.String())
			}
			if out := stdout.String() + stderr.String(); strings.Contains(out, marker) {
				t.Errorf("doctor prints the marker:\n%s", out)
			}
		})
	}
}

// TestDoctorGivesNoCountWhereItFoundNoUnreadableEntry: a journal over
// approvals.max_records whose entries read so far all decode. Doctor's verdict
// stays unknown, and it says what it does not know without counting none.
func TestDoctorGivesNoCountWhereItFoundNoUnreadableEntry(t *testing.T) {
	const found = "; no unreadable entry was found among those read, and those past them are not known: "
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	foreignHold(t, records, holds, "acme", "orders", "req-1")
	foreignHold(t, records, holds, "acme", "orders", "req-2")
	for _, key := range []string{"approvals.max_records", "approvals.max_held", "approvals.reconcile_max"} {
		setEnv(t, key, "1")
	}
	line := doctorLine(t, tr, "unknown approvals ")
	if want := found + "the pass stopped at approvals.max_records"; !strings.HasSuffix(line, want) || strings.Contains(line, "at least 0") {
		t.Errorf("the approvals line is %q, want it to end %q", line, want)
	}
	if got, want := unreadableFound(0, holdjournal.Unreadable{}, errors.New("cut short")), found+"the pass that names them did not finish: cut short"; got != want {
		t.Errorf("a pass that failed having found none says %q, want %q", got, want)
	}
}
