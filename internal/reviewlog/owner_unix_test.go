//go:build unix

package reviewlog

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/segmentlog"
)

// tornReview is the start of a review's line, which Open cuts from a live
// file it takes and leaves in one it refuses.
const tornReview = `{"alg":"ed`

// anotherAccount is a user and group id that is not root's.
const anotherAccount = 65534

func openOrders(dir string) (*Log, error) {
	return Open(Config{Dir: dir, Tenant: "acme", Project: "orders"})
}

// tornLog is the directory of a closed, empty log whose live file ends in a
// torn line, and that file's path.
func tornLog(t *testing.T) (dir, live string) {
	t.Helper()
	dir = filepath.Join(t.TempDir(), "reviews")
	l, err := openOrders(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	live = filepath.Join(dir, segmentlog.LiveName)
	if err := os.WriteFile(live, []byte(tornReview), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir, live
}

// wantRefused requires Open to refuse the log in dir for every error of want
// and to leave its live file as it was; reopen, run then, has to make the
// same log one Open takes.
func wantRefused(t *testing.T, dir, live string, reopen func(), want ...error) {
	t.Helper()
	l, err := openOrders(dir)
	if err == nil {
		_ = l.Close()
	}
	for _, w := range want {
		if !errors.Is(err, w) {
			t.Errorf("Open = %v, want %v", err, w)
		}
	}
	got, err := os.ReadFile(live) //nolint:gosec // G304: the test's own log
	if err != nil || string(got) != tornReview {
		t.Errorf("the refused Open left the live file holding %q, %v", got, err)
	}
	reopen()
	if l, err = openOrders(dir); err != nil {
		t.Fatalf("the control, the same log given back: %v", err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
}

// infoOf is a file's info with another owner, so one account can judge
// another account's file.
type infoOf struct {
	fs.FileInfo
	stat syscall.Stat_t
}

func (i infoOf) Sys() any { return &i.stat }

// TestALiveFileOfAnotherAccountIsRefused: the live file of a log, its mode,
// type and link count as the log left them, is refused once its owner is
// another account, root included, and taken under this one.
func TestALiveFileOfAnotherAccountIsRefused(t *testing.T) {
	_, live := tornLog(t)
	info, err := os.Lstat(live)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Fatalf("the platform's file info is %T, want one naming an owner", info.Sys())
	}
	me := uint32(os.Geteuid()) //nolint:gosec // G115: a user id fits its own kernel type
	judge := func(uid uint32) error {
		owned := infoOf{FileInfo: info, stat: *st}
		owned.stat.Uid = uid
		return judgeFile(owned)
	}
	if err := judge(me); err != nil {
		t.Errorf("this account's live file: %v", err)
	}
	others := []uint32{me + 1}
	if me != 0 {
		others = append(others, 0)
	}
	for _, uid := range others {
		if err := judge(uid); !errors.Is(err, ErrFile) || !errors.Is(err, files.ErrOwner) {
			t.Errorf("a live file of account %d judged by account %d: %v, want ErrFile for its owner", uid, me, err)
		}
	}
}

// TestOpenJudgesTheLogItIsGiven: Open puts the directory and the live file
// through the judgement that refuses another account's, shown by the mode,
// which one account can change: neither is taken, nor the torn line cut.
func TestOpenJudgesTheLogItIsGiven(t *testing.T) {
	chmod := func(path string, mode fs.FileMode) {
		if err := os.Chmod(path, mode); err != nil {
			t.Fatal(err)
		}
	}
	dir, live := tornLog(t)
	chmod(live, 0o640)
	wantRefused(t, dir, live, func() { chmod(live, 0o600) }, ErrFile)
	dir, live = tornLog(t)
	chmod(dir, 0o750)
	wantRefused(t, dir, live, func() { chmod(dir, 0o700) }, segmentlog.ErrDirectory, files.ErrMode)
}

// TestALogAnotherAccountOwnsIsRefused: that account can write the reviews
// whatever the mode says, so a log is not opened when its directory or its
// live file is another account's. A read judges no owner and still reads the
// log, which this pins as current behaviour. Giving a file away needs root.
func TestALogAnotherAccountOwnsIsRefused(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("giving a file another owner needs root; this run is not root")
	}
	chown := func(path string, id int) {
		if err := os.Chown(path, id, id); err != nil {
			t.Fatal(err)
		}
	}
	for name, tc := range map[string]struct {
		given func(dir, live string) string
		want  error
	}{
		"the directory": {func(dir, _ string) string { return dir }, segmentlog.ErrDirectory},
		"the live file": {func(_, live string) string { return live }, ErrFile},
	} {
		t.Run(name, func(t *testing.T) {
			dir, live := tornLog(t)
			given := tc.given(dir, live)
			chown(given, anotherAccount)
			if c, err := Read(dir); err != nil || c.Tail != int64(len(tornReview)) {
				t.Errorf("Read = %+v, %v; want the log read, its torn line counted", c, err)
			}
			wantRefused(t, dir, live, func() { chown(given, os.Geteuid()) }, tc.want, files.ErrOwner)
		})
	}
}
