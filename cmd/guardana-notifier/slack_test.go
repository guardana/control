package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/guardana/control/internal/notice"
)

const (
	// slackPath is the secret part of a webhook's URL; its characters are
	// spelled otherwise by each encoding slackForms knows.
	slackPath = "/services/pathmarker/a+b=c/d?e"
	slackSaid = self + "slack: " + heldID + ": "
	slackMay  = "; the message may have been taken\n"
)

// slackHook stands in for the webhook and counts connections and messages.
type slackHook struct {
	*httptest.Server
	connections, messages atomic.Int64
	last                  atomic.Value
}

func newSlackHook(t *testing.T, answer http.HandlerFunc) *slackHook {
	t.Helper()
	h := &slackHook{}
	h.Server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil && r.Method == http.MethodPost && r.URL.RequestURI() == slackPath {
			h.messages.Add(1)
			h.last.Store(string(body))
		}
		answer(w, r)
	}))
	h.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			h.connections.Add(1)
		}
	}
	h.Start()
	t.Cleanup(h.Close)
	return h
}

func slackSays(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// slackForms are the spellings of a secret an output is searched for. Base64
// has three, one for each place the secret can begin in a longer text.
func slackForms(secret string) []string {
	forms := []string{secret, url.QueryEscape(secret), url.PathEscape(secret), hex.EncodeToString([]byte(secret))}
	for before, skip := range []int{0, 2, 3} {
		text := []byte(strings.Repeat("x", before) + secret)
		whole := text[:len(text)/3*3]
		forms = append(forms, base64.StdEncoding.EncodeToString(whole)[skip:], base64.URLEncoding.EncodeToString(whole)[skip:])
	}
	return forms
}

// slackLeak is the first form of the webhook's URL or its path that output
// holds, or empty. An address is no secret: a refused connection names it.
func slackLeak(output, hook string) string {
	output = strings.ToLower(output)
	for _, secret := range []string{hook, slackPath, "pathmarker"} {
		for _, form := range slackForms(secret) {
			if strings.Contains(output, strings.ToLower(form)) {
				return form
			}
		}
	}
	return ""
}

// slackRun is one run of the program with hook in its credential file. No run
// may print any of it, or claim a delivery.
func slackRun(t *testing.T, name, hook string, args ...string) ran {
	t.Helper()
	r := start(t, strings.NewReader(heldLine), append([]string{"slack", "--url-file", written(t, hook+"\n", 0o600)}, args...)...)
	if form := slackLeak(r.stdout+r.stderr, hook); form != "" {
		t.Errorf("%s: the output holds %q of the URL: %+v", name, form, r)
	}
	if strings.Contains(strings.ToLower(r.stdout+r.stderr), "delivered") {
		t.Errorf("%s: the output claims a delivery: %+v", name, r)
	}
	return r
}

// TestTheSearchForTheURLFindsIt is the control of every run below.
func TestTheSearchForTheURLFindsIt(t *testing.T) {
	const hook = "http://127.0.0.1:1" + slackPath
	for _, printed := range []string{
		hook, strings.ToUpper(hook), "POST " + slackPath, "at pathmarker",
		url.QueryEscape(hook), url.PathEscape(slackPath), hex.EncodeToString([]byte(hook)),
		base64.StdEncoding.EncodeToString([]byte(hook)), base64.RawURLEncoding.EncodeToString([]byte("a" + hook)),
		base64.StdEncoding.EncodeToString([]byte("ab" + slackPath)),
	} {
		if slackLeak(slackSaid+printed+"\n", hook) == "" {
			t.Errorf("not found in %q", printed)
		}
	}
	if form := slackLeak(slackSaid+"HTTP status 404"+slackMay, hook); form != "" {
		t.Errorf("found %q where nothing of the URL is", form)
	}
}

// TestSlackTakesTheMessage: one post holds the notice, and the line names it
// and claims no more than Slack said.
func TestSlackTakesTheMessage(t *testing.T) {
	hook := newSlackHook(t, slackSays(slackAnswers(t).Taken.Status, slackAnswers(t).Taken.Body))
	want := ran{0, "accepted by Slack: " + heldID + "\n", ""}
	if got := slackRun(t, "taken", hook.URL+slackPath); got != want || hook.messages.Load() != 1 {
		t.Fatalf("%+v and %d message(s), want %+v and one", got, hook.messages.Load(), want)
	}
	message, _ := hook.last.Load().(string)
	for _, part := range []string{`{"text":"A tool call is held for approval. ` + heldID + `"`, `"Tool: toolmarker"`, `"Principal: principalmarker"`} {
		if !strings.Contains(message, part) {
			t.Errorf("the message lacks %s: %s", part, message)
		}
	}
}

type slackDocumented struct {
	Taken struct {
		Body   string
		Status int
	}
	Errors []struct {
		Body   string
		Status int
	}
}

func slackAnswers(t *testing.T) slackDocumented {
	t.Helper()
	raw, err := os.ReadFile("../../adapters/notifier/slack/testdata/documented-answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var d slackDocumented
	if err := json.Unmarshal(raw, &d); err != nil || len(d.Errors) == 0 {
		t.Fatalf("%d documented error(s), %v", len(d.Errors), err)
	}
	return d
}

// TestSlackSaysWhyTheMessageIsNotKnownTaken: each answer but the documented
// one exits 1 with one line, which names a documented error and withholds any
// other text.
func TestSlackSaysWhyTheMessageIsNotKnownTaken(t *testing.T) {
	const status = slackSaid + "the service did not say it took the message: HTTP status "
	const unknown = "an answer this program does not know"
	type answer struct {
		status    int
		body, why string
	}
	answers := []answer{
		{200, "OK", unknown}, {200, "<html>ok pathmarker</html>", unknown}, {200, "", unknown}, {201, "ok", unknown},
		{404, "no_service pathmarker", unknown}, {500, "rollup_error", unknown}, {400, strings.Repeat("no_text", 1000), unknown},
	}
	for _, e := range slackAnswers(t).Errors {
		if e.Status == 0 {
			e.Status = 404
		}
		answers = append(answers, answer{e.Status, e.Body, e.Body})
	}
	for _, a := range answers {
		hook := newSlackHook(t, slackSays(a.status, a.body))
		name := fmt.Sprintf("%d %.40q", a.status, a.body)
		want := ran{1, "", fmt.Sprintf("%s%d: %s%s", status, a.status, a.why, slackMay)}
		if got := slackRun(t, name, hook.URL+slackPath); got != want || hook.messages.Load() != 1 {
			t.Errorf("%s: %+v and %d message(s)\nwant %+v and one", name, got, hook.messages.Load(), want)
		}
	}
}

// TestSlackFollowsNoRedirectAndPostsOnce: what else can become of a post, and
// which of it leaves open that the message was taken.
func TestSlackFollowsNoRedirectAndPostsOnce(t *testing.T) {
	elsewhere := newSlackHook(t, slackSays(200, "ok"))
	hangUp := func(w http.ResponseWriter, _ *http.Request) {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close()
		}
	}
	for name, c := range map[string]struct {
		answer http.HandlerFunc
		args   []string
		want   string
	}{
		"a redirect": {func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Location", elsewhere.URL+slackPath)
			w.WriteHeader(http.StatusTemporaryRedirect)
		}, nil, "the service answered with a redirect, which is not followed: HTTP status 307" + slackMay},
		"too many": {slackSays(429, "ok"), nil,
			"the service takes no message now: HTTP status 429, and it asked for no wait of 1 to 5 seconds\n"},
		"no answer": {func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }, []string{"--timeout", "2s"},
			"the post got no answer: no answer within the time limit" + slackMay},
		"a closed connection": {hangUp, nil, "the post got no answer: the connection closed before the answer ended" + slackMay},
	} {
		hook := newSlackHook(t, c.answer)
		want := ran{1, "", slackSaid + c.want}
		if got := slackRun(t, name, hook.URL+slackPath, c.args...); got != want || hook.messages.Load() != 1 {
			t.Errorf("%s: %+v and %d message(s)\nwant %+v and one", name, got, hook.messages.Load(), want)
		}
	}
	if n := elsewhere.connections.Load(); n != 0 {
		t.Errorf("%d connection(s) to where a redirect pointed", n)
	}
	gone := newSlackHook(t, slackSays(200, "ok"))
	gone.Close()
	want := ran{1, "", slackSaid + "the post got no answer: dial tcp " + strings.TrimPrefix(gone.URL, "http://") + ": connect: connection refused\n"}
	if got := slackRun(t, "nobody listens", gone.URL+slackPath); got != want {
		t.Errorf("nobody listens: %+v\nwant %+v", got, want)
	}
}

// TestSlackRefusesAURLBeforeItConnects: each URL leads to the stand-in but
// for what is refused in it.
func TestSlackRefusesAURLBeforeItConnects(t *testing.T) {
	hook := newSlackHook(t, slackSays(200, "ok"))
	host := strings.TrimPrefix(hook.URL, "http://")
	_, port, err := net.SplitHostPort(host)
	if err != nil {
		t.Fatal(err)
	}
	const refused = "the URL is refused: "
	const bytes = refused + "it holds white space or a byte that is not printable ASCII"
	for url, want := range map[string]string{
		"https://localhost:" + port + slackPath:      "the URL's host is neither hooks.slack.com nor a loopback IP address",
		"http://localhost:" + port + slackPath:       refused + "plain http goes only to a loopback IP address",
		"http://user:pathmarker@" + host + slackPath: refused + "it carries a user",
		hook.URL + slackPath + "#pathmarker":         refused + "it carries a fragment",
		hook.URL + slackPath + " ":                   bytes,
		" " + hook.URL + slackPath:                   bytes,
		hook.URL + slackPath + "\n":                  bytes,
		hook.URL + slackPath + "ż":                   bytes,
		"pathmarker":                                 refused + "it is neither https nor http",
	} {
		slackRun(t, url, url).refusedAs(t, url, self+"slack: --url-file: "+want)
	}
	if n := hook.connections.Load(); n != 0 {
		t.Errorf("%d connection(s) for URLs that are refused", n)
	}
}

// TestSlackSendsNoMessageOver16KiB: no notice of the reader is worded that
// long, so the notice is lengthened after it was read.
func TestSlackSendsNoMessageOver16KiB(t *testing.T) {
	hook := newSlackHook(t, slackSays(200, "ok"))
	p := program{name: "slack", declare: func(flags *flag.FlagSet) prepareFunc {
		prepare := declareSlack(flags)
		return func(c common) (sendFunc, error) {
			send, err := prepare(c)
			return func(ctx context.Context, n notice.Notice) (string, error) {
				n.ApprovalID = strings.Repeat("a", 16384)
				return send(ctx, n)
			}, err
		}
	}}
	p.start(t, strings.NewReader(heldLine), "--url-file", written(t, hook.URL+slackPath, 0o600)).refusedAs(t, "too long",
		slackSaid+"nothing was sent: the message is over 16384 bytes of JSON")
	if n := hook.connections.Load(); n != 0 {
		t.Errorf("%d connection(s) for a message that is too long", n)
	}
}
