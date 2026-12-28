package segmentlog_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/adapters/otel"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/segmentlog"
	"github.com/guardana/control/internal/spool"
	"github.com/guardana/control/internal/trailfile"
)

// fullTrailDeadline bounds each wait of the test below, whose appends and
// seals each sync the disk.
const fullTrailDeadline = 30 * time.Second

// TestACollectorOverAFullTrailAnswers503AndReleasesNothing drives a plane's
// exporter against the collector's receiver over a trail that holds as many
// sealed segments as it may: every request is answered 503, the spool keeps
// its records and the trail none of them. Once an operator prunes one segment
// each record arrives once. The bound is lowered to two, so the trail needs
// two segment files rather than 10,000.
func TestACollectorOverAFullTrailAnswers503AndReleasesNothing(t *testing.T) {
	segmentlog.LowerSegmentBound(t, 2)
	events := requests("held-1", "held-2", "held-3", "sent-1", "sent-2")
	trail := fullTrail(t, events[:3])
	before := trail.Manifest()
	answers, url := collectorOver(t, trail)
	kept := spoolOf(t, events[3:])
	plane := exporting(t, kept, url)

	eventually(t, "three requests answered 503, or one otherwise", func() bool {
		return answers.unavailable.Load() >= 3 || answers.other.Load() > 0
	})
	if st := plane.Stats(); st.Acknowledged != 0 || st.Quarantined != 0 || answers.other.Load() != 0 {
		t.Fatalf("over a full trail the exporter reports %+v, and %d request(s) were answered other than 503", st, answers.other.Load())
	}
	if st, err := kept.Stats(); err != nil || st.Unacknowledged == 0 {
		t.Errorf("over a full trail the spool reports %+v, %v; want its records kept", st, err)
	}
	if m := trail.Manifest(); len(m.Segments) != 2 || m.Retained != before.Retained {
		t.Errorf("the refused requests changed the trail from %+v to %+v", before, m)
	}

	if err := trail.Prune(1); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the records to arrive after the prune", func() bool { return plane.Stats().Acknowledged == 2 })
	if m := trail.Manifest(); m.Dropped != 1 || m.Live.Lines != 2 {
		t.Errorf("after the prune the trail is %+v, want one segment dropped and the two records live", m)
	}
}

// requests is one proposed event for each id, each of a request of its own.
func requests(ids ...string) []*controlv1.Event {
	out := make([]*controlv1.Event, 0, len(ids))
	for i, id := range ids {
		out = append(out, &controlv1.Event{EventId: id, Kind: controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED,
			RequestId: "req-" + strconv.Itoa(i), ProjectId: "p1", TenantId: "t1", SchemaVersion: evidence.SchemaVersion,
			EnforcementMode: controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE})
	}
	return out
}

// fullTrail is an open trail holding events, one to a segment and the last of
// them live, with room left under its byte bound; it is full when the next
// append has to seal a segment the bound has no place for.
func fullTrail(t *testing.T, events []*controlv1.Event) *trailfile.Log {
	t.Helper()
	l, err := trailfile.OpenLog(trailfile.LogConfig{Dir: filepath.Join(t.TempDir(), "trail"), Tenant: "t1", Project: "p1",
		SegmentBytes: 1, MaxBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	for _, ev := range events {
		if err := l.Append(context.Background(), evidencetest.LinesOf(t, []*controlv1.Event{ev})); err != nil {
			t.Fatal(err)
		}
	}
	if err := l.Append(context.Background(), evidencetest.LinesOf(t, requests("one-more"))); !errors.Is(err, segmentlog.ErrFull) {
		t.Fatalf("an append to a trail at the bound: %v, want ErrFull", err)
	}
	return l
}

// answered counts a collector's answers.
type answered struct{ unavailable, other atomic.Int64 }

var collectorToken = strings.Repeat("c", otel.MinCredentialBytes)

// collectorOver serves the collector's receiver over sink until the test
// ends, and returns the count of its answers and its logs URL.
func collectorOver(t *testing.T, sink otel.Sink) (*answered, string) {
	t.Helper()
	cred, err := otel.NewCredential(collectorToken)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := otel.NewReceiver(sink, slog.New(slog.DiscardHandler), cred)
	if err != nil {
		t.Fatal(err)
	}
	counts := &answered{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := httptest.NewRecorder()
		receiver.ServeHTTP(rec, r)
		if rec.Code == http.StatusServiceUnavailable {
			counts.unavailable.Add(1)
		} else {
			counts.other.Add(1)
		}
		w.WriteHeader(rec.Code)
	}))
	t.Cleanup(srv.Close)
	return counts, srv.URL + "/v1/logs"
}

func spoolOf(t *testing.T, events []*controlv1.Event) *spool.Spool {
	t.Helper()
	sp, err := spool.Open(spool.Options{Dir: t.TempDir(), MaxBytes: 1 << 20, SegmentBytes: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sp.Close() })
	for _, ev := range events {
		if err := sp.Append(context.Background(), evidencetest.LineOf(t, ev)); err != nil {
			t.Fatal(err)
		}
	}
	return sp
}

// exporting runs a plane's exporter over sp toward url until the test ends.
func exporting(t *testing.T, sp *spool.Spool, url string) *otel.Exporter {
	t.Helper()
	r, err := sp.Reader(spool.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	// Every httptest server serves the one certificate this client trusts.
	trusted := httptest.NewTLSServer(http.NotFoundHandler())
	client := trusted.Client()
	trusted.Close()
	e, err := otel.New(otel.Options{Endpoint: url, Client: client, InFlight: 1,
		Headers: map[string]string{"Authorization": "Bearer " + collectorToken},
		Timeout: fullTrailDeadline, MaxBatch: 16, Linger: 10 * time.Millisecond, Backoff: 10 * time.Millisecond,
		MaxBackoff: 20 * time.Millisecond, Logger: slog.New(slog.DiscardHandler)}, r)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run = %v", err)
		}
		_ = r.Close()
	})
	return e
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(fullTrailDeadline); !cond(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("waited %s for %s", fullTrailDeadline, what)
		}
	}
}
