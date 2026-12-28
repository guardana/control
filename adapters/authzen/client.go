package authzen

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptrace"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
)

// Error is a refusal by the client, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// ErrInvalidOptions is a New whose options cannot reach a decision point
// safely.
const ErrInvalidOptions Error = "authzen: invalid options"

const (
	evaluationPath = "/access/v1/evaluation"
	// maxAnswerBytes bounds what is read of an answer; a longer one is
	// refused.
	maxAnswerBytes = 64 << 10
	maxHeaderBytes = 64 << 10
	// maxNamedEncodingBytes bounds what a refusal quotes of an answer's
	// Content-Encoding.
	maxNamedEncodingBytes = 32
)

// Client asks one decision point. New is the only way to make a usable one;
// the zero value answers every question as unavailable.
type Client struct {
	cfg       config
	headers   map[string]string
	timeout   time.Duration
	slots     chan struct{}
	transport *http.Transport
	// http carries a question; it is transport, but for a test's stand-in.
	http http.RoundTripper
	// missingID is Options.AllowMissingRequestID, and withoutID counts the
	// answers read under it.
	missingID bool
	withoutID atomic.Uint64
}

// Stats counts what a client did since New.
type Stats struct {
	// WithoutRequestID is the answers read as an allow or a denial though they
	// carried no request identifier, which only AllowMissingRequestID permits.
	WithoutRequestID uint64
}

// Stats returns the counts so far; a client nobody built has none.
func (c *Client) Stats() Stats {
	if c == nil {
		return Stats{}
	}
	return Stats{WithoutRequestID: c.withoutID.Load()}
}

// New checks opts and returns a client. It contacts nothing.
func New(opts Options) (*Client, error) {
	cfg, err := opts.check()
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		DialContext:            dialledBy(limited(opts.Timeout+connectMargin, (&net.Dialer{KeepAlive: 30 * time.Second}).DialContext)),
		TLSClientConfig:        &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: opts.RootCAs},
		ForceAttemptHTTP2:      true,
		MaxIdleConnsPerHost:    opts.InFlight,
		IdleConnTimeout:        90 * time.Second,
		MaxResponseHeaderBytes: maxHeaderBytes,
		// A connection still being made outlasts its question, so the slots
		// alone would not bound how many there are.
		MaxConnsPerHost: opts.InFlight,
		// A decoder in the transport would read past maxAnswerBytes unseen.
		DisableCompression: true,
	}
	if opts.AllowMissingRequestID {
		// With no identifier returned, the connection is all that ties an
		// answer to its question, so no connection carries two.
		transport.DisableKeepAlives = true
		transport.Protocols = new(http.Protocols)
		transport.Protocols.SetHTTP1(true)
	}
	if cfg.proxy != nil {
		transport.Proxy = http.ProxyURL(cfg.proxy)
	}
	headers := make(map[string]string, len(opts.Headers))
	for k, v := range opts.Headers {
		headers[k] = v
	}
	return &Client{
		cfg:       cfg,
		headers:   headers,
		timeout:   opts.Timeout,
		slots:     make(chan struct{}, opts.InFlight),
		transport: transport,
		missingID: opts.AllowMissingRequestID,
		http:      transport,
	}, nil
}

// Identifier is the decision point's identifier as configured, for the
// decision that consulted its answer.
func (c *Client) Identifier() string {
	if c == nil {
		return ""
	}
	return c.cfg.raw
}

// Ask asks the decision point about env once, within the options' timeout and
// never past ctx's deadline. Whatever it cannot do is an unanswered state
// naming its cause: an envelope without the identifiers mapping version 1
// needs, a client nobody built, an ask past the in-flight bound or no answer
// are unavailable; the deadline is a timeout; a 200 this client will not read
// is refused, and so, under AllowMissingRequestID, is an answer after an
// interim one that names a request.
func (c *Client) Ask(ctx context.Context, env *controlv1.ActionEnvelope) core.External {
	if c == nil || c.http == nil {
		return core.ExternalUnavailable()
	}
	body, ok := mapV1(env)
	if !ok {
		return core.ExternalUnavailable()
	}
	select {
	case c.slots <- struct{}{}:
	default:
		return core.ExternalUnavailable()
	}
	defer func() { <-c.slots }()
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.post(ctx, body, env.GetRequestId())
}

// post sends one question and reads its answer.
func (c *Client) post(ctx context.Context, body []byte, requestID string) core.External {
	var early interim
	req, err := c.request(ctx, body, requestID, &early)
	if err != nil {
		return core.ExternalUnavailable()
	}
	resp, release, err := c.send(req)
	if err == nil {
		defer release()
	}
	switch {
	case early.named.Load():
		// send can still return an answer: a trace the caller's context carries
		// is asked after early, and its error is the one the transport sees.
		return core.ExternalAnswerRefused()
	case err != nil:
		return failed(ctx)
	}
	return c.answer(ctx, resp, requestID)
}

// request is the question as it is sent. Under the setting, early watches the
// interim answers to it.
func (c *Client) request(ctx context.Context, body []byte, requestID string, early *interim) (*http.Request, error) {
	if c.missingID {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{Got1xxResponse: early.got})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.cfg.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, v := range c.headers {
		req.Header.Set(k, v)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set(requestIDHeader, requestID)
	return req, nil
}

// namedEncoding reports whether h names a content encoding, whatever it says,
// and quotes the start of it, by the names it is spelled under in order.
func namedEncoding(h http.Header) (string, bool) {
	var values []string
	named := false
	for _, name := range slices.Sorted(maps.Keys(h)) {
		if spells(name, "Content-Encoding") {
			named = true
			values = append(values, h[name]...)
		}
	}
	text := strings.Join(values, ", ")
	if len(text) > maxNamedEncodingBytes {
		return strconv.QuoteToASCII(text[:maxNamedEncodingBytes]) + "...", named
	}
	return strconv.QuoteToASCII(text), named
}

// answer reads the response to one question.
func (c *Client) answer(ctx context.Context, resp *http.Response, requestID string) core.External {
	if ctx.Err() != nil {
		// The transport can hand back a response that arrived after ctx
		// ended, such as one the server wrote on seeing the connection
		// close; that is no answer.
		return failed(ctx)
	}
	if resp.StatusCode != http.StatusOK {
		return core.ExternalUnavailable()
	}
	if _, encoded := namedEncoding(resp.Header); encoded {
		return core.ExternalAnswerRefused()
	}
	returned := identify(resp.Header, requestID)
	if !isJSON(resp.Header.Values("Content-Type")) || !c.binds(returned) {
		return core.ExternalAnswerRefused()
	}
	text, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	switch {
	case err != nil || ctx.Err() != nil:
		// A body read to its end after the deadline is no answer within it;
		// the transport can report a body the deadline cut as ending cleanly.
		return failed(ctx)
	case len(text) > maxAnswerBytes:
		return core.ExternalAnswerRefused()
	case c.missingID && identify(resp.Trailer, requestID) == idOther:
		// The trailer is whole only once the body is read to its end.
		return core.ExternalAnswerRefused()
	}
	return c.read(text, returned == idAbsent)
}

// binds reports whether what an answer's header returned ties the answer to
// its question: the identifier sent, or none where the setting reads that.
func (c *Client) binds(returned identity) bool {
	return returned == idSent || c.missingID && returned == idAbsent
}

// read reads the answer's body, and counts one read with no identifier.
func (c *Client) read(text []byte, unnamed bool) core.External {
	answer := readAnswer(text, c.cfg.listed)
	if unnamed && answer != core.ExternalAnswerRefused() {
		c.withoutID.Add(1)
	}
	return answer
}

// failed names why no answer came back: the deadline, or anything else.
func failed(ctx context.Context) core.External {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return core.ExternalTimeout()
	}
	return core.ExternalUnavailable()
}
