package notifier

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// busy answers 429 with these Retry-After values, the first times of them.
func busy(times int64, retryAfter ...string) http.HandlerFunc {
	var n atomic.Int64
	return func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) > times {
			return
		}
		w.Header()["Retry-After"] = retryAfter
		w.WriteHeader(http.StatusTooManyRequests)
	}
}

// clocked is a poster whose waits end at once and are recorded, and whose
// clock says left remains before ctx ends.
func clocked(t *testing.T, to string, left time.Duration) (p *Poster, ctx context.Context, waits *[]time.Duration) {
	t.Helper()
	p, ctx, waits = poster(t, to), limited(t), new([]time.Duration)
	deadline, _ := ctx.Deadline()
	p.now = func() time.Time { return deadline.Add(-left) }
	p.after = func(d time.Duration) <-chan time.Time {
		*waits = append(*waits, d)
		c := make(chan time.Time, 1)
		c <- time.Time{}
		return c
	}
	return p, ctx, waits
}

func TestAWaitOfOneToFiveSecondsIsWaited(t *testing.T) {
	for value, want := range map[string]time.Duration{"1": time.Second, "5": 5 * time.Second} {
		srv, n := service(t, busy(1, value))
		p, ctx, waits := clocked(t, srv.URL, time.Minute)
		answer, err := p.Post(ctx, []byte("a"))
		if err != nil || answer.Status != 200 || n.Load() != 2 || !slices.Equal(*waits, []time.Duration{want}) {
			t.Errorf("Retry-After %s: %+v, %v after %d requests and waits %v", value, answer, err, n.Load(), *waits)
		}
	}
}

func TestAnyOtherWaitFailsAtOnce(t *testing.T) {
	for name, values := range map[string][]string{
		"none": nil, "empty": {""}, "0": {"0"}, "6": {"6"}, "10": {"10"}, "15": {"15"}, "3600": {"3600"}, "negative": {"-1"}, "a sign": {"+5"},
		"a fraction": {"1.5"}, "a letter": {"a"}, "a date": {"Fri, 02 Jan 2099 03:04:05 GMT"}, "two": {"1", "1"},
	} {
		srv, n := service(t, busy(1, values...))
		p, ctx, waits := clocked(t, srv.URL, time.Minute)
		_, err := p.Post(ctx, nil)
		wantFailure(t, name, err, ErrRateLimited, false)
		if n.Load() != 1 || len(*waits) != 0 {
			t.Errorf("%s: %d requests and waits %v, want one and none", name, n.Load(), *waits)
		}
	}
}

// TestAWaitHasToFitTheTimeLeft: a wait that ends as the time does leaves none
// for the second post.
func TestAWaitHasToFitTheTimeLeft(t *testing.T) {
	for left, fits := range map[time.Duration]bool{4 * time.Second: false, 5 * time.Second: false, 5*time.Second + 1: true} {
		srv, n := service(t, busy(1, "5"))
		p, ctx, waits := clocked(t, srv.URL, left)
		_, err := p.Post(ctx, nil)
		if fits {
			if err != nil || n.Load() != 2 {
				t.Errorf("%v left: %v after %d requests, want a second post", left, err, n.Load())
			}
			continue
		}
		wantFailure(t, left.String(), err, ErrRateLimited, false)
		if n.Load() != 1 || len(*waits) != 0 {
			t.Errorf("%v left: %d requests and waits %v, want one and none", left, n.Load(), *waits)
		}
	}
}

func TestASecond429IsFinal(t *testing.T) {
	srv, n := service(t, busy(9, "1"))
	p, ctx, waits := clocked(t, srv.URL, time.Minute)
	_, err := p.Post(ctx, nil)
	wantFailure(t, "a second 429", err, ErrRateLimited, false)
	if n.Load() != 2 || len(*waits) != 1 {
		t.Errorf("%d requests and %d waits, want two and one", n.Load(), len(*waits))
	}
}

func TestAWaitEndsWithTheContext(t *testing.T) {
	srv, n := service(t, busy(1, "5"))
	p, ctx, _ := clocked(t, srv.URL, time.Minute)
	ctx, cancel := context.WithCancel(ctx)
	// Far longer than the test takes, so only a wait that outlives ctx sees it.
	p.after = func(time.Duration) <-chan time.Time { cancel(); return time.After(10 * time.Second) }
	_, err := p.Post(ctx, nil)
	wantFailure(t, "a wait cut short", err, ErrRateLimited, false)
	if n.Load() != 1 {
		t.Errorf("%d requests, want one", n.Load())
	}
}

// TestAPosterWaitsByTheRealClock: the second request comes a second after the
// first, and a wait of five does not fit a limit of less.
func TestAPosterWaitsByTheRealClock(t *testing.T) {
	var asked []time.Time
	first := busy(1, "1")
	srv, n := service(t, func(w http.ResponseWriter, r *http.Request) {
		asked = append(asked, time.Now())
		first(w, r)
	})
	if _, err := poster(t, srv.URL).Post(limited(t), nil); err != nil || len(asked) != 2 {
		t.Fatalf("%v after %d requests", err, len(asked))
	}
	if gap := asked[1].Sub(asked[0]); gap < time.Second {
		t.Errorf("the second request came after %v", gap)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 4900*time.Millisecond)
	defer cancel()
	first = busy(9, "5")
	_, err := poster(t, srv.URL).Post(ctx, nil)
	if !errors.Is(err, ErrRateLimited) || !strings.Contains(err.Error(), "does not fit the time left") || n.Load() != 3 {
		t.Errorf("under a limit of 4.9 s: %v after %d requests in all", err, n.Load())
	}
}
