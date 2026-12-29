package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
)

// decisionPoint answers every evaluation with decision true and context {},
// as the qualified upstream does, and returns X-Request-ID only for the
// subject "echoed".
func decisionPoint(t *testing.T) string {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct {
			Subject struct {
				ID string `json:"id"`
			} `json:"subject"`
		}
		if r.URL.Path != "/access/v1/evaluation" || json.NewDecoder(r.Body).Decode(&q) != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if q.Subject.ID == "echoed" {
			w.Header().Set("X-Request-ID", r.Header.Get("X-Request-ID"))
		}
		_, _ = io.WriteString(w, `{"decision": true, "context": {}}`)
	}))
	t.Cleanup(ts.Close)
	return ts.URL
}

func askCase(id, subject string) qualCase {
	return qualCase{ID: id, Phase: phaseLive, Expected: "allowed", Kernel: "k", Ask: &question{
		Subject: entity{Type: "service", ID: subject}, Action: "files.read", Resource: entity{Type: "doc", ID: "d"},
	}}
}

// TestAskReadsAsTheClientDoes: the outcome is the client's own reading with
// the setting on, so an allow without the echo is read; the control, with the
// setting off, refuses that answer alone, and the bare exchange shows no echo
// came.
func TestAskReadsAsTheClientDoes(t *testing.T) {
	set := &caseSet{timeout: 5 * time.Second, Cases: []qualCase{askCase("echoed", "echoed"), askCase("silent", "silent")}}
	got, err := ask(context.Background(), set, decisionPoint(t), phaseLive)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][3]string{
		"echoed": {"allowed", "allowed", "qualify-echoed"},
		"silent": {"allowed", "answer refused", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("%d observations, want %d", len(got), len(want))
	}
	for _, o := range got {
		w := want[o.ID]
		echoed := strings.Join(o.Observed.Wire.RequestIDEchoed, ",")
		if o.Observed.Outcome != w[0] || o.Observed.Control != w[1] || echoed != w[2] {
			t.Errorf("%s: outcome %q control %q echo %q, want %q", o.ID, o.Observed.Outcome, o.Observed.Control, echoed, w)
		}
		if o.Observed.Wire.Status != http.StatusOK || string(o.Observed.Wire.Body) != `{"decision":true,"context":{}}` {
			t.Errorf("%s: the bare exchange recorded %d %s", o.ID, o.Observed.Wire.Status, o.Observed.Wire.Body)
		}
	}
}

// zipped is text as gzip sends it.
func zipped(t *testing.T, text string) string {
	t.Helper()
	var packed bytes.Buffer
	zw := gzip.NewWriter(&packed)
	_, err := io.WriteString(zw, text)
	if err := errors.Join(err, zw.Close()); err != nil {
		t.Fatal(err)
	}
	return packed.String()
}

// TestTheBareExchangeRecordsAnEncodedAnswerAsItCame: the probe asks for no
// encoding, and an answer that names one is recorded by that name and by the
// bytes sent, never as the text it decodes to. An answer that names none says
// so.
func TestTheBareExchangeRecordsAnEncodedAnswerAsItCame(t *testing.T) {
	const allow = `{"decision":true}`
	type recorded struct {
		Encoding []string        `json:"content_encoding"`
		Body     json.RawMessage `json:"body"`
		Text     string          `json:"text"`
		Encoded  []byte          `json:"encoded_body"`
		Error    string          `json:"error"`
	}
	packed := zipped(t, allow)
	for name, c := range map[string]struct {
		sent string
		want recorded
	}{
		"gzip":                      {packed, recorded{Encoding: []string{"gzip"}, Encoded: []byte(packed)}},
		"plain labelled gzip":       {allow, recorded{Encoding: []string{"gzip"}, Encoded: []byte(allow)}},
		"plain labelled identity":   {allow, recorded{Encoding: []string{"identity"}, Encoded: []byte(allow)}},
		"plain labelled by nothing": {allow, recorded{Encoding: []string{""}, Encoded: []byte(allow)}},
		"named twice":               {allow, recorded{Encoding: []string{"identity", "gzip"}, Encoded: []byte(allow)}},
		"none":                      {allow, recorded{Encoding: []string{}, Body: json.RawMessage(allow)}},
	} {
		t.Run(name, func(t *testing.T) {
			var asked []string
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked = r.Header.Values("Accept-Encoding")
				w.Header().Set("Content-Type", "application/json")
				for _, v := range c.want.Encoding {
					w.Header().Add("Content-Encoding", v)
				}
				_, _ = io.WriteString(w, c.sent)
			}))
			defer ts.Close()
			raw, err := json.Marshal(probe(context.Background(), ts.URL, "q", askCase("a", "a").Ask, 5*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(asked, []string{"identity"}) {
				t.Errorf("the probe asked for encodings %q, want identity alone", asked)
			}
			var got recorded
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("recorded %s, want encoding %q, body %q and encoded body %q", raw, c.want.Encoding, c.want.Body, c.want.Encoded)
			}
		})
	}
}

// TestTheBareExchangeSaysWhenItWasCut: an answer past 4096 bytes is recorded by
// its first 4096 and marked, whatever form it is recorded in, and one of 4096
// is whole.
func TestTheBareExchangeSaysWhenItWasCut(t *testing.T) {
	const allow = `{"decision":true}`
	long := `{"decision":true,"context":{"x":"` + strings.Repeat("a", 6000) + `"}}`
	if len(long) != 6036 {
		t.Fatalf("the long answer holds %d bytes, want 6036", len(long))
	}
	for name, c := range map[string]struct {
		encoding, sent, text, body, encoded string
		cut                                 bool
	}{
		"plain":                      {sent: long, text: long[:4096], cut: true},
		"gzip":                       {encoding: "gzip", sent: long, encoded: long[:4096], cut: true},
		"one byte past":              {sent: strings.Repeat("b", 4097), text: strings.Repeat("b", 4096), cut: true},
		"all of the bound":           {sent: strings.Repeat("b", 4096), text: strings.Repeat("b", 4096)},
		"gzip, one byte past":        {encoding: "gzip", sent: strings.Repeat("b", 4097), encoded: strings.Repeat("b", 4096), cut: true},
		"gzip, all of the bound":     {encoding: "gzip", sent: strings.Repeat("b", 4096), encoded: strings.Repeat("b", 4096)},
		"JSON before the cut":        {sent: allow + strings.Repeat(" ", 4096), body: allow, cut: true},
		"short":                      {sent: allow, body: allow},
		"short gzip":                 {encoding: "gzip", sent: allow, encoded: allow},
		"no UTF-8":                   {sent: "\x1f\x8b\xff", encoded: "\x1f\x8b\xff"},
		"no UTF-8 in a JSON string":  {sent: "{\"x\":\"\xff\"}", encoded: "{\"x\":\"\xff\"}"},
		"a character across the cut": {sent: strings.Repeat("b", 4095) + "\u00e9", encoded: strings.Repeat("b", 4095) + "\xc3", cut: true},
		"the replacement character":  {sent: "\ufffd", text: "\ufffd"},
	} {
		t.Run(name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.encoding != "" {
					w.Header().Set("Content-Encoding", c.encoding)
				}
				_, _ = io.WriteString(w, c.sent)
			}))
			defer ts.Close()
			raw, err := json.Marshal(probe(context.Background(), ts.URL, "q", askCase("a", "a").Ask, 5*time.Second))
			if err != nil {
				t.Fatal(err)
			}
			var got struct {
				Body    json.RawMessage `json:"body"`
				Text    string          `json:"text"`
				Encoded []byte          `json:"encoded_body"`
				Cut     bool            `json:"cut"`
				Error   string          `json:"error"`
			}
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
			if got.Cut != c.cut || got.Error != "" {
				t.Errorf("recorded as cut: %v, error %q; want %v and none", got.Cut, got.Error, c.cut)
			}
			if got.Text != c.text || string(got.Body) != c.body || string(got.Encoded) != c.encoded {
				t.Errorf("recorded text of %d bytes, body of %d and encoded body of %d (%.80q); want %d, %d and %d (%.80q)",
					len(got.Text), len(got.Body), len(got.Encoded), got.Encoded, len(c.text), len(c.body), len(c.encoded), c.encoded)
			}
		})
	}
}

// TestTheHarnessNeverAsksForAnEncodingByItself: a request that names no encoding
// goes out without one, so the transport has nothing to decode unseen.
func TestTheHarnessNeverAsksForAnEncodingByItself(t *testing.T) {
	asked := []string{"never asked"}
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked = r.Header.Values("Accept-Encoding")
	}))
	defer ts.Close()
	if err := waitFor(context.Background(), ts.URL, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Errorf("the request asked for encodings %q, want none named", asked)
	}
}

// TestThePlaneRunsUnderTheSetupTheResultNames: the plane's template sets, in
// its pdp block, the two keys the client cases run with.
func TestThePlaneRunsUnderTheSetupTheResultNames(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "gateway.yaml.tmpl"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, _ := strings.Cut(string(raw), "\npdp:\n")
	block, _, ok := strings.Cut(rest, "\n\n")
	if !ok {
		t.Fatal("the template has no pdp block")
	}
	lines := strings.Split(block, "\n")
	for _, want := range []string{"  identifier: @PDP@", "  allow_plaintext: true", "  allow_missing_request_id: true"} {
		if !slices.Contains(lines, want) {
			t.Errorf("the pdp block lacks %q:\n%s", want, block)
		}
	}
}

// TestTheTrackedCasesLoad: the case set the script runs is one the harness
// reads, with a case of every phase.
func TestTheTrackedCasesLoad(t *testing.T) {
	set, _, err := loadCases(filepath.Join("..", "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, phase := range []string{phaseLive, phaseGateway, phaseStopped} {
		if !slices.ContainsFunc(set.Cases, func(c qualCase) bool { return c.Phase == phase }) {
			t.Errorf("no case runs in the %s phase", phase)
		}
	}
}

// TestAskStoppedIsUnavailable: nothing listening is unavailable, and a
// stopped ask records no exchange of its own.
func TestAskStoppedIsUnavailable(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	stopped := ts.URL
	ts.Close()
	c := askCase("stopped", "echoed")
	c.Phase, c.Expected = phaseStopped, "unavailable"
	got, err := ask(context.Background(), &caseSet{timeout: 5 * time.Second, Cases: []qualCase{c}}, stopped, phaseStopped)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Observed.Outcome != "unavailable" || got[0].Observed.Wire != nil || got[0].Observed.Control != "" {
		t.Errorf("observed %+v, want one unavailable with no exchange", got)
	}
}

// TestAskRefusesAnIdentifierThePlaneWouldRefuse: a plaintext identifier off
// the loopback builds no client, which is the harness's error and no case.
func TestAskRefusesAnIdentifierThePlaneWouldRefuse(t *testing.T) {
	c := askCase("a", "echoed")
	c.Phase = phaseStopped
	set := &caseSet{timeout: time.Second, Cases: []qualCase{c}}
	if got, err := ask(context.Background(), set, "http://192.0.2.1:8080", phaseStopped); err == nil {
		t.Errorf("asked: %+v", got)
	}
}

// TestGatewayObservations: a case's lines are its own file name's, a longer id
// sharing its prefix is another case, lines naming paths are left out, the
// product's names are replaced, and a case with no last line is not observed.
func TestGatewayObservations(t *testing.T) {
	set := &caseSet{Cases: []qualCase{
		{ID: "veto", Phase: phaseGateway}, {ID: "veto-2", Phase: phaseGateway},
		{ID: "gone", Phase: phaseGateway}, {ID: "stuck", Phase: phaseGateway},
	}}
	log := strings.Join([]string{
		"veto.json plane: state in /private/tmp/x",
		"veto.json identity: principal demo-agent, agent q",
		"veto.json step[0].decided.verdict: want DENY, got INDETERMINATE",
		"veto.json failed",
		"veto-2.json step[0] call: ok",
		"veto-2.json passed",
		"stuck.json could not run: " + brand.CLI + " is missing",
		"gone step[0] call: ok",
	}, "\n")
	got := gatewayObservations(set, []byte(log))
	want := map[string]string{
		"veto":   "failed|step[0].decided.verdict: want DENY, got INDETERMINATE|failed",
		"veto-2": "passed|step[0] call: ok|passed",
		"stuck":  "could not run|could not run: <cli> is missing",
	}
	if len(got) != len(want) {
		t.Fatalf("%d observations, want %d: %+v", len(got), len(want), got)
	}
	for _, o := range got {
		line := o.Observed.Outcome + "|" + strings.Join(o.Observed.Lines, "|")
		if line != want[o.ID] {
			t.Errorf("%s: %q, want %q", o.ID, line, want[o.ID])
		}
	}
}

// TestLoadWritesEveryLine: objects go before relations, each as the member
// the writer reads, and a write the directory refuses stops the load.
func TestLoadWritesEveryLine(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	refuse := false
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		paths = append(paths, r.URL.Path+" "+string(body))
		if refuse || err != nil {
			http.Error(w, "no", http.StatusBadRequest)
		}
	}))
	defer ts.Close()
	dir := t.TempDir()
	files := map[string]string{
		"objects.jsonl":   "{\"type\":\"service\",\"id\":\"a\"}\n\n{\"type\":\"doc\",\"id\":\"d\"}\n",
		"relations.jsonl": "{\"object_type\":\"doc\",\"object_id\":\"d\",\"relation\":\"r\",\"subject_type\":\"service\",\"subject_id\":\"a\"}\n",
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	n, err := load(context.Background(), ts.URL, dir)
	if err != nil || n != 3 {
		t.Fatalf("wrote %d, %v; want 3", n, err)
	}
	want := []string{
		`/api/v3/directory/object {"object":{"type":"service","id":"a"}}`,
		`/api/v3/directory/object {"object":{"type":"doc","id":"d"}}`,
		`/api/v3/directory/relation {"relation":{"object_type":"doc","object_id":"d","relation":"r","subject_type":"service","subject_id":"a"}}`,
	}
	if strings.Join(paths, "\n") != strings.Join(want, "\n") {
		t.Errorf("writes\n%s\nwant\n%s", strings.Join(paths, "\n"), strings.Join(want, "\n"))
	}
	mu.Lock()
	refuse = true
	mu.Unlock()
	if _, err := load(context.Background(), ts.URL, dir); err == nil {
		t.Error("a refused write did not stop the load")
	}
	if err := os.WriteFile(filepath.Join(dir, "relations.jsonl"), []byte("[1]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	refuse = false
	mu.Unlock()
	if _, err := load(context.Background(), ts.URL, dir); err == nil {
		t.Error("a line that is no JSON object was written")
	}
}
