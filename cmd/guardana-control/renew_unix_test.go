//go:build unix

package main

import (
	"bytes"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	ondisk "github.com/guardana/control/internal/files"
)

// specialOuts are the --out paths only this platform makes: a named pipe.
func specialOuts(t *testing.T, dir string) map[string]string {
	t.Helper()
	return map[string]string{"a named pipe": mkfifo(t, filepath.Join(dir, "statement-pipe"))}
}

// TestARenewGivesUpOnAReaderLockOfOutWithinItsOwnWait: any account that can
// read --out, a public file, may hold a shared flock of it. The renew waits
// for it only for the wait --out has of its own, exits 1 naming that wait and
// the lock and saying nothing was written there, and lets the floor
// directory's lock go, so the next renew under it is not refused.
func TestARenewGivesUpOnAReaderLockOfOutWithinItsOwnWait(t *testing.T) {
	r := newRenewTree(t)
	renewed(t, r, r.bundle, 3)
	shortLockWaits(t)
	release := readerLocked(t, r.out)
	at := func(serial int) renewPaths {
		p := r.paths()
		p.bundle = filepath.Join(r.dir, "b"+strconv.Itoa(serial)+".bundle")
		writeBundle(t, p.bundle, renewDocument(serial, "allow-reads"), r.bundleSigner)
		return p
	}
	fourth := at(4)
	code, stderr := commandWithin(t, func() (int, string) {
		var stderr bytes.Buffer
		code := renew(fourth, time.Now().Add(time.Second), &bytes.Buffer{}, &stderr)
		return code, stderr.String()
	})
	if code != exitFail {
		t.Errorf("renew: exit %d, stderr %q; want exit 1", code, stderr)
	}
	for _, want := range []string{"--out " + r.out, string(ondisk.ErrLockHeld), "--out's wait of " + shortLockWait.String(), "nothing was written"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("renew said %q, which lacks %q", stderr, want)
		}
	}
	if _, st := freshStatement(t, r.out); st.Serial() != 3 {
		t.Errorf("--out holds serial %d, want 3: the refused renew wrote it", st.Serial())
	}
	release()
	var next bytes.Buffer
	if code := renew(at(5), time.Now().Add(time.Second), &bytes.Buffer{}, &next); code != exitOK {
		t.Errorf("the next renew: exit %d, stderr %q; want 0", code, next.String())
	}
}

// TestARenewWhoseFloorStepOutlastsTheWaitForOutStillJudgesOut: raising the
// floor takes longer than the wait for --out. That wait starts only once
// --out is judged, so the renew still names a reader's lock there, and with
// the reader gone writes its statement.
func TestARenewWhoseFloorStepOutlastsTheWaitForOutStillJudgesOut(t *testing.T) {
	r := newRenewTree(t)
	renewed(t, r, r.bundle, 3)
	shortLockWaits(t)
	afterRaise = func() { time.Sleep(2 * shortLockWait) }
	t.Cleanup(func() { afterRaise = func() {} })
	release := readerLocked(t, r.out)
	run := func() (int, string) {
		var stderr bytes.Buffer
		code := renew(r.paths(), time.Now().Add(time.Second), &bytes.Buffer{}, &stderr)
		return code, stderr.String()
	}
	if code, stderr := commandWithin(t, run); code != exitFail || !strings.Contains(stderr, string(ondisk.ErrLockHeld)) {
		t.Errorf("a renew under a reader's lock: exit %d, stderr %q; want the lock named", code, stderr)
	}
	release()
	if code, stderr := commandWithin(t, run); code != exitOK {
		t.Errorf("a renew with no reader: exit %d, stderr %q; want 0", code, stderr)
	}
}

// TestARenewWaitsForOutOnItsOwn: the wait for the floor directory and the
// one for --out are as long as each other, the raise outlasts the first, and
// a reader holds a lock of --out throughout. The renew gives up once the wait
// for --out ran out and names it alone: the floor directory's ended when the
// renew took that directory's lock. The control is the same renew once the
// reader let go.
func TestARenewWaitsForOutOnItsOwn(t *testing.T) {
	const wait = time.Second
	r := newRenewTree(t)
	renewed(t, r, r.bundle, 3)
	shortenFloorWait(t, wait)
	shortenOutWait(t, wait)
	run := func() (int, string) {
		var stderr bytes.Buffer
		code := renew(newerPaths(t, r), time.Now().Add(time.Second), &bytes.Buffer{}, &stderr)
		return code, stderr.String()
	}
	for name, raiseTakes := range map[string]time.Duration{"a quick raise": 0, "a raise past the floor directory's wait": wait + 100*time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			afterRaise = func() { time.Sleep(raiseTakes) }
			t.Cleanup(func() { afterRaise = func() {} })
			release := readerLocked(t, r.out)
			code, stderr := commandWithin(t, run)
			if code != exitFail || !strings.Contains(stderr, "--out "+r.out) || !strings.Contains(stderr, "--out's wait of 1s") ||
				strings.Contains(stderr, "floor directory's wait") {
				t.Errorf("a renew under a reader's lock of --out: exit %d, stderr %q; want a refusal naming --out's wait of 1s alone", code, stderr)
			}
			release()
			if code, stderr := commandWithin(t, run); code != exitOK {
				t.Errorf("the control, the reader gone: exit %d, stderr %q", code, stderr)
			}
		})
	}
}

// TestARenewLosingOutUntilItsWaitEndsNamesThatWait: another writer puts an
// older statement at --out before every write of a renew; once the wait --out
// has of its own ends, the renew stops, long before the floor directory's,
// and names the wait that ended.
func TestARenewLosingOutUntilItsWaitEndsNamesThatWait(t *testing.T) {
	r := newRenewTree(t)
	bodies := olderStatements(t, r)
	shortLockWaits(t)
	_, last := loseWrites(t, r.out, bodies, -1)
	paths := newerPaths(t, r)
	code, stderr := commandWithin(t, func() (int, string) {
		var stderr bytes.Buffer
		code := renew(paths, time.Now(), &bytes.Buffer{}, &stderr)
		return code, stderr.String()
	})
	want := "--out " + r.out + ": context deadline exceeded: --out's wait of " + shortLockWait.String() +
		"; the signer floor was raised to the statement and this renew wrote nothing there"
	if code != exitFail || !strings.Contains(stderr, want) {
		t.Errorf("a renew that lost every write: exit %d, stderr %q; want %q", code, stderr, want)
	}
	if got := readFile(t, r.out); got != *last {
		t.Errorf("--out holds %q, want what the other writer put there last, %q", got, *last)
	}
}
