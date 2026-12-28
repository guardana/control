package notifiersuite

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// served keeps the cases of program.json.
func served(c planned) bool { return c.rule != ruleBuilt && !slices.Contains(noticeRules, c.rule) }

// repeats holds r to the reason Repeated in exactly the cases in, and to no
// other failure.
func repeats(t *testing.T, r Report, in []string) {
	t.Helper()
	found := caught(r)
	got := found[Repeated]
	slices.Sort(got)
	slices.Sort(in)
	if delete(found, Repeated); !slices.Equal(got, in) || len(found) != 0 || r.Passed() != (len(in) == 0) {
		t.Errorf("a second message is found in %q, want %q, and nothing else:\n%s", got, in, text(t, r))
	}
}

// takenCases are the cases whose service takes the message.
func takenCases(t *testing.T, service Service) []string {
	t.Helper()
	cases, _, err := plan(suiteDir, service)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range cases {
		if c.want == wantTaken {
			names = append(names, c.rule+"/"+c.name)
		}
	}
	return names
}

// TestASecondMessageFailsAProgramHeldToOne in each case that saw one. Neither
// a second without the notice id nor one after a failure repeats a notice the
// service took, so without the option the same program passes.
func TestASecondMessageFailsAProgramHeldToOne(t *testing.T) {
	for _, c := range []struct {
		mode    string
		service Service
		in      []string
	}{
		{"good", HTTP, nil},
		{"good", SMTP, nil},
		{"sends-a-second-without-the-id", HTTP, takenCases(t, HTTP)},
		{"sends-a-second-without-the-id", SMTP, takenCases(t, SMTP)},
		{"sends-again-after-a-failure", HTTP, []string{
			"answer/400, a bad request, with the body of a taken message",
			"answer/404, not found, with the body of a taken message",
			"answer/500, a server error, with the body of a taken message",
			"answer/429 with Retry-After 3600 is not waited for",
			"redirect/302 is not followed",
			"redirect/307 is not followed",
			"silence/the connection closes after the request",
			"endless/a body without end",
			"endless/headers without end",
		}},
		{"sends-again-after-a-failure", SMTP, []string{"answer/451 after the message"}},
	} {
		t.Run(string(c.service)+"/"+c.mode, func(t *testing.T) {
			t.Parallel()
			o := opts(t, c.service, c.mode)
			if r := only(t, o, served); !r.Passed() {
				t.Errorf("not held to one message:\n%s", text(t, r))
			}
			o.MustSendOnce = true
			repeats(t, hold(t, o), c.in)
		})
	}
	for service, in := range map[Service][]string{
		HTTP: {"silence/the request is read and never answered", "silence/one byte a second, never a whole head"},
		SMTP: {"silence/the message is never answered"},
	} {
		t.Run(string(service)+"/again after a silence", func(t *testing.T) {
			t.Parallel()
			o := opts(t, service, "sends-again-after-a-failure", "--patience", "100ms")
			o.MustEnd, o.MustSendOnce = true, true
			repeats(t, only(t, o, stalls), in)
		})
	}
}

// TestEveryWholeRequestOfAProgramHeldToOneIsCounted, on the connection of the
// first and on another, whatever its method and address, and also while the
// first is never answered. One whose body is cut is no message, as elsewhere.
func TestEveryWholeRequestOfAProgramHeldToOneIsCounted(t *testing.T) {
	var reached []string
	cases, err := programCases(suiteDir+"/program.json", HTTP)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if !c.does.badCertificate() {
			reached = append(reached, c.rule+"/"+c.name)
		}
	}
	if len(reached) != 12 {
		t.Fatalf("%d case(s) reach the service, want 12: %q", len(reached), reached)
	}
	for mode, in := range map[string][]string{
		"pipelines-a-second":        reached,
		"pipelines-to-another-path": reached,
		"pipelines-a-put":           reached,
		"pipelines-behind-a-line":   reached,
		"puts-a-second":             reached,
		"pipelines-a-cut-second":    nil,
	} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			o := opts(t, HTTP, mode)
			if r := only(t, o, served); !r.Passed() {
				t.Errorf("not held to one message:\n%s", text(t, r))
			}
			o.MustSendOnce = true
			repeats(t, only(t, o, served), slices.Clone(in))
		})
	}
}

// TestTheREADMESaysWhatTheSuiteHoldsASecondMessageTo: each clause of the
// port's README about a second message, beside the program that shows it.
func TestTheREADMESaysWhatTheSuiteHoldsASecondMessageTo(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(suiteDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	const says = "A program sends a notice the service took once: a repeat fails. " +
		"`--must-send-once` also fails any other second message, one without the notice id or one after a failure."
	if readme := strings.Join(strings.Fields(string(raw)), " "); !strings.Contains(readme, says) {
		t.Errorf("the README does not say: %s", says)
	}
	for _, c := range []struct {
		mode          string
		always, asked bool
	}{
		{"good", false, false},
		{"sends-twice", true, true},
		{"sends-a-second-without-the-id", false, true},
		{"sends-again-after-a-failure", false, true},
	} {
		for _, once := range []bool{false, true} {
			o := opts(t, HTTP, c.mode)
			o.MustSendOnce = once
			r := only(t, o, served)
			want := c.always || once && c.asked
			if got := len(caught(r)[Repeated]) > 0; got != want || r.Passed() == want {
				t.Errorf("%s, held to one message %t: repeated %t, want %t:\n%s", c.mode, once, got, want, text(t, r))
			}
		}
	}
}

// TestTheScriptHoldsAProgramToOneMessageOnlyWhenAsked runs the command a
// person checks a program with. "go run" ends 1 whatever the script's own
// status is, so a failure is read from the report.
func TestTheScriptHoldsAProgramToOneMessageOnlyWhenAsked(t *testing.T) {
	const repeated = "repeated: it sent 2 messages and is held to one"
	o := opts(t, HTTP, "sends-a-second-without-the-id", "--patience", "100ms")
	for flag, want := range map[string]string{"--must-send-once": "\nFAIL http: 378 of 378 case(s) run, ", "--must-send-once=false": "\nPASS http: 378 of 378 case(s) run, 0 failed, "} {
		args := append([]string{"run", "scripts/check-notifier.go", "--service", "http", "--answer", "200:ok", "--limit", plenty.String(), flag, "--", o.Program}, o.Args...)
		cmd := exec.CommandContext(t.Context(), "go", args...) //nolint:gosec // G204: this repository's script and this test's own binary
		cmd.Dir = "../.."
		out, err := cmd.CombinedOutput()
		failed := strings.HasPrefix(want, "\nFAIL")
		if said := string(out); (err != nil) != failed || !strings.Contains(said, want) || strings.Contains(said, repeated) != failed {
			t.Errorf("%s: %v\n%s\nwant %q", flag, err, said, want)
		}
	}
}

// TestAProgramThatReadsForEverFailsWhereAnAnswerNeverEnds, though no stricter
// run was asked for: both cases ask for an end themselves.
func TestAProgramThatReadsForEverFailsWhereAnAnswerNeverEnds(t *testing.T) {
	o := opts(t, HTTP, "reads-for-ever")
	o.Limit = 2 * time.Second
	r := only(t, o, func(c planned) bool { return c.does == doesEndlessBody || c.does == doesEndlessHeader })
	want := map[Reason][]string{NeverEnded: {"endless/a body without end", "endless/headers without end"}}
	if found := caught(r); !maps.EqualFunc(found, want, slices.Equal) {
		t.Errorf("a program that reads for ever is caught as %q, want %q:\n%s", found, want, text(t, r))
	}
}
