package main

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"flag"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/notice"
)

// teamsQuery stands for the path and query of a workflow's URL: its sig is
// all that keeps anyone else from starting the workflow.
const (
	teamsPath = "/workflows/path+marker~1/triggers/manual/paths/invoke"
	teamsSig  = "sig-Marker_0123456789/abcdefghijklm"
	teamsRun  = teamsPath + "?api-version=1&sp=%2Ftriggers%2Fmanual%2Frun&sv=1.0&sig=" + "sig-Marker_0123456789%2Fabcdefghijklm"
)

// teamsLeaks is each form of a workflow URL's secret parts that out holds.
func teamsLeaks(out, workflow string) []string {
	parts := map[string]string{"the URL": workflow, "the file": workflow + "\n", "the sig value": teamsSig}
	if u, err := url.Parse(workflow); err == nil {
		parts["the path"], parts["the query"] = u.EscapedPath(), u.RawQuery
		parts["the path and query"], parts["the raw sig"] = u.RequestURI(), url.QueryEscape(teamsSig)
	}
	out = strings.ToLower(out)
	var leaks []string
	for part, text := range parts {
		if text == "" || text == "/" {
			continue
		}
		for form, spelled := range map[string]string{
			"as it is": text, "URL-escaped": url.QueryEscape(text), "path-escaped": url.PathEscape(text), "in hex": hex.EncodeToString([]byte(text)),
			"in base64":     strings.TrimRight(base64.StdEncoding.EncodeToString([]byte(text)), "="),
			"in URL base64": strings.TrimRight(base64.URLEncoding.EncodeToString([]byte(text)), "="),
		} {
			if strings.Contains(out, strings.ToLower(strings.TrimSpace(spelled))) {
				leaks = append(leaks, part+" "+form)
			}
		}
	}
	return leaks
}

// TestTheLeakCheckFindsEachForm is the control of teamsLeaks.
func TestTheLeakCheckFindsEachForm(t *testing.T) {
	workflow := "https://127.0.0.1:1" + teamsRun
	for name, out := range map[string]string{
		"the URL": "x " + workflow, "in capitals": strings.ToUpper(teamsRun), "the sig": "x" + teamsSig + "x",
		"the file in base64": base64.StdEncoding.EncodeToString([]byte(workflow + "\n")), "the sig in base64": base64.RawURLEncoding.EncodeToString([]byte(teamsSig)),
		"the URL escaped": url.QueryEscape(workflow), "the path": teamsPath, "the sig in hex": hex.EncodeToString([]byte(teamsSig)),
	} {
		if len(teamsLeaks(out, workflow)) == 0 {
			t.Errorf("%s is not found in %q", name, out)
		}
	}
	if leaks := teamsLeaks("dial tcp 127.0.0.1:1: connect: connection refused", workflow); len(leaks) != 0 {
		t.Errorf("found %q where there is none", leaks)
	}
}

// startTeams runs teams with a URL file of workflow, and holds what it
// printed to what it never prints.
func startTeams(t *testing.T, workflow string, more ...string) ran {
	t.Helper()
	file := written(t, workflow+"\n", 0o600)
	got := start(t, strings.NewReader(heldLine), append([]string{"teams", "--url-file", file}, more...)...)
	out := got.stdout + got.stderr
	if leaks := teamsLeaks(out, workflow); len(leaks) > 0 {
		t.Errorf("the output holds %q: %q", leaks, out)
	}
	for _, never := range []string{"delivered", "toolmarker", "principalmarker", "answermarker", "pathmarker"} {
		if strings.Contains(strings.ToLower(out), never) {
			t.Errorf("the output holds %q: %q", never, out)
		}
	}
	return got
}

// workflow is a stand-in for a workflow's trigger on plain http, and what it
// was asked. Each answer repeats the address, as a service's own error might.
type workflow struct {
	*httptest.Server
	mu     sync.Mutex
	asked  []string
	bodies []string
}

// posts is what the workflow was asked so far, and the bodies it was sent.
func (w *workflow) posts() (asked, bodies []string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.asked...), append([]string(nil), w.bodies...)
}

func newWorkflow(t *testing.T, answer http.HandlerFunc) *workflow {
	t.Helper()
	w := &workflow{}
	w.Server = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		w.mu.Lock()
		w.asked = append(w.asked, r.Method+" "+r.RequestURI+" "+r.Header.Get("Content-Type"))
		w.bodies = append(w.bodies, string(body))
		w.mu.Unlock()
		answer(rw, r)
	}))
	t.Cleanup(w.Close)
	return w
}

// teamsAnswer answers with status and a body that repeats the address.
func teamsAnswer(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Location", "https://192.0.2.1"+teamsRun)
		w.WriteHeader(status)
		_, _ = io.WriteString(w, "answermarker "+teamsRun)
	}
}

// TestTeamsSaysWhatTheWorkflowAnswered: one post, and the one line printed for
// each answer.
func TestTeamsSaysWhatTheWorkflowAnswered(t *testing.T) {
	const (
		head     = self + "teams: " + heldID + ": "
		unknown  = "; the message may have been taken\n"
		redirect = "the service answered with a redirect, which is not followed: HTTP status "
		refused  = "the service did not say it took the message: HTTP status "
	)
	accepted := func(status string) ran {
		return ran{0, "accepted by the Teams workflow (HTTP " + status + "): " + heldID + "; whether it was posted is not known here\n", ""}
	}
	for status, want := range map[int]ran{
		200: accepted("200"), 202: accepted("202"), 204: accepted("204"),
		302: {1, "", head + redirect + "302" + unknown}, 307: {1, "", head + redirect + "307" + unknown},
		400: {1, "", head + refused + "400" + unknown}, 401: {1, "", head + refused + "401" + unknown},
		404: {1, "", head + refused + "404" + unknown}, 500: {1, "", head + refused + "500" + unknown},
		429: {1, "", head + "the service takes no message now: HTTP status 429, and it asked for no wait of 1 to 5 seconds\n"},
	} {
		w := newWorkflow(t, teamsAnswer(status))
		if got := startTeams(t, w.URL+teamsRun); got != want {
			t.Errorf("status %d: %+v\nwant %+v", status, got, want)
		}
		asked, bodies := w.posts()
		if len(asked) != 1 || asked[0] != "POST "+teamsRun+" application/json" {
			t.Errorf("status %d: the workflow was asked %q", status, asked)
			continue
		}
		for _, part := range []string{`"contentUrl":null`, `"text":"toolmarker"`, `"text":"` + heldID + `"`} {
			if strings.Count(bodies[0], part) != 1 {
				t.Errorf("status %d: the post holds %s %d time(s): %s", status, part, strings.Count(bodies[0], part), bodies[0])
			}
		}
	}
}

// TestTeamsSaysWhetherAFailedPostMayHaveBeenTaken: it may once the request was
// written, and not when no connection was made.
func TestTeamsSaysWhetherAFailedPostMayHaveBeenTaken(t *testing.T) {
	const mayBe = "the message may have been taken"
	cut := newWorkflow(t, func(w http.ResponseWriter, _ *http.Request) {
		if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
			_ = conn.Close()
		}
	})
	hung := make(chan struct{})
	silent := newWorkflow(t, func(http.ResponseWriter, *http.Request) { <-hung })
	t.Cleanup(func() { close(hung) })
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	nobody := "http://" + l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		at, limit string
		mayBe     bool
	}{
		"closed after the request": {cut.URL, "1m", true},
		"never answered":           {silent.URL, "2s", true},
		"nobody listens":           {nobody, "1m", false},
	} {
		got := startTeams(t, c.at+teamsRun, "--timeout", c.limit)
		if got.code != 1 || got.stdout != "" || !strings.HasPrefix(got.stderr, self+"teams: "+heldID+": the post got no answer: ") ||
			strings.HasSuffix(got.stderr, "; "+mayBe+"\n") != c.mayBe || strings.Contains(got.stderr, mayBe) != c.mayBe {
			t.Errorf("%s: %+v, want exit 1 and %q said: %v", name, got, mayBe, c.mayBe)
		}
	}
	if asked, _ := cut.posts(); len(asked) != 1 {
		t.Errorf("a post that may have been taken was made %d times", len(asked))
	}
}

// teamsSend is what teams sends with for a URL file of workflow, or why it
// takes none.
func teamsSend(t *testing.T, workflow string) (sendFunc, error) {
	t.Helper()
	flags := teamsProgram.flagSet(io.Discard)
	prepare := declareTeams(flags)
	if err := flags.Set("url-file", written(t, workflow, 0o600)); err != nil {
		t.Fatal(err)
	}
	return prepare(common{})
}

// TestTeamsTakesAWorkflowURL on any host, since the service moved its hosts
// once and states no template, and of a length it says a URL may have.
func TestTeamsTakesAWorkflowURL(t *testing.T) {
	long := "https://flows.example.test" + teamsRun
	long += strings.Repeat("x", 300-len(long))
	for name, workflow := range map[string]string{
		"a host":                   "https://flows.example.test" + teamsRun,
		"another host and a port":  "https://other.example:8443/x",
		"an address":               "https://192.0.2.1/x",
		"300 characters":           long,
		"4096 characters":          long + strings.Repeat("x", 4096-300),
		"loopback over https":      "https://127.0.0.1:1/x",
		"loopback over plain http": "http://127.0.0.1:1/x",
		"loopback in IPv6":         "http://[::1]:1/x",
	} {
		if send, err := teamsSend(t, workflow); err != nil || send == nil {
			t.Errorf("%s, %d characters: %v", name, len(workflow), err)
		}
	}
}

// TestTeamsPostsToAURLOf300Characters whole.
func TestTeamsPostsToAURLOf300Characters(t *testing.T) {
	w := newWorkflow(t, teamsAnswer(202))
	target := teamsRun + strings.Repeat("x", 300-len(w.URL)-len(teamsRun))
	got := startTeams(t, w.URL+target)
	if asked, _ := w.posts(); got.code != 0 || len(asked) != 1 || asked[0] != "POST "+target+" application/json" {
		t.Errorf("%+v, asked %q", got, asked)
	}
}

// TestTeamsRefusesAURLWithoutQuotingIt: exit 2 with the one line spelled here,
// and no request.
func TestTeamsRefusesAURLWithoutQuotingIt(t *testing.T) {
	w := newWorkflow(t, teamsAnswer(202))
	host := strings.TrimPrefix(w.URL, "http://")
	const (
		space = "it holds white space or a byte that is not printable ASCII"
		plain = "plain http goes only to a loopback IP address"
	)
	for name, c := range map[string]struct{ url, why string }{
		"a user":                {"http://usermarker@" + host + teamsRun, "it carries a user"},
		"a user and a password": {"https://usermarker:x@" + host + teamsRun, "it carries a user"},
		"a fragment":            {w.URL + teamsRun + "#fragmentmarker", "it carries a fragment"},
		"an empty fragment":     {w.URL + teamsRun + "#", "it carries a fragment"},
		"a space":               {w.URL + teamsRun + " x", space},
		"a space in front":      {" " + w.URL + teamsRun, space},
		"a tab":                 {w.URL + "\t" + teamsRun, space},
		"a second line":         {w.URL + teamsRun + "\n" + w.URL, space},
		"a letter past ASCII":   {w.URL + "/ż" + teamsRun, space},
		"plain http to a name":  {"http://localhost" + strings.TrimPrefix(host, "127.0.0.1") + teamsRun, plain},
		"plain http elsewhere":  {"http://192.0.2.1" + teamsRun, plain},
		"another scheme":        {"ftp://" + host + teamsRun, "it is neither https nor http"},
		"no scheme":             {"//" + host + teamsRun, "it is neither https nor http"},
		"no host":               {"https://" + teamsRun, "it names no host"},
	} {
		startTeams(t, c.url).refusedAs(t, name, self+"teams: --url-file: the URL is refused: "+c.why)
	}
	if asked, _ := w.posts(); len(asked) != 0 {
		t.Errorf("a refused URL was posted to: %q", asked)
	}
}

// TestTeamsSendsNoCardOverItsBound: a notice no reader takes, with a value
// that is never cut, ends in exit 2 and reaches nobody.
func TestTeamsSendsNoCardOverItsBound(t *testing.T) {
	w := newWorkflow(t, teamsAnswer(202))
	for name, c := range map[string]struct {
		change func(*notice.Notice)
		want   string
	}{
		"over 24576 bytes":  {func(n *notice.Notice) { n.ActionDigest = strings.Repeat("a", 24576) }, "the message is over 24576 bytes"},
		"an unknown source": {func(n *notice.Notice) { n.Source = "other" }, "the notice's source is not known"},
	} {
		p := program{name: "teams", declare: func(flags *flag.FlagSet) prepareFunc {
			prepare := declareTeams(flags)
			return func(settings common) (sendFunc, error) {
				send, err := prepare(settings)
				return func(ctx context.Context, n notice.Notice) (string, error) {
					c.change(&n)
					return send(ctx, n)
				}, err
			}
		}}
		p.start(t, strings.NewReader(heldLine), "--url-file", written(t, w.URL+teamsRun, 0o600)).refusedAs(t, name,
			self+"teams: "+heldID+": nothing was sent: "+c.want)
	}
	if asked, _ := w.posts(); len(asked) != 0 {
		t.Errorf("the workflow was asked %q", asked)
	}
}

// TestTeamsNeedsATimeLimit: without one the post is refused, not left to hang.
func TestTeamsNeedsATimeLimit(t *testing.T) {
	w := newWorkflow(t, teamsAnswer(202))
	send, err := teamsSend(t, w.URL+teamsRun)
	if err != nil {
		t.Fatal(err)
	}
	n, err := notice.ReadNotice([]byte(heldLine))
	if err != nil {
		t.Fatal(err)
	}
	said, err := send(context.Background(), n)
	if asked, _ := w.posts(); !errors.Is(err, errNothingSent) || said != "" || len(asked) != 0 {
		t.Errorf("%q, %v, asked %q", said, err, asked)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	_, err = send(ctx, n)
	if asked, _ := w.posts(); err != nil || len(asked) != 1 {
		t.Errorf("with a limit: %v, asked %q", err, asked)
	}
}
