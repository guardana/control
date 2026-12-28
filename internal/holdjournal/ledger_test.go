package holdjournal_test

import (
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/holdjournal"
)

const ledgerBinding = approval.Binding("bind-ledger")

// openLedger opens the ledger of a journal over dir, closed with the journal
// when the test ends.
func openLedger(t *testing.T, dir string, opts ...holdjournal.Option) (*holdjournal.Journal, *holdjournal.Ledger) {
	t.Helper()
	j := openJournal(t, dir, opts...)
	l, err := j.Ledger()
	if err != nil {
		t.Fatalf("opening the ledger: %v", err)
	}
	return j, l
}

// ledgerFiles is the names under the ledger directory, read from the
// directory itself.
func ledgerFiles(t *testing.T, dir string) []string {
	t.Helper()
	listed, err := os.ReadDir(filepath.Join(dir, "ledger"))
	if err != nil {
		t.Fatalf("reading the ledger directory: %v", err)
	}
	var names []string
	for _, e := range listed {
		names = append(names, e.Name())
	}
	return names
}

// TestSixteenSpendsOfOneApprovalSpendItOnce: the spend is one
// compare-and-swap, however many retries race for it, and a plane that comes
// back finds the mark.
func TestSixteenSpendsOfOneApprovalSpendItOnce(t *testing.T) {
	dir := newDir(t)
	j, l := openLedger(t, dir)
	var wg sync.WaitGroup
	results := make([]error, 16)
	for i := range results {
		wg.Go(func() {
			results[i] = l.Spend(context.Background(), ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base())
		})
	}
	wg.Wait()
	spent, refused := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			spent++
		case errors.Is(err, holdjournal.ErrSpent):
			refused++
		default:
			t.Errorf("a spend answered %v", err)
		}
	}
	if spent != 1 || refused != 15 {
		t.Fatalf("16 spends: %d spent, %d refused as spent; want 1 and 15", spent, refused)
	}
	if again, err := j.Ledger(); err != nil || again != l {
		t.Errorf("a second Ledger call answered %p, %v; want the same handle", again, err)
	}
	if _, err := holdjournal.Open(dir); !errors.Is(err, holdjournal.ErrLocked) {
		t.Errorf("a second plane over the directory: %v, want ErrLocked, so no second writer reaches the ledger", err)
	}
	expectSpentAfterRestart(t, dir, j, l)
}

// expectSpentAfterRestart closes j, holds its ledger l to refusing a spend
// once closed, and holds the ledger a plane coming back opens to the mark.
func expectSpentAfterRestart(t *testing.T, dir string, j *holdjournal.Journal, l *holdjournal.Ledger) {
	t.Helper()
	if err := j.Close(); err != nil {
		t.Fatalf("closing: %v", err)
	}
	if err := l.Spend(context.Background(), ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base()); !errors.Is(err, holdjournal.ErrClosed) {
		t.Errorf("a spend on a closed journal's ledger: %v, want ErrClosed", err)
	}
	_, back := openLedger(t, dir)
	if err := back.Spend(context.Background(), ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base().Add(time.Second)); !errors.Is(err, holdjournal.ErrSpent) {
		t.Errorf("the same spend after a restart: %v, want ErrSpent", err)
	}
	marks, err := back.Lookup(context.Background(), ledgerBinding, base())
	if err != nil || !maps.Equal(marks, map[string]holdjournal.Mark{"req-1": holdjournal.MarkConsumed}) {
		t.Errorf("Lookup after a restart = %v, %v; want req-1 consumed", marks, err)
	}
}

// TestASpendAndASettleRefuseEachOther: an approval the plane gave up on is
// never spent, and a spent one is never given up on; each call repeated is
// what it was.
func TestASpendAndASettleRefuseEachOther(t *testing.T) {
	dir := newDir(t)
	_, l := openLedger(t, dir)
	ctx := context.Background()
	if err := l.Settle(ctx, ledgerBinding, "req-1", "appr-1", expiry(), base()); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	if err := l.Settle(ctx, ledgerBinding, "req-1", "appr-1", expiry(), base()); err != nil {
		t.Errorf("a second Settle: %v, want nil, since the mark asked for is the mark on disk", err)
	}
	if err := l.Spend(ctx, ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base()); !errors.Is(err, holdjournal.ErrSettled) {
		t.Errorf("Spend after Settle: %v, want ErrSettled", err)
	}
	if err := l.Spend(ctx, ledgerBinding, "req-2", "appr-2", "duty-officer", expiry(), base()); err != nil {
		t.Fatalf("Spend: %v", err)
	}
	if err := l.Settle(ctx, ledgerBinding, "req-2", "appr-2", expiry(), base()); !errors.Is(err, holdjournal.ErrSpent) {
		t.Errorf("Settle after Spend: %v, want ErrSpent", err)
	}
	// The same request under another approval id is another mark.
	if err := l.Spend(ctx, ledgerBinding, "req-1", "appr-3", "duty-officer", expiry(), base()); err != nil {
		t.Errorf("a spend of another approval of a settled request: %v, want nil", err)
	}
	if got := len(ledgerFiles(t, dir)); got != 4 {
		t.Errorf("the ledger directory holds %d names, want three marks and the marker", got)
	}
}

// TestAMarkThatWillNotDecodeRefusesOnlyTheLookup: a lookup reads every mark
// under its binding, so one that will not decode refuses it. A settle and a
// spend read only their own approval's names, so beside that mark another
// approval is still given up, and a spend of it after that is still refused.
func TestAMarkThatWillNotDecodeRefusesOnlyTheLookup(t *testing.T) {
	dir := newDir(t)
	_, l := openLedger(t, dir)
	ctx := context.Background()
	if err := l.Spend(ctx, ledgerBinding, "req-other", "appr-other", "p", expiry(), base()); err != nil {
		t.Fatalf("Spend: %v", err)
	}
	var mark string
	for _, name := range ledgerFiles(t, dir) {
		if strings.HasSuffix(name, ".consumed") {
			mark = filepath.Join(dir, "ledger", name)
		}
	}
	raw := readFile(t, mark)
	raw[len(raw)-3] ^= 0x01
	writeFile(t, mark, raw)
	if _, err := l.Lookup(ctx, ledgerBinding, base()); !errors.Is(err, holdjournal.ErrCorrupt) {
		t.Fatalf("a lookup beside a mark whose checksum fails: %v, want ErrCorrupt", err)
	}
	if err := l.Settle(ctx, ledgerBinding, "req-1", "appr-1", expiry(), base()); err != nil {
		t.Errorf("a settle beside that mark: %v, want nil", err)
	}
	if err := l.Spend(ctx, ledgerBinding, "req-1", "appr-1", "p", expiry(), base()); !errors.Is(err, holdjournal.ErrSettled) {
		t.Errorf("a spend of the settled approval beside that mark: %v, want ErrSettled", err)
	}
}

// TestLookupAnswersItsBindingAndASpendWins: a lookup reads the marks under
// its binding and no other, and a request with a settled approval and a
// spent one reads as spent, whichever mark the directory lists first.
func TestLookupAnswersItsBindingAndASpendWins(t *testing.T) {
	_, l := openLedger(t, newDir(t))
	ctx := context.Background()
	want := map[string]holdjournal.Mark{}
	for _, req := range []string{"r0", "r1", "r2", "r3", "r4", "r5", "r6", "r7"} {
		if err := l.Settle(ctx, ledgerBinding, req, "settled-"+req, expiry(), base()); err != nil {
			t.Fatalf("Settle %s: %v", req, err)
		}
		if err := l.Spend(ctx, ledgerBinding, req, "spent-"+req, "duty-officer", expiry(), base()); err != nil {
			t.Fatalf("Spend %s: %v", req, err)
		}
		want[req] = holdjournal.MarkConsumed
	}
	if err := l.Settle(ctx, ledgerBinding, "only-settled", "appr-x", expiry(), base()); err != nil {
		t.Fatalf("Settle: %v", err)
	}
	want["only-settled"] = holdjournal.MarkNotResumed
	if err := l.Spend(ctx, "bind-other", "elsewhere", "appr-y", "duty-officer", expiry(), base()); err != nil {
		t.Fatalf("Spend under another binding: %v", err)
	}
	marks, err := l.Lookup(ctx, ledgerBinding, base())
	if err != nil || !maps.Equal(marks, want) {
		t.Errorf("Lookup = %v, %v; want %v", marks, err, want)
	}
	none, err := l.Lookup(ctx, "bind-nobody", base())
	if err != nil || none == nil || len(none) != 0 {
		t.Errorf("Lookup of a binding with no marks = %v, %v; want an empty map", none, err)
	}
}

// TestTheLedgerRefusesWhatNamesNoApproval: no call is read as "any approval
// will do", and each bound is held at its edge.
func TestTheLedgerRefusesWhatNamesNoApproval(t *testing.T) {
	dir := newDir(t)
	_, l := openLedger(t, dir)
	ctx := context.Background()
	at128, at129 := strings.Repeat("r", 128), strings.Repeat("r", 129)
	cases := map[string]struct {
		call func() error
		want error
	}{
		"a zero now":             {func() error { return l.Spend(ctx, ledgerBinding, "r", "a", "p", expiry(), time.Time{}) }, holdjournal.ErrZeroTime},
		"a zero settle":          {func() error { return l.Settle(ctx, ledgerBinding, "r", "a", expiry(), time.Time{}) }, holdjournal.ErrZeroTime},
		"no binding":             {func() error { return l.Spend(ctx, "", "r", "a", "p", expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"no request":             {func() error { return l.Spend(ctx, ledgerBinding, "", "a", "p", expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"no approval":            {func() error { return l.Settle(ctx, ledgerBinding, "r", "", expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"no proof":               {func() error { return l.Spend(ctx, ledgerBinding, "r", "a", "", expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"a proof over 512":       {func() error { return l.Spend(ctx, ledgerBinding, "r", "a", strings.Repeat("p", 513), expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"a request over 128":     {func() error { return l.Spend(ctx, ledgerBinding, at129, "a", "p", expiry(), base()) }, holdjournal.ErrLedgerEntry},
		"a lookup of no binding": {func() error { _, err := l.Lookup(ctx, "", base()); return err }, holdjournal.ErrLedgerEntry},
		"a lookup at zero":       {func() error { _, err := l.Lookup(ctx, ledgerBinding, time.Time{}); return err }, holdjournal.ErrZeroTime},
		"a prune at zero":        {func() error { _, err := l.Prune(ctx, time.Time{}, time.Hour); return err }, holdjournal.ErrZeroTime},
		"a prune of no lifetime": {func() error { _, err := l.Prune(ctx, base(), 0); return err }, holdjournal.ErrPruneLifetime},
		"a prune of less":        {func() error { _, err := l.Prune(ctx, base(), -time.Nanosecond); return err }, holdjournal.ErrPruneLifetime},
		"a spend of no expiry":   {func() error { return l.Spend(ctx, ledgerBinding, "r", "a", "p", time.Time{}, base()) }, holdjournal.ErrLedgerEntry},
		"a settle of no expiry":  {func() error { return l.Settle(ctx, ledgerBinding, "r", "a", time.Time{}, base()) }, holdjournal.ErrLedgerEntry},
		"a spend at the expiry":  {func() error { return l.Spend(ctx, ledgerBinding, "r", "a", "p", expiry(), expiry()) }, holdjournal.ErrLedgerEntry},
		"an expiry no year spells": {func() error {
			return l.Spend(ctx, ledgerBinding, "r", "a", "p", time.Date(10000, time.January, 1, 0, 0, 0, 0, time.UTC), base())
		}, holdjournal.ErrLedgerEntry},
	}
	for name, c := range cases {
		if err := c.call(); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if err := l.Spend(ctx, ledgerBinding, at128, "a", strings.Repeat("p", 512), base().Add(time.Nanosecond), base()); err != nil {
		t.Errorf("a request id, a proof and an expiry at their bounds: %v", err)
	}
	if got := len(ledgerFiles(t, dir)); got != 2 {
		t.Errorf("the ledger holds %d names after the refusals, want one mark and the marker", got)
	}
}

// spentMark is the path of the one spend's mark in the ledger under dir.
func spentMark(t *testing.T, dir string) string {
	t.Helper()
	var found []string
	for _, name := range ledgerFiles(t, dir) {
		if strings.HasSuffix(name, ".consumed") {
			found = append(found, filepath.Join(dir, "ledger", name))
		}
	}
	if len(found) != 1 {
		t.Fatalf("the ledger holds the spends %v, want one", found)
	}
	return found[0]
}

// framedMark frames body as a mark is on disk, computed here from the format
// and not by the package.
func framedMark(body string) []byte {
	out := append([]byte("SPENTLGR"), make([]byte, 8)...)
	binary.BigEndian.PutUint32(out[8:], uint32(len(body))) //nolint:gosec // G115: a test's body is small
	binary.BigEndian.PutUint32(out[12:], crc32.Checksum([]byte(body), crc32.MakeTable(crc32.Castagnoli)))
	return append(out, body...)
}

const (
	spentHead = `"mark":"consumed","binding":"bind-ledger","request_id":"req-1","approval_id":"appr-1","proof":"duty-officer","written":"2026-03-01T12:00:00Z"`
	// spentV10 and spentV11 are one spend at base as an earlier release
	// writes it, and as this one does for an approval that expires at expiry.
	spentV10 = `{"schema_version":"1.0",` + spentHead + `}`
	spentV11 = `{"schema_version":"1.1",` + spentHead + `,"forget_after":"2026-03-01T12:15:00Z"}`
)

// TestEveryMarkSaysHowLongItIsKept: the bytes of a spend, of a give-up before
// the approval's expiry and of one after it. Each is a 1.1 mark; the directory's
// marker is the 1.0 one every release writes.
func TestEveryMarkSaysHowLongItIsKept(t *testing.T) {
	dir := newDir(t)
	_, l := openLedger(t, dir)
	ctx := context.Background()
	if err := errors.Join(
		l.Spend(ctx, ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base()),
		l.Settle(ctx, ledgerBinding, "req-2", "appr-2", expiry(), base()),
		l.Settle(ctx, ledgerBinding, "req-3", "appr-3", expiry(), expiry().Add(time.Second)),
	); err != nil {
		t.Fatal(err)
	}
	settled := func(n, written, forget string) string {
		return `{"schema_version":"1.1","mark":"not_resumed","binding":"bind-ledger","request_id":"req-` + n + `","approval_id":"appr-` + n +
			`","proof":"","written":"` + written + `","forget_after":"` + forget + `"}`
	}
	want := map[string]bool{
		string(framedMark(spentV11)): true,
		string(framedMark(settled("2", "2026-03-01T12:00:00Z", "2026-03-01T12:15:00Z"))): true,
		string(framedMark(settled("3", "2026-03-01T12:15:01Z", "2026-03-01T12:15:01Z"))): true,
		`{"schema_version":"1.0","kind":"spent_ledger"}` + "\n":                          true,
	}
	got := map[string]bool{}
	for _, name := range ledgerFiles(t, dir) {
		got[string(readFile(t, filepath.Join(dir, "ledger", name)))] = true
	}
	if !maps.Equal(got, want) {
		t.Errorf("the ledger holds %v, want %v", got, want)
	}
}

// TestAMarkIsReadByItsVersionAndItsMembersTogether: each body stands under the
// name of the spend it was, its frame whole. One that disagrees with itself on
// how long it is kept is refused by a lookup, an inspection and a prune, and
// stays: the approval still reads spent, since a spend is refused by the name.
func TestAMarkIsReadByItsVersionAndItsMembersTogether(t *testing.T) {
	forget := func(value string) string {
		return `{"schema_version":"1.1",` + spentHead + `,"forget_after":` + value + `}`
	}
	for name, c := range map[string]struct {
		body string
		want error
	}{
		"1.0":                             {spentV10, nil},
		"1.1":                             {spentV11, nil},
		"1.1 kept a nanosecond":           {forget(`"2026-03-01T12:00:00.000000001Z"`), nil},
		"1.1 kept to the last year":       {forget(`"9999-12-31T23:59:59.999999999Z"`), nil},
		"1.0 with the member":             {`{"schema_version":"1.0",` + spentHead + `,"forget_after":"2026-03-01T12:15:00Z"}`, holdjournal.ErrMalformed},
		"1.0 with the member zero":        {`{"schema_version":"1.0",` + spentHead + `,"forget_after":"0001-01-01T00:00:00Z"}`, holdjournal.ErrMalformed},
		"1.0 with the member null":        {`{"schema_version":"1.0",` + spentHead + `,"forget_after":null}`, holdjournal.ErrMalformed},
		"1.1 without it":                  {`{"schema_version":"1.1",` + spentHead + `}`, holdjournal.ErrMalformed},
		"1.2 without it":                  {`{"schema_version":"1.2",` + spentHead + `}`, holdjournal.ErrMalformed},
		"1.2 with another member":         {`{"schema_version":"1.2",` + spentHead + `,"forget_after":"2026-03-01T12:15:00Z","later":1}`, holdjournal.ErrUnknownField},
		"2.0":                             {`{"schema_version":"2.0",` + spentHead + `,"forget_after":"2026-03-01T12:15:00Z"}`, holdjournal.ErrSchemaVersion},
		"the member null":                 {forget(`null`), holdjournal.ErrMalformed},
		"the member twice":                {forget(`"2026-03-01T12:15:00Z","forget_after":"2026-03-01T13:15:00Z"`), holdjournal.ErrMalformed},
		"the member in another case":      {`{"schema_version":"1.1",` + spentHead + `,"Forget_After":"2026-03-01T12:15:00Z"}`, holdjournal.ErrUnknownField},
		"a negative number":               {forget(`-1`), holdjournal.ErrFieldType},
		"a negative number in a string":   {forget(`"-1"`), holdjournal.ErrMalformed},
		"a negative year":                 {forget(`"-2026-03-01T12:15:00Z"`), holdjournal.ErrMalformed},
		"not a time":                      {forget(`"in an hour"`), holdjournal.ErrMalformed},
		"empty":                           {forget(`""`), holdjournal.ErrMalformed},
		"another zone":                    {forget(`"2026-03-01T13:15:00+01:00"`), holdjournal.ErrMalformed},
		"the zero time":                   {forget(`"0001-01-01T00:00:00Z"`), holdjournal.ErrLedgerEntry},
		"past the last year":              {forget(`"10000-01-01T00:00:00Z"`), holdjournal.ErrMalformed},
		"when it was written":             {forget(`"2026-03-01T12:00:00Z"`), holdjournal.ErrLedgerEntry},
		"a nanosecond before it was made": {forget(`"2026-03-01T11:59:59.999999999Z"`), holdjournal.ErrLedgerEntry},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := newDir(t)
			j, l := openLedger(t, dir)
			if err := l.Spend(ctx, ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base()); err != nil {
				t.Fatal(err)
			}
			writeFile(t, spentMark(t, dir), framedMark(c.body))
			_, looked := l.Lookup(ctx, ledgerBinding, base())
			_, inspected := j.InspectLedger()
			n, pruned := l.Prune(ctx, base(), time.Hour)
			for call, err := range map[string]error{"a lookup": looked, "an inspection": inspected, "a prune": pruned} {
				if !errors.Is(err, c.want) {
					t.Errorf("%s: %v, want %v", call, err, c.want)
				}
			}
			if n != 0 {
				t.Errorf("a prune as the mark was written forgot %d", n)
			}
			if c.want != nil {
				if n, err := l.Prune(ctx, base().AddDate(100, 0, 0), time.Hour); n != 0 || !errors.Is(err, c.want) {
					t.Errorf("a prune a century on = %d, %v; want the mark kept and %v", n, err, c.want)
				}
			}
			if err := l.Spend(ctx, ledgerBinding, "req-1", "appr-1", "duty-officer", expiry(), base()); !errors.Is(err, holdjournal.ErrSpent) {
				t.Errorf("the spend again: %v, want ErrSpent", err)
			}
		})
	}
}

// TestTheLedgerDirectoryIsTheJournals: a temporary file a crash left is swept
// when the ledger opens, a name the ledger did not write refuses it, a mark
// that disagrees with its name or will not decode refuses the lookup that
// reads it, and the journal lists its entries with the ledger beside them.
func TestTheLedgerDirectoryIsTheJournals(t *testing.T) {
	dir := newDir(t)
	j, l := openLedger(t, dir)
	record(t, j, "req-held")
	if err := l.Spend(context.Background(), ledgerBinding, "req-1", "appr-1", "p", expiry(), base()); err != nil {
		t.Fatalf("Spend: %v", err)
	}
	listing, err := j.List(context.Background(), 10)
	if err != nil || len(listing.Held) != 1 || !listing.Complete {
		t.Fatalf("the journal beside its ledger lists %+v, %v; want its one entry, complete", listing, err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("closing: %v", err)
	}
	torn := filepath.Join(dir, "ledger", "tmp.TORN.part")
	writeFile(t, torn, []byte("half a mark"))
	_, l = openLedger(t, dir)
	if _, err := os.Lstat(torn); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the torn temporary file is still there after the ledger opened: %v", err)
	}
	stray := filepath.Join(dir, "ledger", "consumed")
	writeFile(t, stray, []byte("a planted name"))
	if _, err := l.Lookup(context.Background(), ledgerBinding, base()); !errors.Is(err, holdjournal.ErrForeignFile) {
		t.Errorf("a lookup beside a foreign name: %v, want ErrForeignFile", err)
	}
	if err := os.Remove(stray); err != nil {
		t.Fatal(err)
	}
	var mark string
	for _, name := range ledgerFiles(t, dir) {
		if strings.HasSuffix(name, ".consumed") {
			mark = filepath.Join(dir, "ledger", name)
		}
	}
	raw := readFile(t, mark)
	raw[len(raw)-3] ^= 0x01
	writeFile(t, mark, raw)
	if _, err := l.Lookup(context.Background(), ledgerBinding, base()); !errors.Is(err, holdjournal.ErrCorrupt) {
		t.Errorf("a lookup of a mark whose checksum fails: %v, want ErrCorrupt", err)
	}
}

// TestAForeignNameOrAFileAtTheLedgerNameRefusesTheLedger: the ledger opens
// over nothing but what it wrote, and the journal reads a regular file named
// like the ledger as the foreign name it is.
func TestAForeignNameOrAFileAtTheLedgerNameRefusesTheLedger(t *testing.T) {
	dir := newDir(t)
	j, _ := openLedger(t, dir)
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "ledger", "stray.json"), []byte("{}"))
	j = openJournal(t, dir)
	if _, err := j.Ledger(); !errors.Is(err, holdjournal.ErrForeignFile) {
		t.Errorf("a ledger holding a foreign name: %v, want ErrForeignFile", err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}

	other := newDir(t)
	if err := openJournal(t, other).Close(); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(other, "ledger"), []byte("not a directory"))
	if _, err := holdjournal.Open(other); !errors.Is(err, holdjournal.ErrForeignFile) {
		t.Errorf("a journal with a regular file at the ledger's name: %v, want ErrForeignFile", err)
	}
	reader, err := holdjournal.OpenReadOnly(dir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	defer func() { _ = reader.Close() }()
	if _, err := reader.Ledger(); !errors.Is(err, holdjournal.ErrReadOnly) {
		t.Errorf("a read-only journal's ledger: %v, want ErrReadOnly", err)
	}
}

// TestAnInspectionPassesAMarkASweepRemovedAsItRead: InspectLedger takes no
// lock, so a live plane's sweep may remove a mark between the listing and its
// read. That mark is gone, not damaged, and the ledger still opens; a mark
// changed in the same gap is still read and refused.
func TestAnInspectionPassesAMarkASweepRemovedAsItRead(t *testing.T) {
	for _, c := range []struct {
		name    string
		change  func(path string) error
		marks   int
		refused bool
	}{
		{"removed", os.Remove, 1, false},
		{"written over", func(path string) error { return os.WriteFile(path, []byte("not a mark\n"), 0o600) }, 0, true},
		{"a directory in its place", func(path string) error {
			return errors.Join(os.Remove(path), os.Mkdir(path, 0o700))
		}, 0, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, reader := twoMarksReadOnly(t)
			changed := ""
			var changeErr error
			restore := holdjournal.SetBeforeInspectMark(func(name string) {
				if changed == "" {
					changed = name
					changeErr = c.change(filepath.Join(dir, "ledger", name))
				}
			})
			defer restore()
			n, err := reader.InspectLedger()
			switch {
			case changed == "" || changeErr != nil:
				t.Fatalf("the inspection changed no mark (%v); the test examines nothing", changeErr)
			case c.refused && err == nil:
				t.Errorf("a mark %s as it was read was passed: %d mark(s)", c.name, n)
			case !c.refused && (err != nil || n != c.marks):
				t.Errorf("InspectLedger with a mark %s as it was read = %d, %v; want %d, nil", c.name, n, err, c.marks)
			}
		})
	}
}

// twoMarksReadOnly is a journal directory whose ledger holds two spent marks,
// opened again read-only as doctor opens it.
func twoMarksReadOnly(t *testing.T) (string, *holdjournal.Journal) {
	t.Helper()
	dir := newDir(t)
	j, l := openLedger(t, dir)
	for _, id := range []string{"one", "two"} {
		if err := l.Spend(context.Background(), ledgerBinding, id, "a-"+id, "p", expiry(), base()); err != nil {
			t.Fatalf("Spend: %v", err)
		}
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	reader, err := holdjournal.OpenReadOnly(dir)
	if err != nil {
		t.Fatalf("OpenReadOnly: %v", err)
	}
	t.Cleanup(func() { _ = reader.Close() })
	return dir, reader
}
