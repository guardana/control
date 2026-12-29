package spool

import (
	"errors"
	"fmt"
	"testing"
)

// earlierUnsynced is the disk of a closed spool of segments segments, one
// record in each, whose segment number unsynced was never forced to disk: a
// process reads it whole, and a power loss leaves half its record.
func earlierUnsynced(t *testing.T, segments, unsynced int) (*lossyDisk, Options, string) {
	t.Helper()
	opts := Options{MaxBytes: 1 << 20, SegmentBytes: sampleSize(t)}
	d := newLossyDisk(t, t.TempDir())
	s := openOrFail(t, "a new spool", d.on(opts))
	for i := range segments {
		appendSample(t, s, i)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	name := segmentFileName(uint64(unsynced)) //nolint:gosec // G115: a small positive number
	whole, ok := d.synced[name]
	if !ok || len(d.names) != segments {
		t.Fatalf("the fixture holds %v, want %d segments, %s among them", d.names, segments, name)
	}
	d.synced[name] = whole[:len(whole)/2]
	lost := opts
	lost.Dir = d.powerLost()
	if again, err := Open(lost); !errors.Is(err, ErrCorrupt) {
		if err == nil {
			_ = again.Close()
		}
		t.Fatalf("Open after a power loss before any start = %v, want ErrCorrupt: the fixture leaves nothing for a start to save", err)
	}
	return d, opts, name
}

// TestAnEarlierSegmentLeftUnsyncedIsForcedAtOpen: a segment before the last
// that a start reads whole and that no sync covered is on disk once the start
// returned, so a power loss right after it, with nothing appended, costs no
// record the start counted.
func TestAnEarlierSegmentLeftUnsyncedIsForcedAtOpen(t *testing.T) {
	for _, tc := range []struct {
		segments, unsynced int
		want               string
	}{
		{2, 1, "0 1"},
		{3, 1, "0 1 2"},
		{3, 2, "0 1 2"},
	} {
		t.Run(fmt.Sprintf("segment %d of %d", tc.unsynced, tc.segments), func(t *testing.T) {
			d, opts, _ := earlierUnsynced(t, tc.segments, tc.unsynced)
			s := openOrFail(t, "the start over the unsynced segment", d.on(opts))
			lost := d.powerLost()
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			wantLog(t, "power lost after the start", lost, opts, tc.want, 0)
		})
	}
}

// TestAStartThatCannotForceAnEarlierSegmentIsRefused: when the sync of a
// segment before the last fails, the start is refused with that failure, and
// the next one, whose sync works, keeps every record over a power loss.
func TestAStartThatCannotForceAnEarlierSegmentIsRefused(t *testing.T) {
	d, opts, name := earlierUnsynced(t, 3, 1)
	d.failSync = name
	if s, err := Open(d.on(opts)); !errors.Is(err, errDiskGone) {
		if err == nil {
			_ = s.Close()
		}
		t.Fatalf("Open with the sync of %s failing = %v, want the failure", name, err)
	}
	if d.failSync != "" {
		t.Fatalf("the start never synced %s", name)
	}
	s := openOrFail(t, "the next start", d.on(opts))
	lost := d.powerLost()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	wantLog(t, "power lost after the next start", lost, opts, "0 1 2", 0)
}
