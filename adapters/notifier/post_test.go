package notifier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestAURLIsJudged(t *testing.T) {
	for raw, host := range map[string]string{
		"https://Hooks.Example.com/services/a?sig=b%20c": "hooks.example.com",
		"https://example.com:8443/@a":                    "example.com:8443",
		"https://127.0.0.1:8443/":                        "127.0.0.1:8443",
		"http://127.0.0.1:8080/a":                        "127.0.0.1:8080",
		"http://[::1]:8080/a":                            "[::1]:8080",
	} {
		target, err := ParseTarget(raw)
		if err != nil || target.Host() != host {
			t.Errorf("%s: host %q, %v, want %q", raw, target.Host(), err, host)
		}
	}
	for name, raw := range map[string]string{
		"empty": "", "no scheme": "example.com/marker", "another scheme": "ftp://example.com/marker",
		"no host": "https:///marker", "only a port": "https://:443/marker", "opaque": "https:marker",
		"a user": "https://marker@example.com/", "a password": (&url.URL{Scheme: "https", User: url.UserPassword("a", "marker"), Host: "example.com"}).String(),
		"a fragment": "https://example.com/#marker", "an empty fragment": "https://example.com/marker#",
		"a space": "https://example.com/a marker", "a space before it": " https://example.com/marker",
		"a line end": "https://example.com/marker\n", "a tab": "https://example.com/\tmarker",
		"non-ASCII": "https://example.com/żmarker", "a delete": "https://example.com/\x7fmarker",
		"a bad escape": "https://example.com/%zzmarker", "a bad port": "https://example.com:marker/",
		"http elsewhere": "http://192.0.2.1/marker", "http to a name": "http://localhost/marker",
		"http to a public name": "http://example.com/marker",
	} {
		target, err := ParseTarget(raw)
		if !errors.Is(err, ErrURL) || ExitStatus(err) != 2 || target != (Target{}) {
			t.Errorf("%s: %v (exit %d), want ErrURL and exit 2", name, err, ExitStatus(err))
			continue
		}
		if strings.Contains(err.Error(), "marker") {
			t.Errorf("%s: the refusal %q quotes the URL", name, err)
		}
	}
}

func TestOnlyALoopbackAddressIsLoopback(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://127.0.0.1/": true, "https://127.9.9.9:1/": true, "https://[::1]/": true, "https://[::ffff:127.0.0.1]/": true,
		"https://localhost/": false, "https://192.0.2.1/": false, "https://127.0.0.1.example.com/": false,
	} {
		target, err := ParseTarget(raw)
		if err != nil || target.Loopback() != want {
			t.Errorf("%s: Loopback %v, %v, want %v", raw, target.Loopback(), err, want)
		}
	}
	if (Target{}).Loopback() || (Target{}).Host() != "" {
		t.Error("the zero target names a host")
	}
}

// TestOnePostIsMade holds what the service is asked, once, to what the program
// gave.
func TestOnePostIsMade(t *testing.T) {
	type asked struct{ method, uri, contentType, encoding, body string }
	var got asked
	srv, n := service(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = asked{r.Method, r.RequestURI, r.Header.Get("Content-Type"), r.Header.Get("Accept-Encoding"), string(body)}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "ok")
	})
	answer, err := poster(t, srv.URL+"/a/b?sig=c%20d").Post(limited(t), []byte(`{"a":1}`))
	if err != nil || answer.Status != 202 || string(answer.Body) != "ok" || !answer.Whole {
		t.Fatalf("Post = %+v, %v", answer, err)
	}
	if want := (asked{"POST", "/a/b?sig=c%20d", "application/json", "", `{"a":1}`}); got != want || n.Load() != 1 {
		t.Errorf("asked %+v %d times, want %+v once", got, n.Load(), want)
	}
}

// TestAnAnswerIsReturnedForTheProgramToJudge: no status but a redirect and a
// 429 is judged here, and none is tried again.
func TestAnAnswerIsReturnedForTheProgramToJudge(t *testing.T) {
	for _, status := range []int{200, 204, 400, 404, 500, 503} {
		srv, n := service(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(status)
		})
		answer, err := poster(t, srv.URL).Post(limited(t), nil)
		if err != nil || answer.Status != status || n.Load() != 1 {
			t.Errorf("status %d: %+v, %v after %d requests, want it back after one", status, answer, err, n.Load())
		}
		wantFailure(t, fmt.Sprint(status), answer.NotTaken("the program's words"), ErrStatus, true)
		if text := answer.NotTaken("the program's words").Error(); !strings.Contains(text, fmt.Sprintf("HTTP status %d: the program's words; ", status)) {
			t.Errorf("status %d: worded %q", status, text)
		}
	}
	if got, want := (Answer{Status: 404}).NotTaken("").Error(), "the service did not say it took the message: HTTP status 404; the message may have been taken"; got != want {
		t.Errorf("no words of the program's: %q, want %q", got, want)
	}
}

// TestAnAnswerIsReadUpTo4096Bytes: one byte less is known to be all of it.
func TestAnAnswerIsReadUpTo4096Bytes(t *testing.T) {
	for size, want := range map[int]struct {
		read  int
		whole bool
	}{0: {0, true}, 4095: {4095, true}, 4096: {4096, false}, 4097: {4096, false}, 1 << 20: {4096, false}} {
		srv, _ := service(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(bytes.Repeat([]byte("a"), size)) })
		answer, err := poster(t, srv.URL).Post(limited(t), nil)
		if err != nil || len(answer.Body) != want.read || answer.Whole != want.whole {
			t.Errorf("%d bytes: read %d, whole %v, %v, want %+v", size, len(answer.Body), answer.Whole, err, want)
		}
	}
}

// TestAnEndlessAnswerEnds: the service writes until the post lets go of it.
func TestAnEndlessAnswerEnds(t *testing.T) {
	srv, _ := service(t, func(w http.ResponseWriter, _ *http.Request) {
		for {
			if _, err := w.Write(make([]byte, 1024)); err != nil {
				return
			}
		}
	})
	if answer, err := poster(t, srv.URL).Post(limited(t), nil); err != nil || len(answer.Body) != 4096 || answer.Whole {
		t.Errorf("read %d bytes, whole %v, %v", len(answer.Body), answer.Whole, err)
	}
}

// TestAnAnswerCutShortIsNotWhole: the body so far reads as a success, so the
// program has to be told that more was to come.
func TestAnAnswerCutShortIsNotWhole(t *testing.T) {
	srv, _ := service(t, raw("HTTP/1.1 200 OK\r\nContent-Length: 10\r\n\r\nok"))
	if answer, err := poster(t, srv.URL).Post(limited(t), nil); err != nil || string(answer.Body) != "ok" || answer.Whole {
		t.Errorf("Post = %q, whole %v, %v, want ok and not whole", answer.Body, answer.Whole, err)
	}
}

// TestASwitchedConnectionIsNotRead: no deadline ends a read of it.
func TestASwitchedConnectionIsNotRead(t *testing.T) {
	srv, _ := service(t, raw("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: a\r\n\r\nok"))
	if answer, err := poster(t, srv.URL).Post(limited(t), nil); err != nil || answer.Status != 101 || len(answer.Body) != 0 || answer.Whole {
		t.Errorf("Post = %+v, %v, want 101 and nothing read", answer, err)
	}
}

func TestARedirectIsNotFollowed(t *testing.T) {
	elsewhere, connections, err := counter()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = elsewhere.Close() })
	for _, status := range []int{300, 301, 302, 303, 307, 308} {
		srv, n := service(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", "http://"+elsewhere.Addr().String()+"/marker")
			w.WriteHeader(status)
		})
		answer, err := poster(t, srv.URL).Post(limited(t), []byte("a"))
		wantFailure(t, fmt.Sprint(status), err, ErrRedirect, true)
		if err != nil && (!strings.Contains(err.Error(), fmt.Sprintf("HTTP status %d", status)) || strings.Contains(err.Error(), "marker")) {
			t.Errorf("status %d: worded %q", status, err)
		}
		if answer.Status != 0 || n.Load() != 1 {
			t.Errorf("status %d: answer %+v after %d requests", status, answer, n.Load())
		}
	}
	// One of its own makes the count of none a reading.
	conn, err := net.Dial("tcp4", elsewhere.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Read(make([]byte, 1))
	_ = conn.Close()
	if got := connections.Load(); got != 1 {
		t.Errorf("%d connections where the redirects point, want only the test's own", got)
	}
}

func TestAPostWithoutATargetOrALimitIsRefused(t *testing.T) {
	srv, n := service(t, func(http.ResponseWriter, *http.Request) {})
	if _, err := NewPoster(Target{}).Post(limited(t), nil); !errors.Is(err, ErrURL) || ExitStatus(err) != 2 {
		t.Errorf("no target: %v", err)
	}
	if _, err := poster(t, srv.URL).Post(t.Context(), nil); !errors.Is(err, ErrNoDeadline) || ExitStatus(err) != 2 {
		t.Errorf("no limit: %v", err)
	}
	if n.Load() != 0 {
		t.Errorf("%d requests, want none", n.Load())
	}
}

// ending is a context whose deadline passes when the test says.
type ending struct {
	context.Context
	done chan struct{}
}

func (e ending) Done() <-chan struct{} { return e.done }

func (e ending) Err() error {
	select {
	case <-e.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// TestTheLimitEndsAPost: the deadline passes once the service has the request
// and says nothing, and once it began an answer it does not end.
func TestTheLimitEndsAPost(t *testing.T) {
	for name, begun := range map[string]bool{"no answer": false, "a begun answer": true} {
		ctx := ending{limited(t), make(chan struct{})}
		release := make(chan struct{})
		srv, _ := service(t, func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.ReadAll(r.Body)
			if begun {
				_, _ = io.WriteString(w, "ok")
				_ = http.NewResponseController(w).Flush()
			}
			close(ctx.done)
			<-release
		})
		answer, err := poster(t, srv.URL).Post(ctx, []byte("a"))
		close(release)
		if begun && err == nil {
			if answer.Whole {
				t.Errorf("%s: %+v is whole", name, answer)
			}
			continue
		}
		wantFailure(t, name, err, ErrTransport, true)
		if err != nil && !strings.Contains(err.Error(), "no answer within the time limit") {
			t.Errorf("%s: worded %q", name, err)
		}
	}
}

// TestAFailureSaysWhetherTheMessageMayHaveBeenTaken: not before the request
// was written, and always after.
func TestAFailureSaysWhetherTheMessageMayHaveBeenTaken(t *testing.T) {
	gone, _, err := counter()
	if err != nil {
		t.Fatal(err)
	}
	_ = gone.Close()
	_, err = poster(t, "http://"+gone.Addr().String()).Post(limited(t), nil)
	wantFailure(t, "nobody listens", err, ErrTransport, false)
	if err != nil && !strings.Contains(err.Error(), "connection refused") {
		t.Errorf("nobody listens: worded %q", err)
	}
	srv, _ := service(t, raw(""))
	_, err = poster(t, srv.URL).Post(limited(t), nil)
	wantFailure(t, "closed after the request", err, ErrTransport, true)
}
