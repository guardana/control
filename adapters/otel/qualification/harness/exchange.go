package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// The kinds of request that brought no answer back.
const (
	failedCertificate = "certificate"
	failedTimeout     = "timeout"
	failedConnection  = "connection"
)

// Bounds of what the recorder reads of an answer, past the exporter's own
// 64 KiB, and of what it keeps of its text.
const (
	maxRecordedAnswer = 128 << 10
	maxAnswerText     = 256
)

// exchange is an answer as it came, or the kind of failure that came instead.
type exchange struct {
	Status   int    `json:"status,omitempty"`
	Bytes    int    `json:"bytes"`
	SHA256   string `json:"sha256,omitempty"`
	Text     string `json:"text,omitempty"`
	Protocol string `json:"protocol,omitempty"`
	TLS      string `json:"tls,omitempty"`
	Failure  string `json:"failure,omitempty"`
	// Times is how many exchanges of a step were alike.
	Times int `json:"times"`
}

// recorder passes the exporter's requests on and keeps what came back. The
// exporter reads the same bytes it would without it.
type recorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	seen []exchange
}

// newRecorder is the transport a plane's own client uses, but for its trust,
// which is trust's alone, and the environment's proxy, which it does not read.
func newRecorder(trust *tls.Config) *recorder {
	return &recorder{base: &http.Transport{TLSClientConfig: trust, ForceAttemptHTTP2: true, MaxIdleConns: 100,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ExpectContinueTimeout: time.Second}}
}

func (r *recorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		r.keep(exchange{Failure: failureKind(err)})
		return nil, err
	}
	text, err := io.ReadAll(io.LimitReader(resp.Body, maxRecordedAnswer))
	sum := sha256.Sum256(text)
	e := exchange{Status: resp.StatusCode, Bytes: len(text), SHA256: hex.EncodeToString(sum[:]), Protocol: resp.Proto,
		Text: strings.ToValidUTF8(string(text[:min(len(text), maxAnswerText)]), "\uFFFD")}
	if resp.TLS != nil {
		e.TLS = tls.VersionName(resp.TLS.Version)
	}
	r.keep(e)
	rest := io.Reader(resp.Body)
	if err != nil {
		rest = failing{err}
	}
	resp.Body = &replayed{Reader: io.MultiReader(bytes.NewReader(text), rest), Closer: resp.Body}
	return resp, nil
}

type replayed struct {
	io.Reader
	io.Closer
}

type failing struct{ err error }

func (f failing) Read([]byte) (int, error) { return 0, f.err }

func failureKind(err error) string {
	var cert *tls.CertificateVerificationError
	var timed interface{ Timeout() bool }
	switch {
	case errors.As(err, &cert):
		return failedCertificate
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &timed) && timed.Timeout():
		return failedTimeout
	}
	return failedConnection
}

func (r *recorder) keep(e exchange) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seen = append(r.seen, e)
}

// take returns what was kept since the last take, one entry for each kind of
// exchange in the order they first came.
func (r *recorder) take() []exchange {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []exchange{}
	at := map[exchange]int{}
	for _, e := range r.seen {
		i, ok := at[e]
		if !ok {
			i = len(out)
			at[e], out = i, append(out, e)
		}
		out[i].Times++
	}
	r.seen = nil
	return out
}
