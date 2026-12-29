package main

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"encoding/pem"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const mailPassword = "password-marker"

// mailServer is an SMTP stand-in that serves one session: it puts what it was
// last asked, and every line before it, into each answer but the greeting, so
// that an error with any of the server's text in it holds the login. answers
// are by the command's first word, "." for the message and "greeting"; one
// that is not named is "250", and an empty one is never given.
type mailServer struct {
	addr, caFile string
	listener     net.Listener
	lines        chan []string
}

// asked is every line the server read, once the program is gone.
func (s mailServer) asked() []string {
	_ = s.listener.Close()
	return <-s.lines
}

func newMailServer(t *testing.T, implicit bool, answers map[string]string) mailServer {
	t.Helper()
	web := httptest.NewTLSServer(nil)
	defer web.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	s := mailServer{addr: l.Addr().String(), listener: l, lines: make(chan []string, 1),
		caFile: written(t, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: web.Certificate().Raw})), 0o600)}
	go func() {
		conn, err := l.Accept()
		if err != nil {
			s.lines <- nil
			return
		}
		defer func() { _ = conn.Close() }()
		_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
		config := &tls.Config{MinVersion: tls.VersionTLS12, Certificates: web.TLS.Certificates}
		if implicit {
			conn = tls.Server(conn, config)
		}
		session := &mailSession{conn: conn, answers: answers}
		session.serve(config)
		s.lines <- session.lines
	}()
	return s
}

// mailSession is one session of a mailServer.
type mailSession struct {
	conn    net.Conn
	in      *bufio.Reader
	answers map[string]string
	lines   []string
}

var mailStandard = map[string]string{"greeting": "220 stand-in", "EHLO": "250-stand-in\r\n250-STARTTLS\r\n250 AUTH PLAIN",
	"STARTTLS": "220", "AUTH": "235", "MAIL": "250", "RCPT": "250", "DATA": "354", ".": "250", "QUIT": "221"}

// say answers what key names and reports whether the session goes on.
func (m *mailSession) say(key string) bool {
	answer, named := m.answers[key]
	if !named {
		answer = mailStandard[key]
	}
	if answer == "" {
		_, _ = io.Copy(io.Discard, m.conn)
		return false
	}
	if key != "greeting" && key != "EHLO" {
		answer += " " + strings.Join(m.lines, " ")
	}
	_, err := io.WriteString(m.conn, answer+"\r\n")
	return err == nil && key != "QUIT"
}

// ask reads one line, or a whole message up to its final dot.
func (m *mailSession) ask(message bool) (key string, ok bool) {
	for {
		line, err := m.in.ReadString('\n')
		if err != nil {
			return "", false
		}
		if line = strings.TrimRight(line, "\r\n"); !message || line == "." {
			m.lines = append(m.lines, line)
			key, _, _ = strings.Cut(line, " ")
			return key, true
		}
	}
}

func (m *mailSession) serve(config *tls.Config) {
	m.in = bufio.NewReader(m.conn)
	goesOn, key := m.say("greeting"), ""
	for goesOn {
		if key, goesOn = m.ask(key == "DATA"); goesOn {
			goesOn = m.say(key)
		}
		if key == "STARTTLS" {
			m.conn = tls.Server(m.conn, config)
			m.in = bufio.NewReader(m.conn)
		}
	}
}

// args is a full command line that sends through s with a login.
func (s mailServer) args(t *testing.T, mode string, more ...string) []string {
	t.Helper()
	return append([]string{"mail", "--server", s.addr, "--from", "a@example.test", "--to", "b@example.test", "--ca-file", s.caFile,
		"--tls", mode, "--username", "u", "--password-file", written(t, mailPassword+"\n", 0o600)}, more...)
}

// keepsTheLogin holds an output to no form of the password, nor to a word
// that says more than an exit of 0 knows.
func (r ran) keepsTheLogin(t *testing.T, name string) {
	t.Helper()
	printed := strings.ToLower(r.stdout + r.stderr)
	for _, form := range []string{mailPassword,
		base64.StdEncoding.EncodeToString([]byte(mailPassword)),
		base64.RawStdEncoding.EncodeToString([]byte(mailPassword)),
		base64.StdEncoding.EncodeToString([]byte("\x00u\x00" + mailPassword)),
		base64.RawStdEncoding.EncodeToString([]byte("\x00u\x00" + mailPassword)),
		base64.StdEncoding.EncodeToString([]byte("u\x00u\x00" + mailPassword)),
		"delivered",
	} {
		if strings.Contains(printed, strings.ToLower(form)) {
			t.Errorf("%s: the output holds %q: %q %q", name, form, r.stdout, r.stderr)
		}
	}
}

const mailTaken = "accepted by the mail server: " + heldID + "; delivery to a mailbox is not known here\n"

// TestMailSaysWhatBecameOfTheNotice: each exit status with the one line it
// prints, over a server that says the login back in every answer.
func TestMailSaysWhatBecameOfTheNotice(t *testing.T) {
	const not = self + "mail: " + heldID + ": the mail server did not say it took the message: "
	const login = "AUTH PLAIN AHUAcGFzc3dvcmQtbWFya2Vy"
	for name, c := range map[string]struct {
		mode    string
		answers map[string]string
		want    ran
		last    string
	}{
		"taken after STARTTLS": {"starttls", nil, ran{0, mailTaken, ""}, "QUIT"},
		"taken inside TLS":     {"implicit", nil, ran{0, mailTaken, ""}, "QUIT"},
		"a refused goodbye":    {"starttls", map[string]string{"QUIT": "421"}, ran{0, mailTaken, ""}, "QUIT"},
		"a refused login": {"implicit", map[string]string{"AUTH": "535", "*": "501"},
			ran{1, "", not + "AUTH: the server answered with code 535\n"}, "QUIT"},
		"a refused recipient": {"starttls", map[string]string{"RCPT": "550"},
			ran{1, "", not + "RCPT TO, recipient 1 of 1: the server answered with code 550\n"}, "RCPT TO:<b@example.test>"},
		"a refused message": {"starttls", map[string]string{".": "451"},
			ran{1, "", not + "the message: the server answered with code 451; the message may have been taken\n"}, "."},
		"no code": {"starttls", map[string]string{"MAIL": "what"},
			ran{1, "", not + "MAIL FROM: the server's answer is not one of SMTP\n"}, "MAIL FROM:<a@example.test>"},
	} {
		s := newMailServer(t, c.mode == "implicit", c.answers)
		got := start(t, strings.NewReader(heldLine), s.args(t, c.mode)...)
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
		got.keepsTheLogin(t, name)
		lines := s.asked()
		if len(lines) == 0 || lines[len(lines)-1] != c.last || !strings.Contains(strings.Join(lines, "\n"), "\n"+login) {
			t.Errorf("%s: the server was asked %q, want %q last and the login", name, lines, c.last)
		}
	}
}

// TestMailEndsByItselfWhenTheServerNeverGreets, at the --timeout it is given.
func TestMailEndsByItselfWhenTheServerNeverGreets(t *testing.T) {
	s := newMailServer(t, false, map[string]string{"greeting": ""})
	began := time.Now()
	got := start(t, strings.NewReader(heldLine), s.args(t, "starttls", "--timeout", "1s")...)
	want := ran{1, "", self + "mail: " + heldID + ": the mail server did not say it took the message: the greeting: no answer within the time limit\n"}
	if took := time.Since(began); got != want || took < time.Second || took > 15*time.Second {
		t.Errorf("after %s: %+v\nwant %+v", took, got, want)
	}
}

// TestMailRefusesWhatItCannotSendWith: each refusal names its flag, repeats
// no value and comes before a connection is opened.
func TestMailRefusesWhatItCannotSendWith(t *testing.T) {
	const server = "mail: --server: the server is not a host:port, with a DNS name or an IP address as the host and a port from 1 to 65535"
	const address = ": the address is not a bare ASCII address, such as name@example.com, of at most 254 bytes"
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = l.Close() }()
	reached := make(chan error, 1)
	go func() {
		_, err := l.Accept()
		reached <- err
	}()
	password := written(t, mailPassword, 0o600)
	line := func(server, from, to string, more ...string) []string {
		return append([]string{"mail", "--server", server, "--from", from, "--to", "b@example.test", "--to", to}, more...)
	}
	const from, to = "a@example.test", "c@example.test"
	here := l.Addr().String()
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"no port":             {line("127.0.0.1", from, to, "--tls", "none"), server},
		"a URL":               {line(hookURL, from, to, "--tls", "none"), server},
		"port 0":              {line("127.0.0.1:0", from, to, "--tls", "none"), server},
		"a sender's name":     {line(here, "Marker <a@example.test>", to, "--tls", "none"), "mail: --from" + address},
		"a recipient's name":  {line(here, from, "Marker <a@example.test>", "--tls", "none"), "mail: --to" + address},
		"letters not ASCII":   {line(here, from, "ż@example.test", "--tls", "none"), "mail: --to" + address},
		"a line break":        {line(here, from, "a@example.test\r\nDATA", "--tls", "none"), "mail: --to" + address},
		"a NUL in a password": {line(here, from, to, "--tls", "implicit", "--username", "u", "--password-file", written(t, "a\x00b", 0o600)), "mail: the login is refused: it holds a NUL"},
		"a login in clear to a loopback address": {line(here, from, to, "--tls", "none", "--username", "u", "--password-file", password),
			"mail: --tls none sends in clear, so it takes no --username, to a loopback address too"},
	} {
		got := start(t, strings.NewReader(heldLine), c.args...)
		got.refusedAs(t, name, self+c.want)
		got.keepsTheLogin(t, name)
	}
	_ = l.Close()
	if err := <-reached; err == nil {
		t.Error("a connection was opened over a refused command line")
	}
}

func TestTheHelpPromisesNoDelivery(t *testing.T) {
	start(t, strings.NewReader(heldLine), "mail", "-h").keepsTheLogin(t, "mail -h")
	start(t, strings.NewReader(heldLine), "--help").keepsTheLogin(t, "--help")
}
