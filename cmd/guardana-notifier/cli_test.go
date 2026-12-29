package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/docscheck/frontmatter"
	"github.com/guardana/control/internal/notice"
)

const (
	cliPage   = "../../docs/reference/notifiers.md"
	guidePage = "../../docs/guides/send-notices-to-chat-or-mail.md"
	pagePin   = "go test ./cmd/" + brand.Notifier + " -run TestCLIPage"
)

func pageText(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: one of the two pages named above
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// helpBlock is the fenced text of page's generated block pin names.
func helpBlock(page, pin string) (string, error) {
	_, rest, marked := strings.Cut(page, "\n"+frontmatter.GeneratedOpen+pin+" -->\n")
	block, _, closed := strings.Cut(rest, "\n"+frontmatter.GeneratedClose+"\n")
	_, fenced, opened := strings.Cut(block, "```text\n")
	text, _, ended := strings.Cut(fenced, "```\n")
	if !marked || !closed || !opened || !ended {
		return "", errors.New("no whole fenced block between the markers of " + pin)
	}
	return text, nil
}

// TestCLIPage pins the page to the help this binary prints, byte for byte,
// and each program's own -h to its part of that help.
func TestCLIPage(t *testing.T) {
	block, err := helpBlock(pageText(t, cliPage), pagePin)
	if err != nil {
		t.Fatalf("%s: %v", cliPage, err)
	}
	if got := start(t, strings.NewReader(heldLine), "--help"); got != (ran{2, "", block}) {
		t.Errorf("--help is not what %s shows\n--- page\n%s--- binary, exit %d\n%s%s", cliPage, block, got.code, got.stdout, got.stderr)
	}
	for _, p := range programs {
		got := start(t, strings.NewReader(heldLine), p.name, "-h")
		flags, titled := strings.CutPrefix(got.stderr, "Usage of "+brand.Notifier+" "+p.name+":\n")
		if part := "\n" + p.name + "\n" + flags; got.code != 2 || got.stdout != "" || !titled || flags == "" || !strings.Contains(block+"\n", part+"\n") {
			t.Errorf("%s -h: exit %d and a text the page lacks:\n%s%s", p.name, got.code, got.stdout, got.stderr)
		}
	}
}

func TestHelpBlockRefusesWhatItCannotFind(t *testing.T) {
	const pin = "go test ./x -run T"
	good := "# A\n\n" + frontmatter.GeneratedOpen + pin + " -->\n\n```text\nusage: x\n```\n\n" + frontmatter.GeneratedClose + "\n"
	if block, err := helpBlock(good, pin); err != nil || block != "usage: x\n" {
		t.Fatalf("helpBlock(good) = %q, %v", block, err)
	}
	for name, page := range map[string]string{
		"no marker":            strings.Replace(good, pin, "go test ./y -run T", 1),
		"a block never closed": strings.Replace(good, frontmatter.GeneratedClose, "", 1),
		"no fence":             strings.Replace(good, "```text\n", "", 1),
		"a fence never closed": strings.Replace(good, "\n```\n", "\n", 1),
	} {
		if block, err := helpBlock(page, pin); err == nil {
			t.Errorf("%s: read as %q", name, block)
		}
	}
}

// TestTheBuiltBinaryNeverAnswersANoticeWithItsVersion: exit 0 over a notice
// would be its delivery, so only a run with nothing to read ends in it.
func TestTheBuiltBinaryNeverAnswersANoticeWithItsVersion(t *testing.T) {
	t.Parallel()
	binary := filepath.Join(t.TempDir(), brand.Notifier)
	build := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X main.version=v1.2.3-test", "-o", binary, ".") //nolint:gosec // G204: a path of this test's own
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	help, err := helpBlock(pageText(t, cliPage), pagePin)
	if err != nil {
		t.Fatal(err)
	}
	version := ran{0, brand.Notifier + " v1.2.3-test (" + brand.Name + ")\n" + statusLine + "\n", ""}
	refused := ran{2, "", self + "something is on standard input and no program is named: slack, teams or mail\n"}
	for name, c := range map[string]struct {
		args  []string
		stdin string
		want  ran
	}{
		"no argument, nothing to read": {nil, "", version},
		"no argument and a notice":     {nil, heldLine, refused},
		"--version and a notice":       {[]string{"--version"}, heldLine, ran{2, "", help}},
		"--version, nothing to read":   {[]string{"--version"}, "", ran{2, "", help}},
		"--help and a notice":          {[]string{"--help"}, heldLine, ran{2, "", help}},
	} {
		cmd := exec.CommandContext(t.Context(), binary, c.args...) //nolint:gosec // G204: the binary built above
		if c.stdin != "" {
			cmd.Stdin = strings.NewReader(c.stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); cmd.ProcessState == nil {
			t.Fatal(err)
		}
		if got := (ran{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}); got != c.want {
			t.Errorf("%s: %+v\nwant %+v", name, got, c.want)
		}
	}
}

// silentService takes connections and answers none, and counts them.
func silentService(t *testing.T) (address string, connections *atomic.Int64) {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	connections = new(atomic.Int64)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			connections.Add(1)
			_ = conn.Close()
		}
	}()
	t.Cleanup(func() { _ = l.Close(); <-done })
	return l.Addr().String(), connections
}

// commandLines are a full command line of each program for a service at
// address, with its credential read from file.
func commandLines(address, file string) map[string][]string {
	return map[string][]string{
		"slack": {"slack", "--url-file", file, "--timeout", "10s"},
		"teams": {"teams", "--url-file", file, "--timeout", "10s"},
		"mail": {"mail", "--server", address, "--from", "from-marker@example.test", "--to", "to-marker@example.test",
			"--tls", "implicit", "--username", "user-marker", "--password-file", file, "--timeout", "10s"},
	}
}

// TestACredentialOthersReachOpensNoConnection: the file is refused for its
// mode or its owner before the service hears of it, and one that is this
// account's alone does reach it.
func TestACredentialOthersReachOpensNoConnection(t *testing.T) {
	const wants = " has to name a regular file of this account, not a link, that the group and others cannot reach, not empty and at most 4096 bytes"
	const mode = " (the mode gives access the caller forbids)"
	address, connections := silentService(t)
	url := "http://" + address + slackPath
	for name, c := range map[string]struct{ file, why string }{
		"the group may read it":  {written(t, url, 0o640), mode},
		"others may read it":     {written(t, url, 0o604), mode},
		"others may write it":    {written(t, url, 0o602), mode},
		"another account's file": {anotherAccountsFile(t), " (owned by another account)"},
	} {
		if c.file == "" {
			continue
		}
		for program, args := range commandLines(address, c.file) {
			flagName := "--url-file"
			if program == "mail" {
				flagName = "--password-file"
			}
			start(t, strings.NewReader(heldLine), args...).refusedAs(t, name, self+program+": "+flagName+wants+c.why)
		}
	}
	if n := connections.Load(); n != 0 {
		t.Fatalf("%d connection(s) were opened with a refused credential", n)
	}
	for program, args := range commandLines(address, written(t, url, 0o600)) {
		before := connections.Load()
		if got := start(t, strings.NewReader(heldLine), args...); got.code != 1 || connections.Load() == before {
			t.Errorf("control: %s with a file of its own: %+v, %d connection(s)", program, got, connections.Load()-before)
		}
	}
}

// anotherAccountsFile is a regular file root owns, or empty for a run as
// root, whose own it is.
func anotherAccountsFile(t *testing.T) string {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Log("NOT CHECKED: this run is root's, so no file here is another account's")
		return ""
	}
	return "/etc/hosts"
}

// quiet runs args over the held notice. The credential, the addresses, the
// notice's free values and the service's own words each hold "marker" in the
// tests below, which no output does, nor the login as AUTH PLAIN spells it.
func quiet(t *testing.T, name string, wantCode int, holds string, args ...string) {
	t.Helper()
	got := start(t, strings.NewReader(heldLine), args...)
	out := got.stdout + got.stderr
	login := base64.StdEncoding.EncodeToString([]byte("\x00user-marker\x00" + mailPassword))
	if got.code != wantCode || !strings.Contains(out, holds) || strings.Contains(strings.ToLower(out), "marker") || strings.Contains(out, login) {
		t.Errorf("%s: %+v\nwant exit %d, %q and no marker", name, got, wantCode, holds)
	}
}

// closedAddress is a loopback address nothing listens on.
func closedAddress(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	return l.Addr().String()
}

func TestAnUnreachableServiceIsNamedByItsAddressAlone(t *testing.T) {
	closed := closedAddress(t)
	for program, args := range commandLines(closed, written(t, "http://"+closed+"/pathmarker?sig=sigmarker", 0o600)) {
		quiet(t, program, 1, closed, args...)
	}
}

func TestNoWebhookAnswerMakesAProgramPrintItsURL(t *testing.T) {
	elsewhere := "http://" + closedAddress(t) + slackPath
	for status, code := range map[int]int{http.StatusOK: 0, http.StatusFound: 1, http.StatusTooManyRequests: 1, http.StatusInternalServerError: 1} {
		body := "answermarker " + slackPath
		if status == http.StatusOK {
			body = "ok"
		}
		for _, program := range []string{"slack", "teams"} {
			hook := newSlackHook(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Location", elsewhere)
				w.WriteHeader(status)
				_, _ = io.WriteString(w, body)
			})
			quiet(t, program+", "+http.StatusText(status), code, heldID, commandLines("", written(t, hook.URL+slackPath, 0o600))[program]...)
		}
	}
}

func TestNoMailServersAnswerMakesMailPrintItsLogin(t *testing.T) {
	for refused, code := range map[string]int{"": 0, "AUTH": 1, "MAIL": 1, "RCPT": 1, ".": 1} {
		answers := map[string]string{}
		if refused != "" {
			answers[refused] = "550"
		}
		s := newMailServer(t, true, answers)
		args := commandLines(s.addr, written(t, mailPassword, 0o600))["mail"]
		quiet(t, "refused at "+refused, code, heldID, append(args, "--ca-file", s.caFile)...)
		asked := strings.Join(s.asked(), "\n")
		if !strings.Contains(asked, "AUTH PLAIN "+base64.StdEncoding.EncodeToString([]byte("\x00user-marker\x00"+mailPassword))) || refused == "RCPT" && !strings.Contains(asked, "to-marker") {
			t.Errorf("refused at %q: the server was asked %q", refused, asked)
		}
	}
}

// TestTheGuidesTestNoticeIsTaken: the line a reader is told to save is a
// notice this binary sends.
func TestTheGuidesTestNoticeIsTaken(t *testing.T) {
	_, rest, found := strings.Cut(pageText(t, guidePage), "```json\n")
	line, _, ended := strings.Cut(rest, "```\n")
	if !found || !ended {
		t.Fatalf("%s shows no notice", guidePage)
	}
	n, err := notice.ReadNotice([]byte(line))
	if err != nil {
		t.Fatalf("%s: %v", guidePage, err)
	}
	hook := newSlackHook(t, slackSays(http.StatusOK, "ok"))
	got := start(t, strings.NewReader(line), "slack", "--url-file", written(t, hook.URL+slackPath, 0o600))
	if want := (ran{0, "accepted by Slack: " + n.NoticeID + "\n", ""}); got != want || hook.messages.Load() != 1 {
		t.Errorf("%+v and %d message(s), want %+v and one", got, hook.messages.Load(), want)
	}
}

func TestTheGuideGivesTheDefaultTimeLimit(t *testing.T) {
	if want := fmt.Sprintf("the program's `--timeout`\n  (%d s by default)", defaultTimeout/time.Second); !strings.Contains(pageText(t, guidePage), want) {
		t.Errorf("%s does not hold %q", guidePage, want)
	}
}
