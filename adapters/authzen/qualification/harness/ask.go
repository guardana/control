package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/guardana/control/adapters/authzen"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

// observation is what one case saw. Outcome is what the verdict compares;
// the rest is there for a reader to see why.
type observation struct {
	ID       string `json:"id"`
	Observed struct {
		Outcome string `json:"outcome"`
		Detail  string `json:"detail,omitempty"`
		Wire    *wire  `json:"wire,omitempty"`
		// Control is what the client reads of the same question with the
		// setting off. It feeds no verdict: it shows whether the setting is
		// what made the answer readable.
		Control string   `json:"control_setting_off,omitempty"`
		Lines   []string `json:"lines,omitempty"`
	} `json:"observed"`
}

// wire is one exchange with the decision point outside the client: the same
// subject, action and resource posted as a bare AuthZEN question, and what
// came back as the client would read it.
type wire struct {
	Status      int      `json:"status"`
	ContentType []string `json:"content_type"`
	// ContentEncoding is every value the answer names, and empty for none.
	ContentEncoding []string        `json:"content_encoding"`
	RequestIDSent   string          `json:"x_request_id_sent"`
	RequestIDEchoed []string        `json:"x_request_id_returned"`
	Body            json.RawMessage `json:"body,omitempty"`
	Text            string          `json:"text,omitempty"`
	// EncodedBody is the bytes, as they came, of an answer that names an
	// encoding or is not UTF-8, which Body and Text could not hold unaltered.
	EncodedBody []byte `json:"encoded_body,omitempty"`
	// Cut says that the answer was longer than wireBytes, and that Body, Text or
	// EncodedBody holds that many of its first bytes alone.
	Cut   bool   `json:"cut,omitempty"`
	Error string `json:"error,omitempty"`
}

// wireBytes is how much of an answer wire holds.
const wireBytes = 4 << 10

// setup is what options sets, as the result states it. gateway.yaml.tmpl sets
// the same two keys for the cases that run through the plane.
const setup = "pdp.allow_missing_request_id setting on, loopback plaintext"

// options are the client's options as the plane builds them from its pdp
// keys, for a plaintext decision point on the loopback that returns no
// request identifier.
func options(identifier string, timeout time.Duration, informational []string) authzen.Options {
	return authzen.Options{
		Identifier:            identifier,
		AllowPlaintext:        true,
		AllowMissingRequestID: true,
		Timeout:               timeout,
		InFlight:              16,
		Informational:         informational,
	}
}

// envelope is the call the plane would propose for q: what mapping version 1
// reads of it and nothing the decision point is not sent.
func envelope(id string, q *question) *controlv1.ActionEnvelope {
	return &controlv1.ActionEnvelope{
		SchemaVersion: "1.0",
		RequestId:     "qualify-" + id,
		ProjectId:     "demo",
		TenantId:      "acme",
		Principal:     &controlv1.Principal{Type: q.Subject.Type, Id: q.Subject.ID},
		Action:        &controlv1.Action{Name: q.Action, Effect: controlv1.EffectClass_EFFECT_CLASS_READ},
		Resource:      &controlv1.Resource{Type: q.Resource.Type, Id: q.Resource.ID},
	}
}

// ask runs every case of phase against identifier through the client and
// returns what each saw. A client the options cannot build is the harness's
// failure, not an observation.
func ask(ctx context.Context, set *caseSet, identifier, phase string) ([]observation, error) {
	var out []observation
	for _, c := range set.Cases {
		if c.Phase != phase || (c.Ask == nil && !c.Discovery) {
			continue
		}
		o, err := askOne(ctx, set, c, identifier)
		if err != nil {
			return nil, fmt.Errorf("case %s: %w", c.ID, err)
		}
		out = append(out, o)
	}
	return out, nil
}

// askOne asks about one case: the metadata, or the question. Live, a question
// also records the bare exchange and the control beside it.
func askOne(ctx context.Context, set *caseSet, c qualCase, identifier string) (observation, error) {
	o := observation{ID: c.ID}
	var informational []string
	if c.Ask != nil {
		informational = c.Ask.Informational
	}
	opts := options(identifier, set.timeout, informational)
	client, err := authzen.New(opts)
	if err != nil {
		return o, err
	}
	if c.Discovery {
		r := client.CheckDiscovery(ctx)
		o.Observed.Outcome, o.Observed.Detail = r.Verdict.String(), r.Detail
		return o, nil
	}
	env := envelope(c.ID, c.Ask)
	o.Observed.Outcome = client.Ask(ctx, env).String()
	if c.Phase != phaseLive {
		return o, nil
	}
	o.Observed.Wire = probe(ctx, identifier, env.GetRequestId(), c.Ask, set.timeout)
	opts.AllowMissingRequestID = false
	control, err := authzen.New(opts)
	if err != nil {
		return o, err
	}
	o.Observed.Control = control.Ask(ctx, env).String()
	return o, nil
}

// probe posts the bare question and records the answer as it came. It never
// feeds a verdict: it shows which of the client's checks an answer met.
func probe(ctx context.Context, identifier, requestID string, q *question, timeout time.Duration) *wire {
	w := &wire{RequestIDSent: requestID}
	body, err := json.Marshal(map[string]any{
		"subject":  map[string]string{"type": q.Subject.Type, "id": q.Subject.ID},
		"action":   map[string]string{"name": q.Action},
		"resource": map[string]string{"type": q.Resource.Type, "id": q.Resource.ID},
	})
	if err != nil {
		w.Error = err.Error()
		return w
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	endpoint := strings.TrimSuffix(identifier, "/") + "/access/v1/evaluation"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		w.Error = err.Error()
		return w
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Encoding", "identity")
	req.Header.Set("X-Request-ID", requestID)
	resp, err := loopbackHTTP.Do(req)
	if err != nil {
		w.Error = err.Error()
		return w
	}
	defer resp.Body.Close() //nolint:errcheck // the answer is read; nothing to lose on close
	w.Status = resp.StatusCode
	w.ContentType = resp.Header.Values("Content-Type")
	w.ContentEncoding = append([]string{}, resp.Header.Values("Content-Encoding")...)
	w.RequestIDEchoed = append([]string{}, resp.Header.Values("X-Request-ID")...)
	text, err := io.ReadAll(io.LimitReader(resp.Body, wireBytes+1))
	if err != nil {
		w.Error = err.Error()
	}
	if len(text) > wireBytes {
		text, w.Cut = text[:wireBytes], true
	}
	if len(w.ContentEncoding) > 0 || !utf8.Valid(text) {
		w.EncodedBody = text
		return w
	}
	var compact bytes.Buffer
	if json.Valid(text) && json.Compact(&compact, text) == nil {
		w.Body = compact.Bytes()
	} else {
		w.Text = string(text)
	}
	return w
}

// loopbackHTTP reaches only what it is pointed at: no proxy from the
// environment and no redirect followed. It never decodes an answer on its own,
// which would hide that one was encoded.
var loopbackHTTP = &http.Client{
	Transport:     &http.Transport{Proxy: nil, DisableCompression: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}
