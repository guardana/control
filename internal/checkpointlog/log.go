package checkpointlog

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"

	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/segmentlog"
)

// NestedDir is the log's directory inside the spool's or the trail's, which
// their own readers pass over.
const NestedDir = segmentlog.NestedDir

// LogKind names the records a checkpoint log holds in its manifest, so a
// reader of another kind refuses one.
const LogKind = "checkpoints"

// The log's byte bounds. Past MaxBytes an append is refused with
// recordlog.ErrBudget until an operator prunes sealed segments.
const (
	SegmentBytes int64 = 8 << 20
	MaxBytes     int64 = 512 << 20
)

// segmentBytes and maxBytes are the bounds a log opens with; a test lowers
// them.
var segmentBytes, maxBytes = SegmentBytes, MaxBytes

// Config is what a checkpoint log opens with.
type Config struct {
	// Dir is the spool's or the trail's directory; the log is NestedDir in it.
	Dir     string
	Binding Binding
	// Now dates seals; nil is the system clock.
	Now func() time.Time
}

// Log is a writer of a checkpoint log, held until Close.
type Log struct {
	mu    sync.Mutex
	rl    recordlog.Log
	bound Binding
	// held is the digest of every line of the segments not pruned, so a line
	// sent again is not written twice.
	held   map[[sha256.Size]byte]struct{}
	last   Entry
	hasAny bool
	closed bool
}

// DirOf is the log's directory beside the spool or trail in dir.
func DirOf(dir string) string { return filepath.Join(dir, NestedDir) }

// Open opens the log in cfg.Dir, making it when absent. Every line of every
// segment not pruned is read, and the open is refused when one is not an
// envelope Parse reads or is of another binding than cfg's.
func Open(cfg Config) (*Log, error) {
	if cfg.Binding.Tenant == "" || cfg.Binding.Project == "" {
		return nil, fmt.Errorf("%w: a checkpoint log is bound to a tenant and a project", ErrBinding)
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	id, err := newLogID()
	if err != nil {
		return nil, err
	}
	l := &Log{bound: cfg.Binding, held: map[[sha256.Size]byte]struct{}{}}
	number := 0
	rc := recordConfig(DirOf(cfg.Dir))
	rc.Tenant, rc.Project, rc.LogID, rc.Now = cfg.Binding.Tenant, cfg.Binding.Project, id, now
	rc.Bounds.SegmentBytes, rc.Bounds.MaxBytes = segmentBytes, maxBytes
	rc.Visit = func(raw []byte) error {
		number++
		line := raw[:len(raw)-1]
		e, err := Parse(line)
		if err == nil && l.bound.refuses(e) {
			err = ErrBinding
		}
		if err != nil {
			return fmt.Errorf("line %d: %w", number, err)
		}
		l.keep(line, e)
		return nil
	}
	rl, err := segmentlog.Open(rc, segmentlog.Options{OpenLive: openLive})
	if err != nil {
		return nil, err
	}
	l.rl = rl
	return l, nil
}

// recordConfig is the log in dir as its readers and its writer open it.
func recordConfig(dir string) recordlog.Config {
	return recordlog.Config{Kind: recordlog.KindSegments, Location: dir, LogKind: LogKind,
		Bounds: recordlog.Bounds{MaxLineBytes: evidence.MaxLineBytes}}
}

func newLogID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("drawing the log id: %w", err)
	}
	return "log-" + hex.EncodeToString(b[:]), nil
}

func (l *Log) keep(line []byte, e Entry) {
	l.held[sha256.Sum256(line)] = struct{}{}
	l.last, l.hasAny = e, true
}

// Append writes line, an envelope without its line end, and returns nil once
// it is durable. A line the log holds byte for byte is not written again,
// and wrote is false. A line Parse refuses is ErrLine, one of another
// binding ErrBinding, and nothing is written for either.
func (l *Log) Append(ctx context.Context, line []byte) (wrote bool, err error) {
	e, err := Parse(line)
	if err != nil {
		return false, err
	}
	if l.bound.refuses(e) {
		return false, ErrBinding
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return false, ErrClosed
	}
	if _, ok := l.held[sha256.Sum256(line)]; ok {
		return false, nil
	}
	buf := make([]byte, 0, len(line)+1)
	buf = append(append(buf, line...), '\n')
	if err := l.rl.Append(ctx, buf); err != nil {
		return false, err
	}
	l.keep(line, e)
	return true, nil
}

// Last is the last checkpoint the log holds, read at open or appended since,
// and false when it holds none.
func (l *Log) Last() (Entry, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.last, l.hasAny
}

// Manifest is the log as it is now.
func (l *Log) Manifest() recordlog.Manifest {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.rl.Manifest()
}

// Close releases the log. A second Close does nothing.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return nil
	}
	l.closed = true
	return l.rl.Close()
}

// IsBudget reports whether err is an append the log's byte bound refused.
func IsBudget(err error) bool { return errors.Is(err, recordlog.ErrBudget) }
