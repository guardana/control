package mcp

import (
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

const openBody = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`

// library stands in for the library's handler: it lists a session for each
// open, names it in the answer, and keeps it. X-Hold holds a request at one
// of the moments the cap has to tell apart.
type library struct {
	mu      sync.Mutex
	ids     []string
	minted  int
	reached chan struct{}
	release chan struct{}
}

func newLibrary() *library {
	return &library{reached: make(chan struct{}), release: make(chan struct{})}
}

func (l *library) live() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ids)
}

func (l *library) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hold := func(at string) {
		if r.Header.Get("X-Hold") == at {
			close(l.reached)
			<-l.release
		}
	}
	hold("before listed")
	l.mu.Lock()
	l.minted++
	id := "s" + strconv.Itoa(l.minted)
	l.ids = append(l.ids, id)
	l.mu.Unlock()
	hold("before answered")
	w.Header().Set(sessionHeader, id)
	w.WriteHeader(http.StatusOK)
	hold("answered")
}

// keepOnly drops every session but the ones named.
func (l *library) keepOnly(ids ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.ids = ids
}

func newCap(limit int, l *library) *sessionCap {
	return &sessionCap{limit: limit, live: l.live, refused: &atomic.Int64{}}
}

// serveOpen sends h one open, held in the library at the moment hold names.
func serveOpen(h http.Handler, hold string) int {
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(openBody))
	req.Header.Set("X-Hold", hold)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec.Code
}

// holdOpen sends h one open, waits until l holds it at the moment hold names,
// and returns where its status arrives.
func holdOpen(t *testing.T, h http.Handler, l *library, hold string) <-chan int {
	t.Helper()
	code := make(chan int, 1)
	go func() { code <- serveOpen(h, hold) }()
	select {
	case <-l.reached:
	case got := <-code:
		t.Fatalf("the open to hold was answered %d before the library held it", got)
	}
	return code
}

// TestAnOpenHoldsOnePlaceAtEveryMoment: beside one live session, an open held
// before the library lists its session, after that and before its answer, or
// once its answer has begun, is one place under a cap of three: one more open
// is served and the next refused.
func TestAnOpenHoldsOnePlaceAtEveryMoment(t *testing.T) {
	for _, moment := range []string{"before listed", "before answered", "answered"} {
		t.Run(moment, func(t *testing.T) { holdOneOpen(t, moment) })
	}
}

func holdOneOpen(t *testing.T, moment string) {
	t.Helper()
	l := newLibrary()
	c := newCap(3, l)
	h := c.handler(l)
	if got := serveOpen(h, ""); got != http.StatusOK {
		t.Fatalf("the first open: %d", got)
	}
	first := holdOpen(t, h, l, moment)
	if got := serveOpen(h, ""); got != http.StatusOK {
		t.Errorf("a third open of three: %d, want 200", got)
	}
	if got := serveOpen(h, ""); got != http.StatusServiceUnavailable {
		t.Errorf("a fourth open of three: %d, want 503", got)
	}
	close(l.release)
	if got := <-first; got != http.StatusOK {
		t.Errorf("the open held in flight: %d", got)
	}
	if n := c.refused.Load(); n != 1 {
		t.Errorf("%d refusals counted, want 1", n)
	}
}

// TestASessionNobodyOpenedIsCounted: a session the library lists and no
// request is known to have opened takes a place all the same.
func TestASessionNobodyOpenedIsCounted(t *testing.T) {
	l := newLibrary()
	l.keepOnly("x", "y")
	h := newCap(2, l).handler(l)
	if got := serveOpen(h, ""); got != http.StatusServiceUnavailable {
		t.Errorf("an open with two of two listed: %d, want 503", got)
	}
	l.keepOnly("x")
	if got := serveOpen(h, ""); got != http.StatusOK {
		t.Errorf("an open with one of two listed: %d, want 200", got)
	}
}

// TestSessionsNobodyOpenedAreCountedBesideAnOpenInFlight: two listed sessions
// no request opened and one open the library has not listed yet are three
// places, whichever came first, so under a cap of three the next is refused.
func TestSessionsNobodyOpenedAreCountedBesideAnOpenInFlight(t *testing.T) {
	for name, listedFirst := range map[string]bool{"listed before the open": true, "listed after it": false} {
		t.Run(name, func(t *testing.T) {
			l := newLibrary()
			if listedFirst {
				l.keepOnly("x", "y")
			}
			h := newCap(3, l).handler(l)
			first := holdOpen(t, h, l, "before listed")
			l.keepOnly("x", "y")
			if got := serveOpen(h, ""); got != http.StatusServiceUnavailable {
				t.Errorf("a fourth place of three: %d, want 503", got)
			}
			close(l.release)
			if got := <-first; got != http.StatusOK {
				t.Errorf("the open held in flight: %d", got)
			}
			if n := len(l.live()); n != 3 {
				t.Errorf("%d sessions listed under a cap of three, want 3", n)
			}
			l.keepOnly("x")
			for i, want := range []int{http.StatusOK, http.StatusOK, http.StatusServiceUnavailable} {
				if got := serveOpen(h, ""); got != want {
					t.Errorf("open %d once one session was left: %d, want %d", i+1, got, want)
				}
			}
		})
	}
}

// TestASessionNobodyOpenedPassesForAnOpenInFlight: a session no request opened,
// listed while an open the library has not listed yet is in flight, is taken
// for that open's. Under a cap of two one more open is served and no other,
// and once the opens return every listed session holds a place.
func TestASessionNobodyOpenedPassesForAnOpenInFlight(t *testing.T) {
	l := newLibrary()
	h := newCap(2, l).handler(l)
	first := holdOpen(t, h, l, "before listed")
	l.keepOnly("x")
	for i, want := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		if got := serveOpen(h, ""); got != want {
			t.Errorf("open %d beside the one in flight: %d, want %d", i+1, got, want)
		}
	}
	close(l.release)
	if got := <-first; got != http.StatusOK {
		t.Errorf("the open held in flight: %d", got)
	}
	if n := len(l.live()); n != 3 {
		t.Errorf("%d sessions listed, want the cap of two and the one open that was in flight", n)
	}
	if got := serveOpen(h, ""); got != http.StatusServiceUnavailable {
		t.Errorf("an open with three listed and none in flight: %d, want 503", got)
	}
	l.keepOnly("x")
	for i, want := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		if got := serveOpen(h, ""); got != want {
			t.Errorf("open %d once only the session nobody opened was left: %d, want %d", i+1, got, want)
		}
	}
}

// TestARequestGivesItsPlaceBackOnce: whatever an answer writes, and when it
// writes nothing or its handler unwinds, its place is given back once.
func TestARequestGivesItsPlaceBackOnce(t *testing.T) {
	for name, answer := range map[string]http.HandlerFunc{
		"an answer written in full": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set(sessionHeader, "s1")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("{"))
			_ = http.NewResponseController(w).Flush()
			_, _ = w.Write([]byte("}"))
		},
		"an answer that names no session": func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusAccepted) },
		"no answer at all":                func(http.ResponseWriter, *http.Request) {},
		"a handler that never returns":    func(http.ResponseWriter, *http.Request) { runtime.Goexit() },
	} {
		c := newCap(1, newLibrary())
		h := c.handler(answer)
		for i := range 3 {
			if got := serveUnwound(h); got == http.StatusServiceUnavailable {
				t.Errorf("%s: request %d found no place", name, i+1)
			}
		}
		if c.serving != 0 {
			t.Errorf("%s: %d requests still counted after three were served, want 0", name, c.serving)
		}
	}
}

// serveUnwound is serveOpen on a goroutine of its own, which the handler may
// end; the status is then 0.
func serveUnwound(h http.Handler) int {
	code := make(chan int, 1)
	go func() {
		defer close(code)
		code <- serveOpen(h, "")
	}()
	return <-code
}

// TestAClosedSessionIsForgotten: the cap remembers no session the library no
// longer lists, so sessions opened and closed for ever cost it nothing.
func TestAClosedSessionIsForgotten(t *testing.T) {
	l := newLibrary()
	c := newCap(1, l)
	h := c.handler(l)
	for range 5 {
		if got := serveOpen(h, ""); got != http.StatusOK {
			t.Fatalf("an open with none live: %d", got)
		}
		l.keepOnly()
	}
	if n := len(c.opened); n != 1 {
		t.Errorf("%d sessions remembered after five were opened and closed, want the last one", n)
	}
}
