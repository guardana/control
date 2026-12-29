package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/guardana/control/adapters/otel"
	"github.com/guardana/control/internal/spool"
)

// source is where a case's records wait for the exporter: a spool of
// evidence, or a list of checkpoints beside an empty spool.
type source struct {
	dir   string
	log   *os.File
	spool *spool.Spool
	// stored reads each line back from the spool, so a verdict compares with
	// what the spool holds and not with what it was handed.
	stored *spool.Reader
	chain  *checkpointChain

	mu   sync.Mutex
	held [][]byte
}

func openSource(kind, dir string) (*source, error) {
	s := &source{dir: filepath.Join(dir, "spool")}
	if err := os.Mkdir(s.dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	if kind == recordsCheckpoints {
		if s.chain, err = newCheckpointChain(); err != nil {
			return nil, err
		}
	}
	if s.log, err = os.OpenFile(filepath.Join(dir, "exporter.log"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600); err != nil { //nolint:gosec // G304: a file of the run's work directory
		return nil, err
	}
	const size = 64 << 20
	if s.spool, err = spool.Open(spool.Options{Dir: s.dir, MaxBytes: size, SegmentBytes: size}); err != nil {
		return nil, errors.Join(err, s.log.Close())
	}
	if s.stored, err = s.spool.Reader(spool.Cursor{}); err != nil {
		return nil, errors.Join(err, s.close())
	}
	return s, nil
}

// close releases the spool; a second close does nothing.
func (s *source) close() error {
	if s.spool == nil {
		return nil
	}
	var reader error
	if s.stored != nil {
		reader = s.stored.Close()
	}
	err := errors.Join(reader, s.spool.Close(), s.log.Close())
	s.spool = nil
	return err
}

// append adds the next record, its line padded by pad bytes.
func (s *source) append(ctx context.Context, pad int) error {
	line, err := s.next(ctx, pad)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.held = append(s.held, line)
	return nil
}

func (s *source) next(ctx context.Context, pad int) ([]byte, error) {
	if s.chain != nil {
		return s.chain.next()
	}
	line, err := evidenceLine(len(s.lines())+1, pad)
	if err != nil {
		return nil, err
	}
	if err := s.spool.Append(ctx, line); err != nil {
		return nil, err
	}
	back, _, err := s.stored.NextLine(ctx)
	return back.Bytes(), err
}

// lines is every record appended, in order.
func (s *source) lines() [][]byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held[:len(s.held):len(s.held)]
}

// export starts an exporter over the source, as the plane builds one but for
// its client and its log.
func (s *source) export(set *caseSet, maxBatch int, endpoint string, headers map[string]string, through http.RoundTripper) (*exporterRun, error) {
	reader, err := s.spool.Reader(spool.Cursor{})
	if err != nil {
		return nil, err
	}
	e, err := otel.New(otel.Options{
		Endpoint: endpoint, Headers: headers, InFlight: set.InFlight, Timeout: set.RequestTimeout.of(), MaxBatch: maxBatch,
		// A batch is sent once it is full, so its size is the case's.
		Linger: time.Second, Backoff: set.Backoff.of(), MaxBackoff: set.MaxBackoff.of(),
		Client: &http.Client{Transport: through}, Logger: slog.New(slog.NewTextHandler(s.log, nil)),
	}, reader)
	if err != nil {
		return nil, errors.Join(err, reader.Close())
	}
	if s.chain == nil {
		return startRun(func(ctx context.Context) error { return errors.Join(e.Run(ctx), reader.Close()) }, func() counters { return evidenceCounters(e.Stats()) }), nil
	}
	c := e.Checkpoints(s.page, nil, otel.CheckpointHooks{})
	return startRun(func(ctx context.Context) error { return errors.Join(c.Run(ctx), reader.Close()) }, func() counters {
		st := c.Stats()
		return counters{acknowledged: st.Accepted + st.Quarantined, refused: st.Refused}
	}), nil
}

// page is the checkpoints after a position, as the plane's log hands them out.
func (s *source) page(after uint64, limit int) (otel.CheckpointPage, error) {
	lines := s.lines()
	if after > uint64(len(lines)) {
		return otel.CheckpointPage{}, errors.New("a position past the last checkpoint")
	}
	rest := lines[after:]
	rest = rest[:min(len(rest), limit)]
	return otel.CheckpointPage{Lines: rest, Next: after + uint64(len(rest))}, nil
}

func evidenceCounters(st otel.Stats) counters {
	return counters{acknowledged: st.Acknowledged, refused: st.Refused, retried: map[string]uint64{
		"transport": st.RetriedTransport, "peer": st.RetriedPeer, "redirect": st.RetriedRedirect, "auth": st.RetriedAuth,
		"throttled": st.RetriedThrottled, "server": st.RetriedServer, "answer": st.RetriedAnswer, "status": st.RetriedStatus,
	}}
}

// counters are the exporter's own, as far as a verdict reads them.
type counters struct {
	acknowledged, refused uint64
	retried               map[string]uint64
}

func (c counters) reached(e expect) bool {
	var retries uint64
	for _, n := range c.retried {
		retries += n
	}
	return c.acknowledged >= e.Acknowledged && c.refused >= e.Refused && retries >= e.MinRetries
}

// since is what c grew by from before, naming only the classes that moved.
func (c counters) since(before counters) counters {
	out := counters{acknowledged: c.acknowledged - before.acknowledged, refused: c.refused - before.refused, retried: map[string]uint64{}}
	for class, n := range c.retried {
		if n > before.retried[class] {
			out.retried[class] = n - before.retried[class]
		}
	}
	return out
}

// exporterRun is one exporter running until it is stopped.
type exporterRun struct {
	cancel context.CancelFunc
	done   chan struct{}
	err    error
	stats  func() counters
	// before is the counters as the last step left them.
	before counters
}

var errEndedEarly = errors.New("the exporter's run ended before it was told to")

func startRun(run func(context.Context) error, stats func() counters) *exporterRun {
	ctx, cancel := context.WithCancel(context.Background())
	e := &exporterRun{cancel: cancel, done: make(chan struct{}), stats: stats}
	go func() {
		defer close(e.done)
		e.err = run(ctx)
	}()
	return e
}

// stop ends the run. One that ended before it was told to is an error even
// where it names none, since an exporter that is not running delivers nothing.
func (e *exporterRun) stop() error {
	early := false
	select {
	case <-e.done:
		early = true
	default:
	}
	e.cancel()
	<-e.done
	if early && e.err == nil {
		return errEndedEarly
	}
	return e.err
}
