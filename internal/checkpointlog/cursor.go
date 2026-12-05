package checkpointlog

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// CursorFile is the file in the plane's spool directory that keeps the
// position after the last checkpoint its collector took.
const CursorFile = "checkpoints.cursor"

// maxCursorBytes bounds the cursor's file: a log id and a position.
const maxCursorBytes = 128

// ErrCursor is a cursor that could not be read or written.
var ErrCursor = errors.New("checkpointlog: the checkpoint cursor")

// Cursor is where a plane's checkpoint exporter stands in its log, kept in
// CursorFile as the log id and the position, so a position of a log made
// again is not taken for one of this log. A lost or damaged cursor costs
// checkpoints sent again, which a collector holds byte for byte and skips.
type Cursor struct {
	path, logID string
}

// NewCursor is the cursor of the log named logID beside the spool in dir.
func NewCursor(dir, logID string) Cursor {
	return Cursor{path: filepath.Join(dir, CursorFile), logID: logID}
}

// Load reads the position stored: 0 when none is or it is of another log,
// and 0 with ErrCursor when the file is not one cursor line.
func (c Cursor) Load() (uint64, error) {
	raw, err := c.read()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return 0, nil
	case err != nil:
		return 0, fmt.Errorf("%w: %w", ErrCursor, err)
	}
	id, digits, ok := strings.Cut(strings.TrimSuffix(string(raw), "\n"), " ")
	at, perr := strconv.ParseUint(digits, 10, 64)
	if !ok || perr != nil || string(cursorLine(id, at)) != string(raw) {
		return 0, fmt.Errorf("%w: %s is not one line of a log id and a position", ErrCursor, c.path)
	}
	if id != c.logID {
		return 0, nil
	}
	return at, nil
}

func (c Cursor) read() ([]byte, error) {
	f, err := os.OpenFile(c.path, os.O_RDONLY|openFlags, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if info, err := f.Stat(); err != nil || !info.Mode().IsRegular() {
		return nil, errors.Join(errors.New("not a regular file"), err)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxCursorBytes+1))
	if err == nil && len(raw) > maxCursorBytes {
		err = fmt.Errorf("over %d bytes", maxCursorBytes)
	}
	return raw, err
}

// Store writes position at durably, over the file in place: a write torn by
// a crash leaves a file Load refuses, and the exporter starts over.
func (c Cursor) Store(at uint64) error {
	if err := c.write(cursorLine(c.logID, at)); err != nil {
		return fmt.Errorf("%w: %w", ErrCursor, err)
	}
	return nil
}

func (c Cursor) write(line []byte) error {
	f, err := os.OpenFile(c.path, os.O_WRONLY|os.O_CREATE|openFlags, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err == nil {
		_, err = f.WriteAt(line, 0)
	}
	if err == nil {
		err = f.Truncate(int64(len(line)))
	}
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func cursorLine(logID string, at uint64) []byte {
	return []byte(logID + " " + strconv.FormatUint(at, 10) + "\n")
}
