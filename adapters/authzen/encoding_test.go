package authzen

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
)

// overBoth runs run against a decision point speaking HTTP/1.1 and one
// speaking HTTP/2.
func overBoth(t *testing.T, run func(t *testing.T, start func(http.HandlerFunc) *pdp)) {
	t.Helper()
	t.Run("h1", func(t *testing.T) {
		run(t, func(h http.HandlerFunc) *pdp { return newPDP(t, h) })
	})
	t.Run("h2", func(t *testing.T) {
		var proto atomic.Int64
		run(t, func(h http.HandlerFunc) *pdp { return newH2PDP(t, &proto, h) })
		if proto.Load() != 2 {
			t.Errorf("the decision point was asked over HTTP/%d, want HTTP/2", proto.Load())
		}
	})
}

// labelled is answer(body) declaring codings, one Content-Encoding header
// each; nil declares none. The body is written as it stands, and its length is
// not declared, so an empty one is still a body to read.
func labelled(codings []string, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if codings != nil {
			w.Header()["Content-Encoding"] = codings
		}
		answer("")(w, r)
		_ = http.NewResponseController(w).Flush()
		_, _ = io.WriteString(w, body)
	}
}

// readsOf counts the reads of every body its transport answers with.
type readsOf struct {
	http.RoundTripper
	reads atomic.Int64
}

type countedBody struct {
	io.ReadCloser
	reads *atomic.Int64
}

func (c *readsOf) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(r)
	if err == nil {
		resp.Body = &countedBody{resp.Body, &c.reads}
	}
	return resp, err
}

func (b *countedBody) Read(p []byte) (int, error) {
	b.reads.Add(1)
	return b.ReadCloser.Read(p)
}

// refusedUnread requires that c refuses what it is asked without one read of
// the answer's body, which only the answer's header can have it do: the body
// is refused for what it holds no sooner than it is read.
func refusedUnread(t *testing.T, c *Client) {
	t.Helper()
	counted := &readsOf{RoundTripper: c.transport}
	c.http = counted
	if got := c.Ask(within(t, 30*time.Second), envelope()); got != core.ExternalAnswerRefused() {
		t.Errorf("got %v, want answer refused", got)
	}
	if n := counted.reads.Load(); n != 0 {
		t.Errorf("the body was read %d times before it was refused, want 0", n)
	}
}

// TestAPlainAnswerIsRead: with no Content-Encoding every body here is read,
// so a body refusedUnread finds unread was refused for that header.
func TestAPlainAnswerIsRead(t *testing.T) {
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		for _, body := range []string{`{"decision":true}`, `{"decision":false}`, "", gzipped(t, `{"decision":true}`)} {
			c := client(t, options(start(labelled(nil, body))))
			counted := &readsOf{RoundTripper: c.transport}
			c.http = counted
			c.Ask(within(t, 10*time.Second), envelope())
			if counted.reads.Load() == 0 {
				t.Errorf("a body of %q with no Content-Encoding was not read", body)
			}
		}
	})
}

// agreeing is the metadata that agrees with the configuration of a decision
// point at base.
func agreeing(base string) string {
	return `{"policy_decision_point":"` + base + `","access_evaluation_endpoint":"` + base + askedPath + `"}`
}

func gzipped(t *testing.T, text string) string {
	t.Helper()
	var b bytes.Buffer
	zw := gzip.NewWriter(&b)
	if _, err := io.WriteString(zw, text); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// codings are Content-Encoding headers an answer can carry.
var codings = map[string][]string{
	"gzip":               {"gzip"},
	"br":                 {"br"},
	"deflate":            {"deflate"},
	"identity":           {"identity"},
	"unknown":            {"x-nobody-knows"},
	"empty":              {""},
	"mixed case":         {"GzIp"},
	"several in one":     {"identity, br"},
	"twice":              {"identity", "identity"},
	"twice, gzip last":   {"identity", "gzip"},
	"8 KiB":              {strings.Repeat("a", 8<<10)},
	"8 KiB in 8 headers": slices.Repeat([]string{strings.Repeat("b", 1<<10)}, 8),
}

// TestAnAnswerThatNamesAnEncodingIsRefused: a Content-Encoding refuses the
// answer whatever it says and whatever the body is, before the body is read.
// The same allow and deny with no such header are decisions.
func TestAnAnswerThatNamesAnEncodingIsRefused(t *testing.T) {
	bodies := map[string]struct {
		text  string
		plain core.External
	}{
		"allow": {`{"decision":true}`, core.ExternalAllowed()},
		"deny":  {`{"decision":false}`, core.ExternalDenied()},
		"none":  {"", core.ExternalAnswerRefused()},
	}
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		for name, body := range bodies {
			p := start(labelled(nil, body.text))
			if got := client(t, options(p)).Ask(within(t, 10*time.Second), envelope()); got != body.plain {
				t.Errorf("%s with no Content-Encoding = %v, want %v", name, got, body.plain)
			}
			for coding, values := range codings {
				t.Run(coding+"/"+name, func(t *testing.T) {
					refusedUnread(t, client(t, options(start(labelled(values, body.text)))))
				})
			}
		}
	})
}

// TestEverySpellingOfAnEncodingIsRefused: the header is found as an answer
// writes it, a name with a space in it included, which the parser keeps as it
// came. Under AllowMissingRequestID the refused answer is not counted as read.
func TestEverySpellingOfAnEncodingIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		lines []string
		want  core.External
	}{
		"none":                     {nil, core.ExternalAllowed()},
		"lower case":               {[]string{"content-encoding: br"}, core.ExternalAnswerRefused()},
		"upper case":               {[]string{"CONTENT-ENCODING: BR"}, core.ExternalAnswerRefused()},
		"spaces around the value":  {[]string{"Content-Encoding: \t br \t "}, core.ExternalAnswerRefused()},
		"no value":                 {[]string{"Content-Encoding:"}, core.ExternalAnswerRefused()},
		"only spaces":              {[]string{"Content-Encoding:    "}, core.ExternalAnswerRefused()},
		"a value on the next line": {[]string{"Content-Encoding:", " br"}, core.ExternalAnswerRefused()},
		"a space before the colon": {[]string{"Content-Encoding : br"}, core.ExternalAnswerRefused()},
		"a space inside the name":  {[]string{"content- encoding: br"}, core.ExternalAnswerRefused()},
		"twice, in two cases":      {[]string{"Content-Encoding: identity", "content-encoding: br"}, core.ExternalAnswerRefused()},
	} {
		t.Run(name, func(t *testing.T) {
			named := rawHeaders(append([]string{"X-Request-ID: req-0001"}, tc.lines...)...)
			if got := client(t, rawOptions(rawPDP(t, named), false)).Ask(within(t, 10*time.Second), envelope()); got != tc.want {
				t.Errorf("%q = %v, want %v", tc.lines, got, tc.want)
			}
			c := client(t, rawOptions(rawPDP(t, rawHeaders(tc.lines...)), true))
			if got := c.Ask(within(t, 10*time.Second), envelope()); got != tc.want {
				t.Errorf("%q with no identifier = %v, want %v", tc.lines, got, tc.want)
			}
			var counted uint64
			if tc.want == core.ExternalAllowed() {
				counted = 1
			}
			if n := c.Stats().WithoutRequestID; n != counted {
				t.Errorf("%q: %d answers counted as read with no identifier, want %d", tc.lines, n, counted)
			}
		})
	}
}

// TestAGzipAnswerIsRefused: an answer that is gzip in truth is refused for
// saying so, whether it holds an allow within the answer bound or inflates past
// it.
func TestAGzipAnswerIsRefused(t *testing.T) {
	const allow = `{"decision":true}`
	bodies := map[string]string{
		"an allow":                       gzipped(t, allow),
		"an allow after 1000 empty ones": strings.Repeat(gzipped(t, ""), 1000) + gzipped(t, allow),
		"an allow inflating to 16 MiB":   gzipped(t, allow+strings.Repeat(" ", 16<<20-len(allow))),
	}
	if n := len(bodies["an allow inflating to 16 MiB"]); n > maxAnswerBytes {
		t.Fatalf("the body is %d bytes as sent, want it within the answer bound", n)
	}
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		for name, body := range bodies {
			t.Run(name, func(t *testing.T) {
				refusedUnread(t, client(t, options(start(labelled([]string{"gzip"}, body)))))
			})
		}
	})
}

// TestAnEncodedAnswerIsNotDownloaded: 64 MiB of gzip that decodes to nothing
// ahead of a small allow is refused with none of it read and most of it unsent.
func TestAnEncodedAnswerIsNotDownloaded(t *testing.T) {
	const total, most = 64 << 20, 16 << 20
	// An empty stored block of DEFLATE: bytes on the wire, none decoded.
	nothing := bytes.Repeat([]byte{0, 0, 0, 0xff, 0xff}, 8<<10)
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		sent := make(chan int, 1)
		p := start(func(w http.ResponseWriter, r *http.Request) {
			n := 0
			defer func() { sent <- n }()
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("X-Request-ID", r.Header.Get("X-Request-ID"))
			zw := gzip.NewWriter(w)
			if err := zw.Flush(); err != nil {
				return
			}
			for n < total {
				m, err := w.Write(nothing)
				n += m
				if err != nil {
					return
				}
			}
			_, _ = io.WriteString(zw, `{"decision":true}`)
			_ = zw.Close()
		})
		opts := options(p)
		opts.Timeout = 20 * time.Second
		refusedUnread(t, client(t, opts))
		select {
		case n := <-sent:
			if n > most {
				t.Errorf("the decision point sent %d bytes of a refused answer, want at most %d", n, most)
			}
		case <-time.After(10 * time.Second):
			t.Error("the decision point is still sending a refused answer")
		}
	})
}

// watched answers every request with a plain text body under header, and
// records whether the body was read and closed.
type watched struct {
	header http.Header
	text   string
	reads  int
	closed bool
	body   *strings.Reader
}

func (w *watched) RoundTrip(r *http.Request) (*http.Response, error) {
	h := w.header.Clone()
	h.Set("Content-Type", "application/json")
	h.Set("X-Request-ID", r.Header.Get("X-Request-ID"))
	w.body = strings.NewReader(w.text)
	return &http.Response{StatusCode: http.StatusOK, Header: h, Body: w, Request: r}, nil
}

func (w *watched) Read(p []byte) (int, error) {
	w.reads++
	return w.body.Read(p)
}

func (w *watched) Close() error {
	w.closed = true
	return nil
}

// TestAnEncodedBodyIsNeverRead: the refusal comes before the first read of
// the body, of an answer and of the metadata.
func TestAnEncodedBodyIsNeverRead(t *testing.T) {
	p := newPDP(t, answer(`{}`))
	asks := map[string]struct {
		text string
		do   func(c *Client)
	}{
		"an answer":    {`{"decision":true}`, func(c *Client) { c.Ask(within(t, 10*time.Second), envelope()) }},
		"the metadata": {agreeing(p.URL), func(c *Client) { c.CheckDiscovery(within(t, 10*time.Second)) }},
	}
	for name, ask := range asks {
		t.Run(name, func(t *testing.T) {
			run := func(h http.Header) *watched {
				w := &watched{header: h, text: ask.text}
				c := client(t, options(p))
				c.http = w
				ask.do(c)
				if !w.closed {
					t.Errorf("%v: the body was not closed", h)
				}
				return w
			}
			if w := run(http.Header{}); w.reads == 0 {
				t.Error("a body with no Content-Encoding was not read, so this test sees nothing")
			}
			for coding, values := range codings {
				if w := run(http.Header{"Content-Encoding": values}); w.reads != 0 {
					t.Errorf("%s: the body was read %d times, want 0", coding, w.reads)
				}
			}
		})
	}
}

// TestEveryRequestAsksForNoEncoding: a question, with and without the setting
// that changes its transport, and the metadata request each ask for identity
// and for nothing else.
func TestEveryRequestAsksForNoEncoding(t *testing.T) {
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		p := start(answer(`{"decision":true}`))
		check := func(what string) {
			t.Helper()
			if got := p.lastRequest(t).Header.Values("Accept-Encoding"); !slices.Equal(got, []string{"identity"}) {
				t.Errorf("%s carried Accept-Encoding %q, want only identity", what, got)
			}
		}
		opts := options(p)
		opts.AllowMissingRequestID = true
		client(t, opts).Ask(within(t, 10*time.Second), envelope())
		check("a question under AllowMissingRequestID")
		c := client(t, options(p))
		c.CheckDiscovery(within(t, 10*time.Second))
		check("the metadata request")
		c.Ask(within(t, 10*time.Second), envelope())
		check("a question")
		if p.hits() != 3 {
			t.Errorf("the decision point saw %d requests, want 3", p.hits())
		}
	})
}

// TestTheTransportDecodesNothing: a request that names no encoding of its own
// gets the bytes as they were sent, still labelled, so a request built without
// the header does not bring the transport's decoder back.
func TestTheTransportDecodesNothing(t *testing.T) {
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		sent := gzipped(t, `{"decision":true}`)
		p := start(labelled([]string{"gzip"}, sent))
		req, err := http.NewRequestWithContext(within(t, 10*time.Second), http.MethodGet, p.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, release, err := client(t, options(p)).send(req)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		got, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != sent || resp.Header.Get("Content-Encoding") != "gzip" || resp.Uncompressed {
			t.Errorf("got %d bytes labelled %q, uncompressed %t; want the %d sent, labelled gzip",
				len(got), resp.Header.Get("Content-Encoding"), resp.Uncompressed, len(sent))
		}
	})
}

// TestMetadataThatNamesAnEncodingIsUnknown: a document that would agree is
// unknown under any Content-Encoding, gzip in truth or in name only, and the
// report says that is why.
func TestMetadataThatNamesAnEncodingIsUnknown(t *testing.T) {
	const encoded = "the metadata answer names a content encoding"
	check := func(t *testing.T, start func(http.HandlerFunc) *pdp, values []string, body func(doc string) string, want DiscoveryVerdict) {
		t.Helper()
		var text string
		p := start(func(w http.ResponseWriter, r *http.Request) { labelled(values, text)(w, r) })
		text = body(agreeing(p.URL))
		r := client(t, options(p)).CheckDiscovery(within(t, 10*time.Second))
		if r.Verdict != want || strings.Contains(r.Detail, encoded) != (want == DiscoveryUnknown) {
			t.Errorf("Content-Encoding %.40q = %v (%.300s), want %v", values, r.Verdict, r.Detail, want)
		}
		if !strings.Contains(r.Detail, "signed_metadata is not verified") {
			t.Errorf("the report does not say signed_metadata is unverified: %.300s", r.Detail)
		}
	}
	plain := func(doc string) string { return doc }
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		t.Run("none", func(t *testing.T) { check(t, start, nil, plain, DiscoveryAgrees) })
		for coding, values := range codings {
			t.Run(coding, func(t *testing.T) { check(t, start, values, plain, DiscoveryUnknown) })
			t.Run(coding+", no body", func(t *testing.T) {
				check(t, start, values, func(string) string { return "" }, DiscoveryUnknown)
			})
		}
		t.Run("gzip in truth", func(t *testing.T) {
			check(t, start, []string{"gzip"}, func(doc string) string { return gzipped(t, doc) }, DiscoveryUnknown)
		})
		t.Run("gzip inflating to 16 MiB", func(t *testing.T) {
			check(t, start, []string{"gzip"}, func(doc string) string {
				return gzipped(t, doc+strings.Repeat(" ", 16<<20-len(doc)))
			}, DiscoveryUnknown)
		})
	})
}

// TestTheNamedEncodingIsBounded: the report quotes at most 32 bytes of what
// the header says, with nothing in it a terminal would act on.
func TestTheNamedEncodingIsBounded(t *testing.T) {
	const before, after = "the metadata answer names a content encoding, ", ", and none is read; signed_metadata is not verified"
	for name, tc := range map[string]struct {
		values []string
		quoted string
	}{
		"short":                  {[]string{"br"}, `"br"`},
		"empty":                  {[]string{""}, `""`},
		"two headers":            {[]string{"gzip", "br"}, `"gzip, br"`},
		"32 bytes":               {[]string{strings.Repeat("a", 32)}, `"` + strings.Repeat("a", 32) + `"`},
		"33 bytes":               {[]string{strings.Repeat("a", 33)}, `"` + strings.Repeat("a", 32) + `"...`},
		"8 KiB":                  {[]string{strings.Repeat("a", 8<<10)}, `"` + strings.Repeat("a", 32) + `"...`},
		"33 headers":             {slices.Repeat([]string{"a"}, 33), `"` + strings.Repeat("a, ", 10) + `a,"...`},
		"8 KiB of escapes":       {[]string{strings.Repeat("\x1b", 8<<10)}, `"` + strings.Repeat(`\x1b`, 32) + `"...`},
		"8 KiB that is not text": {[]string{strings.Repeat("\xff", 8<<10)}, `"` + strings.Repeat(`\xff`, 32) + `"...`},
	} {
		t.Run(name, func(t *testing.T) {
			p := newPDP(t, answer(`{}`))
			c := client(t, options(p))
			c.http = &watched{header: http.Header{"Content-Encoding": tc.values}, text: agreeing(p.URL)}
			r := c.CheckDiscovery(within(t, 10*time.Second))
			if want := before + tc.quoted + after; r.Verdict != DiscoveryUnknown || r.Detail != want {
				t.Errorf("%v (%.300s), want unknown (%s)", r.Verdict, r.Detail, want)
			}
		})
	}
}

// TestTheNamedEncodingHasOneOrder: an answer that spells the header two ways
// is reported in the same words each time.
func TestTheNamedEncodingHasOneOrder(t *testing.T) {
	h := http.Header{"Content-Encoding": {"identity", "gzip"}, "Content- Encoding": {"br"}, "Content-Encoding ": {"zstd"}}
	for range 100 {
		if text, named := namedEncoding(h); text != `"br, identity, gzip, zstd"` || !named {
			t.Fatalf("namedEncoding = %s, %t; want the values in the order of the names", text, named)
		}
	}
}

// TestAnEncodedRedirectIsNotFollowed: a redirect that names an encoding is no
// answer and leads nowhere, for a question and for the metadata.
func TestAnEncodedRedirectIsNotFollowed(t *testing.T) {
	overBoth(t, func(t *testing.T, start func(http.HandlerFunc) *pdp) {
		var p *pdp
		p = start(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path != "/elsewhere":
				w.Header().Set("Location", "/elsewhere")
				w.Header().Set("Content-Encoding", "gzip")
				w.WriteHeader(http.StatusTemporaryRedirect)
			case r.Method == http.MethodGet:
				answer(agreeing(p.URL))(w, r)
			default:
				answer(`{"decision":true}`)(w, r)
			}
		})
		c := client(t, options(p))
		if got := c.Ask(within(t, 10*time.Second), envelope()); got != core.ExternalUnavailable() {
			t.Errorf("an encoded redirect = %v, want unavailable", got)
		}
		if r := c.CheckDiscovery(within(t, 10*time.Second)); r.Verdict != DiscoveryUnknown {
			t.Errorf("an encoded redirect of the metadata = %v (%s), want unknown", r.Verdict, r.Detail)
		}
		if p.hits() != 2 {
			t.Errorf("the decision point saw %d requests, want 2", p.hits())
		}
	})
}
