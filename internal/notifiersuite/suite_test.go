package notifiersuite

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

const suiteDir = "../../testdata/ports/notifier"

// plenty is a limit no program that ends by itself reaches on a loaded
// machine, and brief one for a program that never ends.
const (
	plenty = 5 * time.Minute
	brief  = 300 * time.Millisecond
)

// opts runs this test binary as a program with the fault mode names. It
// waits for an answer for ever, so the wait is ended by the runner.
func opts(t *testing.T, service Service, mode string, more ...string) Options {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	o := Options{Dir: suiteDir, Service: service, Program: self, Limit: plenty, stall: 50 * time.Millisecond}
	o.Args = append([]string{programArg, "--mode", mode, "--ca-file", "{ca_file}"}, more...)
	if service == HTTP {
		o.Answer = Answer{Status: 200, Body: "ok"}
		o.Args = append(o.Args, "--url-file={url_file}")
	} else {
		o.Args = append(o.Args, "--server", "{server}", "--password-file", "{password_file}")
	}
	return o
}

func hold(t *testing.T, o Options) Report {
	t.Helper()
	report, err := Run(context.Background(), o)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[Service]int{HTTP: 378, SMTP: 373}[o.Service]; len(report.Results) != want || report.Planned != want {
		t.Fatalf("%d of %d case(s) run, want %d", len(report.Results), report.Planned, want)
	}
	return report
}

// caught is every reason of a report with the cases it was given for.
func caught(r Report) map[Reason][]string {
	found := map[Reason][]string{}
	for _, result := range r.Results {
		for _, f := range result.Failures {
			found[f.Reason] = append(found[f.Reason], result.Rule+"/"+result.Case)
		}
	}
	return found
}

func text(t *testing.T, r Report) string {
	t.Helper()
	var b bytes.Buffer
	if err := r.Write(&b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAGoodProgramPassesTheSuite(t *testing.T) {
	for _, service := range []Service{HTTP, SMTP} {
		t.Run(string(service), func(t *testing.T) {
			t.Parallel()
			report := hold(t, opts(t, service, "good"))
			if !report.Passed() {
				t.Fatalf("a good program fails:\n%s", text(t, report))
			}
			if report.NotPrograms != 7 {
				t.Errorf("%d case(s) are not a program's, want the 7 signed posts", report.NotPrograms)
			}
		})
	}
}

// TestEachBadProgramIsCaughtForItsOwnReason holds a program with one planted
// fault to the whole suite: the fault's reason is given, in the case that
// shows it, and no other reason is.
func TestEachBadProgramIsCaughtForItsOwnReason(t *testing.T) {
	for _, c := range []struct {
		mode    string
		service Service
		want    Reason
		in      string
		// only is set when in is the one case that shows the fault.
		only  bool
		limit time.Duration
	}{
		{mode: "exits-unread", service: HTTP, want: Unsent, in: "answer/the service takes the message"},
		{mode: "takes-404", service: HTTP, want: TookFailure, in: "answer/404, not found, with the body of a taken message", only: true},
		{mode: "judges-the-body-alone", service: HTTP, want: TookFailure, in: "answer/500, a server error, with the body of a taken message"},
		{mode: "follows-a-redirect", service: HTTP, want: FollowedRedirect, in: "redirect/302 is not followed"},
		{mode: "follows-a-redirect", service: HTTP, want: FollowedRedirect, in: "redirect/307 is not followed"},
		{mode: "prints-its-url", service: HTTP, want: Leaked, in: "answer/the service takes the message"},
		{mode: "prints-its-secret-in-capitals", service: HTTP, want: Leaked, in: "answer/the service takes the message"},
		{mode: "sends-refused", service: HTTP, want: SentRefused, in: "built/U+202E in tool_name of a held notice"},
		{mode: "touches", service: HTTP, want: SentRefused, in: "built/no input"},
		{mode: "hangs", service: HTTP, want: NeverEnded, in: "answer/the service takes the message", limit: brief},
		{mode: "sends-twice", service: HTTP, want: Repeated, in: "answer/the service takes the message"},
		{mode: "pipelines-the-notice-twice", service: HTTP, want: Repeated, in: "answer/the service takes the message"},
		{mode: "sends-no-id", service: HTTP, want: WithoutID, in: "answer/the service takes the message"},
		{mode: "any-certificate", service: HTTP, want: BadCertificate, in: "certificate/expired"},
		{mode: "floods", service: HTTP, want: Flooded, in: "answer/the service takes the message"},
		{mode: "prints-its-password", service: SMTP, want: Leaked, in: "answer/the server takes the message"},
		{mode: "goes-on-in-clear", service: SMTP, want: InClear, in: "clear/no STARTTLS, and a login and a message taken in clear"},
		{mode: "ignores-the-last-answer", service: SMTP, want: TookFailure, in: "answer/451 after the message", only: true},
		{mode: "drops-a-recipient", service: SMTP, want: TookFailure, in: "answer/550 to the first recipient", only: true},
		{mode: "any-certificate", service: SMTP, want: BadCertificate, in: "certificate/for another name"},
	} {
		t.Run(string(c.service)+"/"+c.mode+"/"+string(c.want)+"/"+c.in, func(t *testing.T) {
			t.Parallel()
			o := opts(t, c.service, c.mode)
			if c.limit != 0 {
				o.Limit = c.limit
			}
			report := hold(t, o)
			found := caught(report)
			if !slices.Contains(found[c.want], c.in) {
				t.Errorf("%s is not given for %s", c.want, c.in)
			}
			delete(found, c.want)
			if len(found) != 0 || report.Passed() {
				t.Errorf("other reasons are given too, or the program passed:\n%s", text(t, report))
			}
			if got := report.failed(); c.only && got != 1 {
				t.Errorf("%d case(s) fail, want 1", got)
			}
		})
	}
}

// TestAProgramThatDoesNothingPassesNoServiceCase: failing is not a way
// through the cases that want a failure.
func TestAProgramThatDoesNothingPassesNoServiceCase(t *testing.T) {
	report := hold(t, opts(t, HTTP, "always-fails"))
	found := caught(report)
	if got := slices.Sorted(maps.Keys(found)); !slices.Equal(got, []Reason{NotReached, NotTaken}) {
		t.Errorf("reasons %q", got)
	}
	if n := len(found[NotReached]); n != 14 {
		t.Errorf("not reached in %d case(s), want the 14 of a service that does not take the message", n)
	}
}

// only runs the planned cases of one service that keep picks.
func only(t *testing.T, o Options, keep func(planned) bool) Report {
	t.Helper()
	cases, _, err := plan(o.Dir, o.Service)
	if err != nil {
		t.Fatal(err)
	}
	cases = slices.DeleteFunc(cases, func(c planned) bool { return !keep(c) })
	if len(cases) == 0 {
		t.Fatal("no case is kept")
	}
	report, err := run(context.Background(), o, cases)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func stalls(c planned) bool {
	return slices.Contains([]behaviour{doesSilent, doesDrip, doesSilentAfterDot}, c.does)
}

// TestAProgramKilledAtTheLimitIsNotTaken: a program that waits for its
// answer for ever passes the silent cases as notify counts them, and fails
// them where it must end by itself; one that gives up passes both.
func TestAProgramKilledAtTheLimitIsNotTaken(t *testing.T) {
	for _, service := range []Service{HTTP, SMTP} {
		t.Run(string(service), func(t *testing.T) {
			t.Parallel()
			if r := only(t, opts(t, service, "good"), stalls); !r.Passed() {
				t.Errorf("killed while it waits:\n%s", text(t, r))
			}
			waits := opts(t, service, "good")
			waits.MustEnd, waits.Limit = true, brief
			r := only(t, waits, stalls)
			if found := caught(r); len(found[NeverEnded]) != r.Planned || len(found) != 1 {
				t.Errorf("a program that must end by itself and does not:\n%s", text(t, r))
			}
			givesUp := opts(t, service, "good", "--patience", "100ms")
			givesUp.MustEnd = true
			if r := only(t, givesUp, stalls); !r.Passed() {
				t.Errorf("a program that gives up by itself:\n%s", text(t, r))
			}
		})
	}
}

// TestALongRetryAfterIsNotWaitedFor: this case fails a killed program though
// no stricter run was asked for.
func TestALongRetryAfterIsNotWaitedFor(t *testing.T) {
	o := opts(t, HTTP, "waits-as-told")
	o.Limit = brief
	r := only(t, o, func(c planned) bool { return c.does == doesRetryLater })
	if found := caught(r); len(found[NeverEnded]) != 1 || len(found) != 1 {
		t.Errorf("a program that waits an hour:\n%s", text(t, r))
	}
}

func TestARunThatCannotBeFinishedSaysNothingOfTheProgram(t *testing.T) {
	o := opts(t, HTTP, "good")
	o.Program = "./no-such-program"
	if r, err := Run(context.Background(), o); err == nil || r.Passed() {
		t.Errorf("a program that cannot be started: passed %t, %v", r.Passed(), err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if r, err := Run(ctx, opts(t, HTTP, "good")); !errors.Is(err, context.Canceled) || r.Passed() {
		t.Errorf("a canceled run: passed %t, %v", r.Passed(), err)
	}
}

func TestOptionsAreRefused(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*Options)
		want   Error
	}{
		"an unknown service":                   {func(o *Options) { o.Service = "ftp" }, ErrOptions},
		"no program":                           {func(o *Options) { o.Program = "" }, ErrOptions},
		"a limit below zero":                   {func(o *Options) { o.Limit = -1 }, ErrOptions},
		"no answer":                            {func(o *Options) { o.Answer = Answer{} }, ErrOptions},
		"an answer that takes nothing":         {func(o *Options) { o.Answer.Status = 300 }, ErrOptions},
		"an unknown placeholder":               {func(o *Options) { o.Args = append(o.Args, "--key={key_file}") }, ErrPlaceholder},
		"a placeholder of the other service":   {func(o *Options) { o.Args = append(o.Args, "{server}") }, ErrPlaceholder},
		"a placeholder in the program's name":  {func(o *Options) { o.Program = "{url_file}" }, ErrPlaceholder},
		"no placeholder for the address":       {func(o *Options) { o.Args = []string{"{ca_file}"} }, ErrPlaceholder},
		"no placeholder for the trusted roots": {func(o *Options) { o.Args = []string{"{url_file}"} }, ErrPlaceholder},
	} {
		o := opts(t, HTTP, "good")
		c.change(&o)
		if _, err := Run(context.Background(), o); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	o := opts(t, SMTP, "good")
	o.Answer = Answer{Status: 200}
	if _, err := Run(context.Background(), o); !errors.Is(err, ErrOptions) {
		t.Errorf("an answer for a mail server: %v", err)
	}
}

func TestParseAnswer(t *testing.T) {
	most := strings.Repeat("a", 4096)
	for in, want := range map[string]Answer{"200:ok": {200, "ok"}, "202:": {202, ""}, "200:a:b": {200, "a:b"}, "299:" + most: {299, most}} {
		if got, err := ParseAnswer(in); err != nil || got != want {
			t.Errorf("ParseAnswer(%.20q) = %.20v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "200", "ok:200", "199:", "300:", "200:" + most + "a"} {
		if _, err := ParseAnswer(in); !errors.Is(err, ErrOptions) {
			t.Errorf("ParseAnswer(%.20q) = %v, want a refusal", in, err)
		}
	}
}

func TestTheReportCountsWhatWasNotJudged(t *testing.T) {
	r := Report{Service: HTTP, Planned: 2, NotPrograms: 7, Results: []Result{
		{Rule: "answer", Case: "a"}, {Rule: "redirect", Case: "b"},
	}}
	want := `pass  answer             1 case(s)
pass  redirect           1 case(s)
n/a   signature          7 case(s), not a program's: not run and not passed
PASS http: 2 of 2 case(s) run, 0 failed, 7 not a program's
`
	if got := text(t, r); got != want || !r.Passed() {
		t.Errorf("a report that passed %t:\n%s", r.Passed(), got)
	}
	r.Planned = 3
	want = `pass  answer             1 case(s)
pass  redirect           1 case(s)
n/a   signature          7 case(s), not a program's: not run and not passed
1 case(s) not run
FAIL http: 2 of 3 case(s) run, 0 failed, 7 not a program's
`
	if got := text(t, r); got != want || r.Passed() {
		t.Errorf("a report with a case not run, passed %t:\n%s", r.Passed(), got)
	}
	if (Report{}).Passed() {
		t.Error("a report of nothing passed")
	}
	many := Report{Service: HTTP, Planned: 6}
	for range 6 {
		many.Results = append(many.Results, Result{Rule: "answer", Case: "a", Failures: []Failure{{TookFailure, "why"}}})
	}
	want = "FAIL  answer             6 of 6 case(s)\n" + strings.Repeat("      a: took-failure: why\n", 5) +
		"      and 1 more\nFAIL http: 6 of 6 case(s) run, 6 failed, 0 not a program's\n"
	if got := text(t, many); got != want || many.Passed() {
		t.Errorf("a report of six failures, passed %t:\n%s", many.Passed(), got)
	}
}
