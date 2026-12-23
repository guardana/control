package policystate_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/policy"
	"github.com/guardana/control/internal/policystate"
)

// floorAt is where a floor of any kind stands. count is a stop list floor's
// length and a detector floor's batch sequence, and 0 for every other kind.
type floorAt struct {
	serial int64
	digest string
	count  int64
}

// crashKind is one kind of floor as the crash tests drive it: the names its
// files have and the calls that make, read and raise one floor.
type crashKind struct {
	name, marker, file string
	init               func(ctx context.Context, dir string) error
	read               func(ctx context.Context, dir string) (floorAt, error)
	raise              func(ctx context.Context, dir string, to floorAt) error
	// below refuses a serial under the floor's.
	below error
}

// storeKind is the floor of bundle id in a directory of kind.
func storeKind(t *testing.T, kind policystate.Kind, id, file string) crashKind {
	return crashKind{
		name: string(kind), marker: "floors.meta", file: file,
		init: func(ctx context.Context, dir string) error { return policystate.Init(ctx, dir, kind, id) },
		read: func(ctx context.Context, dir string) (at floorAt, err error) {
			s, err := policystate.OpenContext(ctx, dir, kind)
			if err != nil {
				return floorAt{}, err
			}
			defer func() { err = errors.Join(err, s.Close()) }()
			f, err := s.Floor(ctx, id)
			return floorAt{serial: f.Serial(), digest: f.Digest()}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) (err error) {
			s, err := policystate.OpenContext(ctx, dir, kind)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.Close()) }()
			_, err = s.Raise(ctx, statement(t, id, to.serial, to.digest, "11:00:00"), noon(t))
			return err
		},
		below: policy.ErrBelowFloor,
	}
}

func authorityKind(id, file string) crashKind {
	return crashKind{
		name: "authority", marker: authorityMarker, file: file,
		init: func(ctx context.Context, dir string) error { return policystate.InitAuthority(ctx, dir, id) },
		read: func(_ context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadAuthority(dir, id)
			return floorAt{serial: f.Serial, digest: f.Digest}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaiseAuthority(ctx, dir, id, to.serial, to.digest)
			return err
		},
		below: policystate.ErrAuthorityBelowFloor,
	}
}

func routeKind(id, file string) crashKind {
	return crashKind{
		name: "route", marker: routeMarker, file: file,
		init: func(ctx context.Context, dir string) error { return policystate.InitRoute(ctx, dir, id) },
		read: func(_ context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadRoute(dir, id)
			return floorAt{serial: f.Serial, digest: f.Digest}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaiseRoute(ctx, dir, id, to.serial, to.digest)
			return err
		},
		below: policystate.ErrRouteBelowFloor,
	}
}

func pauseKind() crashKind {
	return crashKind{
		name: "pause", marker: "pause.meta", file: "pause.floor.json",
		init: func(ctx context.Context, dir string) error { return policystate.InitPause(ctx, dir, "t1", "A") },
		read: func(_ context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadPause(dir, "t1", "A")
			return floorAt{serial: f.Serial, digest: f.Digest}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaisePause(ctx, dir, "t1", "A", to.serial, to.digest)
			return err
		},
		below: policystate.ErrPauseBelowFloor,
	}
}

// stopsKind raises through a hold that takes every longer part, as the
// gateway does once it saw the list begin with the floor's part.
func stopsKind() crashKind {
	return crashKind{
		name: "stops", marker: "stops.meta", file: "stops.floor.json",
		init: func(ctx context.Context, dir string) error { return policystate.InitStops(ctx, dir, "t1", "A") },
		read: func(_ context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadStops(dir, "t1", "A")
			return floorAt{serial: f.Serial, digest: f.Digest, count: f.Length}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaiseStopsHeld(ctx, dir, stopsAt(to.serial, to.digest, to.count, d7),
				func(policystate.StopsFloor) error { return nil })
			return err
		},
		below: policystate.ErrStopsBelowFloor,
	}
}

func detectorKind() crashKind {
	return crashKind{
		name: "detector", marker: "detector.meta", file: "detector.floor.json",
		init: func(ctx context.Context, dir string) error { return policystate.InitDetector(ctx, dir, scopeAcme) },
		read: func(ctx context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadDetector(ctx, dir, scopeAcme)
			return floorAt{serial: f.Serial, digest: f.Digest, count: f.Sequence}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaiseDetector(ctx, dir, detectorAt(to.serial, to.digest, to.count))
			return err
		},
		below: policystate.ErrDetectorBelowFloor,
	}
}

func checkpointKind() crashKind {
	return crashKind{
		name: "checkpoint", marker: "checkpoint.meta", file: "checkpoint.floor.json",
		init: func(ctx context.Context, dir string) error { return policystate.InitCheckpoint(ctx, dir, scopeP1) },
		read: func(_ context.Context, dir string) (floorAt, error) {
			f, err := policystate.ReadCheckpoint(dir, scopeP1)
			return floorAt{serial: f.Serial, digest: f.Digest}, err
		},
		raise: func(ctx context.Context, dir string, to floorAt) error {
			_, err := policystate.RaiseCheckpoint(ctx, dir, scopeP1, to.serial, to.digest)
			return err
		},
		below: policystate.ErrCheckpointBelowFloor,
	}
}

func crashKinds(t *testing.T) []crashKind {
	return []crashKind{
		storeKind(t, policystate.KindPlane, idA, fileA),
		storeKind(t, policystate.KindSigner, idA, fileA),
		authorityKind(rosterA, authorityFileA),
		routeKind(routeA, routeFileA),
		pauseKind(), stopsKind(), detectorKind(), checkpointKind(),
	}
}

// writeAs is the shape of both calls that write a floor directory's files.
type writeAs = func(root *os.Root, name string, body []byte, perm fs.FileMode) error

// diesBefore is a write that dies with half its temporary file written: name
// is as it was.
func diesBefore(root *os.Root, _ string, body []byte, _ fs.FileMode) error {
	return errors.Join(root.WriteFile(leftover, body[:len(body)/2], 0o600), errCrash)
}

// diesAfter is write, dying once it gave name its content.
func diesAfter(write writeAs) writeAs {
	return func(root *os.Root, name string, body []byte, perm fs.FileMode) error {
		return errors.Join(write(root, name, body, perm), errCrash)
	}
}

// cutAt is write until it is asked for the file name, which dies as dies does.
func cutAt(name string, write, dies writeAs) writeAs {
	return func(root *os.Root, asked string, body []byte, perm fs.FileMode) error {
		if asked == name {
			return dies(root, asked, body, perm)
		}
		return write(root, asked, body, perm)
	}
}

// expectFloor expects the kind's floor in dir to stand at want.
func (k crashKind) expectFloor(t *testing.T, what, dir string, want floorAt) {
	t.Helper()
	if got, err := k.read(t.Context(), dir); err != nil || got != want {
		t.Errorf("%s: the floor reads %+v, %v; want %+v", what, got, err, want)
	}
}

// expectRaise expects a raise of the kind's floor in dir to to to answer want.
func (k crashKind) expectRaise(t *testing.T, what, dir string, to floorAt, want error) {
	t.Helper()
	if err := k.raise(t.Context(), dir, to); !errors.Is(err, want) {
		t.Errorf("%s: a raise to %+v = %v, want %v", what, to, err, want)
	}
}

// crashStep is one raise a crash cuts. passed is what a raise back to from
// answers once the floor holds to, and again what a raise to to answers then.
type crashStep struct {
	name     string
	kind     crashKind
	from, to floorAt
	passed   error
	again    error
}

func crashSteps(t *testing.T) []crashStep {
	var steps []crashStep
	for _, k := range crashKinds(t) {
		s := crashStep{name: k.name + ", the next serial", kind: k, from: floorAt{serial: 5, digest: d5}, to: floorAt{serial: 6, digest: d6}, passed: k.below}
		switch k.name {
		case "stops":
			s.from.count, s.to.count = 40, 7
		case "detector":
			s.from.count, s.to.count, s.again = 7, 8, policystate.ErrDetectorBelowFloor
		}
		steps = append(steps, s)
	}
	return append(steps,
		crashStep{
			name: "stops, a longer part at the serial", kind: stopsKind(),
			from: floorAt{serial: 5, digest: d5, count: 40}, to: floorAt{serial: 5, digest: d5, count: 41},
			passed: policystate.ErrStopsRewritten,
		},
		crashStep{
			name: "detector, the next batch at the serial", kind: detectorKind(),
			from: floorAt{serial: 5, digest: d5, count: 7}, to: floorAt{serial: 5, digest: d5, count: 8},
			passed: policystate.ErrDetectorBelowFloor, again: policystate.ErrDetectorBelowFloor,
		},
	)
}

// raisedDir is a directory of the step's kind whose floor stands at from.
func (s crashStep) raisedDir(t *testing.T) string {
	t.Helper()
	dir := newDir(t)
	if err := s.kind.init(t.Context(), dir); err != nil {
		t.Fatalf("init: %v", err)
	}
	if err := s.kind.raise(t.Context(), dir, s.from); err != nil {
		t.Fatalf("a raise to %+v: %v", s.from, err)
	}
	s.kind.expectFloor(t, "before the crash", dir, s.from)
	return dir
}

// cutRaise raises the floor in dir to the step's to through a write of its
// file that dies as dies does.
func (s crashStep) cutRaise(t *testing.T, dir string, dies writeAs) {
	t.Helper()
	restore := policystate.SetReplace(cutAt(s.kind.file, files.ReplaceIn, dies))
	err := s.kind.raise(t.Context(), dir, s.to)
	restore()
	if !errors.Is(err, errCrash) {
		t.Fatalf("a raise through a write of %s that died: %v, want the write's error", s.kind.file, err)
	}
}

// TestACrashBeforeARaisesRenameLeavesTheOldFloor: the floor reads as it was,
// byte for byte, still refuses what it refused, and takes the raise again
// beside the torn temporary file.
func TestACrashBeforeARaisesRenameLeavesTheOldFloor(t *testing.T) {
	for _, s := range crashSteps(t) {
		t.Run(s.name, func(t *testing.T) {
			dir := s.raisedDir(t)
			before := readFile(t, filepath.Join(dir, s.kind.file))
			s.cutRaise(t, dir, diesBefore)
			s.kind.expectFloor(t, "after the crash", dir, s.from)
			s.kind.expectRaise(t, "after the crash", dir, floorAt{serial: 4, digest: d3, count: s.to.count}, s.kind.below)
			if after := readFile(t, filepath.Join(dir, s.kind.file)); after != before {
				t.Errorf("the floor file became %q, want %q", after, before)
			}
			s.kind.expectRaise(t, "the raise tried again", dir, s.to, nil)
			s.kind.expectFloor(t, "after the raise tried again", dir, s.to)
		})
	}
}

// TestACrashAfterARaisesRenameLeavesTheNewFloor: the raise answered an
// error, and what the floor held before it is refused from then on.
func TestACrashAfterARaisesRenameLeavesTheNewFloor(t *testing.T) {
	for _, s := range crashSteps(t) {
		t.Run(s.name, func(t *testing.T) {
			dir := s.raisedDir(t)
			s.cutRaise(t, dir, diesAfter(files.ReplaceIn))
			s.kind.expectFloor(t, "after the crash", dir, s.to)
			s.kind.expectRaise(t, "after the crash", dir, s.from, s.passed)
			s.kind.expectRaise(t, "the raise tried again", dir, s.to, s.again)
			s.kind.expectFloor(t, "after the raise tried again", dir, s.to)
		})
	}
}
