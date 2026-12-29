package mail

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http/httptest"
	"net/textproto"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/adapters/notifier"
)

// silent in place of an answer keeps the client waiting, closes ends the
// connection and resets breaks it off. An answer that ends in cut or
// cutCleanly gets no line end, and nothing follows it but, for the second,
// TLS's own word that it ended.
const (
	silent     = "silent"
	closes     = "closes"
	resets     = "resets"
	cut        = "<cut>"
	cutCleanly = "<cut cleanly>"
)

// script is what a server says. An answer that is not named is its command's
// success; "TLS" is the EHLO answer inside TLS, "." the answer to a message
// and "RCPT 2" the one to the second recipient.
type script struct {
	implicit bool
	answers  map[string]string
	// afterStartTLS leaves in the same write as the answer to STARTTLS.
	afterStartTLS string
	maxTLS        uint16
}

const (
	helloClear  = "250-stand-in\r\n250-8BITMIME\r\n250 STARTTLS"
	helloSecure = "250-stand-in\r\n250 AUTH LOGIN PLAIN"
)

var successes = map[string]string{
	"greeting": "220 stand-in", "EHLO": helloClear, "TLS": helloSecure, "STARTTLS": "220 go ahead",
	"AUTH": "235 in", "MAIL": "250 ok", "RCPT": "250 ok", "DATA": "354 go on", ".": "250 taken", "QUIT": "221 bye",
}

// server is an SMTP stand-in on a loopback port. Its certificate is for
// 127.0.0.1 and example.com.
type server struct {
	script
	listener net.Listener
	config   *tls.Config
	roots    *x509.CertPool

	mu          sync.Mutex
	connections int
	// clear and secure are the commands read outside and inside TLS.
	clear, secure []string
	messages      []string
	// wire is every byte that came off the connection.
	wire bytes.Buffer
	done sync.WaitGroup
	// stalled is closed once the server keeps its client waiting.
	stalled chan struct{}
}

func newServer(t *testing.T, s script) *server {
	t.Helper()
	web := httptest.NewTLSServer(nil)
	defer web.Close()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &server{script: s, listener: l, roots: x509.NewCertPool(), stalled: make(chan struct{}),
		//nolint:gosec // G402: a server of an old version is one of the cases
		config: &tls.Config{Certificates: web.TLS.Certificates, MinVersion: tls.VersionTLS10, MaxVersion: s.maxTLS}}
	srv.roots.AddCert(web.Certificate())
	srv.done.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			srv.mu.Lock()
			srv.connections++
			srv.mu.Unlock()
			srv.done.Go(func() {
				defer func() { _ = conn.Close() }()
				srv.serve(conn)
			})
		}
	})
	t.Cleanup(srv.stop)
	return srv
}

// stop ends the server and waits for what it still reads.
func (s *server) stop() {
	_ = s.listener.Close()
	s.done.Wait()
}

func (s *server) answer(keys ...string) string {
	for _, answers := range []map[string]string{s.answers, successes} {
		for _, key := range keys {
			if a, ok := answers[key]; ok {
				return a
			}
		}
	}
	return "502 not known"
}

// tap copies what is read off a connection to the server's wire.
type tap struct {
	net.Conn
	s *server
}

func (t tap) Read(p []byte) (int, error) {
	n, err := t.Conn.Read(p)
	t.s.mu.Lock()
	defer t.s.mu.Unlock()
	t.s.wire.Write(p[:n])
	return n, err
}

type session struct {
	*server
	raw        net.Conn
	conn       net.Conn
	in         *textproto.Reader
	inTLS      bool
	recipients int
}

func (s *server) serve(raw net.Conn) {
	// A client that hangs fails its own test; this ends the server's.
	_ = raw.SetDeadline(time.Now().Add(30 * time.Second))
	c := &session{server: s, raw: raw, conn: tap{raw, s}}
	c.in = textproto.NewReader(bufio.NewReader(c.conn))
	if s.implicit && !c.startTLS() {
		return
	}
	greeting := s.answer("greeting")
	if greeting == silent || greeting == resets {
		// The client's dial may not have returned yet, and has to before the
		// client can be said to wait for a greeting.
		time.Sleep(time.Second)
	}
	if !c.say(greeting, "") {
		return
	}
	for c.command() {
	}
}

func (c *session) startTLS() bool {
	conn := tls.Server(c.conn, c.config)
	if err := conn.Handshake(); err != nil {
		return false
	}
	c.conn, c.in, c.inTLS = conn, textproto.NewReader(bufio.NewReader(conn)), true
	return true
}

// say writes one answer, with more in the same write, and reports whether the
// session goes on.
func (c *session) say(answer, more string) bool {
	switch answer {
	case closes:
		return false
	case resets:
		// Closed without lingering, a TCP connection ends in a reset. A code no
		// case expects stands for a reset that could not be made.
		if tcp, ok := c.raw.(*net.TCPConn); !ok || tcp.SetLinger(0) != nil {
			return c.say("599 no reset", "")
		}
		return false
	case silent:
		close(c.stalled)
		_, _ = io.Copy(io.Discard, c.conn)
		return false
	}
	if part, short := strings.CutSuffix(answer, cutCleanly); short {
		_, _ = io.WriteString(c.conn, part)
		_ = c.conn.Close()
		return false
	}
	if part, short := strings.CutSuffix(answer, cut); short {
		_, _ = io.WriteString(c.conn, part)
		return false
	}
	_, err := io.WriteString(c.conn, answer+"\r\n"+more)
	return err == nil
}

func (c *session) command() bool {
	line, err := c.in.ReadLine()
	if err != nil {
		return false
	}
	c.mu.Lock()
	if c.inTLS {
		c.secure = append(c.secure, line)
	} else {
		c.clear = append(c.clear, line)
	}
	c.mu.Unlock()
	verb, _, _ := strings.Cut(line, " ")
	switch verb {
	case "EHLO":
		if c.inTLS {
			return c.say(c.answer("TLS"), "")
		}
	case "STARTTLS":
		return c.say(c.answer(verb), c.afterStartTLS) && c.startTLS()
	case "RCPT":
		c.recipients++
		return c.say(c.answer("RCPT "+strconv.Itoa(c.recipients), verb), "")
	case "DATA":
		return c.data()
	case "QUIT":
		c.say(c.answer(verb), "")
		return false
	}
	return c.say(c.answer(verb), "")
}

func (c *session) data() bool {
	answer := c.answer("DATA")
	if !c.say(answer, "") {
		return false
	}
	if !strings.HasPrefix(answer, "354") {
		return true
	}
	// Only the bytes of the message itself show how its lines end.
	raw := &bytes.Buffer{}
	for !strings.HasSuffix("\r\n"+raw.String(), "\r\n.\r\n") {
		b, err := c.in.R.ReadByte()
		if err != nil {
			return false
		}
		raw.WriteByte(b)
	}
	c.mu.Lock()
	c.messages = append(c.messages, strings.TrimSuffix(raw.String(), ".\r\n"))
	c.mu.Unlock()
	return c.say(c.answer("."), "")
}

func address(t testing.TB, s string) Address {
	t.Helper()
	a, err := ParseAddress(s)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return a
}

const (
	username = "user-1"
	password = "pass-word-marker"
)

// settings are a mail from a@example.com to b@example.com through s, with a
// login unless the mode has none.
func (s *server) settings(t *testing.T, mode Mode) Settings {
	t.Helper()
	to, err := ParseServer(s.listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	set := Settings{Server: to, Mode: mode, Roots: s.roots, From: address(t, "a@example.com"), To: []Address{address(t, "b@example.com")}}
	if mode != None {
		set.Username, set.Password = username, []byte(password)
	}
	return set
}

var message = notifier.Message{
	NoticeID: "ntc-1", Title: "A title", About: "files.delete",
	Values: []notifier.Value{{Label: "Tool", Text: "files.delete"}},
}

// send hands message to a server of the script and returns, once the server
// stopped, what each saw.
func send(t *testing.T, s script, mode Mode, change ...func(*Settings)) (*server, error) {
	t.Helper()
	srv := newServer(t, s)
	set := srv.settings(t, mode)
	for _, c := range change {
		c(&set)
	}
	sender, err := NewSender(set)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	err = sender.Send(ctx, message)
	srv.stop()
	return srv, err
}
