//go:build unix

package inbox_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/approvals/inbox"
)

// leftoverName is a name File writes an answer under before it links it.
const leftoverName = "tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ.part"

// planeInbox is dir as the plane that reads the answers opens it.
func planeInbox(t *testing.T, dir string) *inbox.Inbox {
	t.Helper()
	in, err := inbox.OpenPlaneInbox(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close() })
	return in
}

// expectAnswers reads APPROVAL1's batch, holds it to being whole and judged
// with want envelopes, and holds that the read counted the leftover alone.
func expectAnswers(t *testing.T, in *inbox.Inbox, want int) {
	t.Helper()
	batch, err := in.Read(context.Background(), "APPROVAL1")
	if err != nil || len(batch.Envelopes) != want || batch.Truncated || batch.Unjudged {
		t.Fatalf("read %d envelope(s), truncated %t, unjudged %t, %v; want %d, whole and judged",
			len(batch.Envelopes), batch.Truncated, batch.Unjudged, err, want)
	}
	if got := in.Counts(); got[inbox.InboxForeignName] != 1 || len(got) != 1 {
		t.Errorf("counts %v; want the leftover as one foreign name and nothing else", got)
	}
}

// TestAnAnswerKilledBeforeItsLinkIsNoAnswer: a process killed before it linked
// an answer leaves the temporary file, empty, torn or whole. The plane reads
// no answer from it, a whole approval included, since nothing says it was
// filed; the same answer can then be filed and is the one read.
func TestAnAnswerKilledBeforeItsLinkIsNoAnswer(t *testing.T) {
	whole := answerFile(t, "APPROVAL1")
	for name, left := range map[string][]byte{
		"empty": nil, "torn": whole[:len(whole)/2], "whole": whole,
	} {
		t.Run(name, func(t *testing.T) {
			dir := inboxDir(t, 0o750)
			put(t, dir, leftoverName, left)
			expectAnswers(t, planeInbox(t, dir), 0)
			if err := openInbox(t, dir).File(ownName, whole); err != nil {
				t.Fatalf("filing the answer again: %v", err)
			}
			expectAnswers(t, planeInbox(t, dir), 1)
		})
	}
}

// TestAnAnswerKilledAfterItsLinkIsOneAnswer: a process killed after it linked
// an answer and before it removed the temporary name leaves one file under two
// names. The plane reads one answer and the operator's second filing is refused
// as filed already and changes nothing. A lifetime later the prune takes the
// temporary name of a hold still live and the answer still reads; once the
// approval is over it takes the answer.
func TestAnAnswerKilledAfterItsLinkIsOneAnswer(t *testing.T) {
	dir := inboxDir(t, 0o750)
	raw := answerFile(t, "APPROVAL1")
	put(t, dir, leftoverName, raw)
	if err := os.Link(filepath.Join(dir, leftoverName), filepath.Join(dir, ownName)); err != nil {
		t.Fatal(err)
	}
	expectAnswers(t, planeInbox(t, dir), 1)
	if err := openInbox(t, dir).File(ownName, []byte("another answer")); !errors.Is(err, approvals.ErrAnswerFiled) {
		t.Fatalf("filing the answer again: %v, want ErrAnswerFiled", err)
	}
	in := planeInbox(t, dir)
	expectAnswers(t, in, 1)
	if got := string(readTestFile(t, filepath.Join(dir, ownName))); got != string(raw) {
		t.Errorf("the refused filing left %q under the answer's name", got)
	}
	over := time.Now().Add(time.Hour)
	expectPrune(t, in, over, time.Minute, true, inbox.Pruned{Removed: 1})
	expectNames(t, dir, ownName)
	batch, err := in.Read(context.Background(), "APPROVAL1")
	if err != nil || len(batch.Envelopes) != 1 || batch.Truncated || batch.Unjudged {
		t.Errorf("after the prune: %d envelope(s), truncated %t, unjudged %t, %v; want the one answer, whole and judged",
			len(batch.Envelopes), batch.Truncated, batch.Unjudged, err)
	}
	expectPrune(t, in, over, time.Minute, false, inbox.Pruned{Removed: 1})
	expectNames(t, dir)
}

// expectPrune prunes in at now, with every approval live or none, and holds
// what it did to want.
func expectPrune(t *testing.T, in *inbox.Inbox, now time.Time, ttl time.Duration, live bool, want inbox.Pruned) {
	t.Helper()
	got, err := in.Prune(context.Background(), now, ttl, func(string) bool { return live })
	if err != nil || got != want {
		t.Errorf("the prune at %s: %+v, %v; want %+v", now.Format(time.RFC3339Nano), got, err, want)
	}
}

// expectNames holds dir to exactly the names want.
func expectNames(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the inbox holds %q, want %q", got, want)
	}
}

// putAged files raw under name in dir, last modified at.
func putAged(t *testing.T, dir, name string, raw []byte, at time.Time) {
	t.Helper()
	put(t, dir, name, raw)
	if err := os.Chtimes(filepath.Join(dir, name), at, at); err != nil {
		t.Fatal(err)
	}
}

var pruneNow = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

const pruneTTL = 15 * time.Minute

// TestThePruneRemovesALeftoverOnlyOfTheWritersForm: a name File writes under
// goes at one lifetime of age and stays a nanosecond younger; a name that
// departs from that form by one character, or in case, stays however old.
func TestThePruneRemovesALeftoverOnlyOfTheWritersForm(t *testing.T) {
	const day = 24 * time.Hour
	for name, c := range map[string]struct {
		age  time.Duration
		goes bool
	}{
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ.part":        {pruneTTL, true},
		"tmp.22222333334444455555666677.part":        {pruneTTL, true},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWX27.part":        {pruneTTL - time.Nanosecond, false},
		"tmp.x.part":                                 {day, false},
		"tmp..part":                                  {day, false},
		"tmp.part":                                   {day, false},
		"tmp.notes":                                  {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXY.part":         {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZA.part":       {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXY1.part":        {day, false},
		"tmp.8BCDEFGHIJKLMNOPQRSTUVWXYZ.part":        {day, false},
		"tmp.ABCDEFGHIJKLM_OPQRSTUVWXYZ.part":        {day, false},
		"tmp.ABCDEFGHIJKLM.OPQRSTUVWXYZ.part":        {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWX\u00c9.part":    {day, false},
		"tmp.abcdefghijklmnopqrstuvwxyz.part":        {day, false},
		"TMP.ABCDEFGHIJKLMNOPQRSTUVWXYZ.part":        {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ.PART":        {day, false},
		"xtmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ.part":       {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ.part.answer": {day, false},
		"tmp.ABCDEFGHIJKLMNOPQRSTUVWXYZ":             {day, false},
		"ABCDEFGHIJKLMNOPQRSTUVWXYZ.part":            {day, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := inboxDir(t, 0o750)
			putAged(t, dir, name, nil, pruneNow.Add(-c.age))
			in := planeInbox(t, dir)
			if c.goes {
				expectPrune(t, in, pruneNow, pruneTTL, true, inbox.Pruned{Removed: 1})
				expectNames(t, dir)
				return
			}
			expectPrune(t, in, pruneNow, pruneTTL, false, inbox.Pruned{})
			expectNames(t, dir, name)
		})
	}
}

// TestLeftoversThatFilledTheInboxEndWithThePrune: leftovers at the bound on
// names truncate every read beside one answer, whatever they are; after the
// prune the same read is whole and judged.
func TestLeftoversThatFilledTheInboxEndWithThePrune(t *testing.T) {
	dir := inboxDir(t, 0o750)
	put(t, dir, ownName, answerFile(t, "APPROVAL1"))
	for i := range 4096 {
		name := fmt.Sprintf("tmp.AAAAAAAAAAAAAAAAAAAAAA%c%c%c%c.part", 'A'+i>>9, 'A'+i>>6&7, 'A'+i>>3&7, 'A'+i&7)
		putAged(t, dir, name, nil, pruneNow.Add(-pruneTTL))
	}
	in := planeInbox(t, dir)
	if batch, err := in.Read(context.Background(), "APPROVAL1"); err != nil || !batch.Truncated {
		t.Fatalf("beside 4096 leftovers: truncated %t, %v; want the read truncated", batch.Truncated, err)
	}
	expectPrune(t, in, pruneNow, pruneTTL, true, inbox.Pruned{Removed: 4096})
	batch, err := in.Read(context.Background(), "APPROVAL1")
	if err != nil || batch.Truncated || batch.Unjudged || len(batch.Envelopes) != 1 {
		t.Errorf("after the prune: %d envelope(s), truncated %t, unjudged %t, %v; want the one answer, whole and judged",
			len(batch.Envelopes), batch.Truncated, batch.Unjudged, err)
	}
}

// TestALeftoverNameOfNoRegularFileStays: File makes only regular files, so a
// link, a directory or a pipe under a leftover's name is not its leftover. It
// stays, and so does what a link names, inside the inbox or outside it.
func TestALeftoverNameOfNoRegularFileStays(t *testing.T) {
	for name, plant := range map[string]func(outside, at string) error{
		"a link to a file inside":  func(_, at string) error { return os.Symlink("notes.txt", at) },
		"a link to a file outside": os.Symlink,
		"a dangling link":          func(_, at string) error { return os.Symlink("nothing", at) },
		"an empty directory":       func(_, at string) error { return os.Mkdir(at, 0o700) },
		"a pipe":                   func(_, at string) error { return syscall.Mkfifo(at, 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			dir, elsewhere := inboxDir(t, 0o750), t.TempDir()
			put(t, dir, "notes.txt", []byte("inside"))
			put(t, elsewhere, "kept", []byte("outside"))
			if err := plant(filepath.Join(elsewhere, "kept"), filepath.Join(dir, leftoverName)); err != nil {
				t.Fatal(err)
			}
			expectPrune(t, planeInbox(t, dir), time.Now().Add(time.Hour), time.Minute, false, inbox.Pruned{})
			expectNames(t, dir, "notes.txt", leftoverName)
			expectNames(t, elsewhere, "kept")
		})
	}
}

// TestALeftoverGoesWhateverItsModeOrLinks: the prune takes a leftover by its
// name, kind and age, without opening it; a second name the file has outside
// the inbox keeps it.
func TestALeftoverGoesWhateverItsModeOrLinks(t *testing.T) {
	for _, mode := range []os.FileMode{0, 0o222, 0o777, os.ModeSetuid | 0o755} {
		dir, elsewhere := inboxDir(t, 0o750), t.TempDir()
		putAged(t, dir, leftoverName, []byte("left"), pruneNow.Add(-pruneTTL))
		if err := os.Link(filepath.Join(dir, leftoverName), filepath.Join(elsewhere, "kept")); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(filepath.Join(dir, leftoverName), mode); err != nil {
			t.Fatal(err)
		}
		expectPrune(t, planeInbox(t, dir), pruneNow, pruneTTL, false, inbox.Pruned{Removed: 1})
		expectNames(t, dir)
		expectNames(t, elsewhere, "kept")
	}
}

// TestThePruneRemovesALeftoverAnotherAccountOwns: an operator's leftover goes
// with the plane's prune, since the directory's owner may unlink any name under
// the sticky bit. Giving a file away needs root.
func TestThePruneRemovesALeftoverAnotherAccountOwns(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("giving a file another owner needs root; this run is not root")
	}
	dir := inboxDir(t, 0o770|os.ModeSticky)
	putAged(t, dir, leftoverName, nil, pruneNow.Add(-pruneTTL))
	if err := os.Chown(filepath.Join(dir, leftoverName), 1, 1); err != nil {
		t.Fatal(err)
	}
	expectPrune(t, planeInbox(t, dir), pruneNow, pruneTTL, false, inbox.Pruned{Removed: 1})
	expectNames(t, dir)
}

// TestADateSetOnALeftoverMovesNothingButItself: only a file's owner may set
// its time, and a writer who back-dates a leftover loses that name alone. One
// dated ahead of the clock given, as after a clock set back, stays until a
// lifetime past its date.
func TestADateSetOnALeftoverMovesNothingButItself(t *testing.T) {
	dir := inboxDir(t, 0o750)
	const ahead, fresh = "tmp.AAAAAAAAAAAAAAAAAAAAAAAAAA.part", "tmp.BBBBBBBBBBBBBBBBBBBBBBBBBB.part"
	putAged(t, dir, leftoverName, nil, pruneNow.AddDate(-20, 0, 0))
	putAged(t, dir, ahead, nil, pruneNow.Add(time.Hour))
	putAged(t, dir, fresh, nil, pruneNow)
	putAged(t, dir, ownName, answerFile(t, "APPROVAL1"), pruneNow)
	in := planeInbox(t, dir)
	expectPrune(t, in, pruneNow, pruneTTL, false, inbox.Pruned{Removed: 1})
	expectNames(t, dir, ahead, fresh, ownName)
	expectPrune(t, in, pruneNow.Add(time.Hour+pruneTTL-time.Nanosecond), pruneTTL, true, inbox.Pruned{Removed: 1})
	expectNames(t, dir, ahead, ownName)
	expectPrune(t, in, pruneNow.Add(time.Hour+pruneTTL), pruneTTL, true, inbox.Pruned{Removed: 1})
	expectNames(t, dir, ownName)
}

// TestALeftoverWhoseAgeCannotBeReadIsCountedAndStays: the directory loses its
// search bit when the prune asks about the first answer, so the leftovers
// listed after it cannot be judged. Each is counted refused and stays.
func TestALeftoverWhoseAgeCannotBeReadIsCountedAndStays(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root searches a directory without its search bit")
	}
	dir := inboxDir(t, 0o750)
	old := pruneNow.Add(-time.Hour)
	for i := range 26 {
		putAged(t, dir, fmt.Sprintf("HELD%02d.alice.answer", i), nil, old)
		putAged(t, dir, fmt.Sprintf("tmp.%s.part", strings.Repeat(string(rune('A'+i)), 26)), nil, old)
	}
	before, after := leftoversAroundTheFirstAnswer(t, dir)
	if len(after) == 0 {
		t.Fatal("no leftover is listed after an answer, so the case examines nothing")
	}
	in := planeInbox(t, dir)
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) }) //nolint:gosec // G302: gives the temp dir back to its cleanup
	got, err := in.Prune(context.Background(), pruneNow, pruneTTL, func(string) bool {
		if err := os.Chmod(dir, 0o600); err != nil {
			t.Error(err)
		}
		return true
	})
	if err != nil || got != (inbox.Pruned{Removed: len(before), Refused: len(after)}) || in.Counts()[inbox.InboxUnremoved] != uint64(len(after)) {
		t.Errorf("the prune: %+v, %v, counts %v; want %d removed and %d refused", got, err, in.Counts(), len(before), len(after))
	}
	if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // G302: gives the test its view of the directory back
		t.Fatal(err)
	}
	for _, name := range after {
		if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
			t.Errorf("a leftover the prune could not judge: %v", err)
		}
	}
}

// leftoversAroundTheFirstAnswer is the leftovers dir lists before its first
// answer and after it, in the order the directory gives them.
func leftoversAroundTheFirstAnswer(t *testing.T, dir string) (before, after []string) {
	t.Helper()
	d, err := os.Open(dir) //nolint:gosec // G304: a directory this test made
	if err != nil {
		t.Fatal(err)
	}
	names, err := d.Readdirnames(-1)
	if err := errors.Join(err, d.Close()); err != nil {
		t.Fatal(err)
	}
	answered := false
	for _, name := range names {
		switch {
		case strings.HasSuffix(name, ".answer"):
			answered = true
		case answered:
			after = append(after, name)
		default:
			before = append(before, name)
		}
	}
	return before, after
}

// TestAWriterThePruneOvertookFilesNothingAndSaysSo: a prune whose clock reads
// a lifetime past a writer's file takes the temporary name File itself chose,
// before its link. File then reports the failed link and no answer stands; any
// filing it reports done reads whole. The same answer can be filed again.
func TestAWriterThePruneOvertookFilesNothingAndSaysSo(t *testing.T) {
	dir := inboxDir(t, 0o750)
	raw := answerFile(t, "APPROVAL1")
	stop := pruneWithoutPause(t, planeInbox(t, dir))
	writer, answer := openInbox(t, dir), filepath.Join(dir, ownName)
	var link *os.LinkError
	for deadline := time.Now().Add(20 * time.Second); link == nil; {
		if time.Now().After(deadline) {
			t.Fatal("no prune took a name File chose before its link")
		}
		err := writer.File(ownName, raw)
		if err == nil {
			if got := readTestFile(t, answer); string(got) != string(raw) {
				t.Fatalf("a filing reported done reads %q", got)
			}
			if err := os.Remove(answer); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if _, statErr := os.Lstat(answer); !errors.Is(statErr, fs.ErrNotExist) {
			t.Fatalf("File = %v, and the answer's name: %v; want no answer", err, statErr)
		}
		if !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("File = %v; want the name that is gone", err)
		}
		if !errors.Is(err, approvals.ErrOutcomeUnknown) && !errors.As(err, &link) {
			t.Fatalf("File = %v; want the failed link", err)
		}
		if link != nil {
			t.Logf("File = %v", err)
		}
	}
	stop()
	if err := writer.File(ownName, raw); err != nil {
		t.Fatalf("filing the answer again: %v", err)
	}
	expectNames(t, dir, ownName)
}

// pruneWithoutPause prunes in over and over at a clock an hour ahead, with
// every approval live, until the function it returns is called.
func pruneWithoutPause(t *testing.T, in *inbox.Inbox) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			got, err := in.Prune(context.Background(), time.Now().Add(time.Hour), time.Minute, func(string) bool { return true })
			if err != nil || got.Refused != 0 {
				t.Errorf("a prune beside a writer: %+v, %v", got, err)
				return
			}
		}
	}()
	stop = func() { cancel(); <-done }
	t.Cleanup(stop)
	return stop
}

// TestAnAnswerWhoseTemporaryNameIsTakenAfterItsLinkIsTakenBack: a temporary
// name gone between the link and the writer's own unlink leaves the writer
// unable to say that what it linked is what it wrote, so File reports the
// outcome unknown and leaves no answer.
func TestAnAnswerWhoseTemporaryNameIsTakenAfterItsLinkIsTakenBack(t *testing.T) {
	dir := inboxDir(t, 0o750)
	raw, writer, answer := answerFile(t, "APPROVAL1"), openInbox(t, dir), filepath.Join(dir, ownName)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); {
		stop := takeAfterTheLink(dir, answer)
		err := writer.File(ownName, raw)
		stop()
		if err != nil {
			if !errors.Is(err, approvals.ErrOutcomeUnknown) {
				t.Errorf("File = %v, want ErrOutcomeUnknown", err)
			}
			expectNames(t, dir)
			return
		}
		expectNames(t, dir, ownName)
		if err := os.Remove(answer); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("no filing reported a temporary name taken between its link and its unlink")
}

// takeAfterTheLink unlinks the temporary name dir holds as soon as answer is
// linked, as a prune may, unless the function it returns ends the watch first.
func takeAfterTheLink(dir, answer string) (stop func()) {
	ended, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var tmp []string
		for {
			select {
			case <-ended:
				return
			default:
			}
			if len(tmp) == 0 {
				tmp, _ = filepath.Glob(filepath.Join(dir, "tmp.*"))
				continue
			}
			if _, err := os.Lstat(answer); err == nil {
				_ = os.Remove(tmp[0]) // The writer may have removed it first.
				return
			}
		}
	}()
	return func() { close(ended); <-done }
}
