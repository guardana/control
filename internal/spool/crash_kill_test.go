package spool

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence/evidencetest"
)

// crashWalk takes a spool of records two to a segment through every kill and
// every power loss the disk's steps allow. The process after the first kill
// writes larger records, which do not fit behind one already there, so it
// rolls where the one before it would have gone on.
type crashWalk struct {
	t    *testing.T
	opts Options
	seen map[string]bool
	// shorter and torn count the losses that took a record and those that left
	// a torn tail, without which the walk showed nothing.
	shorter, torn int
}

const walkRecords = 5

func firstRecords(n int) string {
	return strings.Join(strings.Fields("0 1 2 3 4 5 6 7 8")[:n], " ")
}

// look requires every directory a power loss now may leave of d to open and
// send the first records, from durable of them to most, and runs what follows
// a process killed now while kills last.
func (w *crashWalk) look(d *lossyDisk, durable, most, kills int) {
	state := fmt.Sprintf("%q %q %q %q %d %d %d", d.files(), d.names, d.made, d.synced, durable, most, kills)
	if w.seen[state] {
		return
	}
	w.seen[state] = true
	what := fmt.Sprintf("%d to %d records, %d more kills", durable, most, kills)
	d.eachLoss(what, w.opts, func(at string, s *Spool, log string) {
		n := recordsOn(s)
		if n < durable || n > most || log != firstRecords(n) {
			w.t.Errorf("%s: the log sends %q", at, log)
		}
		if n < most {
			w.shorter++
		}
		st, err := s.Stats()
		if err != nil {
			w.t.Errorf("%s: Stats = %v", at, err)
		}
		if st.Truncated > 0 {
			w.torn++
		}
	})
	if kills > 0 {
		w.run(d.afterKill(), durable, most, kills-1)
	}
}

// run starts a spool on d, which holds from durable to most records, and
// appends up to walkRecords, looking at every step.
func (w *crashWalk) run(d *lossyDisk, durable, most, kills int) {
	look := func() { w.look(d, durable, most, kills) }
	d.step = look
	s, err := Open(d.on(w.opts))
	if err != nil {
		w.t.Errorf("a start with %d to %d records: Open = %v", durable, most, err)
		return
	}
	found := recordsOn(s)
	if found < durable || found > most {
		w.t.Errorf("a start found %d records, want %d to %d", found, durable, most)
	}
	// A reader may be sent whatever the start found, so all of it is durable.
	durable, most = found, found
	look()
	for i := found; i < walkRecords; i++ {
		most = i + 1
		ev := sample(i)
		if kills == 1 {
			ev.RequestId = strings.Repeat("r", 40)
		}
		if err := s.Append(context.Background(), evidencetest.LineOf(w.t, ev)); err != nil {
			w.t.Fatalf("appending record %d: %v", i, err)
		}
		durable = max(durable, w.durableAfter(d, i))
		look()
	}
	d.step = nil
	if err := s.Close(); err != nil {
		w.t.Errorf("Close = %v", err)
	}
}

// durableAfter is how many records are on disk once record i was appended:
// all of them, or under the timer those before the first of the newest
// segment, which its name counts from one.
func (w *crashWalk) durableAfter(d *lossyDisk, i int) int {
	if w.opts.Fsync == FsyncEveryRecord {
		return i + 1
	}
	newest := 0
	for _, name := range namesIn(w.t, d.dir) {
		if m := segmentName.FindStringSubmatch(name); m != nil {
			seq, err := strconv.Atoi(m[1])
			if err != nil {
				w.t.Fatal(err)
			}
			newest = max(newest, seq)
		}
	}
	return newest - 1
}

// TestNoKillAndPowerLossRefusesTheOpen: a process killed at any step of an
// open, an append or a roll, up to twice, then a power loss at any step of
// what runs next. What the killed process wrote and did not sync is there for
// the next start to read, so that start forces it to disk before it writes
// behind it.
func TestNoKillAndPowerLossRefusesTheOpen(t *testing.T) {
	for name, opts := range policies {
		t.Run(name, func(t *testing.T) {
			opts.MaxBytes, opts.SegmentBytes = 1<<20, 2*sampleSize(t)
			w := &crashWalk{t: t, opts: opts, seen: map[string]bool{}}
			w.run(newLossyDisk(t, t.TempDir()), 0, 0, 2)
			if w.shorter == 0 || w.torn == 0 {
				t.Errorf("of %d states, %d losses took a record and %d left a torn tail; want some of each", len(w.seen), w.shorter, w.torn)
			}
			t.Logf("%d states, %d losses short of a record, %d torn", len(w.seen), w.shorter, w.torn)
		})
	}
}

// TestTheSegmentARollLeavesIsOnDiskBeforeTheNextOnesName: within one process
// and under both policies, every byte of the segment a roll leaves is synced
// before the directory entry of the next, also when a failed write closed that
// segment before the roll.
func TestTheSegmentARollLeavesIsOnDiskBeforeTheNextOnesName(t *testing.T) {
	for name, opts := range policies {
		for step, failWrite := range map[string]bool{"a full segment": false, "a segment a failed write closed": true} {
			t.Run(step+", "+name, func(t *testing.T) {
				opts.MaxBytes, opts.SegmentBytes = 1<<20, 2*sampleSize(t)
				d := newLossyDisk(t, t.TempDir())
				s := openOrFail(t, "a new spool", d.on(opts))
				appendSample(t, s, 0)
				if failWrite {
					d.writeErr = errDiskGone
					if err := s.Append(context.Background(), evidencetest.LineOf(t, sample(1))); !errors.Is(err, errDiskGone) {
						t.Fatalf("an append whose write failed = %v", err)
					}
				} else {
					appendSample(t, s, 1)
				}
				left, rolls := segmentFileName(1), 0
				d.beforeDirSync = func() {
					rolls++
					if held := d.files()[left]; len(held) == 0 || !bytes.Equal(held, d.synced[left]) {
						t.Errorf("the roll names the next segment with %d of %d bytes of the last on disk", len(d.synced[left]), len(held))
					}
				}
				if err := s.Append(context.Background(), largeLine(t)); err != nil {
					t.Fatal(err)
				}
				if rolls != 1 {
					t.Errorf("the record synced the directory %d times, want one roll", rolls)
				}
			})
		}
	}
}

// quarantineFirst has r quarantine record 0 and returns how many it wrote.
func quarantineFirst(t *testing.T, r *Reader) int {
	t.Helper()
	n, err := r.Quarantine(evidencetest.LinesOf(t, []*controlv1.Event{sample(0)}))
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// killedInAQuarantine is the disk of a process killed before the sync of the
// quarantine append of record 0, which its first segment holds too.
func killedInAQuarantine(t *testing.T, policy Options) (*lossyDisk, Options) {
	t.Helper()
	d, _, r, _, opts := deliveredUnder(t, policy)
	var k *lossyDisk
	d.beforeSync = func(file string) {
		if file == quarantineName {
			k = d.afterKill()
		}
	}
	quarantineFirst(t, r)
	if k == nil {
		t.Fatal("the quarantine append synced nothing")
	}
	return k, opts
}

// TestAQuarantinedRecordAKillLeftUnsyncedIsNotLost: a process killed before
// the sync of a quarantine append leaves a record the next start reads as
// quarantined, so nothing writes it again and the acknowledgement releases the
// segment that holds it. The start has to have forced it to disk.
func TestAQuarantinedRecordAKillLeftUnsyncedIsNotLost(t *testing.T) {
	for name, policy := range policies {
		t.Run(name, func(t *testing.T) {
			d, opts := killedInAQuarantine(t, policy)
			s := openOrFail(t, "after the kill", d.on(opts))
			r, err := s.Reader(Cursor{})
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close() //nolint:errcheck // read only; nothing to lose on close
			var c Cursor
			for range 2 {
				if _, c, err = r.Next(context.Background()); err != nil {
					t.Fatal(err)
				}
			}
			if n := quarantineFirst(t, r); n != 0 {
				t.Fatalf("quarantining the record again wrote %d records, want it held", n)
			}
			if err := r.Ack(c); err != nil {
				t.Fatal(err)
			}
			d.eachLoss("after the release", opts, func(at string, s *Spool, log string) {
				if st, err := s.Stats(); err != nil || st.QuarantinedRecords != 1 || strings.HasPrefix(log, "0") {
					t.Errorf("%s: Stats = %+v, %v and the log sends %q; want record 0 in the quarantine alone", at, st, err, log)
				}
			})
		})
	}
}

// TestAStartThatCannotForceAFileToDiskIsRefused: the last segment or the
// quarantine whose sync fails at open refuses the start, and the next start,
// which syncs it again, keeps every record. The test's disk still holds what a
// failed sync did not write, so the second sync writes it; a disk that drops
// it and answers that sync with success is outside the model.
func TestAStartThatCannotForceAFileToDiskIsRefused(t *testing.T) {
	for _, file := range []string{segmentFileName(1), quarantineName} {
		for name, opts := range policies {
			t.Run(file+", "+name, func(t *testing.T) {
				opts.MaxBytes, opts.SegmentBytes = 1<<20, 1<<16
				d := newLossyDisk(t, tornSpool(t, opts.SegmentBytes, false))
				d.failSync = file
				if s, err := Open(d.on(opts)); !errors.Is(err, errDiskGone) {
					if err == nil {
						_ = s.Close()
					}
					t.Fatalf("Open with a failed sync of %s = %v, want its failure", file, err)
				}
				whole := func(at string, s *Spool, log string) {
					if st, err := s.Stats(); err != nil || st.QuarantinedRecords != 1 || log != "0 1 2" {
						t.Errorf("%s: Stats = %+v, %v and the log sends %q", at, st, err, log)
					}
				}
				d.eachLoss("after the refused start", opts, whole)
				openOrFail(t, "the next start", d.on(opts))
				d.eachLoss("after the next start", opts, whole)
			})
		}
	}
}

// TestALastSegmentItsOwnerMayNotWriteStillOpens: a start syncs the last
// segment through a descriptor opened to read, so a mode that keeps its owner
// from writing refuses the next append and not the start.
func TestALastSegmentItsOwnerMayNotWriteStillOpens(t *testing.T) {
	d, s, opts := roomForOne(t, Options{})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(d.dir, segmentFileName(1)), 0o400); err != nil {
		t.Fatal(err)
	}
	opts.Dir = d.dir
	s = openOrFail(t, "a last segment of mode 0400", opts)
	if got := replayed(t, s, recordsOn(s)); got != "0 1" {
		t.Errorf("the log sends %q, want %q", got, "0 1")
	}
}
