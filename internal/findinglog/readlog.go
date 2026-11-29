package findinglog

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	findingv1alpha1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1alpha1"
	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// moveRetries bounds how often a read of a log starts again when a seal or a
// prune moved a segment it was opening.
const moveRetries = 3

// Committed is what a read of a findings log found.
type Committed struct {
	// Records are those of every write a report closes, in log order, after
	// the header a single-file log may start with.
	Records []*findingv1alpha1.Record
	// Lines are the lines the log holds for Records, one each, newline
	// included.
	Lines [][]byte
	// Tail is what the log held past its last committed write.
	Tail Tail
	// LogID names a log of segments; a single-file log has none.
	LogID string
	// Pruned is how many segments of a log of segments are gone, pruned or
	// their tombstones dropped, so Records are not the whole log; a
	// single-file log has none.
	Pruned int
}

func (c *Committed) keep(write []*findingv1alpha1.Record, lines [][]byte) {
	c.Records = append(c.Records, write...)
	c.Lines = append(c.Lines, lines...)
}

// ReadDir reads the findings log in dir, of either form: the single-file
// log as ReadFileTail reads it, or a log of segments as ReadLog does. A
// directory holding both is ErrDamaged, and one holding neither is ErrNoLog,
// which matches fs.ErrNotExist too.
func ReadDir(dir string) (Committed, error) {
	single, err := present(filepath.Join(dir, FileName))
	if err != nil {
		return Committed{}, err
	}
	segments, err := present(filepath.Join(dir, segmentlog.ManifestName))
	switch {
	case err != nil:
		return Committed{}, err
	case single && segments:
		return Committed{}, fmt.Errorf("%w: %s holds the single-file log and a log of segments", ErrDamaged, strconv.Quote(dir))
	case single:
		return readFileTail(filepath.Join(dir, FileName))
	case segments:
		return ReadLog(dir)
	}
	return Committed{}, fmt.Errorf("%w: %s: %w", ErrNoLog, strconv.Quote(dir), fs.ErrNotExist)
}

func present(path string) (bool, error) {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	}
	return false, err
}

// ReadLog returns, in order, the records of the log of segments in dir that
// a report closes, from every segment not pruned, with their lines, as the
// log stood when read. It takes no lock and writes nothing. A line no writer
// of this package leaves, a header, a record of another tenant or project
// than the log is bound to, and a sealed segment not closed by a report are
// ErrDamaged. What follows the last report of the live segment is a write
// still open, left out and counted in Tail; the segments gone are counted as
// Pruned.
func ReadLog(dir string) (Committed, error) {
	for range moveRetries {
		c, err := readLog(dir)
		if errors.Is(err, recordlog.ErrMoved) {
			continue
		}
		return c, err
	}
	return Committed{}, fmt.Errorf("%w: %d times running", recordlog.ErrMoved, moveRetries)
}

func readLog(dir string) (Committed, error) {
	v, err := segmentlog.Inspect(recordConfig(dir))
	if err != nil {
		return Committed{}, err
	}
	m := v.Manifest()
	r, total, done, err := openSegments(v, m)
	if err != nil {
		return Committed{}, err
	}
	defer done()
	var c Committed
	_, committed, err := scanLog(r, false, c.keep)
	if err != nil {
		return Committed{}, err
	}
	bound := binding{tenant: m.Tenant, project: m.Project}
	for i, rec := range c.Records {
		if bound.refuses(rec) {
			return Committed{}, fmt.Errorf("%w: %w: record %d", ErrDamaged, ErrBinding, i+1)
		}
	}
	if committed < total-m.Live.Bytes {
		return Committed{}, fmt.Errorf("%w: a sealed segment ends in a write no report closes", ErrDamaged)
	}
	_, pruned := m.Counts()
	c.LogID, c.Pruned = m.LogID, m.Dropped+pruned
	if tail := total - committed + m.Tail; tail > 0 {
		held, err := v.Holding().Held()
		if err != nil {
			return Committed{}, err
		}
		c.Tail = Tail{Bytes: tail, Held: held}
	}
	return c, nil
}

// openSegments opens every segment of v that is not pruned and returns their
// whole lines as one reader, in order, each to the length it had when
// opened, with their length and what closes them.
func openSegments(v recordlog.Reader, m recordlog.Manifest) (io.Reader, int64, func(), error) {
	var readers []io.Reader
	var opened []recordlog.Content
	var total int64
	done := func() {
		for _, c := range opened {
			_ = c.Close()
		}
	}
	for _, s := range append(m.Segments, m.Live) {
		if s.State == recordlog.StatePruned {
			continue
		}
		c, err := v.Open(s)
		if err != nil {
			done()
			return nil, 0, nil, err
		}
		opened = append(opened, c)
		if s.Bytes > c.Size() {
			done()
			return nil, 0, nil, fmt.Errorf("%w: segment %d is shorter than the log names it", ErrDamaged, s.Seq)
		}
		readers = append(readers, io.NewSectionReader(c, 0, s.Bytes))
		total += s.Bytes
	}
	return io.MultiReader(readers...), total, done, nil
}
