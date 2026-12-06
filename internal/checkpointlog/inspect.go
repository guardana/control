package checkpointlog

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// Inspect reads the checkpoint log beside the spool or trail in dir as Open
// would open it bound to b, writing nothing, making nothing and taking no
// lock: the manifest bound to b's tenant and project, every line of every
// segment not pruned an envelope Parse reads of b, the live segment's file
// and what follows its last line end as Open judges them, and the prune
// record. It returns the highest checkpoint the log holds. A log with no
// directory, or a directory with no manifest and no segment, holds none,
// as Open makes it.
func Inspect(dir string, b Binding) (Entry, bool, error) {
	if b.Tenant == "" || b.Project == "" {
		return Entry{}, false, fmt.Errorf("%w: a checkpoint log is bound to a tenant and a project", ErrBinding)
	}
	var err error
	for range movedTries {
		var e Entry
		var ok bool
		e, ok, err = inspect(DirOf(dir), b)
		if !errors.Is(err, recordlog.ErrMoved) {
			return e, ok, err
		}
	}
	return Entry{}, false, err
}

func inspect(logDir string, b Binding) (Entry, bool, error) {
	if unmade, err := notMade(logDir); unmade || err != nil {
		return Entry{}, false, err
	}
	cfg := recordConfig(logDir)
	cfg.Tenant, cfg.Project = b.Tenant, b.Project
	r, err := segmentlog.Inspect(cfg)
	if err != nil {
		return Entry{}, false, err
	}
	if _, err := readPruned(logDir); err != nil {
		return Entry{}, false, err
	}
	if err := judgeLive(logDir); err != nil {
		return Entry{}, false, err
	}
	return highestOf(r, b)
}

// highestOf reads every line of every segment of r not pruned as Parse reads
// it, refuses one of another binding than b, and returns the highest.
func highestOf(r recordlog.Reader, b Binding) (Entry, bool, error) {
	var highest Entry
	var found bool
	m := r.Manifest()
	for _, s := range append(m.Segments, m.Live) {
		if s.State == recordlog.StatePruned || s.Lines == 0 {
			continue
		}
		err := eachLine(r, s, func(e Entry) error {
			if b.refuses(e) {
				return ErrBinding
			}
			if !found || e.Sequence > highest.Sequence {
				highest, found = e, true
			}
			return nil
		})
		if err != nil {
			return Entry{}, false, fmt.Errorf("segment %d: %w", s.Seq, err)
		}
	}
	return highest, found, nil
}

// notMade reports a log Open would make: no directory, or one holding no
// manifest and no segment.
func notMade(logDir string) (bool, error) {
	if _, err := os.Lstat(logDir); errors.Is(err, fs.ErrNotExist) {
		return true, nil
	}
	if _, err := os.Lstat(filepath.Join(logDir, segmentlog.ManifestName)); !errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	holds, err := segmentlog.HoldsSegment(logDir)
	return !holds, err
}

// judgeLive refuses the live segment's file as Open refuses it: not a
// private regular file of this account with one name, or damaged after its
// last line end. No file is what Open makes.
func judgeLive(logDir string) error {
	f, err := os.OpenFile(filepath.Join(logDir, segmentlog.LiveName), os.O_RDONLY|openFlags, 0) //nolint:gosec // G304: the log's own directory
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	size, err := judgedSize(f)
	if err != nil {
		return err
	}
	_, err = lastLineEnd(f, size)
	return err
}
