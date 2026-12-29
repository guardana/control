package slack

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/guardana/control/adapters/notifier"
)

// TestOnlySlackOrALoopbackAddressIsPostedTo: any other host is refused before
// there is anything to post with, and no refusal repeats the URL.
func TestOnlySlackOrALoopbackAddressIsPostedTo(t *testing.T) {
	for _, url := range []string{
		"https://hooks.slack.com/pathmarker", "https://HOOKS.slack.com/pathmarker",
		"https://127.0.0.1:8443/pathmarker", "http://127.0.0.1:8080/pathmarker", "http://[::1]:8080/pathmarker",
	} {
		if _, err := ParseTarget(url); err != nil {
			t.Errorf("%s: %v", url, err)
		}
	}
	for url, want := range map[string]notifier.Refusal{
		"https://example.com/pathmarker":                         ErrHost,
		"https://slack.com/pathmarker":                           ErrHost,
		"https://hooks.slack.com.example.com/pathmarker":         ErrHost,
		"https://xhooks.slack.com/pathmarker":                    ErrHost,
		"https://hooks.slack.com./pathmarker":                    ErrHost,
		"https://hooks.slack.com:8443/pathmarker":                ErrHost,
		"https://localhost/pathmarker":                           ErrHost,
		"https://10.0.0.1/pathmarker":                            ErrHost,
		"https://example.com/hooks.slack.com/pathmarker":         ErrHost,
		"http://hooks.slack.com/pathmarker":                      notifier.ErrURL,
		"http://localhost:8080/pathmarker":                       notifier.ErrURL,
		"https://user@hooks.slack.com/pathmarker":                notifier.ErrURL,
		"https://hooks.slack.com@example.com/pathmarker":         notifier.ErrURL,
		"https://hooks.slack.com/pathmarker#":                    notifier.ErrURL,
		"https://hooks.slack.com/pathmarker#f":                   notifier.ErrURL,
		"https://hooks.slack.com/pathmarker ":                    notifier.ErrURL,
		"https://hooks.slack.com/path marker":                    notifier.ErrURL,
		"https://hooks.slack.com/pathmarker\n":                   notifier.ErrURL,
		"https://hooks.slack.com/pathmarker/ż":                   notifier.ErrURL,
		"https://hooks.s\u0142ack.com/pathmarker":                notifier.ErrURL,
		"ftp://hooks.slack.com/pathmarker":                       notifier.ErrURL,
		"hooks.slack.com/pathmarker":                             notifier.ErrURL,
		"https://hooks.slack.com/pathmarker%zz":                  notifier.ErrURL,
		"https://hooks.slack.com/pathmarker\nhttps://a.test/two": notifier.ErrURL,
	} {
		target, err := ParseTarget(url)
		if !errors.Is(err, want) || notifier.ExitStatus(err) != 2 || target != (notifier.Target{}) {
			t.Errorf("%q: %v (exit %d), want %q, exit 2 and no target", url, err, notifier.ExitStatus(err), want)
			continue
		}
		if text := err.Error(); strings.Contains(text, "marker") || strings.Contains(text, "://") || strings.Contains(text, "example.com") {
			t.Errorf("%q: the refusal repeats it: %s", url, text)
		}
	}
}

type documented struct {
	Taken  documentedAnswer
	Errors []documentedAnswer
}

type documentedAnswer struct {
	Status int
	Body   string
}

func answers(t *testing.T) documented {
	t.Helper()
	raw, err := os.ReadFile("testdata/documented-answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var d documented
	if err := json.Unmarshal(raw, &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Errors) != 14 {
		t.Fatalf("%d documented errors, want 14", len(d.Errors))
	}
	return d
}

const unknown = "an answer this program does not know"

// TestOnlyTheDocumentedAnswerIsTaken: a page that answers 200 to anything is
// no service that took the message.
func TestOnlyTheDocumentedAnswerIsTaken(t *testing.T) {
	taken := answers(t).Taken
	if err := Taken(notifier.Answer{Status: taken.Status, Body: []byte(taken.Body), Whole: true}); err != nil {
		t.Errorf("the documented answer: %v", err)
	}
	for name, c := range map[string]struct {
		answer notifier.Answer
		why    string
	}{
		"in capitals":           {notifier.Answer{Status: 200, Body: []byte("OK"), Whole: true}, unknown},
		"HTML":                  {notifier.Answer{Status: 200, Body: []byte("<html>ok</html>"), Whole: true}, unknown},
		"an empty body":         {notifier.Answer{Status: 200, Whole: true}, unknown},
		"more than ok":          {notifier.Answer{Status: 200, Body: []byte("ok\n"), Whole: true}, unknown},
		"ok, and maybe more":    {notifier.Answer{Status: 200, Body: []byte("ok")}, unknown},
		"another status":        {notifier.Answer{Status: 202, Body: []byte("ok"), Whole: true}, unknown},
		"a failure that is ok":  {notifier.Answer{Status: 500, Body: []byte("ok"), Whole: true}, unknown},
		"an error with a 200":   {notifier.Answer{Status: 200, Body: []byte("no_text"), Whole: true}, "no_text"},
		"an error, cut short":   {notifier.Answer{Status: 400, Body: []byte("no_text")}, unknown},
		"nothing is known here": {notifier.Answer{}, unknown},
	} {
		holdFailure(t, name, c.answer, c.why)
	}
}

// TestADocumentedErrorIsNamedAndNoOther: another text is the peer's own and
// may repeat the URL.
func TestADocumentedErrorIsNamedAndNoOther(t *testing.T) {
	for _, e := range answers(t).Errors {
		if e.Status == 0 {
			e.Status = 404
		}
		holdFailure(t, e.Body, notifier.Answer{Status: e.Status, Body: []byte(e.Body), Whole: true}, e.Body)
	}
	for _, body := range []string{
		"rollup_error", "invalid_blocks", "No_text", " no_text", "no_text\n", "no_text no_team", "no_", "",
		"textmarker", "no_service: /services/textmarker", `{"error":"no_text"}`,
	} {
		holdFailure(t, body, notifier.Answer{Status: 404, Body: []byte(body), Whole: true}, unknown)
	}
}

func holdFailure(t *testing.T, name string, a notifier.Answer, why string) {
	t.Helper()
	err := Taken(a)
	if err == nil {
		t.Errorf("%q: taken, want a failure", name)
		return
	}
	text := err.Error()
	if !errors.Is(err, notifier.ErrStatus) || notifier.ExitStatus(err) != 1 ||
		!strings.HasSuffix(text, ": "+why+"; the message may have been taken") || strings.Contains(text, "marker") {
		t.Errorf("%q: %s (exit %d), want ErrStatus, exit 1 and %q", name, text, notifier.ExitStatus(err), why)
	}
}
