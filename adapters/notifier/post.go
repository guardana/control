package notifier

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/netip"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/guardana/control/internal/noticepost"
	"github.com/guardana/control/internal/transportcause"
)

// maxAnswerBytes is as much of an answer's body as is read.
const maxAnswerBytes = 4 << 10

// causes word a post's failure. The HTTP client's own text can quote the URL,
// which is the credential, or what the peer sent.
var causes = transportcause.Words{
	Withheld: "the exchange failed; its text is withheld, since it can quote the URL or the answer",
	Deadline: "no answer within the time limit",
}

// Target is a URL this package posts to. The URL is a credential, so a Target
// prints as fixed words.
type Target struct{ at *endpoint }

// endpoint keeps the URL a second pointer away from whatever holds a Target:
// fmt calls no method of an unexported field, and follows one pointer in it
// under a verb it cannot apply.
type endpoint struct{ url *url.URL }

// ParseTarget reads a URL: https to any host, or http to a loopback address
// written as an IP address. It refuses with ErrURL a user, a fragment, white
// space and any byte that is not printable ASCII, and never quotes the URL.
// Which hosts a service has is the program's to check, with Host.
func ParseTarget(raw string) (Target, error) {
	for _, c := range []byte(raw) {
		if c <= ' ' || c >= 0x7f {
			return Target{}, fmt.Errorf("%w: it holds white space or a byte that is not printable ASCII", ErrURL)
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Target{}, fmt.Errorf("%w: it does not parse", ErrURL)
	}
	t := Target{at: &endpoint{url: u}}
	switch {
	case u.Scheme != "https" && u.Scheme != "http":
		return Target{}, fmt.Errorf("%w: it is neither https nor http", ErrURL)
	case u.Hostname() == "":
		return Target{}, fmt.Errorf("%w: it names no host", ErrURL)
	case u.User != nil:
		return Target{}, fmt.Errorf("%w: it carries a user", ErrURL)
	case strings.Contains(raw, "#"):
		return Target{}, fmt.Errorf("%w: it carries a fragment", ErrURL)
	case u.Scheme == "http" && !t.Loopback():
		return Target{}, fmt.Errorf("%w: plain http goes only to a loopback IP address", ErrURL)
	}
	return t, nil
}

// Host is the host in lower case, with the port when the URL names one.
func (t Target) Host() string {
	if t.at == nil {
		return ""
	}
	return strings.ToLower(t.at.url.Host)
}

// Loopback reports whether the host is a loopback IP address. A name that
// resolves to one is not.
func (t Target) Loopback() bool {
	if t.at == nil {
		return false
	}
	a, err := netip.ParseAddr(t.at.url.Hostname())
	return err == nil && a.Unmap().IsLoopback()
}

// Format prints fixed words under every verb.
func (t Target) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, "a URL that is not printed") }

// Answer is what a service said to a post.
type Answer struct {
	Status int
	// Body is at most 4096 bytes of the peer's own text, which can echo the
	// URL: a program compares it and never prints it.
	Body []byte
	// Whole is false when Body may not be all the service said.
	Whole bool

	retryAfter []string
}

// NotTaken is the failure of an answer the program does not read as a success.
// why is the program's own words, or empty.
func (a Answer) NotTaken(why string) error {
	if why != "" {
		why = ": " + why
	}
	return fmt.Errorf("%w: HTTP status %d%s; %s", ErrStatus, a.Status, why, MayHaveBeenTaken)
}

// Poster posts to one target.
type Poster struct {
	target    Target
	transport http.RoundTripper
	// now and after are the clock of the wait a service asks for.
	now   func() time.Time
	after func(time.Duration) <-chan time.Time
}

// NewPoster posts to t over the connections options describe, each a fresh
// one, with no proxy of the environment and TLS 1.2 or later.
func NewPoster(t Target, options ...noticepost.Option) *Poster {
	transport := noticepost.NewDialer(t.at != nil && t.at.url.Scheme == "http", options...).Transport()
	// The bound on an answer counts the bytes that were sent, not what they
	// expand to.
	transport.DisableCompression = true
	return &Poster{target: t, transport: transport, now: time.Now, after: time.After}
}

// Post sends body as JSON and returns the answer, whose status and body the
// program judges. A post is not repeatable, so whatever fails is final, but
// for a 429, which says the message was not taken: when it asks for a wait of
// 1 to 5 seconds that ends before ctx does, Post waits and tries once more.
// A redirect is not followed. ctx must have a deadline, which bounds it all.
func (p *Poster) Post(ctx context.Context, body []byte) (Answer, error) {
	deadline, limited := ctx.Deadline()
	switch {
	case p.target.at == nil:
		return Answer{}, ErrURL
	case !limited:
		return Answer{}, ErrNoDeadline
	}
	answer, err := p.once(ctx, body)
	if err != nil || answer.Status != http.StatusTooManyRequests {
		return answer, err
	}
	if err := p.wait(ctx, deadline, answer.retryAfter); err != nil {
		return Answer{}, err
	}
	answer, err = p.once(ctx, body)
	if err == nil && answer.Status == http.StatusTooManyRequests {
		return Answer{}, fmt.Errorf("%w: HTTP status 429, and again after the wait it asked for", ErrRateLimited)
	}
	return answer, err
}

// wait waits as long as a Retry-After asks, or fails at once.
func (p *Poster) wait(ctx context.Context, deadline time.Time, retryAfter []string) error {
	if len(retryAfter) != 1 || len(retryAfter[0]) != 1 || retryAfter[0] < "1" || retryAfter[0] > "5" {
		return fmt.Errorf("%w: HTTP status 429, and it asked for no wait of 1 to 5 seconds", ErrRateLimited)
	}
	pause := time.Duration(retryAfter[0][0]-'0') * time.Second
	if deadline.Sub(p.now()) <= pause {
		return fmt.Errorf("%w: HTTP status 429, and the wait it asked for does not fit the time left", ErrRateLimited)
	}
	select {
	case <-ctx.Done():
		return fmt.Errorf("%w: HTTP status 429, and the wait it asked for was cut short", ErrRateLimited)
	case <-p.after(pause):
		return nil
	}
}

// once makes one request. It asks the transport itself, which follows no
// redirect.
func (p *Poster) once(ctx context.Context, body []byte) (Answer, error) {
	// The headers are written before the last of the request leaves, so a
	// failure with this unset is one the service cannot have read whole.
	var written atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteHeaders: func() { written.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.target.at.url.String(), bytes.NewReader(body))
	if err != nil {
		return Answer{}, ErrURL
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.transport.RoundTrip(req)
	if err != nil {
		text := causeOf(err)
		if written.Load() {
			text += "; " + MayHaveBeenTaken
		}
		return Answer{}, fmt.Errorf("%w: %s", ErrTransport, text)
	}
	return read(resp)
}

// read is resp as an Answer, or ErrRedirect. The body is read only where a
// program judges it: a redirect's and a 429's say nothing more, and the body
// of a 101 is the bare connection, which no deadline ends.
func read(resp *http.Response) (Answer, error) {
	answer := Answer{Status: resp.StatusCode, retryAfter: resp.Header.Values("Retry-After")}
	redirected := answer.Status >= 300 && answer.Status <= 399
	if !redirected && answer.Status >= 200 && answer.Status != http.StatusTooManyRequests {
		var err error
		answer.Body, err = io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes))
		answer.Whole = err == nil && len(answer.Body) < maxAnswerBytes
	}
	if err := resp.Body.Close(); err != nil {
		answer.Whole = false
	}
	if redirected {
		return Answer{}, fmt.Errorf("%w: HTTP status %d; %s", ErrRedirect, answer.Status, MayHaveBeenTaken)
	}
	return answer, nil
}

// causeOf words why no answer came, by the error's type alone.
func causeOf(err error) string {
	var dns *net.DNSError
	if errors.As(err, &dns) && !dns.Timeout() {
		return "the host's name did not resolve"
	}
	return causes.Of(err)
}
