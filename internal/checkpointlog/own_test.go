package checkpointlog

import (
	"errors"
	"testing"
)

// TestAPlaneLogRefusesAForkOfItsOwn: a plane's own log refuses a checkpoint
// of a sequence it holds with another envelope and writes nothing; a
// collector's log keeps the same line as a fork.
func TestAPlaneLogRefusesAForkOfItsOwn(t *testing.T) {
	lines := chain(t, planeA, 2)
	own := openAt(t, spoolDir(t), planeA)
	defer func() { _ = own.Close() }()
	appendAll(t, own, lines)
	if got, err := own.Keep(t.Context(), forkOf(t, planeA)); !errors.Is(err, ErrOwnFork) {
		t.Errorf("a fork in the plane's own log: Keep = %v, %v; want ErrOwnFork", got, err)
	}
	if wrote, err := own.Append(t.Context(), forkOf(t, planeA)); wrote || !errors.Is(err, ErrOwnFork) {
		t.Errorf("a fork in the plane's own log: Append = %v, %v; want ErrOwnFork", wrote, err)
	}
	if got := own.Manifest().Live.Lines; got != 2 {
		t.Errorf("the plane's log holds %d lines after a refused fork, want 2", got)
	}
	collector := openAt(t, spoolDir(t), collectorOf(planeA))
	defer func() { _ = collector.Close() }()
	appendAll(t, collector, lines)
	if got, err := collector.Keep(t.Context(), forkOf(t, planeA)); err != nil || got != KeptFork {
		t.Errorf("a fork in a collector's log: Keep = %v, %v; want a fork", got, err)
	}
}

// TestHighestIsTheHighestSequenceHeld: a log whose last line is not its
// highest sequence names the highest, when written and after an open.
func TestHighestIsTheHighestSequenceHeld(t *testing.T) {
	dir := spoolDir(t)
	lines := chain(t, planeA, 3)
	l := openAt(t, dir, planeA)
	if _, ok := l.Highest(); ok {
		t.Fatal("a new log names a highest checkpoint")
	}
	appendAll(t, l, [][]byte{lines[0], lines[2], lines[1]})
	want, err := Parse(lines[2])
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := l.Highest(); !ok || got != want {
		t.Errorf("Highest = %+v, %v; want sequence 3 %+v", got, ok, want)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	again := openAt(t, dir, planeA)
	defer func() { _ = again.Close() }()
	if got, ok := again.Highest(); !ok || got != want {
		t.Errorf("Highest after an open = %+v, %v; want sequence 3 %+v", got, ok, want)
	}
}
