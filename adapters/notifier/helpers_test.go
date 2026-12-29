package notifier

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/noticepost"
)

func TestMain(m *testing.M) { os.Exit(runWithProxies(m)) }

// counter counts the connections to a listener it closes at once.
func counter() (net.Listener, *atomic.Int64, error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, nil, err
	}
	n := new(atomic.Int64)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			n.Add(1)
			_ = conn.Close()
		}
	}()
	return l, n, nil
}

var proxied *atomic.Int64

// runWithProxies names a proxy in the environment before the first post of the
// process, since net/http reads those variables once.
func runWithProxies(m *testing.M) int {
	l, n, err := counter()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	proxied = n
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		err = errors.Join(err, os.Setenv(name, "http://"+l.Addr().String()))
	}
	for _, name := range []string{"NO_PROXY", "no_proxy", "REQUEST_METHOD"} {
		err = errors.Join(err, os.Unsetenv(name))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

// service is a server that counts the requests it was asked.
func service(t *testing.T, answer http.HandlerFunc) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	n := new(atomic.Int64)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		answer(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv, n
}

// secure is service over TLS of these versions, with the options that reach
// it as https://<name>: its certificate is for example.com and 127.0.0.1.
func secure(t *testing.T, oldest, newest uint16, answer http.HandlerFunc) (port string, asked *atomic.Int64, options []noticepost.Option) {
	t.Helper()
	asked = new(atomic.Int64)
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		answer(w, r)
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{MinVersion: oldest, MaxVersion: newest}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return u.Port(), asked, []noticepost.Option{noticepost.WithRoots(roots), noticepost.WithLookup(
		func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		})}
}

// raw answers with bytes of its own and closes the connection.
func raw(answer string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		_, _ = io.WriteString(conn, answer)
		_ = conn.Close()
	}
}

func poster(t *testing.T, to string, options ...noticepost.Option) *Poster {
	t.Helper()
	target, err := ParseTarget(to)
	if err != nil {
		t.Fatalf("ParseTarget(%s): %v", to, err)
	}
	return NewPoster(target, options...)
}

// limited is a context that ends well after any test here does.
func limited(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// wantFailure holds err to one failure, its exit status and whether it says
// the message may have been taken.
func wantFailure(t *testing.T, name string, err error, want Failure, mayBeTaken bool) {
	t.Helper()
	if !errors.Is(err, want) || ExitStatus(err) != 1 {
		t.Errorf("%s: %v (exit %d), want %q and exit 1", name, err, ExitStatus(err), want)
		return
	}
	if got := strings.Contains(err.Error(), "the message may have been taken"); got != mayBeTaken {
		t.Errorf("%s: %q, want it to say the message may have been taken: %v", name, err, mayBeTaken)
	}
}
