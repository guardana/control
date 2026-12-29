//go:build unix

package reviewlog_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/reviewlog"
	"github.com/guardana/control/internal/segmentlog"
)

// openUnbounded opens a new log in dir with no bounds given.
func openUnbounded(t *testing.T, dir string) *reviewlog.Log {
	t.Helper()
	l, err := reviewlog.Open(reviewlog.Config{Dir: dir, Tenant: "acme", Project: "orders"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	return l
}

// TestALogOpenedWithNoBoundsSealsPast8MiB: a review that brings the live
// segment to 8 MiB leaves it live, and one that would bring it a byte past
// seals what it held.
func TestALogOpenedWithNoBoundsSealsPast8MiB(t *testing.T) {
	const segment = 8388608
	raw := line(t, "fnd-a", 1)
	for _, c := range []struct{ past, sealed, live int }{{0, 0, segment}, {1, 1, len(raw)}} {
		dir := newDir(t)
		l := openUnbounded(t, dir)
		held := append(bytes.Repeat([]byte("x"), segment-len(raw)+c.past-1), '\n')
		if err := l.AppendRaw(context.Background(), held); err != nil {
			t.Fatal(err)
		}
		appendWants(t, l, raw, nil)
		sealed, _ := l.Manifest().Counts()
		info, err := os.Stat(filepath.Join(dir, segmentlog.LiveName))
		if err != nil {
			t.Fatal(err)
		}
		if sealed != c.sealed || info.Size() != int64(c.live) {
			t.Errorf("a review ending %d bytes past 8 MiB: %d segments sealed and a live one of %d bytes, want %d and %d",
				c.past, sealed, info.Size(), c.sealed, c.live)
		}
	}
}

// endsAtTheFile is a context the log finds live and its file, asked next,
// finds ended: an append the log's bounds admit stops there, with nothing
// written.
type endsAtTheFile struct {
	context.Context
	asked int
}

func (c *endsAtTheFile) Err() error {
	c.asked++
	if c.asked > 1 {
		return context.Canceled
	}
	return nil
}

// TestALogOpenedWithNoBoundsRefusesPast1GiB: an append that would bring the
// log to 1 GiB passes its bound, and one a byte longer is refused by it.
// Neither is written.
func TestALogOpenedWithNoBoundsRefusesPast1GiB(t *testing.T) {
	const most = 1073741824
	raw := line(t, "fnd-a", 1)
	l := openUnbounded(t, newDir(t))
	appendWants(t, l, raw, nil)
	left := most - len(raw)
	more := make([]byte, left+1)
	more[left-1], more[left] = '\n', '\n'
	if err := l.AppendRaw(&endsAtTheFile{Context: context.Background()}, more[:left]); !errors.Is(err, context.Canceled) || errors.Is(err, recordlog.ErrBudget) {
		t.Errorf("an append to 1 GiB = %v, want it past the bound and stopped at the file", err)
	}
	if err := l.AppendRaw(&endsAtTheFile{Context: context.Background()}, more); !errors.Is(err, recordlog.ErrBudget) {
		t.Errorf("an append to 1 GiB and a byte = %v, want recordlog.ErrBudget", err)
	}
	if got := l.Manifest().Retained; got != int64(len(raw)) {
		t.Errorf("the log holds %d bytes, want the first review's %d", got, len(raw))
	}
}
