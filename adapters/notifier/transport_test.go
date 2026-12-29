package notifier

import (
	"crypto/tls"
	"net/http"
	"testing"
)

func TestNoProxyIsTakenFromTheEnvironment(t *testing.T) {
	port, asked, options := secure(t, tls.VersionTLS12, 0, func(http.ResponseWriter, *http.Request) {})
	probe, err := http.NewRequestWithContext(t.Context(), http.MethodPost, "https://example.com:"+port, nil)
	if err != nil {
		t.Fatal(err)
	}
	if proxy, err := http.ProxyFromEnvironment(probe); err != nil || proxy == nil {
		t.Fatalf("the environment names no proxy for this post: %v, %v", proxy, err)
	}
	before := proxied.Load()
	if _, err := poster(t, "https://example.com:"+port, options...).Post(limited(t), nil); err != nil || asked.Load() != 1 {
		t.Errorf("Post = %v, the service asked %d times", err, asked.Load())
	}
	if got := proxied.Load() - before; got != 0 {
		t.Errorf("%d connections to the environment's proxy", got)
	}
}

func TestTLSBefore12IsRefused(t *testing.T) {
	for _, c := range []struct {
		version uint16
		taken   bool
	}{{tls.VersionTLS11, false}, {tls.VersionTLS12, true}, {tls.VersionTLS13, true}} {
		port, asked, options := secure(t, c.version, c.version, func(http.ResponseWriter, *http.Request) {})
		_, err := poster(t, "https://example.com:"+port, options...).Post(limited(t), nil)
		if (err == nil) != c.taken || (asked.Load() == 1) != c.taken {
			t.Errorf("%s: %v after %d requests, want taken %v", tls.VersionName(c.version), err, asked.Load(), c.taken)
		}
		if !c.taken {
			wantFailure(t, tls.VersionName(c.version), err, ErrTransport, false)
		}
	}
}

func TestACertificateThatDoesNotVerifyIsAskedNothing(t *testing.T) {
	port, asked, options := secure(t, tls.VersionTLS12, 0, func(http.ResponseWriter, *http.Request) {})
	_, err := poster(t, "https://example.com:"+port, options[1]).Post(limited(t), nil)
	wantFailure(t, "an unknown authority", err, ErrTransport, false)
	_, err = poster(t, "https://other.test:"+port, options...).Post(limited(t), nil)
	wantFailure(t, "another name", err, ErrTransport, false)
	if asked.Load() != 0 {
		t.Errorf("%d requests, want none", asked.Load())
	}
}
