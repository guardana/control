package authzen

import (
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
)

// TestOnlyAnAbsentRequestIDIsReadUnderTheSetting: with the setting off an
// answer without the header is refused; with it on that answer is read and
// counted, and any header value but the one sent is refused and not counted.
func TestOnlyAnAbsentRequestIDIsReadUnderTheSetting(t *testing.T) {
	const allow, deny = `{"decision":true}`, `{"decision":false}`
	refused := core.ExternalAnswerRefused()
	cases := map[string]struct {
		allowed bool
		echo    []string
		body    string
		want    core.External
		counted uint64
	}{
		"absent on an allow, setting off":  {false, nil, allow, refused, 0},
		"absent on a denial, setting off":  {false, nil, deny, refused, 0},
		"absent on an allow":               {true, nil, allow, core.ExternalAllowed(), 1},
		"absent on a denial":               {true, nil, deny, core.ExternalDenied(), 1},
		"absent with an obligation":        {true, nil, `{"decision":true,"context":{"obligations":[{}]}}`, core.ExternalDeniedObligations(), 1},
		"absent on an unreadable allow":    {true, nil, `{"decision":true,"context":{"note":"x"}}`, refused, 0},
		"absent on no JSON":                {true, nil, `decision`, refused, 0},
		"returned":                         {true, []string{"req-0001"}, allow, core.ExternalAllowed(), 0},
		"empty":                            {true, []string{""}, allow, refused, 0},
		"only spaces":                      {true, []string{"  "}, allow, refused, 0},
		"another question's":               {true, []string{"req-0002"}, allow, refused, 0},
		"another question's on a denial":   {true, []string{"req-0002"}, deny, refused, 0},
		"another case":                     {true, []string{"REQ-0001"}, allow, refused, 0},
		"twice, the same":                  {true, []string{"req-0001", "req-0001"}, allow, refused, 0},
		"twice, another question's first":  {true, []string{"req-0002", "req-0001"}, allow, refused, 0},
		"twice, both empty":                {true, []string{"", ""}, allow, refused, 0},
		"twice in one value":               {true, []string{"req-0001, req-0001"}, allow, refused, 0},
		"another question's, another name": {true, []string{"req-0001", "req-0003"}, allow, refused, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := newPDP(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.Header()["X-Request-Id"] = tc.echo
				_, _ = io.WriteString(w, tc.body)
			})
			opts := options(p)
			opts.AllowMissingRequestID = tc.allowed
			c := client(t, opts)
			if got := c.Ask(within(t, 10*time.Second), envelope()); got != tc.want {
				t.Errorf("echo %q = %v, want %v", tc.echo, got, tc.want)
			}
			if got := c.Stats().WithoutRequestID; got != tc.counted {
				t.Errorf("%d answers counted as read without an identifier, want %d", got, tc.counted)
			}
		})
	}
}

// TestAnUnansweredAskIsNotCountedAsRead: a status that is no answer and an
// answer past the deadline carry no identifier either, and neither was read.
func TestAnUnansweredAskIsNotCountedAsRead(t *testing.T) {
	p := newPDP(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) })
	opts := options(p)
	opts.AllowMissingRequestID = true
	c := client(t, opts)
	if got := c.Ask(within(t, 10*time.Second), envelope()); got != core.ExternalUnavailable() {
		t.Errorf("a 500 = %v, want unavailable", got)
	}
	opts.Timeout = 50 * time.Millisecond
	late := client(t, opts)
	late.http.Transport = answersPastTheDeadline{status: http.StatusOK, header: http.Header{"Content-Type": {"application/json"}}, body: `{"decision":true}`}
	if got := late.Ask(within(t, 30*time.Second), envelope()); got != core.ExternalTimeout() {
		t.Errorf("an allow past the deadline = %v, want timeout", got)
	}
	var none *Client
	if n := c.Stats().WithoutRequestID + late.Stats().WithoutRequestID + none.Stats().WithoutRequestID; n != 0 {
		t.Errorf("%d answers counted as read without an identifier, want none", n)
	}
}

// connCounter is a decision point that returns no identifier and counts the
// connections it accepted, the requests each carried and their protocol.
type connCounter struct {
	url   string
	roots *x509.CertPool

	mu       sync.Mutex
	accepted int
	carried  map[string]int
	majors   map[int]int
}

// newConnCounter serves over TLS, offering HTTP/2, or over plaintext.
func newConnCounter(t *testing.T, echo, plaintext bool) *connCounter {
	t.Helper()
	d := &connCounter{carried: map[string]int{}, majors: map[int]int{}, roots: x509.NewCertPool()}
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		d.mu.Lock()
		d.carried[r.RemoteAddr]++
		d.majors[r.ProtoMajor]++
		d.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if echo {
			w.Header().Set("X-Request-ID", r.Header.Get("X-Request-ID"))
		}
		_, _ = io.WriteString(w, `{"decision":true}`)
	}))
	ts.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			d.mu.Lock()
			d.accepted++
			d.mu.Unlock()
		}
	}
	if plaintext {
		ts.Start()
	} else {
		ts.EnableHTTP2 = true
		ts.StartTLS()
		d.roots.AddCert(ts.Certificate())
	}
	t.Cleanup(ts.Close)
	d.url = ts.URL
	return d
}

// askAll asks two questions one after the other and then four at once.
func (d *connCounter) askAll(t *testing.T, missing bool) {
	t.Helper()
	c := client(t, Options{Identifier: d.url, Timeout: 10 * time.Second, InFlight: 4, RootCAs: d.roots,
		AllowPlaintext: strings.HasPrefix(d.url, "http://"), AllowMissingRequestID: missing})
	ctx := within(t, 30*time.Second)
	ask := func() {
		if got := c.Ask(ctx, envelope()); got != core.ExternalAllowed() {
			t.Errorf("ask = %v, want allowed", got)
		}
	}
	ask()
	ask()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(ask)
	}
	wg.Wait()
}

// TestQuestionsUnderTheSettingNeverShareAConnection: a server that keeps
// connections open, over plaintext or over TLS with HTTP/2 offered, accepts
// one connection per question, asked in turn and at once, each carrying one
// HTTP/1 request. With the setting off the same questions share, so the count
// can tell the two apart.
func TestQuestionsUnderTheSettingNeverShareAConnection(t *testing.T) {
	for _, c := range []struct {
		name      string
		plaintext bool
		// major is the protocol the questions share a connection over.
		major int
	}{{"TLS", false, 2}, {"plaintext", true, 1}} {
		t.Run(c.name, func(t *testing.T) {
			d := newConnCounter(t, false, c.plaintext)
			d.askAll(t, true)
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.accepted != 6 || len(d.carried) != 6 {
				t.Errorf("6 questions took %d accepted connections and arrived on %d, want 6 and 6", d.accepted, len(d.carried))
			}
			if d.majors[1] != 6 {
				t.Errorf("requests by protocol: %v, want 6 over HTTP/1", d.majors)
			}

			shared := newConnCounter(t, true, c.plaintext)
			shared.askAll(t, false)
			shared.mu.Lock()
			defer shared.mu.Unlock()
			if shared.accepted >= 6 || shared.majors[c.major] != 6 {
				t.Errorf("with the setting off 6 questions took %d connections, by protocol %v; want fewer than 6, over HTTP/%d", shared.accepted, shared.majors, c.major)
			}
		})
	}
}
