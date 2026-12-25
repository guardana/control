//go:build unix

package inbox_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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
// names. The plane reads one answer, the operator's second filing is refused
// as filed already and changes nothing, and once the approval is over the
// prune takes the answer. The leftover stays: a prune removes only the names
// of answers.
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
	got, err := in.Prune(context.Background(), over, time.Minute, func(string) bool { return false })
	if err != nil || got != (inbox.Pruned{Removed: 1}) {
		t.Errorf("the prune: %+v, %v; want the answer removed alone", got, err)
	}
	left, err := os.ReadDir(dir)
	if err != nil || len(left) != 1 || left[0].Name() != leftoverName {
		t.Errorf("the prune left %v, %v; want the leftover alone", left, err)
	}
}
