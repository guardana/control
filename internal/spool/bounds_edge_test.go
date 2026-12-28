package spool

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
)

// longestRecordLine is the longest line a record holds, line end included,
// spelled out so a change of the bound shows here.
const longestRecordLine = 786_433

// lineOfLength is ev's line padded in its run id to exactly n bytes, without
// a line end.
func lineOfLength(t *testing.T, ev *controlv1.Event, n int) evidence.Line {
	t.Helper()
	ev.RunId = "r"
	ev.RunId = strings.Repeat("r", 1+n-len(evidencetest.LineOf(t, ev).Bytes()))
	line := evidencetest.LineOf(t, ev)
	if got := len(line.Bytes()); got != n {
		t.Fatalf("the padded line is %d bytes, want %d", got, n)
	}
	return line
}

// recordOf lays a line out as the format states it, apart from the code that
// writes one.
func recordOf(line []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(line))) //nolint:gosec // G115: the tests' lines are under a megabyte
	out = binary.BigEndian.AppendUint32(out, crc32.Checksum(line, crc32.MakeTable(crc32.Castagnoli)))
	return append(out, line...)
}

// smallRecord is sample 0 as a record.
func smallRecord(t *testing.T) []byte {
	t.Helper()
	return recordOf(append(evidencetest.LineOf(t, sample(0)).Bytes(), '\n'))
}

// openOver opens a spool whose one segment holds parts, one after another.
func openOver(t *testing.T, parts ...[]byte) (*Spool, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(firstSegmentPath(dir), bytes.Join(parts, nil), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(Options{Dir: dir, MaxBytes: 1 << 24, SegmentBytes: 1 << 24})
	if err == nil {
		t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

// wantKept requires s to hold kept bytes and to have cut the rest.
func wantKept(t *testing.T, s *Spool, kept, cut int) {
	t.Helper()
	st, err := s.Stats()
	if err != nil {
		t.Fatal(err)
	}
	if st.Bytes != int64(kept) || st.Truncated != int64(cut) {
		t.Errorf("the log holds %d bytes and cut %d, want %d and %d", st.Bytes, st.Truncated, kept, cut)
	}
}

// TestTheLongestLineIsARecordAndOneByteMoreIsNot: the scan at Open, the read
// of one record and the search behind a torn one take the same longest line.
// The longer record's checksum is right, so its length alone refuses it.
func TestTheLongestLineIsARecordAndOneByteMoreIsNot(t *testing.T) {
	small := smallRecord(t)
	longest := lineOfLength(t, sample(1), longestRecordLine-1).Bytes()
	fits := recordOf(append(bytes.Clone(longest), '\n'))
	over := recordOf(append(bytes.Clone(longest), ' ', '\n'))

	t.Run("the longest line is read back", func(t *testing.T) {
		s, err := openOver(t, small, fits)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		wantKept(t, s, len(small)+len(fits), 0)
		if got := replayed(t, s, recordsOn(s)); got != "0 1" {
			t.Errorf("the log sends %q, want both records", got)
		}
	})
	t.Run("one byte more ends the log", func(t *testing.T) {
		s, err := openOver(t, small, over)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		wantKept(t, s, len(small), len(over))
	})
	t.Run("one record read", func(t *testing.T) {
		line, next, err := readRecord(bytes.NewReader(fits), 0, int64(len(fits)))
		if err != nil || len(line) != longestRecordLine || next != int64(len(fits)) {
			t.Errorf("the longest line reads as %d bytes to %d, %v", len(line), next, err)
		}
		if line, _, err := readRecord(bytes.NewReader(over), 0, int64(len(over))); line != nil || !errors.Is(err, ErrCorrupt) {
			t.Errorf("one byte more reads as %d bytes, %v; want ErrCorrupt", len(line), err)
		}
	})
	t.Run("behind a torn byte", func(t *testing.T) {
		if _, err := openOver(t, small, []byte{0xff}, fits); !errors.Is(err, ErrCorrupt) {
			t.Errorf("Open with the longest record behind a torn byte = %v, want ErrCorrupt", err)
		}
		s, err := openOver(t, small, []byte{0xff}, over)
		if err != nil {
			t.Fatalf("Open with a longer one behind it = %v, want the tail cut", err)
		}
		wantKept(t, s, len(small), 1+len(over))
	})
}

// TestASegmentRollsOneByteShortOfTwoRecords: a segment of exactly two records
// takes both, whether the second goes to the open segment or to the one a
// start found; a byte less puts the second in a segment of its own. An append
// to the open segment opens no file: closing it early leaves the same bytes on
// disk, so the opens are what shows it.
func TestASegmentRollsOneByteShortOfTwoRecords(t *testing.T) {
	two := int64(2 * len(smallRecord(t)))
	for name, tc := range map[string]struct {
		segmentBytes int64
		reopen       bool
		segments     int
		opens        int64
	}{
		"exactly two records":                   {two, false, 1, 0},
		"one byte less":                         {two - 1, false, 2, 1},
		"exactly two records, opened between":   {two, true, 1, 1},
		"one byte less, opened between the two": {two - 1, true, 2, 1},
	} {
		t.Run(name, func(t *testing.T) {
			var opens int64
			opts := Options{Dir: t.TempDir(), MaxBytes: 1 << 20, SegmentBytes: tc.segmentBytes}
			opts.openFile = func(root *os.Root, name string, flag int) (segmentFile, error) {
				opens++
				return openOSFile(root, name, flag)
			}
			s := openOrFail(t, "a new spool", opts)
			appendSample(t, s, 0)
			if tc.reopen {
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
				s = openOrFail(t, "the second start", opts)
			}
			opens = 0
			appendSample(t, s, 1)
			wantKept(t, s, int(two), 0)
			if st, err := s.Stats(); err != nil || st.Segments != tc.segments {
				t.Errorf("two records of %d bytes under SegmentBytes %d are in %d segments, %v; want %d", two/2, tc.segmentBytes, st.Segments, err, tc.segments)
			}
			if opens != tc.opens {
				t.Errorf("the second append opened %d files, want %d", opens, tc.opens)
			}
		})
	}
}

// appendKind appends a record of kind for the request n.
func appendKind(t *testing.T, s *Spool, kind controlv1.EventKind, n int) error {
	t.Helper()
	ev := sample(n)
	ev.Kind, ev.RequestId = kind, "req-"+strconv.Itoa(n)
	return s.Append(context.Background(), evidencetest.LineOf(t, ev))
}

// TestTheDefaultCeilingIs1024OpenTrails: with MaxOpenTrails left out, 1024
// trails open and the next is refused, by the ceiling and not by the budget,
// which still takes a record that opens none.
func TestTheDefaultCeilingIs1024OpenTrails(t *testing.T) {
	const started = controlv1.EventKind_EVENT_KIND_ACTION_STARTED
	s := openOrFail(t, "a new spool", Options{
		Dir: t.TempDir(), MaxBytes: 1 << 24, SegmentBytes: 1 << 24, ClosingReserve: 1,
		Fsync: FsyncInterval, Interval: time.Hour,
	})
	for n := 1; n <= 1024; n++ {
		if err := appendKind(t, s, started, n); err != nil {
			t.Fatalf("opening trail %d of 1024 = %v", n, err)
		}
	}
	if err := appendKind(t, s, started, 1025); !errors.Is(err, ErrFull) {
		t.Errorf("opening trail 1025 = %v, want ErrFull", err)
	}
	if err := appendKind(t, s, controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED, 1026); err != nil {
		t.Errorf("a record that opens no trail = %v, want it taken", err)
	}
}

// TestTheDefaultReserveIs64KiB: with ClosingReserve left out, a trail opens
// only where 65536 bytes are left beside its opening record, and on that full
// budget a closing record of 65536 bytes is taken and one of 65537 refused.
func TestTheDefaultReserveIs64KiB(t *testing.T) {
	const reserve = 65_536
	opening := sample(1)
	opening.Kind = controlv1.EventKind_EVENT_KIND_ACTION_STARTED
	openingLine := evidencetest.LineOf(t, opening)
	budget := int64(8+len(openingLine.Bytes())+1) + reserve

	spoolOf := func(t *testing.T, maxBytes int64) *Spool {
		t.Helper()
		return openOrFail(t, "a new spool", Options{Dir: t.TempDir(), MaxBytes: maxBytes, SegmentBytes: maxBytes})
	}
	t.Run("one byte short of the reserve", func(t *testing.T) {
		if err := spoolOf(t, budget-1).Append(context.Background(), openingLine); !errors.Is(err, ErrFull) {
			t.Errorf("ACTION_STARTED with 65535 bytes left beside it = %v, want ErrFull", err)
		}
	})
	for name, tc := range map[string]struct {
		record int
		want   error
	}{
		"a closing record of the reserve": {reserve, nil},
		"a closing record one byte over":  {reserve + 1, ErrFull},
	} {
		t.Run(name, func(t *testing.T) {
			s := spoolOf(t, budget)
			if err := s.Append(context.Background(), openingLine); err != nil {
				t.Fatalf("ACTION_STARTED with 65536 bytes left beside it = %v", err)
			}
			closing := sample(2)
			closing.Kind = controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED
			err := s.Append(context.Background(), lineOfLength(t, closing, tc.record-8-1))
			if !errors.Is(err, tc.want) {
				t.Errorf("ACTION_COMPLETED of %d bytes = %v, want %v", tc.record, err, tc.want)
			}
		})
	}
}

// TestANegativeMaxOpenTrailsIsRefused: a negative ceiling is no spelling of
// the default, which zero alone is, for Open and Inspect alike.
func TestANegativeMaxOpenTrailsIsRefused(t *testing.T) {
	opts := Options{Dir: t.TempDir(), MaxBytes: 1 << 20, SegmentBytes: 1 << 16}
	if err := openOrFail(t, "a ceiling of zero", opts).Close(); err != nil {
		t.Fatal(err)
	}
	opts.MaxOpenTrails = -1
	const says = "spool: invalid options: MaxOpenTrails -1 is negative"
	s, err := Open(opts)
	if s != nil || !errors.Is(err, ErrInvalidOptions) || err.Error() != says {
		t.Errorf("Open = %v, %v; want ErrInvalidOptions, saying %q", s, err, says)
	}
	if _, err := Inspect(opts); !errors.Is(err, ErrInvalidOptions) || err.Error() != says {
		t.Errorf("Inspect = %v; want ErrInvalidOptions, saying %q", err, says)
	}
}

// costlyTail is a tail that holds no record and in which exactly eleven
// offsets read as a length a record can have. The lengths add up to work, the
// bytes a search of the whole tail checksums. Every other byte is 0xff, which
// makes any length that takes one in too long.
func costlyTail(t *testing.T, work int) []byte {
	t.Helper()
	const headers, apart, each = 11, 16, 762_600
	last := work - (headers-1)*each
	tail := bytes.Repeat([]byte{0xff}, (headers+1)*apart+last)
	for i := 1; i <= headers; i++ {
		length := each
		if i == headers {
			length = last
		}
		binary.BigEndian.PutUint32(tail[i*apart:], uint32(length))
	}
	return tail
}

// TestATailIsSearchedForExactly8MiB: a tail whose search checksums 8 MiB is
// searched to its end and cut as torn; one byte more is an unknown, and the
// start is refused.
func TestATailIsSearchedForExactly8MiB(t *testing.T) {
	const most = 8_388_608
	small := smallRecord(t)
	tail := costlyTail(t, most)
	s, err := openOver(t, small, tail)
	if err != nil {
		t.Fatalf("Open over a tail that costs %d bytes = %v, want the tail cut", most, err)
	}
	wantKept(t, s, len(small), len(tail))

	if _, err := openOver(t, small, costlyTail(t, most+1)); !errors.Is(err, ErrCorrupt) || !errors.Is(err, errTailCost) {
		t.Errorf("Open over a tail that costs %d bytes = %v, want ErrCorrupt for its cost", most+1, err)
	}
}
