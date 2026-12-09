package reviewlog

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/reviewlog/review"
	"github.com/guardana/control/internal/segmentlog"
)

// movedTries is how many times a read starts over when a writer sealed or
// pruned the segment it was opening.
const movedTries = 3

// Committed is what a read of a reviews log found.
type Committed struct {
	Tenant, Project, LogID string
	// Lines are the reviews of the segments not pruned, in log order.
	Lines []review.Line
	// Pruned is how many segments are gone, pruned or their tombstones
	// dropped, so Lines may not be every review the log took.
	Pruned int
	// Tail is the bytes after the live segment's last line end: an append
	// in flight, or what a crash left, which the next writer cuts.
	Tail int64
}

// Read reads the reviews log in dir as it is now, writing nothing and taking
// no lock. Every line of the segments not pruned is read as Open reads it,
// and the read is refused as ErrDamaged as Open refuses it, except that a
// target's first review may make any revision once a segment was pruned. A
// directory holding another kind of log is recordlog.ErrLogKind.
func Read(dir string) (Committed, error) {
	var err error
	for range movedTries {
		var c Committed
		c, err = read(dir)
		if !errors.Is(err, recordlog.ErrMoved) {
			return c, err
		}
	}
	return Committed{}, err
}

func read(dir string) (Committed, error) {
	r, err := segmentlog.Inspect(recordConfig(dir))
	if err != nil {
		return Committed{}, err
	}
	m := r.Manifest()
	_, pruned := m.Counts()
	c := Committed{Tenant: m.Tenant, Project: m.Project, LogID: m.LogID, Pruned: pruned + m.Dropped, Tail: m.Tail}
	v := &visitor{heads: map[string]int64{}, first: map[string]int64{}, tenant: m.Tenant, project: m.Project}
	for _, s := range append(m.Segments, m.Live) {
		if s.State == recordlog.StatePruned || s.Lines == 0 {
			continue
		}
		if err := c.readSegment(r, s, v); err != nil {
			return Committed{}, fmt.Errorf("segment %s: %w", strconv.Itoa(s.Seq), err)
		}
	}
	if err := v.firstHold(c.Pruned > 0); err != nil {
		return Committed{}, err
	}
	return c, nil
}

// readSegment appends the whole lines of s, each judged by v.
func (c *Committed) readSegment(r recordlog.Reader, s recordlog.Segment, v *visitor) error {
	content, err := r.Open(s)
	if err != nil {
		return err
	}
	defer func() { _ = content.Close() }()
	in := bufio.NewReaderSize(io.NewSectionReader(content, 0, content.Size()), review.MaxLineBytes+1)
	for range s.Lines {
		raw, err := in.ReadSlice('\n')
		if err != nil {
			return fmt.Errorf("%w: the segment holds fewer whole lines than its manifest names: %w", ErrDamaged, err)
		}
		l, err := v.judge(raw)
		if err != nil {
			return err
		}
		c.Lines = append(c.Lines, l)
	}
	return nil
}
