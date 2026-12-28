//go:build unix

package holdjournal_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/holdjournal"
)

// respell rewrites the entry of req-1 under dir with old spelled as with,
// framed so that only the change can refuse it.
func respell(t *testing.T, dir, old, with string) (path string) {
	t.Helper()
	path = entryFileOf(t, dir, "req-1")
	body := string(readFile(t, path)[16:])
	if strings.Count(body, old) == 0 {
		t.Fatalf("the entry holds no %s, so the case changes nothing", old)
	}
	writeFile(t, path, framedEntry(strings.Replace(body, old, with, 1)))
	return path
}

// TestAnEntryOfALaterReleaseIsUnreadableToEveryCaller: whatever an entry's
// approval holds that this build cannot name, a listing counts it unreadable
// and holds nothing from it, a flip is refused, a prune forgets no mark, and
// the file stays as it was.
func TestAnEntryOfALaterReleaseIsUnreadableToEveryCaller(t *testing.T) {
	for name, change := range map[string][2]string{
		"a member":         {`"approvalId"`, `"later":1,"approvalId"`},
		"a state's name":   {`"APPROVAL_STATE_PENDING"`, `"APPROVAL_STATE_LATER"`},
		"a state's number": {`"APPROVAL_STATE_PENDING"`, `99`},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, dir := context.Background(), newDir(t)
			j := openJournal(t, dir)
			l, err := j.Ledger()
			if err != nil {
				t.Fatal(err)
			}
			if err := l.Spend(ctx, approval.Binding("bind-other"), "req-other", "appr-other", "alice", expiry(), base()); err != nil {
				t.Fatal(err)
			}
			record(t, j, "req-1")
			path := respell(t, dir, change[0], change[1])
			before := string(readFile(t, path))

			expectUnreadableEverywhere(t, j, l)
			if after := string(readFile(t, path)); after != before {
				t.Error("the entry was written")
			}
		})
	}
}

// expectUnreadableEverywhere holds each caller that reads the entry of req-1,
// the journal's one, to refusing it, beside a ledger of one mark.
func expectUnreadableEverywhere(t *testing.T, j *holdjournal.Journal, l *holdjournal.Ledger) {
	t.Helper()
	ctx := context.Background()
	listing, err := j.List(ctx, 8)
	if want := (holdjournal.Listing{Unreadable: 1}); err != nil || !reflect.DeepEqual(listing, want) {
		t.Errorf("List = %+v, %v; want %+v", listing, err, want)
	}
	for _, state := range []holdjournal.State{holdjournal.StateResuming, holdjournal.StateClosing} {
		if err := j.Mark(ctx, "req-1", state); err == nil {
			t.Errorf("the entry was flipped into %v", state)
		}
	}
	if n, err := l.Prune(ctx, expiry().Add(24*time.Hour), time.Minute); n != 0 || err == nil {
		t.Errorf("Prune = %d, %v; want no mark forgotten and the pass refused", n, err)
	}
	if marks, err := j.InspectLedger(); err != nil || marks != 1 {
		t.Errorf("the ledger holds %d mark(s), %v; want the one spent", marks, err)
	}
}

// TestARefusedEntryQuotesNoValueOfItself: a marker stands in each place of an
// entry a writer can put bytes. The entry is refused, and no refusal of it
// holds the marker.
func TestARefusedEntryQuotesNoValueOfItself(t *testing.T) {
	const marker = "s3cr3t-value"
	for name, change := range map[string][2]string{
		"a member of the entry":        {`"binding"`, `"` + marker + `":1,"binding"`},
		"the schema version":           {`"schema_version":"1.1"`, `"schema_version":"` + marker + `"`},
		"the state":                    {`"state":"held"`, `"state":"` + marker + `"`},
		"the expiry":                   {`"expires":"2026`, `"expires":"` + marker + `2026`},
		"the line digest":              {`"last_line_digest":"`, `"last_line_digest":"` + marker},
		"a member of the approval":     {`"approvalId"`, `"` + marker + `":1,"approvalId"`},
		"a member's value":             {`"approvalId"`, `"later":"` + marker + `","approvalId"`},
		"the approval's state":         {`"APPROVAL_STATE_PENDING"`, `"` + marker + `"`},
		"the approval's time":          {`"requestedAt":"`, `"requestedAt":"` + marker},
		"the approval's version":       {`"schemaVersion":"1.0"`, `"schemaVersion":"` + marker + `"`},
		"the approval's request":       {`"requestId":"req-1"`, `"requestId":"` + marker + `"`},
		"a string where a bool stands": {`"approvalId"`, `"multiUse":"` + marker + `","approvalId"`},
	} {
		t.Run(name, func(t *testing.T) { expectNoValue(t, change[0], change[1], marker) })
	}
	const digits = "4111111111111111"
	t.Run("a number", func(t *testing.T) { expectNoValue(t, `"binding"`, `"event_count":-`+digits+`,"binding"`, digits) })
	t.Run("a number for a state", func(t *testing.T) { expectNoValue(t, `"APPROVAL_STATE_PENDING"`, digits, digits) })
	t.Run("a number for a text", func(t *testing.T) {
		expectNoValue(t, `"approvalId":"appr-req-1"`, `"approvalId":`+digits, digits)
	})
	t.Run("a version of digits", func(t *testing.T) {
		expectNoValue(t, `"schema_version":"1.1"`, `"schema_version":"`+digits+`.0"`, digits)
	})
}

// expectNoValue plants marker in the entry of req-1 and holds each refusal
// that reads it to a text without it.
func expectNoValue(t *testing.T, old, with, marker string) {
	t.Helper()
	dir := newDir(t)
	j := openJournal(t, dir)
	l, err := j.Ledger()
	if err != nil {
		t.Fatal(err)
	}
	record(t, j, "req-1")
	respell(t, dir, old, with)
	seen, err := j.InspectUnreadable(context.Background())
	if err != nil || len(seen.Named) != 1 {
		t.Fatalf("InspectUnreadable = %+v, %v; want the entry named", seen, err)
	}
	_, pruneErr := l.Prune(context.Background(), expiry(), time.Minute)
	for what, err := range map[string]error{
		"the inspection": seen.Named[0].Cause,
		"a flip":         j.Mark(context.Background(), "req-1", holdjournal.StateClosing),
		"a prune":        pruneErr,
	} {
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("%s is refused with %v; want a refusal without the marker", what, err)
		}
	}
}

// TestAnInspectionQuotesNoRequestIDItReadInAnEntry: an entry filed under
// another request's name holds an id its writer chose. The inspection says that
// the two disagree and not what the entry holds.
func TestAnInspectionQuotesNoRequestIDItReadInAnEntry(t *testing.T) {
	dir := newDir(t)
	j := openJournal(t, dir)
	record(t, j, "req-1")
	path := entryFileOf(t, dir, "req-1")
	body := string(readFile(t, path)[16:])
	writeFile(t, path, framedEntry(strings.ReplaceAll(body, "req-1", "s3cr3t-value")))
	expectOneUnreadable(t, j, holdjournal.UnreadableDamaged, holdjournal.ErrNameMismatch)
	seen, err := j.InspectUnreadable(context.Background())
	if err != nil || strings.Contains(seen.Named[0].Cause.Error(), "s3cr3t") {
		t.Errorf("the cause is %v, %v; want no byte of the entry's request id", seen.Named[0].Cause, err)
	}
}
