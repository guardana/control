package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"io"
	netmail "net/mail"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/guardana/control/adapters/notifier"
)

const (
	notTaken  = "the mail server did not say it took the message: "
	mayBe     = "; the message may have been taken"
	withClear = "the session's commands outside TLS"
	withinTLS = "the session's commands inside TLS"
)

// loginLine is the one form a login takes: base64 of NUL, user-1, NUL and
// pass-word-marker.
const loginLine = "AUTH PLAIN AHVzZXItMQBwYXNzLXdvcmQtbWFya2Vy"

func same(t *testing.T, name, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: %s are\n got %q\nwant %q", name, what, got, want)
	}
}

// failsAs holds err to one failure of status 1 with the text spelled here.
func failsAs(t *testing.T, name string, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want || !errors.Is(err, ErrNotTaken) || notifier.ExitStatus(err) != 1 {
		t.Errorf("%s:\n got %v\nwant %s", name, err, want)
	}
}

// TestEachModeHandsOverTheMailOnce: every command is spelled here, so a login
// or a part of the envelope on the wrong side of TLS shows.
func TestEachModeHandsOverTheMailOnce(t *testing.T) {
	envelope := []string{"MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "RCPT TO:<c@example.com>", "DATA", "QUIT"}
	hello := []string{"EHLO localhost"}
	for _, c := range []struct {
		mode          Mode
		hello         string
		clear, secure []string
	}{
		{StartTLS, helloClear, slices.Concat(hello, []string{"STARTTLS"}), slices.Concat(hello, []string{loginLine}, envelope)},
		{Implicit, helloClear, nil, slices.Concat(hello, []string{loginLine}, envelope)},
		{None, "250 stand-in", slices.Concat(hello, envelope), nil},
	} {
		srv, err := send(t, script{implicit: c.mode == Implicit, answers: map[string]string{"EHLO": c.hello}}, c.mode, func(s *Settings) {
			s.To = append(s.To, address(t, "c@example.com"))
		})
		if err != nil {
			t.Errorf("%s: %v", c.mode, err)
		}
		same(t, string(c.mode), withClear, srv.clear, c.clear)
		same(t, string(c.mode), withinTLS, srv.secure, c.secure)
		if srv.connections != 1 || len(srv.messages) != 1 {
			t.Fatalf("%s: %d connection(s) and the messages %q", c.mode, srv.connections, srv.messages)
		}
		parsed, err := netmail.ReadMessage(strings.NewReader(srv.messages[0]))
		if err != nil {
			t.Fatalf("%s: %v", c.mode, err)
		}
		if got := parsed.Header.Get("Message-Id"); got != "<ntc-1@example.com>" {
			t.Errorf("%s: the Message-ID is %q", c.mode, got)
		}
		sent, err := parsed.Header.Date()
		if since := time.Since(sent); err != nil || since < -time.Minute || since > time.Minute {
			t.Errorf("%s: the date is %s, %v", c.mode, sent, err)
		}
		if got := body(t, []byte(srv.messages[0])); got != "A title\n\nTool: files.delete\nNotice: ntc-1\n" {
			t.Errorf("%s: the text is %q", c.mode, got)
		}
	}
}

// TestWithoutALoginNoneIsSent though the server offers one.
func TestWithoutALoginNoneIsSent(t *testing.T) {
	srv, err := send(t, script{}, StartTLS, func(s *Settings) { s.Username, s.Password = "", nil })
	if err != nil {
		t.Error(err)
	}
	same(t, "no login", withinTLS, srv.secure, []string{"EHLO localhost", "MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "DATA", "QUIT"})
}

// TestAServerWithoutSTARTTLSGetsNothing: it offers a login in clear, on a
// loopback address, where the standard library would send one.
func TestAServerWithoutSTARTTLSGetsNothing(t *testing.T) {
	for name, c := range map[string]struct{ hello, helo string }{
		"it offers AUTH":       {"250-stand-in\r\n250 AUTH PLAIN LOGIN", ""},
		"it offers nothing":    {"250 stand-in", ""},
		"it knows no EHLO":     {"502 no", "250 stand-in"},
		"STARTTLS as its name": {"250 STARTTLS", ""},
	} {
		answers := map[string]string{"EHLO": c.hello}
		want := []string{"EHLO localhost"}
		if c.helo != "" {
			answers["HELO"] = c.helo
			want = append(want, "HELO localhost")
		}
		srv, err := send(t, script{answers: answers}, StartTLS)
		failsAs(t, name, err, notTaken+"STARTTLS: the server does not offer it, so no login and no mail was sent")
		same(t, name, withClear, srv.clear, want)
		if wire := srv.wire.String(); wire != strings.Join(want, "\r\n")+"\r\n" {
			t.Errorf("%s: the wire holds %q", name, wire)
		}
	}
}

// TestALoginInClearIsRefusedBeforeTheServerIsReached, and so are other
// settings no mail could leave with.
func TestALoginInClearIsRefusedBeforeTheServerIsReached(t *testing.T) {
	srv := newServer(t, script{})
	for name, c := range map[string]struct {
		change func(*Settings)
		want   error
	}{
		"a login in clear":    {func(s *Settings) { s.Mode = None }, ErrLogin},
		"no password":         {func(s *Settings) { s.Password = nil }, ErrLogin},
		"no user name":        {func(s *Settings) { s.Username = "" }, ErrLogin},
		"a NUL in the login":  {func(s *Settings) { s.Password = []byte("a\x00b") }, ErrLogin},
		"a NUL in the name":   {func(s *Settings) { s.Username = "a\x00b" }, ErrLogin},
		"no mode":             {func(s *Settings) { s.Mode = "" }, ErrMode},
		"another mode":        {func(s *Settings) { s.Mode = "STARTTLS" }, ErrMode},
		"no server":           {func(s *Settings) { s.Server = Server{} }, ErrServer},
		"no sender":           {func(s *Settings) { s.From = Address{} }, ErrAddress},
		"an empty recipient":  {func(s *Settings) { s.To = append(s.To, Address{}) }, ErrAddress},
		"no recipient":        {func(s *Settings) { s.To = nil }, ErrRecipients},
		"eleven recipients":   {func(s *Settings) { s.To = slices.Repeat(s.To, 11) }, ErrRecipients},
		"ten, as the control": {func(s *Settings) { s.To = slices.Repeat(s.To, 10) }, nil},
	} {
		set := srv.settings(t, StartTLS)
		c.change(&set)
		if sender, err := NewSender(set); !errors.Is(err, c.want) || (sender == nil) != (c.want != nil) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		} else if err != nil && notifier.ExitStatus(err) != 2 {
			t.Errorf("%s: %v ends with %d", name, err, notifier.ExitStatus(err))
		}
	}
	srv.stop()
	if srv.connections != 0 {
		t.Errorf("%d connection(s) over refused settings", srv.connections)
	}
}

// TestALoginIsPlainAndOnlyWhereOffered, inside TLS and nowhere else.
func TestALoginIsPlainAndOnlyWhereOffered(t *testing.T) {
	for name, hello := range map[string]string{
		"no AUTH":          "250 stand-in",
		"other mechanisms": "250-stand-in\r\n250 AUTH LOGIN CRAM-MD5 XOAUTH2",
		"a longer name":    "250-stand-in\r\n250 AUTH PLAIN-CLIENTTOKEN XPLAIN",
	} {
		// Outside TLS it offers PLAIN, which counts for nothing.
		srv, err := send(t, script{answers: map[string]string{"EHLO": "250-stand-in\r\n250-STARTTLS\r\n250 AUTH PLAIN", "TLS": hello}}, StartTLS)
		failsAs(t, name, err, notTaken+"AUTH: the server does not offer PLAIN, so no login was sent")
		same(t, name, withinTLS, srv.secure, []string{"EHLO localhost"})
	}
	if _, err := send(t, script{answers: map[string]string{"TLS": "250-stand-in\r\n250 AUTH login plain"}}, StartTLS); err != nil {
		t.Errorf("in lower case: %v", err)
	}
}

// TestPlainTextAfterTheAnswerToSTARTTLSIsNotRead: whoever is on the way can
// put answers behind the 220 in one segment, and none of them may stand for
// one the server gives inside TLS.
func TestPlainTextAfterTheAnswerToSTARTTLSIsNotRead(t *testing.T) {
	forged := "250-stand-in\r\n250 AUTH PLAIN\r\n235 in\r\n" + strings.Repeat("250 ok\r\n", 4) + "354 go on\r\n250 taken\r\n"
	srv, err := send(t, script{afterStartTLS: forged, answers: map[string]string{"MAIL": "451 no"}}, StartTLS)
	failsAs(t, "forged answers", err, notTaken+"MAIL FROM: the server answered with code 451")
	same(t, "forged answers", withinTLS, srv.secure, []string{"EHLO localhost", loginLine, "MAIL FROM:<a@example.com>"})
}

// TestOneRefusedRecipientSendsNoMail to the others either.
func TestOneRefusedRecipientSendsNoMail(t *testing.T) {
	srv, err := send(t, script{answers: map[string]string{"RCPT 2": "550 no such mailbox"}}, StartTLS, func(s *Settings) {
		s.To = append(s.To, address(t, "c@example.com"), address(t, "d@example.com"))
	})
	failsAs(t, "the second of three", err, notTaken+"RCPT TO, recipient 2 of 3: the server answered with code 550")
	same(t, "the second of three", withinTLS, srv.secure, []string{"EHLO localhost", loginLine,
		"MAIL FROM:<a@example.com>", "RCPT TO:<b@example.com>", "RCPT TO:<c@example.com>"})
	if len(srv.messages) != 0 {
		t.Errorf("the server got %q", srv.messages)
	}
}

// TestAServerMaySend262144Bytes up to its answer to the mail, and with one
// byte more the session fails, in one long line and in many.
func TestAServerMaySend262144Bytes(t *testing.T) {
	const others = len("250 stand-in\r\n" + "250 ok\r\n" + "250 ok\r\n" + "354 go on\r\n" + "250 taken\r\n")
	line := func(n int) string { return "220 " + strings.Repeat("x", n-6) }
	lines := func(n int) string {
		const one = "220-stand-in\r\n"
		return strings.Repeat(one, n/len(one)-2) + line(n%len(one)+2*len(one))
	}
	for name, greeting := range map[string]func(n int) string{"one line": line, "many lines": lines} {
		answers := map[string]string{"EHLO": "250 stand-in", "greeting": greeting(262144 - others)}
		if _, err := send(t, script{answers: answers}, None); err != nil {
			t.Errorf("%s of 262144 bytes: %v", name, err)
		}
		answers["greeting"] = greeting(262145 - others)
		_, err := send(t, script{answers: answers}, None)
		failsAs(t, name+", 262145 bytes", err, notTaken+"the message: the server sent more than 262144 bytes"+mayBe)
		answers["greeting"] = greeting(300000)
		_, err = send(t, script{answers: answers}, None)
		failsAs(t, name+", 300000 bytes", err, notTaken+"the greeting: the server sent more than 262144 bytes")
	}
	_, err := send(t, script{answers: map[string]string{"TLS": "250 " + strings.Repeat("x", 300000)}}, StartTLS)
	failsAs(t, "inside TLS", err, notTaken+"STARTTLS: the server sent more than 262144 bytes")
}

// echo stands in an answer for the server's text, which can hold the login in
// each form it was sent or typed.
const echo = "marker " + password + " AHVzZXItMQBwYXNzLXdvcmQtbWFya2Vy"

// TestAFailureNamesTheStepAndTheCodeAlone: the server's text is in none.
func TestAFailureNamesTheStepAndTheCodeAlone(t *testing.T) {
	for step, want := range map[string]string{
		"greeting": "the greeting", "EHLO": "EHLO", "STARTTLS": "STARTTLS", "TLS": "STARTTLS", "AUTH": "AUTH",
		"MAIL": "MAIL FROM", "RCPT": "RCPT TO, recipient 1 of 1", "DATA": "DATA", ".": "the message",
	} {
		end := ""
		if step == "." {
			end = mayBe
		}
		for name, c := range map[string]struct{ answer, why string }{
			"a refusal": {"454 " + echo, "the server answered with code 454"},
			"lines":     {"554-" + echo + "\r\n554 " + echo, "the server answered with code 554"},
			"no code":   {echo, "the server's answer is not one of SMTP"},
			// Without a code the first line has no last one.
			"no code in lines": {"abc-" + echo + strings.Repeat("\r\nx", 100000), "the server sent more than 262144 bytes"},
			"no answer":        {closes, "the connection closed before the answer ended"},
		} {
			answers := map[string]string{step: c.answer, "HELO": c.answer}
			_, err := send(t, script{answers: answers}, StartTLS)
			failsAs(t, step+", "+name, err, notTaken+want+": "+c.why+end)
		}
	}
	_, err := send(t, script{answers: map[string]string{"AUTH": "334 " + base64.StdEncoding.EncodeToString([]byte(echo))}}, StartTLS)
	failsAs(t, "a challenge", err, notTaken+"AUTH: the exchange failed; its text is withheld, since it can quote the server")
}

// TestOnlyACleanAnswerToTheWholeMailIsASuccess: another code of success is
// none, nor is a 250 cut short, and what follows a success changes nothing.
func TestOnlyACleanAnswerToTheWholeMailIsASuccess(t *testing.T) {
	for name, c := range map[string]struct{ answer, why string }{
		"251":        {"251 will forward", "the server answered with code 251"},
		"354 again":  {"354 go on", "the server answered with code 354"},
		"two digits": {"25 taken", "the server's answer is not one of SMTP"},
		"cut short":  {"250 tak" + cut, "the connection closed before the answer ended"},
		"too long":   {"250 " + strings.Repeat("x", 300000), "the server sent more than 262144 bytes"},
	} {
		srv, err := send(t, script{answers: map[string]string{".": c.answer}}, StartTLS)
		failsAs(t, name, err, notTaken+"the message: "+c.why+mayBe)
		if len(srv.messages) != 1 {
			t.Errorf("%s: the server got %d messages", name, len(srv.messages))
		}
	}
	for name, answer := range map[string]string{"refused": "421 no", "closed": closes, "no code": echo, "never answered": silent} {
		began := time.Now()
		srv, err := send(t, script{answers: map[string]string{"QUIT": answer}}, StartTLS)
		if err != nil || len(srv.messages) != 1 {
			t.Errorf("QUIT %s: %v, %d message(s)", name, err, len(srv.messages))
		}
		if took := time.Since(began); took > 12*time.Second {
			t.Errorf("QUIT %s: the goodbye was waited for %s", name, took)
		}
	}
	// notify kills a program that is not done in its time, and hands the
	// notice over again.
	srv := newServer(t, script{answers: map[string]string{"QUIT": silent}})
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	began := time.Now()
	if err := sendTo(ctx, t, srv, StartTLS); err != nil {
		t.Errorf("QUIT never answered, with 2 seconds for it all: %v", err)
	}
	if took := time.Since(began); took >= 3*time.Second {
		t.Errorf("QUIT was waited for past the time limit, %s in all", took)
	}
}

// TestAReplyCutShortInsideTLSIsNoSuccess: the server ends TLS as the protocol
// asks, so nothing fails below it, and what it said has no line end. The same
// end after a whole line takes nothing back.
func TestAReplyCutShortInsideTLSIsNoSuccess(t *testing.T) {
	for _, mode := range []Mode{StartTLS, Implicit} {
		for answer, want := range map[string]string{
			"250 tak" + cutCleanly:                    notTaken + "the message: the connection closed before the answer ended" + mayBe,
			"250-taken\r\n250 tak" + cutCleanly:       notTaken + "the message: the connection closed before the answer ended" + mayBe,
			"250 taken\r\n" + cutCleanly:              "",
			"250-taken\r\n250 taken\r\n" + cutCleanly: "",
		} {
			srv, err := send(t, script{implicit: mode == Implicit, answers: map[string]string{".": answer}}, mode)
			if want != "" {
				failsAs(t, string(mode)+", "+answer, err, want)
			} else if err != nil {
				t.Errorf("%s, %q: %v", mode, answer, err)
			}
			if len(srv.messages) != 1 {
				t.Errorf("%s, %q: the server got %d messages", mode, answer, len(srv.messages))
			}
		}
	}
}

// TestAFailureBesideAWholeLineIsKeptForTheNextRead: the last bytes and the
// end can come in one read.
func TestAFailureBesideAWholeLineIsKeptForTheNextRead(t *testing.T) {
	a := &answerReader{from: iotest.DataErrReader(strings.NewReader("250 ok\r\n"))}
	in := bufio.NewReader(a)
	if line, err := in.ReadString('\n'); line != "250 ok\r\n" || err != nil || a.failure != nil {
		t.Errorf("a whole line: %q, %v, failure %v", line, err, a.failure)
	}
	if _, err := in.ReadString('\n'); !errors.Is(err, io.EOF) || !errors.Is(a.failure, io.EOF) {
		t.Errorf("after it: %v, failure %v, want the end", err, a.failure)
	}
}

// untilStalled is a context whose time is up, or that is canceled, once the
// server keeps its client waiting. No step before that one has to be fast.
type untilStalled struct {
	context.Context
	srv *server
	err error
}

func (u untilStalled) Done() <-chan struct{} { return u.srv.stalled }

func (u untilStalled) Err() error {
	select {
	case <-u.srv.stalled:
		return u.err
	default:
		return nil
	}
}

// TestASessionEndsWithItsTime: a server that stops answering at any step is
// left once the time is up or the caller is told to stop.
func TestASessionEndsWithItsTime(t *testing.T) {
	const unanswered = ": no answer within the time limit"
	for _, c := range []struct {
		name, step string
		// tls is the server's side; mode is what the client believes.
		tls  bool
		mode Mode
		err  error
		want string
	}{
		{"the greeting", "greeting", false, StartTLS, context.DeadlineExceeded, "the greeting" + unanswered},
		{"the greeting in clear", "greeting", false, None, context.DeadlineExceeded, "the greeting" + unanswered},
		{"the greeting inside TLS", "greeting", true, Implicit, context.DeadlineExceeded, "the greeting" + unanswered},
		{"the handshake", "greeting", false, Implicit, context.DeadlineExceeded, "the TLS handshake" + unanswered},
		{"EHLO", "EHLO", false, StartTLS, context.DeadlineExceeded, "EHLO" + unanswered},
		{"STARTTLS", "STARTTLS", false, StartTLS, context.DeadlineExceeded, "STARTTLS" + unanswered},
		{"EHLO inside TLS", "TLS", false, StartTLS, context.DeadlineExceeded, "STARTTLS" + unanswered},
		{"AUTH", "AUTH", false, StartTLS, context.DeadlineExceeded, "AUTH" + unanswered},
		{"DATA", "DATA", false, StartTLS, context.DeadlineExceeded, "DATA" + unanswered},
		{"the message", ".", false, StartTLS, context.DeadlineExceeded, "the message" + unanswered + mayBe},
		{"stopped at the message", ".", false, StartTLS, context.Canceled, "the message: the request was canceled" + mayBe},
		{"stopped at the greeting", "greeting", false, StartTLS, context.Canceled, "the greeting: the request was canceled"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			srv := newServer(t, script{implicit: c.tls, answers: map[string]string{c.step: silent}})
			limited, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			failsAs(t, c.name, sendTo(untilStalled{limited, srv, c.err}, t, srv, c.mode), notTaken+c.want)
		})
	}
}

// TestNoConnectionIsOpenedOnceTheTimeIsUp: the step that connects is under
// the same limit as those that follow it.
func TestNoConnectionIsOpenedOnceTheTimeIsUp(t *testing.T) {
	srv := newServer(t, script{})
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	failsAs(t, "the time is up", sendTo(ctx, t, srv, StartTLS), notTaken+"connecting: no answer within the time limit")
	srv.stop()
	if srv.connections != 0 {
		t.Errorf("%d connection(s)", srv.connections)
	}
}

func sendTo(ctx context.Context, t *testing.T, srv *server, mode Mode) error {
	t.Helper()
	sender, err := NewSender(srv.settings(t, mode))
	if err != nil {
		t.Fatal(err)
	}
	return sender.Send(ctx, message)
}

// TestWithoutATimeLimitNothingIsSent, nor for a mail that cannot be written.
func TestWithoutATimeLimitNothingIsSent(t *testing.T) {
	srv := newServer(t, script{})
	sender, err := NewSender(srv.settings(t, StartTLS))
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(context.Background(), message); !errors.Is(err, notifier.ErrNoDeadline) {
		t.Errorf("no limit: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	bad := message
	bad.About = "a\nb"
	if err := sender.Send(ctx, bad); !errors.Is(err, ErrHeader) {
		t.Errorf("a line break in the subject: %v", err)
	}
	srv.stop()
	if srv.connections != 0 {
		t.Errorf("%d connection(s)", srv.connections)
	}
	failsAs(t, "nobody listens", sender.Send(ctx, message),
		notTaken+"connecting: dial tcp "+srv.listener.Addr().String()+": connect: connection refused")
}

// TestAServerWithoutAGoodCertificateIsToldNothing in both modes with TLS.
func TestAServerWithoutAGoodCertificateIsToldNothing(t *testing.T) {
	for _, mode := range []Mode{StartTLS, Implicit} {
		step := "STARTTLS: "
		if mode == Implicit {
			step = "the TLS handshake: "
		}
		s := script{implicit: mode == Implicit}
		srv, err := send(t, s, mode, func(s *Settings) { s.Roots = x509.NewCertPool() })
		failsAs(t, string(mode), err, notTaken+step+"the certificate is signed by an unknown authority")
		same(t, string(mode), withinTLS, srv.secure, nil)
		srv, err = send(t, s, mode, func(s *Settings) { s.Server.host = "localhost" })
		failsAs(t, string(mode), err, notTaken+step+"the certificate is not valid for the host")
		same(t, string(mode), withinTLS, srv.secure, nil)
		s.maxTLS = tls.VersionTLS11
		if srv, err = send(t, s, mode); !errors.Is(err, ErrNotTaken) || len(srv.secure) != 0 {
			t.Errorf("%s: TLS 1.1: %v, %q", mode, err, srv.secure)
		}
	}
}

// TestTheLoginNeverCrossesTheWireInClear reads every byte the server got
// before it was decrypted.
func TestTheLoginNeverCrossesTheWireInClear(t *testing.T) {
	for _, mode := range []Mode{StartTLS, Implicit} {
		srv, err := send(t, script{implicit: mode == Implicit}, mode)
		if err != nil || !slices.Contains(srv.secure, loginLine) {
			t.Errorf("%s: %v, %q", mode, err, srv.secure)
		}
		for _, form := range []string{password, username, "AUTH", loginLine[len("AUTH PLAIN "):]} {
			if srv.wire.Len() == 0 || bytes.Contains(srv.wire.Bytes(), []byte(form)) {
				t.Errorf("%s: %d bytes on the wire hold %q", mode, srv.wire.Len(), form)
			}
		}
	}
}

// TestAServerIsAHostAndAPort, and a refusal does not repeat it.
func TestAServerIsAHostAndAPort(t *testing.T) {
	for _, s := range []string{"mail.example.com:587", "localhost:1", "127.0.0.1:65535", "[::1]:465", "mail_1:25"} {
		if got, err := ParseServer(s); err != nil || got.host == "" || got.port == "" {
			t.Errorf("%q: %v, %v", s, got, err)
		}
	}
	for _, s := range []string{"", "marker", "marker:", ":25", "marker:0", "marker:65536", "marker:+25", "marker:smtp", "marker:-1",
		"::1:25", "[::1%marker]:25", "[marker]x:25", "mar ker:25", "marker\r\n:25", "żmarker:25", "https://marker:25", "marker/:25", "a@marker:25"} {
		got, err := ParseServer(s)
		if !errors.Is(err, ErrServer) || got != (Server{}) || strings.Contains(err.Error(), "marker") {
			t.Errorf("%q: %v, %v, want ErrServer", s, got, err)
		}
	}
}
