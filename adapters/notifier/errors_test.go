package notifier

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/internal/noticepost"
)

// TestEachErrorHasItsExitStatus: a refusal this package or a program states is
// 2, whatever was tried is 1, and so is an error nobody named.
func TestEachErrorHasItsExitStatus(t *testing.T) {
	const program Refusal = "a program's own refusal"
	_, unread := notice.ReadNotice([]byte("{}"))
	_, unreadable := noticepost.ReadCredential(filepath.Join(t.TempDir(), "absent"))
	for name, c := range map[string]struct {
		err  error
		want int
	}{
		"taken":                         {nil, 0},
		"an unknown source":             {ErrSource, 2},
		"a URL":                         {fmt.Errorf("%w: a cause", ErrURL), 2},
		"no limit":                      {ErrNoDeadline, 2},
		"a program's":                   {fmt.Errorf("%w: a cause", program), 2},
		"a notice":                      {unread, 2},
		"a credential file":             {unreadable, 2},
		"no answer":                     {ErrTransport, 1},
		"a redirect":                    {ErrRedirect, 1},
		"a 429":                         {ErrRateLimited, 1},
		"another answer":                {ErrStatus, 1},
		"an error nobody named":         {errors.New("unknown"), 1},
		"a refusal met after an answer": {errors.Join(ErrURL, ErrStatus), 1},
	} {
		if got := ExitStatus(c.err); got != c.want {
			t.Errorf("%s: %v ends with %d, want %d", name, c.err, got, c.want)
		}
	}
}

const marker = "url-echo-marker"

// echoes are services that say the marker of the URL back in each way a
// client's error or log could quote.
var echoes = map[string]http.HandlerFunc{
	"a status with a body": func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, r.RequestURI)
	},
	"a status line's reason": func(w http.ResponseWriter, r *http.Request) { raw("HTTP/1.1 500 "+marker+"\r\n\r\n")(w, r) },
	"a redirect": func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again"+r.RequestURI, http.StatusFound)
	},
	"a 429": func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", r.RequestURI)
		w.WriteHeader(http.StatusTooManyRequests)
	},
	"a malformed answer":    raw("BOGUS " + marker + "\r\n\r\n"),
	"a malformed header":    raw("HTTP/1.1 200 OK\r\n" + marker + "\r\n\r\n"),
	"a malformed length":    raw("HTTP/1.1 200 OK\r\nContent-Length: " + marker + "\r\n\r\n"),
	"an unasked for answer": raw("HTTP/1.1 500 no\r\nContent-Length: 0\r\n\r\nHTTP/1.1 200 " + marker + "\r\n\r\n"),
	"a closed connection":   raw(""),
}

// TestTheURLIsInNoErrorAndNoOutput plants a marker in the path, the query and
// the host of the URL and has the service and the resolver say it back.
func TestTheURLIsInNoErrorAndNoOutput(t *testing.T) {
	var logged bytes.Buffer
	before := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(before) })
	said := map[string]error{}
	for name, answer := range echoes {
		srv, _ := service(t, answer)
		said[name] = post(t, poster(t, srv.URL+"/"+marker+"?sig="+marker))
	}
	port, _, options := secure(t, tls.VersionTLS12, 0, func(http.ResponseWriter, *http.Request) {})
	said["a certificate for another name"] = post(t, poster(t, "https://"+marker+".test:"+port+"/"+marker, options...))
	said["a name that does not resolve"] = post(t, poster(t, "https://"+marker+".test/"+marker, noticepost.WithLookup(
		func(_ context.Context, host string) ([]netip.Addr, error) {
			return nil, &net.DNSError{Err: "no such host", Name: host, IsNotFound: true}
		})))
	said["a name of no address"] = post(t, poster(t, "https://"+marker+".test/"+marker, noticepost.WithLookup(
		func(context.Context, string) ([]netip.Addr, error) { return nil, nil })))
	for name, err := range said {
		if ExitStatus(err) != 1 {
			t.Errorf("%s: %v, want a failure", name, err)
			continue
		}
		for _, text := range []string{err.Error(), fmt.Sprintf("%+v %#v", err, err)} {
			if strings.Contains(strings.ToLower(text), marker) || strings.ContainsAny(text, "\r\n") {
				t.Errorf("%s: %q quotes the URL or is not one line", name, text)
			}
		}
	}
	if want := "the host's name did not resolve"; !strings.Contains(said["a name that does not resolve"].Error(), want) {
		t.Errorf("a name that does not resolve: %v, want %q", said["a name that does not resolve"], want)
	}
	if logged.Len() != 0 {
		t.Errorf("logged %q", logged.String())
	}
}

// post is why the message is not known to be taken, as a program that takes
// only a 200 words it.
func post(t *testing.T, p *Poster) error {
	t.Helper()
	answer, err := p.Post(limited(t), []byte("a"))
	if err == nil && answer.Status != http.StatusOK {
		return answer.NotTaken("")
	}
	return err
}

func TestATargetPrintsAsFixedWords(t *testing.T) {
	target, err := ParseTarget("https://" + marker + ".test/" + marker)
	if err != nil {
		t.Fatal(err)
	}
	type holder struct{ to Target }
	p, h := NewPoster(target), holder{target}
	for _, format := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
		if got := fmt.Sprintf(format, target); got != "a URL that is not printed" {
			t.Errorf("%s prints %q", format, got)
		}
		for _, got := range []string{fmt.Sprintf(format, p), fmt.Sprintf(format, *p), fmt.Sprintf(format, h), fmt.Sprintf(format, &h)} {
			if strings.Contains(got, marker) {
				t.Errorf("%s of what holds a target prints %q", format, got)
			}
		}
	}
}
