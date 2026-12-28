package authzen

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
)

// wire counts the connections a client dialled: how many, how many stood open
// at once, and the bytes the client took from them.
type wire struct {
	mu                 sync.Mutex
	dialled, most, got int
	conns              []*dialled
}

// open is how many connections are not closed yet; w.mu is held.
func (w *wire) open() int {
	w.conns = slices.DeleteFunc(w.conns, func(d *dialled) bool {
		select {
		case <-d.gone:
			return true
		default:
			return false
		}
	})
	return len(w.conns)
}

func (w *wire) read() (dialled, open, most, got int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.dialled, w.open(), w.most, w.got
}

// wired is one connection on a wire, over the one NetConn names.
type wired struct {
	net.Conn
	w *wire
}

func (c *wired) NetConn() net.Conn { return c.Conn }

func (c *wired) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.w.mu.Lock()
	defer c.w.mu.Unlock()
	c.w.got += n
	return n, err
}

// onWire has c dial through the wire returned.
func onWire(c *Client) *wire {
	w := &wire{}
	dial := c.transport.DialContext
	c.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		d, ok := conn.(*dialled)
		if !ok {
			return nil, fmt.Errorf("dialled a %T", conn)
		}
		w.mu.Lock()
		defer w.mu.Unlock()
		w.dialled++
		w.conns = append(w.conns, d)
		w.most = max(w.most, w.open())
		return &wired{Conn: conn, w: w}, nil
	}
	return w
}

// peer is what a client connects to, and counts the connections it has.
type peer struct {
	at             string
	mu             sync.Mutex
	accepted, open int
}

func (p *peer) add(accepted, open int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.accepted += accepted
	p.open += open
}

func (p *peer) read() (accepted, open int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.accepted, p.open
}

// newPeer listens on the loopback and runs serve on each connection, which is
// closed when serve returns or the test ends.
func newPeer(t *testing.T, serve func(conn net.Conn)) *peer {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &peer{at: l.Addr().String()}
	over, end := context.WithCancel(context.Background())
	t.Cleanup(func() {
		end()
		_ = l.Close()
	})
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			p.add(1, 1)
			go func() {
				defer p.add(0, -1)
				defer conn.Close() //nolint:errcheck // nothing to lose on close
				defer context.AfterFunc(over, func() { _ = conn.Close() })()
				serve(conn)
			}()
		}
	}()
	return p
}

// silent reads what comes and says nothing, until the client is gone.
func silent(conn net.Conn) { _, _ = io.Copy(io.Discard, conn) }

// speak answers every question on conn with what say writes, until a question
// does not come.
func speak(conn net.Conn, say func(conn net.Conn)) {
	br := bufio.NewReader(conn)
	for {
		req, err := http.ReadRequest(br)
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, req.Body)
		say(conn)
	}
}

// keepAlivePDP answers over HTTP/1.1 as say writes and lets the client end
// each connection. It returns its identifier.
func keepAlivePDP(t *testing.T, say func(conn net.Conn)) string {
	t.Helper()
	return "http://" + newPeer(t, func(conn net.Conn) { speak(conn, say) }).at
}

// TestAnAnswerRefusedUnreadEndsItsConnection: over HTTP/1.1, in the clear and
// under TLS, an answer whose body the client leaves unread takes its
// connection with it, so the transport does not read the rest to keep the
// connection. An answer read to its end, or with no body to read, leaves its
// connection to the next question.
func TestAnAnswerRefusedUnreadEndsItsConnection(t *testing.T) {
	const allow = `{"decision":true}`
	refused, unavailable := core.ExternalAnswerRefused(), core.ExternalUnavailable()
	named := func(name, value, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Request-ID", r.Header.Get("X-Request-ID"))
			w.Header().Set(name, value)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			_, _ = io.WriteString(w, body)
		}
	}
	status := func(code int, location, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", location)
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(code)
			_, _ = io.WriteString(w, body)
		}
	}
	for name, tc := range map[string]struct {
		first http.HandlerFunc
		want  core.External
		kept  bool
	}{
		"an encoded answer":              {named("Content-Encoding", "br", allow), refused, false},
		"an answer that is not JSON":     {named("Content-Type", "text/plain", allow), refused, false},
		"an answer to another question":  {named("X-Request-ID", "req-0002", allow), refused, false},
		"an answer over the bound":       {named("X-Long", "yes", allow+strings.Repeat(" ", maxAnswerBytes)), refused, false},
		"a 503 with a body":              {status(http.StatusServiceUnavailable, "/elsewhere", allow), unavailable, false},
		"a redirect with a body":         {status(http.StatusTemporaryRedirect, "/elsewhere", allow), unavailable, false},
		"a redirect to no URL":           {status(http.StatusTemporaryRedirect, "http://%zz/", allow), unavailable, false},
		"an allow":                       {answer(allow), core.ExternalAllowed(), true},
		"an answer read and refused":     {answer(`{"decision":"yes"}`), refused, true},
		"an encoded answer with no body": {named("Content-Encoding", "br", ""), refused, true},
		"a 503 with no body":             {status(http.StatusServiceUnavailable, "/elsewhere", ""), unavailable, true},
	} {
		for transport, start := range map[string]func(*testing.T, http.HandlerFunc) *pdp{"plaintext": newPlainPDP, "TLS": newPDP} {
			t.Run(name+"/"+transport, func(t *testing.T) {
				var once sync.Once
				p := start(t, func(w http.ResponseWriter, r *http.Request) {
					handle := answer(allow)
					once.Do(func() { handle = tc.first })
					handle(w, r)
				})
				opts := options(p)
				opts.AllowPlaintext = transport == "plaintext"
				c := client(t, opts)
				w := onWire(c)
				ctx := within(t, opts.Timeout)
				if got := c.Ask(ctx, envelope()); got != tc.want || ctx.Err() != nil {
					t.Fatalf("the first ask = %v with the deadline %v, want %v before it", got, ctx.Err(), tc.want)
				}
				if _, open, _, _ := w.read(); open == 1 != tc.kept {
					t.Errorf("%d connection(s) open once the ask returned, want kept %t", open, tc.kept)
				}
				if got := c.Ask(within(t, 10*time.Second), envelope()); got != core.ExternalAllowed() {
					t.Errorf("the next ask = %v, want allowed", got)
				}
				if dialled, _, _, _ := w.read(); dialled == 1 != tc.kept {
					t.Errorf("two asks used %d connection(s), want the first kept %t", dialled, tc.kept)
				}
			})
		}
	}
}

// TestMetadataRefusedUnreadEndsItsConnection is
// TestAnAnswerRefusedUnreadEndsItsConnection for the metadata.
func TestMetadataRefusedUnreadEndsItsConnection(t *testing.T) {
	for name, tc := range map[string]struct {
		codings []string
		open    int
	}{"encoded": {[]string{"br"}, 0}, "read": {nil, 1}} {
		t.Run(name, func(t *testing.T) {
			p := newPDP(t, labelled(tc.codings, `{}`))
			c := client(t, options(p))
			w := onWire(c)
			c.CheckDiscovery(within(t, 10*time.Second))
			if _, open, _, _ := w.read(); open != tc.open {
				t.Errorf("%d connection(s) open once the check returned, want %d", open, tc.open)
			}
		})
	}
}

// TestARefusalOverHTTP2KeepsTheConnection: over HTTP/2 a refused answer ends
// its stream, before the deadline, and leaves the connection, which carries
// the other questions, open.
func TestARefusalOverHTTP2KeepsTheConnection(t *testing.T) {
	var proto atomic.Int64
	c := client(t, options(newH2PDP(t, &proto, labelled([]string{"br"}, `{"decision":true}`))))
	w := onWire(c)
	ctx := within(t, 5*time.Second)
	for range 3 {
		if got := c.Ask(ctx, envelope()); got != core.ExternalAnswerRefused() || ctx.Err() != nil {
			t.Fatalf("an encoded answer = %v with the deadline %v, want answer refused before it", got, ctx.Err())
		}
	}
	if dialled, open, _, _ := w.read(); dialled != 1 || open != 1 || proto.Load() != 2 {
		t.Errorf("three asks over HTTP/%d used %d connections and left %d open, want one over HTTP/2, left open", proto.Load(), dialled, open)
	}
}

// TestNoRefusedAnswerIsDrained: a refused answer that arrived whole in one
// read is the one a transport drains at once and keeps the connection of. A
// client that closes the body before the transport has seen the question end
// leaves it to pick, so it takes many questions to show one drained.
func TestNoRefusedAnswerIsDrained(t *testing.T) {
	const asks = 5000
	c := client(t, rawOptions("http://127.0.0.1:1", false))
	encoded := rawHeaders("X-Request-ID: req-0001", "Content-Encoding: br")
	c.transport.DialContext = dialledBy(func(context.Context, string, string) (net.Conn, error) {
		near, far := net.Pipe()
		go func() {
			defer far.Close() //nolint:errcheck // a pipe's close cannot fail
			speak(far, func(conn net.Conn) { _, _ = io.WriteString(conn, encoded) })
		}()
		return near, nil
	})
	w := onWire(c)
	for range asks {
		if got := c.Ask(context.Background(), envelope()); got != core.ExternalAnswerRefused() {
			t.Fatalf("an encoded answer = %v, want answer refused", got)
		}
	}
	if dialled, open, most, _ := w.read(); dialled != asks || open != 0 || most != 1 {
		t.Errorf("%d refused answers came on %d connections, %d open at once and %d at the end; want one each and none left",
			asks, dialled, most, open)
	}
}

// TestAConnectionTheTransportKeepsIsClosedAtTheDeadline: a connection the
// transport has not closed by the question's deadline is closed then, so no
// ask waits on it longer and none outlives its ask.
func TestAConnectionTheTransportKeepsIsClosedAtTheDeadline(t *testing.T) {
	near, far := net.Pipe()
	t.Cleanup(func() { _ = far.Close() })
	// Nobody reads the other end, so a write to a connection left open would
	// wait for good.
	if err := near.SetWriteDeadline(time.Now().Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	d := &dialled{Conn: near, gone: make(chan struct{})}
	ended := make(chan struct{})
	go func() {
		d.ended(within(t, 20*time.Millisecond))
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting for the transport past the deadline")
	}
	if _, err := near.Write([]byte("x")); !errors.Is(err, io.ErrClosedPipe) {
		t.Errorf("a write to the connection past the deadline = %v, want it closed", err)
	}
}

// pour writes an answer refused by its headers and then its body, up to total
// bytes, until the client is gone, and returns what it got rid of.
func pour(conn net.Conn, total int) int {
	if tcp, ok := conn.(*net.TCPConn); !ok || tcp.SetWriteBuffer(16<<10) != nil {
		return 0
	}
	block := bytes.Repeat([]byte("z"), 4096)
	copy(block, fmt.Sprintf("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nX-Request-ID: req-0001\r\n"+
		"Content-Encoding: br\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n", total))
	n := 0
	for n < total {
		m, err := conn.Write(block)
		n += m
		if err != nil {
			break
		}
	}
	return n
}

// smallReads has c's sockets hold little that c has not read.
func smallReads(c *Client) {
	dial := c.transport.DialContext
	c.transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		d, ok := conn.(*dialled)
		if !ok {
			return nil, fmt.Errorf("dialled a %T", conn)
		}
		tcp, ok := d.Conn.(*net.TCPConn)
		if !ok {
			return nil, fmt.Errorf("dialled a %T, want TCP", d.Conn)
		}
		return conn, tcp.SetReadBuffer(16 << 10)
	}
}

// TestARefusedBodyIsNotTaken: of an answer refused by its headers the client
// takes no more than the 4096 bytes its first read asks for, and a decision
// point that goes on writing gets rid of 128 KiB at most, what the two
// sockets hold.
func TestARefusedBodyIsNotTaken(t *testing.T) {
	const firstRead, mostSent = 4096, 128 << 10
	sent := make(chan int, 1)
	c := client(t, rawOptions(keepAlivePDP(t, func(conn net.Conn) { sent <- pour(conn, 8<<20) }), false))
	smallReads(c)
	w := onWire(c)
	if got := c.Ask(within(t, 10*time.Second), envelope()); got != core.ExternalAnswerRefused() {
		t.Errorf("an encoded answer that does not end = %v, want answer refused", got)
	}
	select {
	case n := <-sent:
		if n < firstRead || n > mostSent {
			t.Errorf("the decision point got rid of %d bytes of a refused answer, want %d to %d", n, firstRead, mostSent)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the decision point is still sending a refused answer")
	}
	if _, _, _, got := w.read(); got > firstRead {
		t.Errorf("the client took %d bytes of a refused answer from its connection, want at most %d", got, firstRead)
	}
}

// eventually waits up to six seconds for done: the second a connection may
// outlast its question's timeout, and room for a machine under load.
func eventually(done func() bool) bool {
	for start := time.Now(); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 6*time.Second {
			return false
		}
	}
	return true
}

// askAll asks asks questions through c, inFlight at a time, until one is not
// answered with want.
func askAll(t *testing.T, c *Client, asks, inFlight int, want core.External) {
	t.Helper()
	var asking sync.WaitGroup
	for range inFlight {
		asking.Go(func() {
			for n := range asks / inFlight {
				if got := c.Ask(context.Background(), envelope()); got != want {
					t.Errorf("ask %d = %v, want %v", n, got, want)
					return
				}
			}
		})
	}
	asking.Wait()
}

// TestNoMoreConnectionsThanQuestionsInFlight: a decision point that never
// finishes an answer has one connection for each question the client may have
// in flight and no other, and the client keeps none of them. That holds
// whether the answer is refused, trickles past the deadline or never starts,
// and where the connection is accepted and never gets as far as a question: a
// silent TLS handshake, a proxy that does not answer CONNECT, and a tunnel
// with nothing behind it. The last three are timeouts by name, and their
// connections are closed a second and the timeout after they were begun.
func TestNoMoreConnectionsThanQuestionsInFlight(t *testing.T) {
	const head = "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nX-Request-ID: req-0001\r\nContent-Length: 100\r\n"
	says := func(text string) func(net.Conn) {
		return func(conn net.Conn) { speak(conn, func(conn net.Conn) { _, _ = io.WriteString(conn, text) }) }
	}
	tunnel := func(conn net.Conn) {
		if _, err := http.ReadRequest(bufio.NewReader(conn)); err == nil {
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
			silent(conn)
		}
	}
	plain := func(o *Options, at string) { o.Identifier = "http://" + at }
	overTLS := func(o *Options, at string) { o.Identifier, o.AllowPlaintext = "https://"+at, false }
	proxied := func(o *Options, at string) {
		o.Identifier, o.AllowPlaintext, o.Proxy = "https://127.0.0.1:1", false, "http://"+at
	}
	for name, tc := range map[string]struct {
		serve   func(net.Conn)
		set     func(o *Options, at string)
		timeout time.Duration
		asks    int
		want    core.External
		// anew is whether each question has a connection of its own.
		anew bool
	}{
		"an encoded answer":                     {says(head + "Content-Encoding: br\r\n\r\nz"), plain, 5 * time.Second, 60, core.ExternalAnswerRefused(), true},
		"a redirect to no URL":                  {says("HTTP/1.1 307 No\r\nLocation: http://%zz/\r\nContent-Length: 100\r\n\r\nz"), plain, 5 * time.Second, 60, core.ExternalUnavailable(), true},
		"an answer that does not end":           {says(head + "\r\n{"), plain, 20 * time.Millisecond, 60, core.ExternalTimeout(), true},
		"an answer that does not come":          {says(""), plain, 20 * time.Millisecond, 60, core.ExternalTimeout(), true},
		"a TLS handshake that is not answered":  {silent, overTLS, 10 * time.Millisecond, 201, core.ExternalTimeout(), false},
		"a CONNECT that is not answered":        {silent, proxied, 10 * time.Millisecond, 201, core.ExternalTimeout(), false},
		"a tunnel with no handshake at its end": {tunnel, proxied, 10 * time.Millisecond, 201, core.ExternalTimeout(), false},
	} {
		for _, inFlight := range []int{1, 3} {
			t.Run(fmt.Sprintf("%s/%d", name, inFlight), func(t *testing.T) {
				p := newPeer(t, tc.serve)
				opts := Options{AllowPlaintext: true, Timeout: tc.timeout, InFlight: inFlight}
				tc.set(&opts, p.at)
				c := client(t, opts)
				w := onWire(c)
				before := runtime.NumGoroutine()
				askAll(t, c, tc.asks, inFlight, tc.want)
				atLeast := 1
				if tc.anew {
					atLeast = inFlight + 1
				}
				if dialled, _, most, _ := w.read(); most > inFlight || dialled < atLeast {
					t.Errorf("%d asks, %d in flight: %d connections, %d open at once; want at least %d, and at most %d at once",
						tc.asks, inFlight, dialled, most, atLeast, inFlight)
				}
				if !eventually(func() bool { _, open := p.read(); return open == 0 && runtime.NumGoroutine() <= before }) {
					accepted, open := p.read()
					t.Errorf("of %d connections accepted %d are still open, with %d goroutines where %d ran before the asks",
						accepted, open, runtime.NumGoroutine(), before)
				}
			})
		}
	}
}

// slowTLS answers a CONNECT when proxied, then a TLS handshake, then each
// question with an allow, and is late with each step.
func slowTLS(cfg *tls.Config, proxied bool, late time.Duration) func(net.Conn) {
	return func(conn net.Conn) {
		if proxied {
			if _, err := http.ReadRequest(bufio.NewReader(conn)); err != nil {
				return
			}
			time.Sleep(late)
			_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\n\r\n")
		}
		time.Sleep(late)
		speak(tls.Server(conn, cfg), func(conn net.Conn) {
			time.Sleep(late)
			allow := rawHeaders("X-Request-ID: req-0001")
			_, _ = io.WriteString(conn, allow[:len(allow)-1])
			time.Sleep(late)
			_, _ = io.WriteString(conn, allow[len(allow)-1:])
		})
	}
}

// TestASlowConnectionIsNotCut: a decision point slow at every step, but
// within the timeout, is answered from, and its connection carries the next
// questions past the time it had to be made in, over HTTP/1.1 and HTTP/2.
func TestASlowConnectionIsNotCut(t *testing.T) {
	const late, timeout = 100 * time.Millisecond, 1500 * time.Millisecond
	cert := newPDP(t, answer("{}"))
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: cert.TLS.Certificates}
	var proto atomic.Int64
	h2 := newH2PDP(t, &proto, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(late)
		answer(`{"decision":true}`)(w, r)
	})
	for name, tc := range map[string]struct {
		pdp     *pdp
		serve   func(net.Conn)
		proxied bool
	}{
		"direct":  {cert, slowTLS(cfg, false, late), false},
		"proxied": {cert, slowTLS(cfg, true, late), true},
		"h2":      {h2, lateTo(h2.Listener.Addr().String(), late), false},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPeer(t, tc.serve)
			opts := options(tc.pdp)
			opts.Identifier, opts.Timeout, opts.InFlight = "https://"+p.at, timeout, 1
			if tc.proxied {
				opts.Identifier, opts.Proxy = "https://127.0.0.1:1", "http://"+p.at
			}
			c := client(t, opts)
			for start := time.Now(); time.Since(start) < timeout+connectMargin+late; {
				if got := c.Ask(context.Background(), envelope()); got != core.ExternalAllowed() {
					t.Fatalf("an ask %v after the first = %v, want allowed", time.Since(start), got)
				}
			}
			if accepted, _ := p.read(); accepted != 1 {
				t.Errorf("the asks used %d connections, want one", accepted)
			}
			if tc.pdp == h2 && proto.Load() != 2 {
				t.Errorf("the asks came over HTTP/%d, want HTTP/2", proto.Load())
			}
		})
	}
}

// lateTo carries a connection to the server at address and back, and is late
// with taking it there.
func lateTo(address string, late time.Duration) func(net.Conn) {
	return func(conn net.Conn) {
		time.Sleep(late)
		server, err := net.Dial("tcp", address)
		if err != nil {
			return
		}
		defer server.Close() //nolint:errcheck // nothing to lose on close
		go func() {
			_, _ = io.Copy(server, conn)
			_ = server.Close()
		}()
		_, _ = io.Copy(conn, server)
	}
}

// TestASpareConnectionEndsWithItsQuestion: a question can be handed the
// connection another has finished with while its own is still in a handshake.
// Its own is closed all the same when it is not made in time, and the one it
// was handed is kept.
func TestASpareConnectionEndsWithItsQuestion(t *testing.T) {
	cert := newPDP(t, answer("{}"))
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: cert.TLS.Certificates}
	var accepted atomic.Int64
	second := make(chan struct{})
	p := newPeer(t, func(conn net.Conn) {
		n := accepted.Add(1)
		if n == 2 {
			close(second)
		}
		if n > 1 {
			silent(conn)
			return
		}
		speak(tls.Server(conn, cfg), func(conn net.Conn) {
			<-second
			_, _ = io.WriteString(conn, rawHeaders("X-Request-ID: req-0001"))
		})
	})
	opts := options(cert)
	opts.Identifier, opts.InFlight, opts.Timeout = "https://"+p.at, 2, 2*time.Second
	c := client(t, opts)
	w := onWire(c)
	askAll(t, c, 2, 2, core.ExternalAllowed())
	if dialled, _, _, _ := w.read(); dialled != 2 {
		t.Errorf("two questions dialled %d connections, want 2", dialled)
	}
	if !eventually(func() bool { _, open := p.read(); return open == 1 }) {
		_, open := p.read()
		t.Errorf("%d connections are open at the decision point, want 1", open)
	}
	if got := c.Ask(context.Background(), envelope()); got != core.ExternalAllowed() {
		t.Errorf("an ask after the spare connection went = %v, want allowed", got)
	}
	if dialled, _, _, _ := w.read(); dialled != 2 {
		t.Errorf("an ask after the spare connection went dialled again, %d connections in all, want 2", dialled)
	}
}

// TestASlowHandshakeIsNotStartedAnew: where one connection answers faster
// than another can be made, questions are answered on the first and the
// handshakes under way go on, so there is not one for each question, and
// never more connections than questions in flight.
func TestASlowHandshakeIsNotStartedAnew(t *testing.T) {
	const inFlight = 4
	cert := newPDP(t, answer("{}"))
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: cert.TLS.Certificates}
	var once sync.Once
	opts := options(cert)
	opts.Identifier, opts.InFlight, opts.Timeout = "https://127.0.0.1:1", inFlight, 30*time.Second
	c := client(t, opts)
	c.transport.DialContext = dialledBy(func(context.Context, string, string) (net.Conn, error) {
		near, far := net.Pipe()
		late := 200 * time.Millisecond
		once.Do(func() { late = 0 })
		go func() {
			defer far.Close() //nolint:errcheck // a pipe's close cannot fail
			time.Sleep(late)
			speak(tls.Server(far, cfg), func(conn net.Conn) {
				time.Sleep(time.Millisecond)
				_, _ = io.WriteString(conn, rawHeaders("X-Request-ID: req-0001"))
			})
		}()
		return near, nil
	})
	w := onWire(c)
	askAll(t, c, 400, inFlight, core.ExternalAllowed())
	if dialled, _, _, _ := w.read(); dialled > inFlight {
		t.Errorf("400 questions, %d in flight, dialled %d connections, want at most %d", inFlight, dialled, inFlight)
	}
}

// TestAConnectionLostIsReplaced: a connection that is gone leaves its place
// to a new one, over HTTP/1.1 and HTTP/2, more often than the client may have
// connections at once. A question sent as its connection goes is unanswered,
// so each round asks until one is.
func TestAConnectionLostIsReplaced(t *testing.T) {
	const inFlight, rounds = 2, 6
	for _, h2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("h2=%t", h2), func(t *testing.T) {
			var proto atomic.Int64
			start := func(handle http.HandlerFunc) *pdp { return newPDP(t, handle) }
			if h2 {
				start = func(handle http.HandlerFunc) *pdp { return newH2PDP(t, &proto, handle) }
			}
			p := start(answer(`{"decision":true}`))
			opts := options(p)
			opts.InFlight, opts.Timeout = inFlight, time.Second
			c := client(t, opts)
			w := onWire(c)
			for range rounds {
				var asking sync.WaitGroup
				for range inFlight {
					asking.Go(func() { c.Ask(context.Background(), envelope()) })
				}
				asking.Wait()
				if !eventually(func() bool { return c.Ask(context.Background(), envelope()) == core.ExternalAllowed() }) {
					t.Fatal("no ask was answered after the connections went")
				}
				p.CloseClientConnections()
				if !eventually(func() bool { _, open, _, _ := w.read(); return open == 0 }) {
					t.Fatal("the client kept a connection the decision point closed")
				}
			}
			if dialled, _, most, _ := w.read(); dialled < rounds || most > inFlight {
				t.Errorf("%d connections, %d at once; want at least %d and at most %d", dialled, most, rounds, inFlight)
			}
		})
	}
}

// TestAConnectionSlowerThanTheTimeoutIsMade: a connection that takes longer
// to make than a question may wait is a timeout for that question and there
// for a later one.
func TestAConnectionSlowerThanTheTimeoutIsMade(t *testing.T) {
	const timeout, late = 400 * time.Millisecond, 700 * time.Millisecond
	cert := newPDP(t, answer("{}"))
	cfg := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: cert.TLS.Certificates}
	p := newPeer(t, func(conn net.Conn) {
		time.Sleep(late)
		speak(tls.Server(conn, cfg), func(conn net.Conn) { _, _ = io.WriteString(conn, rawHeaders("X-Request-ID: req-0001")) })
	})
	opts := options(cert)
	opts.Identifier, opts.Timeout, opts.InFlight = "https://"+p.at, timeout, 1
	c := client(t, opts)
	if got := c.Ask(context.Background(), envelope()); got != core.ExternalTimeout() {
		t.Errorf("an ask with a handshake of %v and a timeout of %v = %v, want timeout", late, timeout, got)
	}
	if !eventually(func() bool { return c.Ask(context.Background(), envelope()) == core.ExternalAllowed() }) {
		t.Error("no later ask was answered")
	}
}

// TestAnAttemptToConnectIsLimited: an attempt still under way at its limit is
// given up, and a connection made too late is of no use.
func TestAnAttemptToConnectIsLimited(t *testing.T) {
	near, far := net.Pipe()
	// The read below ends with this where the connection has no deadline.
	closing := time.AfterFunc(5*time.Second, func() { _ = far.Close() })
	t.Cleanup(func() {
		closing.Stop()
		_ = far.Close()
	})
	conn, err := limited(20*time.Millisecond, func(ctx context.Context, _, _ string) (net.Conn, error) {
		select {
		case <-ctx.Done():
			return near, nil
		case <-time.After(5 * time.Second):
			return nil, errors.New("the attempt was not given up")
		}
	})(context.Background(), "tcp", "127.0.0.1:1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Errorf("a read from a connection made too late = %v, want its deadline passed", err)
	}
}

// closes counts the closes of a question's body.
type closes struct {
	io.Reader
	n atomic.Int64
}

func (b *closes) Close() error {
	b.n.Add(1)
	return nil
}

// TestTheQuestionsBodyIsClosed: the body of a question is closed whether it
// was answered, redirected or never sent.
func TestTheQuestionsBodyIsClosed(t *testing.T) {
	redirect := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "http://%zz/")
		w.WriteHeader(http.StatusTemporaryRedirect)
	}
	gone := newPlainPDP(t, answer("{}"))
	gone.Close()
	for name, p := range map[string]*pdp{"answered": newPlainPDP(t, answer("{}")), "redirected": newPlainPDP(t, redirect), "not sent": gone} {
		t.Run(name, func(t *testing.T) {
			opts := rawOptions(p.URL, false)
			c := client(t, opts)
			body := &closes{Reader: strings.NewReader("{}")}
			req, err := http.NewRequestWithContext(within(t, opts.Timeout), http.MethodPost, p.URL, body)
			if err != nil {
				t.Fatal(err)
			}
			_, release, err := c.send(req)
			if err == nil {
				release()
			}
			if (err != nil) != (name == "not sent") {
				t.Errorf("send = %v", err)
			}
			if !eventually(func() bool { return body.n.Load() > 0 }) {
				t.Error("the question's body was not closed")
			}
		})
	}
}

// TestAProtocolSwitchIsNoAnswer: a decision point that switches protocols
// hands its connection to the client, which closes it at once rather than
// waiting for the transport to.
func TestAProtocolSwitchIsNoAnswer(t *testing.T) {
	id := keepAlivePDP(t, func(conn net.Conn) {
		_, _ = io.WriteString(conn, "HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: other\r\n\r\n")
	})
	opts := rawOptions(id, false)
	opts.Timeout = 20 * time.Second
	c := client(t, opts)
	w := onWire(c)
	ctx := within(t, 20*time.Second)
	if got := c.Ask(ctx, envelope()); got != core.ExternalUnavailable() || ctx.Err() != nil {
		t.Errorf("a switch of protocols = %v with the deadline %v, want unavailable before it", got, ctx.Err())
	}
	if _, open, _, _ := w.read(); open != 0 {
		t.Errorf("%d connection(s) open once the ask returned, want none", open)
	}
}
