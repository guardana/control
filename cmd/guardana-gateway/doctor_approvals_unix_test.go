//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/base32"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/holdjournal"
)

// TestDoctorJudgesTheApprovalDirectoriesAsRunOpensThem: each directory the
// file provider names is refused by doctor where `run`'s open refuses it, a
// mode a group may write and another account's ownership, through a link as
// directly, and a link to a sound directory passes, as `run` follows one.
// Each refusal is first shown to be one the store's own open makes, and
// doctor's line carries that store's own refusal.
func TestDoctorJudgesTheApprovalDirectoriesAsRunOpensThem(t *testing.T) {
	for _, key := range []string{"approvals.dir", "approvals.hold_journal_dir"} {
		t.Run(key, func(t *testing.T) {
			groupWritable := storeRefusal(key, approvals.ErrPermissions, holdjournal.ErrPermissions) + ": mode 0770"
			t.Run("group-writable", func(t *testing.T) {
				tr := newTree(t)
				dir := tr.approvalDir(t, key)
				chmod(t, dir, 0o770)
				expectStoreRefuses(t, key, dir)
				expectDoctorRefuses(t, tr, key+": ", groupWritable)
			})
			t.Run("a link to a group-writable directory", func(t *testing.T) {
				tr := newTree(t)
				target := filepath.Join(tr.dir, "shared")
				if err := os.Mkdir(target, 0o750); err != nil {
					t.Fatal(err)
				}
				chmod(t, target, 0o770)
				link := tr.linkApprovalDir(t, key, target)
				expectStoreRefuses(t, key, link)
				expectDoctorRefuses(t, tr, key+": ", groupWritable)
			})
			t.Run("owned by another account", func(t *testing.T) {
				if os.Geteuid() == 0 {
					t.Skip("the root account owns the directory this case points at, so nothing here is another account's")
				}
				tr := newTree(t)
				tr.approvalDir(t, key)
				setEnv(t, key, "/usr")
				expectStoreRefuses(t, key, "/usr")
				expectDoctorRefuses(t, tr, key+": ", storeRefusal(key, approvals.ErrOwner, holdjournal.ErrOwner))
			})
			t.Run("a link to a sound directory", func(t *testing.T) {
				tr := newTree(t)
				target := filepath.Join(tr.dir, "elsewhere")
				if err := os.Mkdir(target, 0o750); err != nil {
					t.Fatal(err)
				}
				tr.linkApprovalDir(t, key, target)
				var out bytes.Buffer
				doctor(context.Background(), tr.config, &out, &out)
				if !strings.Contains(out.String(), "\nok      approvals ") {
					t.Errorf("a link to a directory run opens is refused:\n%s", out.String())
				}
			})
		})
	}
}

// TestDoctorJudgesTheSpentLedgerAsRunOpensIt: a ledger beside the hold
// journal that run refuses to open, by a damaged marker, a name it did not
// write or a mark that will not decode, fails doctor, which names the
// ledger; the intact ledger passes.
func TestDoctorJudgesTheSpentLedgerAsRunOpensIt(t *testing.T) {
	for _, c := range []struct {
		name   string
		damage func(t *testing.T, ledger string)
		why    string
	}{
		{"a damaged marker", func(t *testing.T, ledger string) {
			writeOver(t, filepath.Join(ledger, "ledger.meta"), "{\"schema_version\":\"1.0\",\"kind\":\"journal\"}\n")
		}, `the ledger's marker names kind "journal"`},
		{"a name the ledger did not write", func(t *testing.T, ledger string) {
			writeOver(t, filepath.Join(ledger, "notes.txt"), "x\n")
		}, `the ledger's "notes.txt"`},
		{"a mark that will not decode", func(t *testing.T, ledger string) {
			marks, err := filepath.Glob(filepath.Join(ledger, "*"))
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for _, m := range marks {
				if filepath.Base(m) != "ledger.meta" {
					writeOver(t, m, "not a mark\n")
					n++
				}
			}
			if n != 1 {
				t.Fatalf("the ledger holds %d mark(s), want the one this test spent", n)
			}
		}, "the spent ledger, which run opens and sweeps: the ledger's \""},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTree(t)
			_, holds := tr.fileProvider(t)
			spendOnce(t, holds)
			if line := doctorLine(t, tr, "ok      approvals "); !strings.Contains(line, "the spent ledger holds 1 mark(s)") {
				t.Fatalf("the intact ledger's line is %q, want it to count the one mark", line)
			}
			c.damage(t, filepath.Join(holds, "ledger"))
			if _, j, err := openJournal(tr.load(t)); err == nil {
				_ = j.Close()
				t.Fatal("run opens the damaged ledger, so the case is not one run refuses")
			}
			expectDoctorRefuses(t, tr, "approvals.hold_journal_dir: ", c.why)
		})
	}
}

// spendOnce makes the journal in holds and its ledger, and spends one
// approval in it, as a plane that resumed one hold leaves them.
func spendOnce(t *testing.T, holds string) {
	t.Helper()
	j, err := holdjournal.Open(holds)
	if err != nil {
		t.Fatalf("opening the journal: %v", err)
	}
	l, err := j.Ledger()
	if err != nil {
		t.Fatalf("opening the ledger: %v", err)
	}
	if err := l.Spend(context.Background(), approval.Binding("binding-a"), "req-1", "appr-1", "alice", time.Now().Add(time.Minute), time.Now()); err != nil {
		t.Fatalf("Spend: %v", err)
	}
	if err := j.Close(); err != nil {
		t.Fatalf("closing the journal: %v", err)
	}
}

func writeOver(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// approvalDir sets the tree up for the directory authority and returns the
// directory key names.
func (tr tree) approvalDir(t *testing.T, key string) string {
	t.Helper()
	records, holds := tr.fileProvider(t)
	if key == "approvals.dir" {
		return records
	}
	return holds
}

// linkApprovalDir sets the tree up for the directory authority and points key at a
// link to target.
func (tr tree) linkApprovalDir(t *testing.T, key, target string) string {
	t.Helper()
	tr.approvalDir(t, key)
	link := filepath.Join(tr.dir, "linked")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	setEnv(t, key, link)
	return link
}

func chmod(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// expectStoreRefuses opens dir with the handle of key's store that takes no
// lock, which judges the directory as the plane's open does, and wants a
// refusal.
func expectStoreRefuses(t *testing.T, key, dir string) {
	t.Helper()
	var err error
	if key == "approvals.dir" {
		var a *approvals.Approver
		if a, err = approvals.OpenApprover(dir); err == nil {
			_ = a.Close()
		}
	} else {
		var j *holdjournal.Journal
		if j, err = holdjournal.OpenReadOnly(dir); err == nil {
			_ = j.Close()
		}
	}
	if err == nil {
		t.Fatalf("the store opens %s, so the case is not one run refuses", dir)
	}
}

// storeRefusal is the text of the refusal key's store makes.
func storeRefusal(key string, records, holds error) string {
	if key == "approvals.dir" {
		return records.Error()
	}
	return holds.Error()
}

// expectDoctorRefuses wants the approvals check to fail, naming key and why.
func expectDoctorRefuses(t *testing.T, tr tree, key, why string) {
	t.Helper()
	line := doctorLine(t, tr, "fail    approvals ")
	if !strings.Contains(line, key) || !strings.Contains(line, why) {
		t.Errorf("the approvals line is %q, want it to name %q and %q", line, key, why)
	}
}

// What doctor says ends each kind of entry the journal cannot read.
const (
	restoreIt  = "; remedy for wrong owner or mode: check who wrote the entry first, since whoever could write it may have changed it, then give the file back to the account that runs the plane, with mode 0600"
	otherBuild = "; remedy for newer version or unknown member: start the release that wrote it, which reads it"
	raiseBound = "; remedy for too large: raise approvals.max_record_bytes above its size"
	moveItOut  = "; remedy for damaged: stop the plane, move the file out of the directory and start again; its trail stays open"
	otherCause = "; remedy for another cause: clear what the cause names, then run doctor again"
	marksStand = ", and no ledger mark is forgotten while one stands"
	atTheBound = ", a floor and not a total: the pass stopped at approvals.max_records"
)

// holdFile is the path of the entry the journal files for requestID.
func holdFile(holds, requestID string) string {
	return filepath.Join(holds, base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString([]byte(requestID))+".hold")
}

// refile rewrites the entry at path with its body changed, framed so that only
// the change can refuse it.
func refile(t *testing.T, path string, change func(body string) string) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a path this test composed under its own temporary directory
	if err != nil {
		t.Fatal(err)
	}
	was := string(raw[16:])
	body := change(was)
	if body == was {
		t.Fatal("the case changes nothing")
	}
	framed := binary.BigEndian.AppendUint32([]byte("HOLDJRNL"), uint32(len(body))) //nolint:gosec // G115: a test's body is far below the field
	framed = binary.BigEndian.AppendUint32(framed, crc32.Checksum([]byte(body), crc32.MakeTable(crc32.Castagnoli)))
	writeOver(t, path, string(framed)+body)
}

// The ways an entry is spoiled, one for each kind a test can make.
func spoilMode(t *testing.T, path string) { t.Helper(); chmod(t, path, 0o620) }

func spoilVersion(t *testing.T, path string) {
	t.Helper()
	refile(t, path, func(b string) string {
		return strings.Replace(b, `"schema_version":"1.0"`, `"schema_version":"2.0"`, 1)
	})
}

func spoilMember(t *testing.T, path string) {
	t.Helper()
	refile(t, path, func(b string) string { return strings.Replace(b, "{", `{"later":1,`, 1) })
}

func spoilSize(t *testing.T, path string) {
	t.Helper()
	refile(t, path, func(b string) string { return b + strings.Repeat(" ", 16384) })
}

func spoilTail(t *testing.T, path string) {
	t.Helper()
	if err := os.Truncate(path, 20); err != nil {
		t.Fatal(err)
	}
}

// spoiledHold leaves a hold of the plane's own under requestID, spoiled.
func spoiledHold(t *testing.T, records, holds, requestID string, spoil func(*testing.T, string)) {
	t.Helper()
	foreignHold(t, records, holds, "acme", "orders", requestID)
	spoil(t, holdFile(holds, requestID))
}

// TestDoctorNamesTheEntriesItCannotRead: five entries that cannot be read, one
// of each kind and one behind the hold that stops the pass at
// approvals.reconcile_max. Doctor counts all five, names the first three by
// file name with their causes, gives every kind's remedy, since it does not say
// which kinds the other two are, and changes nothing, with the journal free and
// beside the plane that holds it.
func TestDoctorNamesTheEntriesItCannotRead(t *testing.T) {
	for _, beside := range []string{"free", "held by a plane"} {
		t.Run(beside, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			foreignHold(t, records, holds, "acme", "orders", "req-5")
			foreignHold(t, records, holds, "acme", "orders", "req-6")
			spoiledHold(t, records, holds, "req-1", spoilMode)
			spoiledHold(t, records, holds, "req-2", spoilVersion)
			spoiledHold(t, records, holds, "req-3", spoilSize)
			spoiledHold(t, records, holds, "req-4", spoilTail)
			spoiledHold(t, records, holds, "req-7", spoilTail)
			setEnv(t, "approvals.reconcile_max", "1")
			if beside != "free" {
				j, err := holdjournal.Open(holds)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = j.Close() })
			}
			pinTree(t, tr.dir)
			before := treeState(t, tr.dir)
			line := doctorLine(t, tr, "unknown approvals ")
			if moved := treeChanges(before, treeState(t, tr.dir)); len(moved) > 0 {
				t.Errorf("doctor changed what it inspected:\n  %s", strings.Join(moved, "\n  "))
			}
			_, said, found := strings.Cut(line, "; 5 entry(ies) cannot be read")
			if !found {
				t.Fatalf("the approvals line is %q, want it to count 5 entries that cannot be read", line)
			}
			want := marksStand +
				"; " + filepath.Base(holdFile(holds, "req-1")) + ` (wrong owner or mode): holdjournal: a file under the directory is not the journal's: "` +
				filepath.Base(holdFile(holds, "req-1")) + `" has mode 0620` +
				"; " + filepath.Base(holdFile(holds, "req-2")) + ` (newer version or unknown member): the entry of "req-2": holdjournal: the entry's schema version is not one this build reads: "2.0"` +
				"; " + filepath.Base(holdFile(holds, "req-3")) + " (too large): holdjournal: the entry is larger than the bound allows: over 16400 bytes" +
				"; 2 more not named" + restoreIt + otherBuild + raiseBound + moveItOut + otherCause
			if said != want {
				t.Errorf("after the count doctor says\n%q\nwant\n%q", said, want)
			}
		})
	}
}

// TestDoctorGivesEachUnreadableEntryItsOwnRemedy: one entry spoiled in each
// way, alone in its journal, is named under its kind with that kind's remedy
// and no other's.
func TestDoctorGivesEachUnreadableEntryItsOwnRemedy(t *testing.T) {
	for name, c := range map[string]struct {
		spoil        func(*testing.T, string)
		kind, remedy string
	}{
		"group-writable": {spoilMode, "wrong owner or mode", restoreIt},
		"another major":  {spoilVersion, "newer version or unknown member", otherBuild},
		"a later member": {spoilMember, "newer version or unknown member", otherBuild},
		"past the bound": {spoilSize, "too large", raiseBound},
		"torn":           {spoilTail, "damaged", moveItOut},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			spoiledHold(t, records, holds, "req-1", c.spoil)
			line := doctorLine(t, tr, "unknown approvals ")
			start := "; 1 entry(ies) cannot be read" + marksStand + "; " + filepath.Base(holdFile(holds, "req-1")) + " (" + c.kind + "): "
			if !strings.Contains(line, start) || !strings.HasSuffix(line, c.remedy) || strings.Count(line, "remedy for ") != 1 {
				t.Errorf("the approvals line is %q, want %q, then a cause, then only %q", line, start, c.remedy)
			}
		})
	}
}

// TestDoctorSaysWhenTheUnreadableTotalIsAFloor: as many entries as
// approvals.max_records are all read, and their number is a total. With one
// more the pass stops, and doctor says the number is a floor.
func TestDoctorSaysWhenTheUnreadableTotalIsAFloor(t *testing.T) {
	for bound, want := range map[string]string{
		"3": "; 3 entry(ies) cannot be read" + marksStand,
		"2": "; at least 2 entry(ies) cannot be read" + atTheBound + marksStand,
	} {
		t.Run(bound, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			for _, id := range []string{"req-1", "req-2", "req-3"} {
				spoiledHold(t, records, holds, id, spoilTail)
			}
			setEnv(t, "approvals.max_records", bound)
			setEnv(t, "approvals.max_held", "1")
			if line := doctorLine(t, tr, "unknown approvals "); !strings.Contains(line, want) {
				t.Errorf("the approvals line is %q, want it to say %q", line, want)
			}
		})
	}
}

// TestDoctorSaysNothingUnreadableWhereAllDecodes: a listing that stopped at
// approvals.reconcile_max over entries that all decode is no pass, and its line
// names no unreadable entry and no remedy.
func TestDoctorSaysNothingUnreadableWhereAllDecodes(t *testing.T) {
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	foreignHold(t, records, holds, "acme", "orders", "req-1")
	foreignHold(t, records, holds, "acme", "orders", "req-2")
	setEnv(t, "approvals.reconcile_max", "1")
	if line := doctorLine(t, tr, "unknown approvals "); !strings.HasSuffix(line, "so those counts are a floor and not a total") {
		t.Errorf("the approvals line is %q, want it to end at the counts", line)
	}
}

// askedContext runs asked each time the context is asked whether it is done,
// with how often it was asked before, and answers what asked returns.
type askedContext struct {
	context.Context
	times int
	asked func(before int) error
}

func (c *askedContext) Err() error {
	c.times++
	return c.asked(c.times - 1)
}

// TestDoctorNeverPassesAnUnreadableEntryItCouldNotName: the listing counts one
// entry that will not decode, and the pass that names it is cut short, before
// its first entry or at it. Doctor keeps the listing's count as a floor, says
// why, and gives every remedy.
func TestDoctorNeverPassesAnUnreadableEntryItCouldNotName(t *testing.T) {
	for _, answered := range []int{1, 2} {
		tr := newTree(t)
		records, holds := tr.fileProvider(t)
		spoiledHold(t, records, holds, "req-1", spoilTail)
		ctx := &askedContext{Context: context.Background(), asked: func(before int) error {
			if before < answered {
				return nil
			}
			return context.Canceled
		}}
		verdict, _, found := (&examination{cfg: tr.load(t)}).holdJournal(ctx)
		want := "; at least 1 entry(ies) cannot be read, a floor and not a total: the pass that names them did not finish: context canceled" +
			marksStand + "; 1 more not named" + restoreIt + otherBuild + raiseBound + moveItOut + otherCause
		if verdict != verdictUnknown || !strings.HasSuffix(found, want) {
			t.Errorf("cut after %d answers: %s %q, want unknown and %q", answered, verdict, found, want)
		}
	}
}

// TestDoctorDoesNotNameAnEntryThatVanished: a running plane forgets an entry
// after the listing counted it. Doctor names no entry and gives no remedy, and
// what it could not read once is still no pass.
func TestDoctorDoesNotNameAnEntryThatVanished(t *testing.T) {
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	spoiledHold(t, records, holds, "req-1", spoilTail)
	ctx := &askedContext{Context: context.Background(), asked: func(before int) error {
		if before == 1 {
			return os.Remove(holdFile(holds, "req-1"))
		}
		return nil
	}}
	verdict, _, found := (&examination{cfg: tr.load(t)}).holdJournal(ctx)
	const want = "; read again, no entry is unreadable, so what did not decode is gone: run doctor again"
	if verdict != verdictUnknown || !strings.HasSuffix(found, want) || strings.Contains(found, "remedy") {
		t.Errorf("%s %q, want unknown, %q and no remedy", verdict, found, want)
	}
}

// TestAHostileNameInTheJournalStaysOnDoctorsLine: a request id and a file name
// that clear the screen and print a passing check are read out of the journal's
// directory. Doctor prints one line for the check, and no control character.
func TestAHostileNameInTheJournalStaysOnDoctorsLine(t *testing.T) {
	const hostile = "\x1b[2J\nok      approvals     nothing to close\u009b2J"
	for name, c := range map[string]struct {
		path    func(holds string) string
		verdict string
	}{
		"a request id": {func(holds string) string { return holdFile(holds, hostile) }, "unknown"},
		"a file name":  {func(holds string) string { return filepath.Join(holds, hostile+".hold") }, "fail   "},
	} {
		t.Run(name, func(t *testing.T) {
			tr := newTree(t)
			records, holds := tr.fileProvider(t)
			lostHold(t, records, holds, time.Now().Add(time.Minute))
			writeOver(t, c.path(holds), "x")
			var out bytes.Buffer
			doctor(context.Background(), tr.config, &out, &out)
			if strings.Contains(out.String(), "\nok      approvals ") || !strings.Contains(out.String(), "\n"+c.verdict+" approvals ") {
				t.Errorf("the name reached the report:\n%s", out.String())
			}
			if strings.ContainsAny(out.String(), "\x1b\u009b") {
				t.Errorf("the report holds a control character: %q", out.String())
			}
		})
	}
}

// TestAnUnreadableEntrysNameAndCauseAreBounded: a name and a cause of a
// mebibyte, each full of what a terminal obeys, are cut and quoted, and the
// remedy after them is whole. At 256 bytes a cause is kept, one more is cut,
// and a cut falls between two characters.
func TestAnUnreadableEntrysNameAndCauseAreBounded(t *testing.T) {
	entry := func(name, cause string) string {
		return unreadableFound(0, holdjournal.Unreadable{Total: 1, Complete: true, Named: []holdjournal.UnreadableEntry{
			{Name: name, Kind: holdjournal.UnreadableOther, Cause: errors.New(cause)}}}, nil)
	}
	hostile := strings.Repeat("\x1b[2J\nok approvals\u009b\u202e", 1<<20/20)
	got := entry(hostile, hostile)
	if len(got) > 1024 || !strings.HasSuffix(got, "..."+otherCause) {
		t.Errorf("a mebibyte of name and of cause prints %d bytes, ending %q", len(got), got[max(0, len(got)-200):])
	}
	if !utf8.ValidString(got) || strings.ContainsAny(got, "\x1b\n\u009b\u202e") {
		t.Errorf("the line holds what a terminal obeys: %q", got[:min(len(got), 1024)])
	}
	if got := unreadableFound(1, holdjournal.Unreadable{}, errors.New(hostile)); len(got) > 1536 || strings.ContainsAny(got, "\x1b\n\u009b\u202e") {
		t.Errorf("a pass that failed with a mebibyte prints %d bytes", len(got))
	}
	for cause, want := range map[string]string{
		strings.Repeat("a", 256):       strings.Repeat("a", 256),
		strings.Repeat("a", 257):       strings.Repeat("a", 256) + "...",
		strings.Repeat("a", 255) + "ż": strings.Repeat("a", 255) + "...",
	} {
		if got := entry("X.hold", cause); !strings.HasSuffix(got, "; X.hold (another cause): "+want+otherCause) {
			t.Errorf("a cause of %d bytes prints %q, want %q", len(cause), got, want)
		}
	}
	longest := filepath.Base(holdFile("", strings.Repeat("r", holdjournal.MaxRequestIDBytes)))
	if got := entry(longest, "x"); !strings.Contains(got, "; "+longest+" (") {
		t.Errorf("the longest name an entry can have is cut: %q", got)
	}
}
