package reviewlog

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/guardana/control/internal/recordlog"
	"github.com/guardana/control/internal/reviewlog/review"
	"github.com/guardana/control/internal/segmentlog"
)

// LogKind names the records a reviews log holds in its manifest, so a reader
// or writer of another kind refuses one.
const LogKind = "reviews"

// The bounds a log opens with when its Config gives none. Past MaxBytes an
// append is refused with recordlog.ErrBudget until an operator prunes.
const (
	DefaultSegmentBytes int64 = 8 << 20
	DefaultMaxBytes     int64 = 1 << 30
)

// Error is a refusal by this package, matched with errors.Is.
type Error string

func (e Error) Error() string { return string(e) }

// The refusals.
const (
	// ErrDamaged is a log a line of which is no review this format reads, is
	// of another tenant or project than the log, or makes a revision its
	// target's earlier lines do not lead to.
	ErrDamaged Error = "reviewlog: the log is damaged"
	// ErrBinding is a review of another tenant or project than the log.
	ErrBinding Error = "reviewlog: a review of another tenant or project than the log"
	// ErrConflict is a review over a revision its target has moved past:
	// another review was written over the same base first.
	ErrConflict Error = "reviewlog: the target is past the revision the review was written over"
	// ErrUnknownBase is a review over a revision the segments not pruned do
	// not hold: one never written, or one a prune removed.
	ErrUnknownBase Error = "reviewlog: the log does not hold the revision the review was written over"
	// ErrClosed is a call on a log that was closed.
	ErrClosed Error = "reviewlog: the log is closed"
	// ErrLocked is a log another writer holds.
	ErrLocked Error = "reviewlog: another writer holds the log"
)

// Config is what a log opens with.
type Config struct {
	// Dir is the log's directory, created mode 0700 when absent.
	Dir string
	// Tenant and Project bind the log and every review it takes.
	Tenant, Project string
	// SegmentBytes and MaxBytes bound a live segment before it is sealed and
	// the segments not pruned; both zero are the defaults.
	SegmentBytes, MaxBytes int64
	// Now dates seals; nil is the system clock.
	Now func() time.Time
}

// Log appends reviews to a reviews log, held until Close.
type Log struct {
	mu    sync.Mutex
	rl    recordlog.Log
	heads map[string]int64
	// pruned says segments of the log are gone, so a target the segments
	// not pruned hold no review of may have had one.
	pruned          bool
	tenant, project string
	failed          error
}

// Open opens the log in cfg.Dir and holds it until Close, making it when the
// directory holds none; a log another writer holds is ErrLocked. Every line
// of every segment not pruned is read, and the open is refused as ErrDamaged
// when one is no review, is of another tenant or project, or makes a
// revision its target's earlier lines do not lead to. A log bound to another
// tenant or project is recordlog.ErrBinding, and one of another kind
// recordlog.ErrLogKind.
func Open(cfg Config) (*Log, error) {
	if cfg.Dir == "" || cfg.Tenant == "" || cfg.Project == "" {
		return nil, fmt.Errorf("%w: a reviews log is a directory bound to a tenant and a project", recordlog.ErrConfig)
	}
	id, err := newLogID()
	if err != nil {
		return nil, err
	}
	v := &visitor{heads: map[string]int64{}, first: map[string]int64{}, tenant: cfg.Tenant, project: cfg.Project}
	rc := recordConfig(cfg.Dir)
	rc.Tenant, rc.Project, rc.LogID, rc.Visit, rc.Now = cfg.Tenant, cfg.Project, id, v.line, cfg.Now
	rc.Bounds.SegmentBytes, rc.Bounds.MaxBytes = cfg.SegmentBytes, cfg.MaxBytes
	if rc.Bounds.SegmentBytes == 0 && rc.Bounds.MaxBytes == 0 {
		rc.Bounds.SegmentBytes, rc.Bounds.MaxBytes = DefaultSegmentBytes, DefaultMaxBytes
	}
	if rc.Now == nil {
		rc.Now = time.Now
	}
	rl, err := segmentlog.Open(rc, segmentlog.Options{OpenLive: openLive})
	if errors.Is(err, segmentlog.ErrLocked) {
		return nil, fmt.Errorf("%w: %w", ErrLocked, err)
	}
	if err != nil {
		return nil, err
	}
	pruned := prunedAny(rl.Manifest())
	if err := v.firstHold(pruned); err != nil {
		return nil, errors.Join(err, rl.Close())
	}
	return &Log{rl: rl, heads: v.heads, pruned: pruned, tenant: cfg.Tenant, project: cfg.Project}, nil
}

// recordConfig is the log in dir as its writer and readers open it.
func recordConfig(dir string) recordlog.Config {
	return recordlog.Config{Kind: recordlog.KindSegments, Location: dir, LogKind: LogKind,
		Bounds: recordlog.Bounds{MaxLineBytes: review.MaxLineBytes}}
}

func newLogID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("drawing the log id: %w", err)
	}
	return "log-" + hex.EncodeToString(b[:]), nil
}

// prunedAny reports whether m names a pruned segment or dropped tombstones.
func prunedAny(m recordlog.Manifest) bool {
	_, pruned := m.Counts()
	return pruned > 0 || m.Dropped > 0
}

// visitor reads the lines of a log as its writer opens it.
type visitor struct {
	heads, first    map[string]int64
	tenant, project string
	number          int
}

func (v *visitor) line(raw []byte) error {
	_, err := v.judge(raw)
	return err
}

// judge reads raw, a whole line with its newline, as the next line of the
// log.
func (v *visitor) judge(raw []byte) (review.Line, error) {
	v.number++
	l, err := review.ParseLine(raw[:len(raw)-1])
	if err != nil {
		return review.Line{}, fmt.Errorf("%w: line %d of the segments not pruned: %w", ErrDamaged, v.number, err)
	}
	r := l.Review
	if r.Tenant != v.tenant || r.Project != v.project {
		return review.Line{}, fmt.Errorf("%w: %w: line %d of the segments not pruned", ErrDamaged, ErrBinding, v.number)
	}
	target := r.Target.ID()
	head, known := v.heads[target]
	switch {
	case known && r.Revision != head+1:
		return review.Line{}, fmt.Errorf("%w: line %d of the segments not pruned makes revision %d of a target at revision %d",
			ErrDamaged, v.number, r.Revision, head)
	case !known:
		v.first[target] = r.Revision
	}
	v.heads[target] = r.Revision
	return l, nil
}

// firstHold refuses, on a log no segment of which was pruned, a target whose
// first review the log holds makes a revision past 1.
func (v *visitor) firstHold(pruned bool) error {
	if pruned {
		return nil
	}
	for target, rev := range v.first {
		if rev != 1 {
			return fmt.Errorf("%w: the first review of %s the log holds makes revision %d, and no segment was pruned",
				ErrDamaged, strconv.Quote(target), rev)
		}
	}
	return nil
}

// Head is the latest revision of target the segments not pruned hold, and
// false when they hold none.
func (l *Log) Head(target string) (int64, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	rev, ok := l.heads[target]
	return rev, ok
}

// Pruned reports whether segments of the log are gone.
func (l *Log) Pruned() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.pruned
}

// Append appends one review's line, as review.MarshalLine writes it, in one
// append that is durable before Append returns. It refuses, writing nothing:
// a line review.ParseLine refuses, as review.ErrMalformed; a review of
// another tenant or project than the log, as ErrBinding; a revision its
// target has already reached, as ErrConflict; and a revision over a base the
// segments not pruned do not hold, as ErrUnknownBase. Revision 1 of a target
// the log holds no review of is that base only on a log no segment of which
// was pruned. An append past the log's byte bound is recordlog.ErrBudget.
func (l *Log) Append(ctx context.Context, line []byte) (review.Line, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch {
	case l.rl == nil:
		return review.Line{}, ErrClosed
	case l.failed != nil:
		return review.Line{}, l.failed
	case len(line) == 0 || line[len(line)-1] != '\n':
		return review.Line{}, review.ErrMalformed
	}
	parsed, err := review.ParseLine(line[:len(line)-1])
	if err != nil {
		return review.Line{}, err
	}
	r := parsed.Review
	if r.Tenant != l.tenant || r.Project != l.project {
		return review.Line{}, ErrBinding
	}
	target := r.Target.ID()
	if err := l.base(target, r.Revision); err != nil {
		return review.Line{}, err
	}
	if err := l.rl.Append(ctx, line); err != nil {
		if errors.Is(err, recordlog.ErrFailed) {
			l.failed = err
		}
		return review.Line{}, err
	}
	l.heads[target] = r.Revision
	return parsed, nil
}

// base refuses revision rev of target unless the log holds its base.
func (l *Log) base(target string, rev int64) error {
	head, known := l.heads[target]
	switch {
	case known && rev == head+1:
		return nil
	case known && rev <= head:
		return fmt.Errorf("%w: revision %d of %s, which is at revision %d", ErrConflict, rev, strconv.Quote(target), head)
	case known:
		return fmt.Errorf("%w: revision %d of %s, which is at revision %d", ErrUnknownBase, rev, strconv.Quote(target), head)
	case rev == 1 && !l.pruned:
		return nil
	case rev == 1:
		return fmt.Errorf("%w: a first review of %s, which the segments not pruned hold no review of; a pruned segment may have held one",
			ErrUnknownBase, strconv.Quote(target))
	}
	return fmt.Errorf("%w: revision %d of %s, which the segments not pruned hold no review of", ErrUnknownBase, rev, strconv.Quote(target))
}

// Manifest is the log as it is now.
func (l *Log) Manifest() recordlog.Manifest {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rl == nil {
		return recordlog.Manifest{}
	}
	return l.rl.Manifest()
}

// Close releases the log. A second Close does nothing.
func (l *Log) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.rl == nil {
		return nil
	}
	err := l.rl.Close()
	l.rl = nil
	return err
}
