package spool

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence/evidencetest"
)

// lossyDisk is a spool's directory and what a power loss would leave of it at
// the worst: the names the directory held at its last sync, each with the
// bytes its file held at its own last sync. Nothing else written, cut or
// removed since is kept.
type lossyDisk struct {
	t      *testing.T
	dir    string
	names  []string
	synced map[string][]byte
	// beforeDirSync, beforeSync and beforeTruncate, when set, run where a
	// process may die: before the call they name, with the file's name.
	beforeDirSync              func()
	beforeSync, beforeTruncate func(name string)
}

// newLossyDisk is dir as a power loss leaves it before anything more is done.
func newLossyDisk(t *testing.T, dir string) *lossyDisk {
	t.Helper()
	d := &lossyDisk{t: t, dir: dir, synced: map[string][]byte{}}
	d.names = namesIn(t, dir)
	for _, name := range d.names {
		d.synced[name] = bytesOf(t, filepath.Join(dir, name))
	}
	return d
}

func namesIn(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func bytesOf(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's temp dir
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// lossyFile is a file of a lossyDisk; its sync is the disk's record of it.
type lossyFile struct {
	segmentFile
	d    *lossyDisk
	name string
}

func (f lossyFile) Sync() error {
	if f.d.beforeSync != nil {
		f.d.beforeSync(f.name)
	}
	f.d.synced[f.name] = bytesOf(f.d.t, filepath.Join(f.d.dir, f.name))
	return nil
}

func (f lossyFile) Truncate(size int64) error {
	if f.d.beforeTruncate != nil {
		f.d.beforeTruncate(f.name)
	}
	return f.segmentFile.Truncate(size)
}

// on is opts for a spool in d's directory that syncs through d.
func (d *lossyDisk) on(opts Options) Options {
	opts.Dir = d.dir
	opts.openFile = func(root *os.Root, name string, flag int) (segmentFile, error) {
		f, err := openOSFile(root, name, flag)
		if err != nil {
			return nil, err
		}
		return lossyFile{segmentFile: f, d: d, name: name}, nil
	}
	opts.syncDir = func(*os.Root) error {
		if d.beforeDirSync != nil {
			d.beforeDirSync()
		}
		d.names = namesIn(d.t, d.dir)
		return nil
	}
	return opts
}

// killed is a copy of the directory as a process killed now leaves it.
func (d *lossyDisk) killed() string {
	d.t.Helper()
	files := map[string][]byte{}
	for _, name := range namesIn(d.t, d.dir) {
		files[name] = bytesOf(d.t, filepath.Join(d.dir, name))
	}
	return dirOf(d.t, files)
}

// powerLost is a copy of what a power loss now leaves.
func (d *lossyDisk) powerLost() string {
	d.t.Helper()
	files := map[string][]byte{}
	for _, name := range d.names {
		files[name] = d.synced[name]
	}
	return dirOf(d.t, files)
}

func dirOf(t *testing.T, files map[string][]byte) string {
	t.Helper()
	dir := t.TempDir()
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(dir, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// sampleSize is the bytes one sample record takes in a segment.
func sampleSize(t *testing.T) int64 {
	t.Helper()
	return int64(len(frame(append(evidencetest.LineOf(t, sample(0)).Bytes(), '\n'))))
}

func appendSample(t *testing.T, s *Spool, n int) {
	t.Helper()
	if err := s.Append(context.Background(), evidencetest.LineOf(t, sample(n))); err != nil {
		t.Fatalf("appending record %d: %v", n, err)
	}
}

func openOrFail(t *testing.T, what string, opts Options) *Spool {
	t.Helper()
	s, err := Open(opts)
	if err != nil {
		t.Fatalf("%s: Open = %v", what, err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// wantLog opens a plain spool on dir and requires it to send exactly the
// records want, in order, and to have discarded truncated bytes; then that it
// takes one more record and holds it, behind the others, when opened again.
func wantLog(t *testing.T, what, dir string, opts Options, want string, truncated int64) {
	t.Helper()
	opts.Dir = dir
	s := openOrFail(t, what, opts)
	if got := replayed(t, s, recordsOn(s)); got != want {
		t.Errorf("%s: the log sends %q, want %q", what, got, want)
	}
	if st, err := s.Stats(); err != nil || st.Truncated != truncated {
		t.Errorf("%s: Stats = %+v, %v; want %d bytes truncated", what, st, err, truncated)
	}
	appendSample(t, s, 9)
	if err := s.Close(); err != nil {
		t.Fatalf("%s: Close = %v", what, err)
	}
	s = openOrFail(t, what+", opened again", opts)
	if got, want := replayed(t, s, recordsOn(s)), strings.TrimSpace(want+" 9"); got != want {
		t.Errorf("%s: after one more record the log sends %q, want %q", what, got, want)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("%s: Close = %v", what, err)
	}
}

func recordsOn(s *Spool) int {
	n := 0
	for _, seg := range s.segments {
		n += seg.records
	}
	return n
}

// TestARollCutAnywhereLosesNoDurableRecord: records two to a segment, with
// the process killed and the power lost after each append and, in each roll,
// between the new segment's creation and the sync of the directory naming it.
// The log opens on what is left and sends every record that was durable under
// the policy, once each and in order. Under the timer, which never fires
// here, a record is durable once its segment is retired.
func TestARollCutAnywhereLosesNoDurableRecord(t *testing.T) {
	const all = "0 1 2 3 4"
	for name, tc := range map[string]struct {
		fsync    FsyncPolicy
		interval time.Duration
		// durable is how many records are on disk once record i was appended.
		durable [5]int
	}{
		"every record": {FsyncEveryRecord, 0, [5]int{1, 2, 3, 4, 5}},
		"on the timer": {FsyncInterval, time.Hour, [5]int{0, 0, 2, 2, 4}},
	} {
		t.Run(name, func(t *testing.T) {
			first := func(n int) string { return strings.Join(strings.Fields(all)[:n], " ") }
			opts := Options{MaxBytes: 1 << 20, SegmentBytes: 2 * sampleSize(t), Fsync: tc.fsync, Interval: tc.interval}
			d := newLossyDisk(t, t.TempDir())
			i, rolls := 0, 0
			d.beforeDirSync = func() {
				rolls++
				// A roll retires the segment before, so all i records are durable.
				wantLog(t, "killed in the roll", d.killed(), opts, first(i), 0)
				wantLog(t, "power lost in the roll", d.powerLost(), opts, first(i), 0)
			}
			s := openOrFail(t, "a new spool", d.on(opts))
			for ; i < 5; i++ {
				appendSample(t, s, i)
				wantLog(t, "killed after an append", d.killed(), opts, first(i+1), 0)
				wantLog(t, "power lost after an append", d.powerLost(), opts, first(tc.durable[i]), 0)
			}
			if rolls != 3 {
				t.Errorf("five records two to a segment synced the directory %d times, want 3", rolls)
			}
		})
	}
}

// delivered opens a spool of six records, two to a segment, on a lossyDisk
// and has one reader deliver them all; at is the cursor past each.
func delivered(t *testing.T) (d *lossyDisk, s *Spool, r *Reader, at []Cursor, opts Options) {
	t.Helper()
	opts = Options{MaxBytes: 1 << 20, SegmentBytes: 2 * sampleSize(t)}
	d = newLossyDisk(t, t.TempDir())
	s = openOrFail(t, "a new spool", d.on(opts))
	for i := range 6 {
		appendSample(t, s, i)
	}
	r, err := s.Reader(Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for range 6 {
		_, c, err := r.Next(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		at = append(at, c)
	}
	return d, s, r, at, opts
}

// TestARestartSendsAgainFromTheFirstSegmentLeft: the acknowledged position is
// kept in memory alone, so a process killed after an acknowledgement sends
// again every record of the segment that position is in, the acknowledged
// ones too, and no unacknowledged record is ever missing. A power loss can
// bring back a released segment, and then sends it again as well.
func TestARestartSendsAgainFromTheFirstSegmentLeft(t *testing.T) {
	for acked, want := range map[int]string{
		1: "0 1 2 3 4 5",
		2: "2 3 4 5",
		3: "2 3 4 5",
		4: "4 5",
		5: "4 5",
		6: "",
	} {
		d, _, r, at, opts := delivered(t)
		if err := r.Ack(at[acked-1]); err != nil {
			t.Fatalf("acknowledging %d records: %v", acked, err)
		}
		wantLog(t, "killed after an acknowledgement", d.killed(), opts, want, 0)
		wantLog(t, "power lost after an acknowledgement", d.powerLost(), opts, "0 1 2 3 4 5", 0)
	}
}

// TestAReleaseCutMidwayKeepsAWholeSuffix: an acknowledgement of everything
// releases three segments, oldest first; cut after the first or the second
// removal, the log opens on the segments left and sends them again.
func TestAReleaseCutMidwayKeepsAWholeSuffix(t *testing.T) {
	t.Run("after the first removal", func(t *testing.T) {
		d, s, r, at, opts := delivered(t)
		// A name nothing stands at makes the second removal fail, which stops
		// the release there.
		s.segments[1].name = segmentFileName(99)
		if err := r.Ack(at[5]); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("an acknowledgement whose second removal failed = %v, want its failure", err)
		}
		if err := s.Append(context.Background(), evidencetest.LineOf(t, sample(6))); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("an append after a release that failed = %v, want the failure", err)
		}
		wantLog(t, "cut after the first removal", d.killed(), opts, "2 3 4 5", 0)
	})
	t.Run("after the second removal", func(t *testing.T) {
		d, _, r, at, opts := delivered(t)
		// The last segment is synced and closed before its own removal.
		cuts := 0
		d.beforeSync = func(string) {
			cuts++
			wantLog(t, "cut after the second removal", d.killed(), opts, "4 5", 0)
		}
		if err := r.Ack(at[5]); err != nil {
			t.Fatal(err)
		}
		if cuts != 1 {
			t.Errorf("the release synced %d segments, want the last one alone", cuts)
		}
	})
}

// The bytes the torn tails below hold: fewer than a record's header, and more.
const (
	tornSegment    = 5
	tornQuarantine = 9
)

// tornSpool is a closed spool's directory holding records 0 to 2, two to a
// segment when split, and a quarantine of record 0, with a torn tail behind
// each, or, when split, with nothing but a torn record in a third segment.
func tornSpool(t *testing.T, segmentBytes int64, split bool) string {
	t.Helper()
	dir := t.TempDir()
	s := openOrFail(t, "a new spool", Options{Dir: dir, MaxBytes: 1 << 20, SegmentBytes: segmentBytes})
	for i := range 3 {
		appendSample(t, s, i)
	}
	r, err := s.Reader(Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Next(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Quarantine(evidencetest.LinesOf(t, []*controlv1.Event{sample(0)})); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(r.Close(), s.Close()); err != nil {
		t.Fatal(err)
	}
	last := segmentFileName(1)
	if split {
		last = segmentFileName(4)
	}
	torn := frame(append(evidencetest.LineOf(t, sample(3)).Bytes(), '\n'))
	tear(t, filepath.Join(dir, last), torn[:tornSegment])
	tear(t, filepath.Join(dir, quarantineName), torn[:tornQuarantine])
	return dir
}

func tear(t *testing.T, path string, tail []byte) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600) //nolint:gosec // G304: a file under the test's temp dir
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(tail)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
}

// TestAnOpenCutWhileItCutsTheTornTails: an open cuts the last segment's torn
// tail, or removes a last segment holding no whole record, and then the
// quarantine's tail. Killed before either cut or after both, the next open
// finishes, counts what it still found torn, and keeps every whole record.
func TestAnOpenCutWhileItCutsTheTornTails(t *testing.T) {
	for name, tc := range map[string]struct {
		split bool
		// torn is what the opens after each cut still find torn: before the
		// segment's truncation when there is one, then before the quarantine's.
		torn []int64
	}{
		"a torn tail behind whole records": {false, []int64{tornSegment + tornQuarantine, tornQuarantine}},
		"a last segment of a torn record":  {true, []int64{tornQuarantine}},
	} {
		t.Run(name, func(t *testing.T) {
			opts := Options{MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
			if tc.split {
				opts.SegmentBytes = 2 * sampleSize(t)
			}
			d := newLossyDisk(t, tornSpool(t, opts.SegmentBytes, tc.split))
			cuts := 0
			d.beforeTruncate = func(file string) {
				if cuts++; cuts <= len(tc.torn) {
					wantTorn(t, "killed before cutting "+file, d.killed(), opts, tc.torn[cuts-1])
				}
			}
			s := openOrFail(t, "the torn spool", d.on(opts))
			if cuts != len(tc.torn) {
				t.Errorf("the open truncated %d files, want %d", cuts, len(tc.torn))
			}
			wantTorn(t, "killed after the cuts", d.killed(), opts, 0)
			// The cuts are not forced to disk, so a power loss can undo both.
			wantTorn(t, "power lost after the cuts", d.powerLost(), opts, tornSegment+tornQuarantine)
			if st, err := s.Stats(); err != nil || st.Truncated != tornSegment+tornQuarantine {
				t.Errorf("Stats of the open that cut = %+v, %v", st, err)
			}
		})
	}
}

// wantTorn requires the spool in dir to open with truncated bytes discarded,
// its three records and its one quarantined record whole.
func wantTorn(t *testing.T, what, dir string, opts Options, truncated int64) {
	t.Helper()
	opts.Dir = dir
	wantLog(t, what, dir, opts, "0 1 2", truncated)
	s := openOrFail(t, what, opts)
	if st, err := s.Stats(); err != nil || st.QuarantinedRecords != 1 || st.Truncated != 0 {
		t.Errorf("%s: Stats once cut = %+v, %v; want one quarantined record and nothing torn", what, st, err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestARemovalThePowerLossUndidRefusesTheOpen pins current behaviour: the
// spool does not sync the directory after it removes a segment, so a disk may
// bring one back beside later writes it kept. The next open then refuses the
// log as ErrCorrupt, where a synced removal would have let it open. Every
// record is still on disk, so nothing is lost silently.
func TestARemovalThePowerLossUndidRefusesTheOpen(t *testing.T) {
	t.Run("an empty segment an open removed", func(t *testing.T) {
		size := sampleSize(t)
		opts := Options{MaxBytes: 1 << 20, SegmentBytes: 3 * size}
		d := newLossyDisk(t, t.TempDir())
		s := openOrFail(t, "a new spool", d.on(opts))
		appendSample(t, s, 0)
		appendSample(t, s, 1)
		var cut string
		d.beforeDirSync = func() { cut = d.killed() }
		large := sample(2)
		large.RequestId = strings.Repeat("r", 64)
		if err := s.Append(context.Background(), evidencetest.LineOf(t, large)); err != nil {
			t.Fatal(err)
		}
		if cut == "" {
			t.Fatal("the larger record started no segment, so nothing was cut")
		}

		// The start after the kill removes the empty segment, and its first
		// record is small enough for the segment before.
		d = newLossyDisk(t, cut)
		s = openOrFail(t, "after the kill", d.on(opts))
		appendSample(t, s, 2)
		lost := d.powerLost()
		opts.Dir = lost
		wantCorrupt(t, opts)
		if err := os.Remove(filepath.Join(lost, segmentFileName(3))); err != nil {
			t.Fatal(err)
		}
		wantLog(t, "the empty segment removed by hand", lost, opts, "0 1 2", 0)
	})
	t.Run("an older segment of a release", func(t *testing.T) {
		d, _, r, at, opts := delivered(t)
		if err := r.Ack(at[3]); err != nil {
			t.Fatal(err)
		}
		lost := d.powerLost()
		for _, seq := range []uint64{1, 3} {
			if _, err := os.Lstat(filepath.Join(d.dir, segmentFileName(seq))); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the release left segment %d: %v", seq, err)
			}
		}
		// The disk kept the second removal and not the first.
		if err := os.Remove(filepath.Join(lost, segmentFileName(3))); err != nil {
			t.Fatal(err)
		}
		opts.Dir = lost
		wantCorrupt(t, opts)
		if err := os.Remove(filepath.Join(lost, segmentFileName(1))); err != nil {
			t.Fatal(err)
		}
		wantLog(t, "the older segment removed by hand", lost, opts, "4 5", 0)
	})
}

func wantCorrupt(t *testing.T, opts Options) {
	t.Helper()
	s, err := Open(opts)
	if err == nil {
		_ = s.Close()
	}
	if !errors.Is(err, ErrCorrupt) {
		t.Fatalf("Open = %v, want ErrCorrupt", err)
	}
}
