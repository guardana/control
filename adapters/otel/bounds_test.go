package otel

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// roundTrip is a transport that answers in process, so a run over it blocks on
// nothing but the time of its bubble.
type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func answering(r *http.Request, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}
}

// overTransport is the options of an exporter that sends one request at a time
// through rt and takes every other default.
func overTransport(rt roundTrip) Options {
	return Options{Endpoint: "https://collector.invalid/v1/logs", Client: &http.Client{Transport: rt},
		InFlight: 1, Timeout: time.Second, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
}

// TestARequestHoldsAtMostMaxBatchRecords: a queue one record longer than two
// full batches goes out as two full requests and one of a single record.
func TestARequestHoldsAtMostMaxBatchRecords(t *testing.T) {
	for name, tc := range map[string]struct {
		queued, maxBatch int
		want             []int
	}{
		"nine at four":                {9, 4, []int{4, 4, 1}},
		"two hundred and fifty-seven": {257, 0, []int{128, 128, 1}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				_, r, _ := spoolOf(t, tc.queued)
				var sizes []int
				opts := overTransport(func(r *http.Request) (*http.Response, error) {
					var req exportLogsServiceRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("the request does not decode: %v", err)
						return nil, err
					}
					n := 0
					for _, rl := range req.ResourceLogs {
						for _, sl := range rl.ScopeLogs {
							n += len(sl.LogRecords)
						}
					}
					sizes = append(sizes, n)
					return answering(r, http.StatusOK), nil
				})
				opts.MaxBatch = tc.maxBatch
				e, err := New(opts, r)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
				defer cancel()
				if err := e.Run(ctx); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(sizes, tc.want) {
					t.Errorf("%d queued records went out in requests of %v, want %v", tc.queued, sizes, tc.want)
				}
				if got := e.Stats().Acknowledged; got != uint64(tc.queued) { //nolint:gosec // G115: a count of records queued is never negative
					t.Errorf("%d records acknowledged, want %d", got, tc.queued)
				}
			})
		})
	}
}

// TestTheWaitBetweenRetriesDoublesToItsBound: a collector that is down is asked
// again after a wait that doubles from the default and stays at its bound.
func TestTheWaitBetweenRetriesDoublesToItsBound(t *testing.T) {
	want := []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second, 4 * time.Second,
		8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second}
	synctest.Test(t, func(t *testing.T) {
		_, r, _ := spoolOf(t, 1)
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		var gaps []time.Duration
		var last time.Time
		e, err := New(overTransport(func(r *http.Request) (*http.Response, error) {
			now := time.Now()
			if !last.IsZero() {
				gaps = append(gaps, now.Sub(last))
			}
			last = now
			if len(gaps) == len(want) {
				cancel()
			}
			return answering(r, http.StatusServiceUnavailable), nil
		}), r)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(gaps, want) {
			t.Errorf("a collector that always answers 503 was asked again after %v, want %v", gaps, want)
		}
	})
}
