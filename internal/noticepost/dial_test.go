package noticepost

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// answers is a Lookup of fixed addresses, whatever the name.
func answers(addrs ...string) Option {
	return WithLookup(func(context.Context, string) ([]netip.Addr, error) {
		var out []netip.Addr
		for _, a := range addrs {
			out = append(out, netip.MustParseAddr(a))
		}
		return out, nil
	})
}

// listen is the port of a listener on 127.0.0.1. Its backlog completes a
// connection nobody accepts.
func listen(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	mustDo(t, err)
	t.Cleanup(func() { _ = l.Close() })
	_, port, err := net.SplitHostPort(l.Addr().String())
	mustDo(t, err)
	return port
}

// TestAPlainDialReachesOnlyLoopback: every address a name resolves to has to
// be loopback, so one elsewhere beside a loopback one refuses the name before
// the first is dialled; an address given as itself is held to the same rule.
func TestAPlainDialReachesOnlyLoopback(t *testing.T) {
	port := listen(t)
	for name, c := range map[string]struct {
		host string
		to   []string
		want error
	}{
		"a name on loopback":           {"receiver.test", []string{"127.0.0.1"}, nil},
		"a mapped loopback address":    {"receiver.test", []string{"::ffff:127.0.0.1"}, nil},
		"loopback as itself":           {"127.0.0.1", nil, nil},
		"a loopback name elsewhere":    {"localhost", []string{"192.0.2.1"}, ErrNotLoopback},
		"loopback first, then another": {"receiver.test", []string{"127.0.0.1", "192.0.2.1"}, ErrNotLoopback},
		"a mapped address elsewhere":   {"receiver.test", []string{"::ffff:192.0.2.1"}, ErrNotLoopback},
		"an address elsewhere":         {"192.0.2.1", nil, ErrNotLoopback},
	} {
		conn, err := NewDialer(true, answers(c.to...)).DialContext(t.Context(), "tcp", net.JoinHostPort(c.host, port))
		if !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
			t.Errorf("%s: DialContext = %v, want %v", name, err, c.want)
		}
		if conn != nil {
			mustDo(t, conn.Close())
		}
	}
}

// TestADialThatIsNotPlainIsNotHeldToLoopback: its context is done, so the
// dial ends there and not over the address.
func TestADialThatIsNotPlainIsNotHeldToLoopback(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err := NewDialer(false, answers("192.0.2.1")).DialContext(ctx, "tcp", "receiver.test:443")
	if err == nil || errors.Is(err, ErrNotLoopback) {
		t.Errorf("DialContext = %v, want the done context's error", err)
	}
}

// TestAnAddressIsJudgedAgainAsItIsDialled holds the dialler's own check to
// the rule, whatever was resolved before it.
func TestAnAddressIsJudgedAgainAsItIsDialled(t *testing.T) {
	for _, c := range []struct {
		plain   bool
		dialled string
		want    error
	}{
		{true, "127.0.0.1:80", nil}, {true, "[::1]:80", nil}, {false, "192.0.2.1:443", nil},
		{true, "192.0.2.1:80", ErrNotLoopback}, {true, "localhost:80", ErrNotLoopback},
	} {
		if err := judgeDialled(c.plain, c.dialled); !errors.Is(err, c.want) || (err == nil) != (c.want == nil) {
			t.Errorf("judgeDialled(%v, %s) = %v, want %v", c.plain, c.dialled, err, c.want)
		}
	}
	if err := judgeDialled(true, "127.0.0.1"); err == nil {
		t.Error("an address without a port was taken")
	}
}

// lateContext runs late when a dial first asks it for a deadline, which is
// after the addresses were judged and before the first is dialled.
type lateContext struct {
	context.Context
	once sync.Once
	late func()
}

func (c *lateContext) Deadline() (time.Time, bool) {
	c.once.Do(c.late)
	return c.Context.Deadline()
}

// TestADialIsHeldToTheAddressItDials: the second address stops being loopback
// once both were judged and the first is dialled. The dial refuses it as not
// loopback; the replacement is a multicast address, which no TCP dial reaches.
func TestADialIsHeldToTheAddressItDials(t *testing.T) {
	addrs := []netip.Addr{netip.MustParseAddr("::1"), netip.MustParseAddr("127.0.0.1")}
	ctx := &lateContext{Context: t.Context(), late: func() { addrs[1] = netip.MustParseAddr("224.0.0.1") }}
	kept := WithLookup(func(context.Context, string) ([]netip.Addr, error) { return addrs, nil })
	conn, err := NewDialer(true, kept).DialContext(ctx, "tcp", net.JoinHostPort("receiver.test", listen(t)))
	if conn != nil {
		mustDo(t, conn.Close())
	}
	if !errors.Is(err, ErrNotLoopback) {
		t.Errorf("DialContext = %v, want ErrNotLoopback for the address dialled", err)
	}
}

// TestANameIsDialledAtEachOfItsAddresses: the second address is reached when
// the first refuses, and a name of no address or of a failed lookup reaches
// nothing.
func TestANameIsDialledAtEachOfItsAddresses(t *testing.T) {
	address := net.JoinHostPort("receiver.test", listen(t))
	conn, err := NewDialer(true, answers("::1", "127.0.0.1")).DialContext(t.Context(), "tcp", address)
	if err != nil {
		t.Fatalf("a listener on the second address: %v", err)
	}
	mustDo(t, conn.Close())
	if _, err := NewDialer(true, answers()).DialContext(t.Context(), "tcp", address); err == nil || !strings.Contains(err.Error(), "resolves to no address") {
		t.Errorf("a name of no address: %v", err)
	}
	down := errors.New("the resolver is down")
	failing := WithLookup(func(context.Context, string) ([]netip.Addr, error) { return nil, down })
	if _, err := NewDialer(true, failing).DialContext(t.Context(), "tcp", address); !errors.Is(err, down) {
		t.Errorf("a failed lookup: %v", err)
	}
}

// get asks a server as example.com, which httptest's certificate names,
// through a transport of these options.
func get(t *testing.T, srv *httptest.Server, options ...Option) error {
	t.Helper()
	u, err := url.Parse(srv.URL)
	mustDo(t, err)
	tr := NewDialer(u.Scheme == "http", append(options, answers("127.0.0.1"))...).Transport()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u.Scheme+"://example.com:"+u.Port()+"/", nil)
	mustDo(t, err)
	resp, err := tr.RoundTrip(req)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	return errors.Join(err, resp.Body.Close())
}

// TestATransportHoldsThePeerToTheRootsItWasGiven: the certificate verifies
// under roots that hold it and under no others.
func TestATransportHoldsThePeerToTheRootsItWasGiven(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	if err := get(t, srv, WithRoots(roots)); err != nil {
		t.Errorf("the certificate's own roots: %v", err)
	}
	for name, options := range map[string][]Option{"empty roots": {WithRoots(x509.NewCertPool())}, "the system's": nil} {
		var refused *tls.CertificateVerificationError
		if err := get(t, srv, options...); !errors.As(err, &refused) {
			t.Errorf("%s: %v, want the certificate refused", name, err)
		}
	}
}

// TestATransportSpeaksTLS12OrLater: a peer whose latest version is TLS 1.2 is
// answered, and one whose latest is TLS 1.1 is refused for its version.
func TestATransportSpeaksTLS12OrLater(t *testing.T) {
	for latest, refusal := range map[uint16]string{tls.VersionTLS12: "", tls.VersionTLS11: "protocol version not supported"} {
		srv, trusted := sends(t, func(srv *httptest.Server) {
			srv.Config.ErrorLog = log.New(io.Discard, "", 0)
			srv.TLS = &tls.Config{MinVersion: tls.VersionTLS10, MaxVersion: latest} //nolint:gosec // G402: the peer an old version is refused of
			srv.StartTLS()
		}, "HTTP/1.1 204 No Content\r\n\r\n")
		err := get(t, srv, trusted)
		if (err == nil) != (refusal == "") || err != nil && !strings.Contains(err.Error(), refusal) {
			t.Errorf("%s: %v, want %q", tls.VersionName(latest), err, refusal)
		}
	}
}

// sends is a server that answers a request with exactly answer and closes,
// and the option that trusts it.
func sends(t *testing.T, start func(*httptest.Server), answer string) (*httptest.Server, Option) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("taking the connection: %v", err)
			return
		}
		_, _ = io.WriteString(conn, answer) // a client that refuses the answer closes first
		_ = conn.Close()
	}))
	start(srv)
	t.Cleanup(srv.Close)
	roots := x509.NewCertPool()
	if srv.Certificate() != nil {
		roots.AddCert(srv.Certificate())
	}
	return srv, WithRoots(roots)
}

// TestATransportBoundsAnAnswersHeaders: an answer is taken with 16384 bytes
// ahead of its body, the status line and every line end among them, and is
// refused for its headers with one more. An informational answer sent before it
// counts into the same bytes; the body does not, and neither does TLS.
func TestATransportBoundsAnAnswersHeaders(t *testing.T) {
	const (
		status = "HTTP/1.1 200 OK\r\nContent-Length: 20000\r\nX-Filler: "
		end    = "\r\n\r\n"
	)
	body := strings.Repeat("b", 20000)
	for scheme, start := range map[string]func(*httptest.Server){"http": (*httptest.Server).Start, "https": (*httptest.Server).StartTLS} {
		for before, informational := range map[string]string{"alone": "", "after another": "HTTP/1.1 103 Early Hints\r\nLink: </a>\r\n\r\n"} {
			for size, refusal := range map[int]string{16384: "", 16385: "server response headers exceeded 16384 bytes"} {
				filler := strings.Repeat("f", size-len(informational)-len(status)-len(end))
				srv, trusted := sends(t, start, informational+status+filler+end+body)
				err := get(t, srv, trusted)
				if refusal == "" && err != nil {
					t.Errorf("%s, %s: %d bytes of headers: %v, want them taken", scheme, before, size, err)
				}
				if refusal != "" && (err == nil || !strings.Contains(err.Error(), refusal)) {
					t.Errorf("%s, %s: %d bytes of headers: %v, want %q", scheme, before, size, err, refusal)
				}
			}
		}
	}
}
