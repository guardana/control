package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// acknowledge is the upstream saying the stream being opened on w is open.
func acknowledge(t *testing.T, w *watcher) {
	t.Helper()
	if _, err := w.receiving(func(context.Context, string, mcp.Request) (mcp.Result, error) { return nil, nil })(t.Context(), methodListenOpen, nil); err != nil {
		t.Fatal(err)
	}
}

// signalled takes the read asked of w, if one is.
func signalled(w *watcher) bool {
	select {
	case <-w.changed:
		return true
	default:
		return false
	}
}

// streams runs w's listening over an upstream that serves its n-th stream with
// serve, until serve has been called for n streams, and returns when each
// request was sent, from the first.
func streams(t *testing.T, w *watcher, n int, serve func(i int)) []time.Duration {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	began := time.Now()
	var sent []time.Duration
	h := w.listening(func(context.Context, string, mcp.Request) (mcp.Result, error) {
		sent = append(sent, time.Since(began))
		serve(len(sent) - 1)
		if len(sent) == n {
			cancel()
		}
		return nil, errors.New("ended")
	})
	if _, err := h(ctx, methodListen, nil); err == nil {
		t.Error("the library was told that no stream ended")
	}
	return sent
}

// TestAStreamThatKeepsEndingIsReopenedLessOften: the wait before a stream is
// opened again starts at a second and doubles to a minute. A stream that
// lived a minute starts it over, and one a nanosecond short does not.
func TestAStreamThatKeepsEndingIsReopenedLessOften(t *testing.T) {
	seconds := func(s ...int) (out []time.Duration) {
		for _, n := range s {
			out = append(out, time.Duration(n)*time.Second)
		}
		return out
	}
	t.Run("none lives", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			got := streams(t, newWatcher(&sync.Mutex{}, time.Hour, steadyPace), 9, func(int) {})
			if want := seconds(0, 1, 3, 7, 15, 31, 63, 123, 183); !slices.Equal(got, want) {
				t.Errorf("opened at %v, want %v", got, want)
			}
		})
	})
	for name, tc := range map[string]struct {
		lived time.Duration
		next  time.Duration
	}{
		"the fourth lives a minute":        {time.Minute, time.Second},
		"the fourth lives not quite one":   {time.Minute - 1, 8 * time.Second},
		"the fourth ends as it is opened ": {0, 8 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				got := streams(t, newWatcher(&sync.Mutex{}, time.Hour, steadyPace), 5, func(i int) {
					if i == 3 {
						time.Sleep(tc.lived)
					}
				})
				if wait := got[4] - got[3] - tc.lived; wait != tc.next {
					t.Errorf("opened again %v after it ended, want %v", wait, tc.next)
				}
			})
		})
	}
}

// TestAStreamsEndAsksForOneRead: what a read is asked for as streams come and
// go. Each asks as it is known to be open, by its upstream's word or because it
// has lived ten seconds, and once more when the word comes after that. The end
// of an open one asks at the next failure to open another.
func TestAStreamsEndAsksForOneRead(t *testing.T) {
	never := func(*testing.T, *watcher) {}
	type step struct {
		serve func(*testing.T, *watcher)
		// opens is whether a read is asked for while the stream is open, and
		// fails whether one is once it has ended.
		opens, fails bool
	}
	lives := func(d time.Duration) func(*testing.T, *watcher) {
		return func(*testing.T, *watcher) { time.Sleep(d); synctest.Wait() }
	}
	late := func(t *testing.T, w *watcher) {
		lives(10*time.Second)(t, w)
		if !signalled(w) {
			t.Error("no read asked for after ten seconds without a word")
		}
		acknowledge(t, w)
	}
	for name, steps := range map[string][]step{
		"acknowledged, then again":             {{acknowledge, true, false}, {acknowledge, true, false}, {acknowledge, true, false}},
		"acknowledged, then never":             {{acknowledge, true, false}, {never, false, true}, {never, false, false}},
		"acknowledged, then late":              {{acknowledge, true, false}, {never, false, true}, {acknowledge, true, false}},
		"never open":                           {{never, false, false}, {never, false, false}},
		"never open, then acknowledged":        {{never, false, false}, {acknowledge, true, false}},
		"no word for ten seconds":              {{lives(10 * time.Second), true, false}, {lives(10 * time.Second), true, false}},
		"a word after ten seconds":             {{late, true, false}, {late, true, false}},
		"no word for a moment less, no stream": {{lives(10*time.Second - 1), false, false}, {lives(10*time.Second - 1), false, false}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatcher(&sync.Mutex{}, time.Hour, steadyPace)
				ended := make([]bool, len(steps)+1)
				streams(t, w, len(steps)+1, func(i int) {
					ended[i] = signalled(w)
					if i == len(steps) {
						return
					}
					steps[i].serve(t, w)
					if got := signalled(w); got != steps[i].opens {
						t.Errorf("stream %d: a read asked for while it is open: %v, want %v", i+1, got, steps[i].opens)
					}
				})
				for i, s := range steps {
					if ended[i+1] != s.fails {
						t.Errorf("stream %d: a read asked for once it ended: %v, want %v", i+1, ended[i+1], s.fails)
					}
				}
			})
		})
	}
}

// TestAStreamWithoutAWordIsTakenForOpenAtItsBound: a stream its upstream has
// not acknowledged is open, and its list read, once the pace's opening has
// passed and not a nanosecond before. One that ended before it was never open
// and asks for nothing later.
func TestAStreamWithoutAWordIsTakenForOpenAtItsBound(t *testing.T) {
	const opening = 40 * time.Millisecond
	for name, tc := range map[string]struct {
		lived time.Duration
		open  bool
	}{
		"ends a nanosecond before the bound": {opening - 1, false},
		"lives to the bound":                 {opening, true},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := steadyPace
				p.opening = opening
				w := newWatcher(&sync.Mutex{}, time.Hour, p)
				open, _, err := w.listen(t.Context(), func(context.Context) (mcp.Result, error) {
					time.Sleep(opening - 1)
					synctest.Wait()
					if signalled(w) {
						t.Error("a read asked for before the bound")
					}
					time.Sleep(tc.lived - (opening - 1))
					synctest.Wait()
					if got := signalled(w); got != tc.open {
						t.Errorf("a read asked for after %v: %v, want %v", tc.lived, got, tc.open)
					}
					return nil, errors.New("ended")
				})
				if err == nil || open != tc.open {
					t.Errorf("a stream that lived %v and ended with %v was open: %v, want %v", tc.lived, err, open, tc.open)
				}
				time.Sleep(opening)
				synctest.Wait()
				if signalled(w) {
					t.Error("a read asked for once the stream had ended")
				}
			})
		})
	}
}

// TestWhenAListIsReadAgain: when a watcher reads, from the start, by what each
// read came to. A list that could not be had is asked for again after a wait
// that doubles from a second to a minute, never longer than the period; one
// read, or answered with a list that cannot be held, waits the period out.
func TestWhenAListIsReadAgain(t *testing.T) {
	refused, unanswered := &jsonrpc.Error{Code: -32603}, context.DeadlineExceeded
	const m = 60
	for name, tc := range map[string]struct {
		period int
		reads  []error
		want   []int // seconds
	}{
		"each read":                         {5 * m, []error{nil, nil}, []int{300, 600, 900}},
		"each over the bound":               {5 * m, []error{ErrListBound, ErrListBound}, []int{300, 600, 900}},
		"unanswered eight times":            {5 * m, []error{unanswered, unanswered, unanswered, unanswered, unanswered, unanswered, unanswered, unanswered}, []int{300, 301, 303, 307, 315, 331, 363, 423, 483}},
		"refused, read, refused":            {5 * m, []error{refused, refused, nil, refused}, []int{300, 301, 303, 603, 604}},
		"unanswered, bound, unanswered":     {5 * m, []error{unanswered, unanswered, ErrListBound, unanswered}, []int{300, 301, 303, 603, 604}},
		"unanswered past a ten second time": {10, []error{unanswered, unanswered, unanswered, unanswered, unanswered, unanswered}, []int{10, 11, 13, 17, 25, 35, 45}},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				w := newWatcher(&sync.Mutex{}, time.Duration(tc.period)*time.Second, steadyPace)
				began, last := time.Now(), make(chan struct{})
				var got []int
				w.start(func(context.Context) error {
					got = append(got, int(time.Since(began)/time.Second))
					if len(got) > len(tc.reads) {
						close(last)
						w.cancel()
						return nil
					}
					return tc.reads[len(got)-1]
				})
				<-last
				w.stop()
				if !slices.Equal(got, tc.want) {
					t.Errorf("read at %v, want %v", got, tc.want)
				}
			})
		})
	}
}

// TestAChangeIsReadAtOnce: a change is read without waiting for the period or
// for a wait after a failure, and changes that arrive during a read are read
// once, after it.
func TestAChangeIsReadAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWatcher(&sync.Mutex{}, time.Hour, steadyPace)
		began := time.Now()
		var got []time.Duration
		w.start(func(context.Context) error {
			got = append(got, time.Since(began))
			if len(got) == 1 {
				w.signal()
				w.signal()
				w.signal()
				time.Sleep(time.Minute)
			}
			return context.DeadlineExceeded
		})
		w.signal()
		time.Sleep(time.Minute + 500*time.Millisecond)
		w.signal()
		synctest.Wait()
		w.stop()
		if want := []time.Duration{0, time.Minute, time.Minute + 500*time.Millisecond}; !slices.Equal(got, want) {
			t.Errorf("read at %v, want %v", got, want)
		}
	})
}

// TestWhatIsTriedAgain: which failures of a read are lost, and tried again at
// once, and which are the upstream's answer that its list cannot be held.
func TestWhatIsTriedAgain(t *testing.T) {
	calling := func(err error) error { return fmt.Errorf("calling %q: %w", methodListTools, err) }
	for name, tc := range map[string]struct {
		err         error
		lost, unfit bool
	}{
		"no failure":               {nil, false, false},
		"no answer in time":        {context.DeadlineExceeded, true, false},
		"a closed connection":      {fmt.Errorf("%w: calling", mcp.ErrConnectionClosed), true, false},
		"a stream cut short":       {calling(errors.New("request terminated without response")), true, false},
		"the server unavailable":   {calling(&jsonrpc.Error{Code: -32005}), true, false},
		"the upstream's refusal":   {calling(&jsonrpc.Error{Code: -32603}), false, false},
		"a method it has not":      {calling(&jsonrpc.Error{Code: -32601}), false, false},
		"over the bound":           {fmt.Errorf("%w: more", ErrListBound), false, true},
		"a member of another kind": {calling(&json.UnmarshalTypeError{}), false, true},
		"no JSON":                  {calling(&json.SyntaxError{}), false, true},
	} {
		if lost, unfit := lost(tc.err), unfit(tc.err); lost != tc.lost || unfit != tc.unfit {
			t.Errorf("%s: lost %v and unfit %v, want %v and %v", name, lost, unfit, tc.lost, tc.unfit)
		}
	}
}

// TestTheListRefreshPeriod: a configuration that names no period is read every
// five minutes, and one that does as it says.
func TestTheListRefreshPeriod(t *testing.T) {
	for set, want := range map[time.Duration]time.Duration{0: 5 * time.Minute, time.Nanosecond: time.Nanosecond, time.Hour: time.Hour} {
		if got := (&Adapter{cfg: Config{ListRefresh: set}}).listRefresh(); got != want {
			t.Errorf("a period set to %v is %v, want %v", set, got, want)
		}
	}
}
