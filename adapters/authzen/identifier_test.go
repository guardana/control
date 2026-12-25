package authzen

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
)

const rawAllow = `{"decision":true}`

// rawPDP reads each question on a connection of its own and writes answer to
// it as it stands, so an answer no HTTP library would write can be sent. It
// returns its identifier.
func rawPDP(t *testing.T, answer string) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close() //nolint:errcheck // the answer is written; nothing to lose on close
				req, err := http.ReadRequest(bufio.NewReader(conn))
				if err != nil {
					return
				}
				_, _ = io.Copy(io.Discard, req.Body)
				_, _ = io.WriteString(conn, answer)
			}()
		}
	}()
	return "http://" + l.Addr().String()
}

func rawOptions(identifier string, allowMissing bool) Options {
	return Options{Identifier: identifier, AllowPlaintext: true, Timeout: 5 * time.Second, InFlight: 1, AllowMissingRequestID: allowMissing}
}

// rawHeaders is an allow whose header holds the lines given beside its type.
func rawHeaders(lines ...string) string {
	head := append([]string{"HTTP/1.1 200 OK", "Content-Type: application/json"}, lines...)
	return strings.Join(head, "\r\n") + fmt.Sprintf("\r\nContent-Length: %d\r\n\r\n%s", len(rawAllow), rawAllow)
}

// rawTrailers is a chunked allow whose header holds head and whose trailer
// holds the lines given.
func rawTrailers(head []string, lines ...string) string {
	out := strings.Join(append([]string{"HTTP/1.1 200 OK", "Content-Type: application/json"}, head...), "\r\n")
	out += fmt.Sprintf("\r\nTransfer-Encoding: chunked\r\n\r\n%x\r\n%s\r\n0\r\n", len(rawAllow), rawAllow)
	for _, line := range lines {
		out += line + "\r\n"
	}
	return out + "\r\n"
}

// TestEverySpellingOfARequestIDIsJudged: a header whose name is the
// identifier's once spaces are out of it is an identifier the answer carries,
// so it is never read as none, and beside the right one it is a second.
func TestEverySpellingOfARequestIDIsJudged(t *testing.T) {
	refused, allowed := core.ExternalAnswerRefused(), core.ExternalAllowed()
	const right, declared = "X-Request-ID: req-0001", "Trailer: X-Request-ID"
	for name, tc := range map[string]struct {
		answer  string
		off, on core.External
		counted uint64
	}{
		"none":                               {rawHeaders(), refused, allowed, 1},
		"the right one":                      {rawHeaders(right), allowed, allowed, 0},
		"the right one in lower case":        {rawHeaders("x-request-id: req-0001"), allowed, allowed, 0},
		"the right one in padding":           {rawHeaders("X-Request-ID:   req-0001  "), allowed, allowed, 0},
		"a space before the colon":           {rawHeaders("X-Request-ID : req-0002"), refused, refused, 0},
		"two spaces before the colon":        {rawHeaders("x-request-id  : req-0002"), refused, refused, 0},
		"a space inside the name":            {rawHeaders("X-Request- ID: req-0002"), refused, refused, 0},
		"spaces everywhere, upper case":      {rawHeaders("X - REQUEST - ID : req-0002"), refused, refused, 0},
		"the right value, a misspelled name": {rawHeaders("X-Request-ID : req-0001"), refused, refused, 0},
		"an empty value, a misspelled name":  {rawHeaders("X-Request-ID :"), refused, refused, 0},
		"the right one, then a misspelled":   {rawHeaders(right, "X-Request-ID : req-0002"), refused, refused, 0},
		"a misspelled, then the right one":   {rawHeaders("X-Request- ID: req-0002", right), refused, refused, 0},
		"the right one twice, misspelled":    {rawHeaders(right, "X-Request-ID : req-0001"), refused, refused, 0},
		"a longer name":                      {rawHeaders("X-Request-ID-2: req-0002"), refused, allowed, 1},

		"another in a declared trailer":       {rawTrailers([]string{declared}, "X-Request-ID: req-0002"), refused, refused, 0},
		"another in an undeclared trailer":    {rawTrailers(nil, "X-Request-ID: req-0002"), refused, refused, 0},
		"a misspelled one in a trailer":       {rawTrailers(nil, "X-Request-ID : req-0001"), refused, refused, 0},
		"the right one twice in a trailer":    {rawTrailers(nil, right, right), refused, refused, 0},
		"the right one in a trailer":          {rawTrailers([]string{declared}, right), refused, allowed, 1},
		"a trailer declared and not sent":     {rawTrailers([]string{declared}), refused, allowed, 1},
		"the right one, another in a trailer": {rawTrailers([]string{right}, "X-Request-ID: req-0002"), allowed, refused, 0},

		"another in a 103":                 {"HTTP/1.1 103 Early Hints\r\nX-Request-ID: req-0002\r\n\r\n" + rawHeaders(), refused, refused, 0},
		"another in a 100":                 {"HTTP/1.1 100 Continue\r\nX-Request-ID: req-0002\r\n\r\n" + rawHeaders(), refused, refused, 0},
		"the right one in a 103":           {"HTTP/1.1 103 Early Hints\r\nX-Request-ID: req-0001\r\n\r\n" + rawHeaders(), refused, refused, 0},
		"a misspelled one in a 103":        {"HTTP/1.1 103 Early Hints\r\nX-Request-ID : req-0002\r\n\r\n" + rawHeaders(), refused, refused, 0},
		"another in a 103, then the right": {"HTTP/1.1 103 Early Hints\r\nX-Request-ID: req-0002\r\n\r\n" + rawHeaders(right), allowed, refused, 0},
		"a 103 that names none":            {"HTTP/1.1 103 Early Hints\r\nLink: </a>\r\n\r\n" + rawHeaders(), refused, allowed, 1},
	} {
		t.Run(name, func(t *testing.T) {
			identifier := rawPDP(t, tc.answer)
			for allowMissing, want := range map[bool]core.External{false: tc.off, true: tc.on} {
				c := client(t, rawOptions(identifier, allowMissing))
				if got := c.Ask(within(t, 10*time.Second), envelope()); got != want {
					t.Errorf("setting %v: %v, want %v", allowMissing, got, want)
				}
				counted := tc.counted
				if !allowMissing {
					counted = 0
				}
				if got := c.Stats().WithoutRequestID; got != counted {
					t.Errorf("setting %v: %d answers counted as read without an identifier, want %d", allowMissing, got, counted)
				}
			}
		})
	}
}

// TestInterimAnswersAreBounded: a decision point that sends interim answers
// without end is unavailable long before the deadline, with the setting on or
// off.
func TestInterimAnswersAreBounded(t *testing.T) {
	flood := strings.Repeat("HTTP/1.1 103 Early Hints\r\nLink: </"+strings.Repeat("a", 1000)+">\r\n\r\n", 200)
	identifier := rawPDP(t, flood+rawHeaders("X-Request-ID: req-0001"))
	for _, allowMissing := range []bool{false, true} {
		c := client(t, rawOptions(identifier, allowMissing))
		if got := c.Ask(within(t, 10*time.Second), envelope()); got != core.ExternalUnavailable() {
			t.Errorf("setting %v: %v, want unavailable", allowMissing, got)
		}
	}
}

// TestSixteenInterimAnswersAreReadAndNoMore: sixteen that name no request
// leave the answer after them to be taken, and a seventeenth leaves none.
func TestSixteenInterimAnswersAreReadAndNoMore(t *testing.T) {
	for n, want := range map[int]core.External{16: core.ExternalAllowed(), 17: core.ExternalUnavailable()} {
		early := strings.Repeat("HTTP/1.1 103 Early Hints\r\nLink: </a>\r\n\r\n", n)
		c := client(t, rawOptions(rawPDP(t, early+rawHeaders("X-Request-ID: req-0001")), true))
		if got := c.Ask(within(t, 10*time.Second), envelope()); got != want {
			t.Errorf("%d interim answers, then an allow: %v, want %v", n, got, want)
		}
	}
}

// TestACallersTraceDoesNotHideAnInterimIdentifier: a caller's context can
// carry a trace of its own, whose nil error stands in for the client's. The
// allow after a 103 that names another request is refused all the same, and
// one after a 103 that names none is still read.
func TestACallersTraceDoesNotHideAnInterimIdentifier(t *testing.T) {
	for name, tc := range map[string]struct {
		early   string
		want    core.External
		counted uint64
	}{
		"another request": {"X-Request-ID: req-0002", core.ExternalAnswerRefused(), 0},
		"none":            {"Link: </a>", core.ExternalAllowed(), 1},
	} {
		t.Run(name, func(t *testing.T) {
			seen := make(chan int, 1)
			ctx := httptrace.WithClientTrace(within(t, 10*time.Second), &httptrace.ClientTrace{
				Got1xxResponse: func(code int, _ textproto.MIMEHeader) error { seen <- code; return nil },
			})
			c := client(t, rawOptions(rawPDP(t, "HTTP/1.1 103 Early Hints\r\n"+tc.early+"\r\n\r\n"+rawHeaders()), true))
			if got := c.Ask(ctx, envelope()); got != tc.want {
				t.Errorf("an allow after a 103 naming %s: %v, want %v", name, got, tc.want)
			}
			if got := c.Stats().WithoutRequestID; got != tc.counted {
				t.Errorf("%d answers counted as read without an identifier, want %d", got, tc.counted)
			}
			if len(seen) != 1 {
				t.Error("the caller's own hook did not see the 103")
			}
		})
	}
}
