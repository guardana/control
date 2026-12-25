package spool

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
)

var errDirSync = errors.New("directory sync failed")

// policies are both fsync policies; the timer never fires in these tests, so
// under it a record is on disk only once its segment is retired.
var policies = map[string]Options{
	"every record": {Fsync: FsyncEveryRecord},
	"on the timer": {Fsync: FsyncInterval, Interval: time.Hour},
}

// orWithout is logs, and under the timer each of them also without the
// records unsynced at its end, which that policy may lose.
func orWithout(opts Options, unsynced string, logs ...string) []string {
	if opts.Fsync == FsyncInterval {
		for _, log := range slices.Clone(logs) {
			logs = append(logs, strings.TrimSpace(strings.TrimSuffix(log, unsynced)))
		}
	}
	return logs
}

// unsyncedFile spares a copy of a disk the syncs nothing there depends on.
type unsyncedFile struct{ segmentFile }

func (unsyncedFile) Sync() error { return nil }

// eachLoss opens every directory a power loss now may leave, which has to
// open, hands check the log it sends, and requires the log to go on from
// there. It returns how many there are.
func (d *lossyDisk) eachLoss(what string, opts Options, check func(at string, s *Spool, log string)) int {
	d.t.Helper()
	opts.syncDir = func(*os.Root) error { return nil }
	opts.openFile = func(root *os.Root, name string, flag int) (segmentFile, error) {
		f, err := openOSFile(root, name, flag)
		if err != nil {
			return nil, err
		}
		return unsyncedFile{f}, nil
	}
	losses := d.losses()
	for _, files := range losses {
		dir := dirOf(d.t, files)
		at := what + ", leaving " + strings.Join(namesIn(d.t, dir), " ")
		opts.Dir = dir
		s, err := Open(opts)
		if err != nil {
			d.t.Errorf("%s: Open = %v", at, err)
			continue
		}
		log := replayed(d.t, s, recordsOn(s))
		check(at, s, log)
		if err := s.Close(); err != nil {
			d.t.Fatalf("%s: Close = %v", at, err)
		}
		wantLog(d.t, at, dir, opts, log, 0)
	}
	return len(losses)
}

// wantEveryLoss requires every directory a power loss now may leave to open
// with nothing torn and to send one of the logs want. It returns how many
// there are.
func (d *lossyDisk) wantEveryLoss(what string, opts Options, want []string) int {
	d.t.Helper()
	return d.eachLoss(what, opts, func(at string, s *Spool, log string) {
		if !slices.Contains(want, log) {
			d.t.Errorf("%s: the log sends %q, want one of %q", at, log, want)
		}
		if st, err := s.Stats(); err != nil || st.Truncated != 0 {
			d.t.Errorf("%s: Stats = %+v, %v; want nothing torn", at, st, err)
		}
	})
}

// largeLine is record 2 in a line too long for a segment of three samples
// that holds two, which sample 2 itself still fits.
func largeLine(t *testing.T) evidence.Line {
	t.Helper()
	large := sample(2)
	large.RequestId = strings.Repeat("r", 64)
	return evidencetest.LineOf(t, large)
}

// roomForOne opens a spool of records 0 and 1 in a segment with room for a
// third sample.
func roomForOne(t *testing.T, opts Options) (*lossyDisk, *Spool, Options) {
	t.Helper()
	opts.MaxBytes, opts.SegmentBytes = 1<<20, 3*sampleSize(t)
	d := newLossyDisk(t, t.TempDir())
	s := openOrFail(t, "a new spool", d.on(opts))
	appendSample(t, s, 0)
	appendSample(t, s, 1)
	return d, s, opts
}

// killedInARoll is a disk holding what a process killed in a roll leaves:
// records 0 and 1, and an empty segment behind theirs.
func killedInARoll(t *testing.T, opts Options) (*lossyDisk, Options) {
	t.Helper()
	d, s, opts := roomForOne(t, opts)
	var cut string
	d.beforeDirSync = func() { cut = d.killed() }
	if err := s.Append(context.Background(), largeLine(t)); err != nil {
		t.Fatal(err)
	}
	if cut == "" {
		t.Fatal("the larger record started no segment, so nothing was cut")
	}
	return newLossyDisk(t, cut), opts
}

func holdsSegment(t *testing.T, dir string, seq uint64) bool {
	t.Helper()
	return slices.Contains(namesIn(t, dir), segmentFileName(seq))
}

// TestNoRemovalAPowerLossUndoesRefusesTheOpen: wherever the spool removes a
// segment, every directory a power loss may leave opens, before the removal is
// synced, after it, and once the next record is in: no later write reaches the
// disk ahead of the removal it relies on. No record that was durable is lost.
func TestNoRemovalAPowerLossUndoesRefusesTheOpen(t *testing.T) {
	for name, policy := range policies {
		t.Run("an empty segment an open removes, "+name, func(t *testing.T) {
			d, opts := killedInARoll(t, policy)
			undone := 0
			d.beforeDirSync = func() { undone += d.wantEveryLoss("before the removal is synced", opts, []string{"0 1"}) }
			s := openOrFail(t, "after the kill", d.on(opts))
			if holdsSegment(t, d.dir, 3) || undone != 2 {
				t.Errorf("the open removed no segment, or %d losses before its sync, want 2", undone)
			}
			d.beforeDirSync = nil
			d.wantEveryLoss("once open", opts, []string{"0 1"})
			appendSample(t, s, 2)
			if holdsSegment(t, d.dir, 3) {
				t.Fatal("the next record did not go into the segment before")
			}
			d.wantEveryLoss("after the next record", opts, orWithout(opts, "2", "0 1 2"))
		})
		for step, arm := range map[string]func(*lossyDisk){
			"its record is not written":         func(d *lossyDisk) { d.writeErr = errDiskGone },
			"its directory entry is not synced": func(d *lossyDisk) { d.dirSyncs = []error{errDiskGone} },
			"its file is refused":               func(d *lossyDisk) { d.statErr = errDiskGone },
		} {
			t.Run("a new segment when "+step+", "+name, func(t *testing.T) {
				d, s, opts := roomForOne(t, policy)
				arm(d)
				if err := s.Append(context.Background(), largeLine(t)); !errors.Is(err, errDiskGone) {
					t.Fatalf("an append that failed = %v, want its failure", err)
				}
				if holdsSegment(t, d.dir, 3) {
					t.Fatal("the failed append left its segment")
				}
				d.wantEveryLoss("after the failed append", opts, []string{"0 1"})
				appendSample(t, s, 2)
				d.wantEveryLoss("after the next record", opts, orWithout(opts, "2", "0 1 2"))
			})
		}
		t.Run("the segments a release removes, "+name, func(t *testing.T) {
			// The logs a power loss may leave while acked records are released, the
			// one left once they are last.
			for acked, logs := range map[int][]string{
				1: {"0 1 2 3 4 5"},
				2: {"0 1 2 3 4 5", "2 3 4 5"},
				4: {"0 1 2 3 4 5", "2 3 4 5", "4 5"},
				6: {"0 1 2 3 4 5", "2 3 4 5", "4 5", ""},
			} {
				d, s, r, at, opts := deliveredUnder(t, policy)
				syncs := 0
				d.beforeDirSync = func() {
					syncs++
					d.wantEveryLoss("in the release", opts, orWithout(opts, "4 5", logs...))
				}
				if err := r.Ack(at[acked-1]); err != nil {
					t.Fatal(err)
				}
				if removed := acked / 2; syncs != removed {
					t.Errorf("a release of %d segments synced the directory %d times", removed, syncs)
				}
				left := logs[len(logs)-1]
				d.wantEveryLoss("after the release", opts, orWithout(opts, "4 5", left))
				d.beforeDirSync = nil
				appendSample(t, s, 6)
				d.wantEveryLoss("after the next record", opts, orWithout(opts, "6", strings.TrimSpace(left+" 6")))
			}
		})
	}
}

// TestARemovalThatCannotBeForcedToDiskIsReported: a directory sync that fails
// after a removal reaches the caller; an open refuses, and a spool that is
// open takes nothing more, since what it would write next relies on the
// removal. A start afterwards syncs the directory before anything else, so
// it goes on whatever a power loss then leaves.
func TestARemovalThatCannotBeForcedToDiskIsReported(t *testing.T) {
	failedRoll := func(arm func(*lossyDisk)) func(*testing.T, Options) (*lossyDisk, *Spool, Options, error) {
		return func(t *testing.T, opts Options) (*lossyDisk, *Spool, Options, error) {
			d, s, opts := roomForOne(t, opts)
			arm(d)
			return d, s, opts, s.Append(context.Background(), largeLine(t))
		}
	}
	release := func(syncs ...error) func(*testing.T, Options) (*lossyDisk, *Spool, Options, error) {
		return func(t *testing.T, opts Options) (*lossyDisk, *Spool, Options, error) {
			d, s, r, at, opts := deliveredUnder(t, opts)
			d.dirSyncs = syncs
			return d, s, opts, r.Ack(at[5])
		}
	}
	for name, tc := range map[string]struct {
		fail func(*testing.T, Options) (*lossyDisk, *Spool, Options, error)
		// left are the segments still named after the failure, and log what they
		// send.
		left []uint64
		log  string
	}{
		"an open": {func(t *testing.T, opts Options) (*lossyDisk, *Spool, Options, error) {
			d, opts := killedInARoll(t, opts)
			d.dirSyncs = []error{errDirSync}
			s, err := Open(d.on(opts))
			return d, s, opts, err
		}, []uint64{1}, "0 1"},
		"a record not written": {failedRoll(func(d *lossyDisk) {
			d.writeErr, d.dirSyncs = errDiskGone, []error{nil, errDirSync}
		}), []uint64{1}, "0 1"},
		"a directory entry not synced": {failedRoll(func(d *lossyDisk) {
			d.dirSyncs = []error{errDiskGone, errDirSync}
		}), []uint64{1}, "0 1"},
		"a new file refused": {failedRoll(func(d *lossyDisk) {
			d.statErr, d.dirSyncs = errDiskGone, []error{errDirSync}
		}), []uint64{1}, "0 1"},
		"the first segment of a release": {release(errDirSync), []uint64{3, 5}, "2 3 4 5"},
		"the last segment of a release":  {release(nil, nil, errDirSync), nil, ""},
	} {
		for under, policy := range policies {
			t.Run(name+", "+under, func(t *testing.T) {
				d, s, opts, err := tc.fail(t, policy)
				if !errors.Is(err, errDirSync) {
					t.Fatalf("the failed sync of a removal = %v, want its failure", err)
				}
				var left []uint64
				for _, seq := range []uint64{1, 3, 5} {
					if holdsSegment(t, d.dir, seq) {
						left = append(left, seq)
					}
				}
				if !slices.Equal(left, tc.left) {
					t.Errorf("the failure left segments %v, want %v", left, tc.left)
				}
				if s != nil {
					wantBroken(t, s)
				}

				s = openOrFail(t, "a start after the failure", d.on(opts))
				d.wantEveryLoss("after the start", opts, []string{tc.log})
				d.beforeDirSync = func() {
					d.wantEveryLoss("in a roll after the start", opts, []string{tc.log})
				}
				appendSample(t, s, 7)
				d.beforeDirSync = nil
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				d.wantEveryLoss("after the next record", opts, []string{strings.TrimSpace(tc.log + " 7")})
			})
		}
	}
}

// wantBroken requires s to refuse a record, its Stats and its Close with the
// failed directory sync.
func wantBroken(t *testing.T, s *Spool) {
	t.Helper()
	if err := s.Append(context.Background(), evidencetest.LineOf(t, sample(8))); !errors.Is(err, errDirSync) {
		t.Errorf("an append after the failure = %v, want the failure", err)
	}
	if _, err := s.Stats(); !errors.Is(err, errDirSync) {
		t.Errorf("Stats after the failure = %v, want the failure", err)
	}
	if err := s.Close(); !errors.Is(err, errDirSync) {
		t.Errorf("Close after the failure = %v, want the failure", err)
	}
}
