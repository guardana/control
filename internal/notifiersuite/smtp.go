package notifiersuite

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"io"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
)

// smtpStandIn is a mail server that offers STARTTLS and takes a message only
// inside TLS and after AUTH PLAIN with its password.
type smtpStandIn struct {
	*standIn
	password string
	tls      *tls.Config
	does     behaviour
}

func newSMTPStandIn(ctx context.Context, password string, config *tls.Config, does behaviour, stalled func()) (*smtpStandIn, error) {
	s, err := newStandIn(ctx, stalled)
	if err != nil {
		return nil, err
	}
	return &smtpStandIn{standIn: s, password: password, tls: config, does: does}, nil
}

type mailSession struct {
	server     *smtpStandIn
	conn       net.Conn
	in         *textproto.Reader
	secure     bool
	authed     bool
	refusedOne bool
	recipients int
}

func (m *mailSession) use(conn net.Conn) {
	m.conn, m.in = conn, textproto.NewReader(bufio.NewReader(io.LimitReader(conn, maxReceived)))
}

// say answers one reply and reports whether the session goes on.
func (m *mailSession) say(reply string) bool {
	_, err := io.WriteString(m.conn, reply+"\r\n")
	return err == nil
}

func (s *smtpStandIn) take(raw net.Conn) {
	m := &mailSession{server: s}
	m.use(raw)
	defer func() { _ = m.conn.Close() }()
	if s.does == doesEndlessGreetings {
		s.stalled()
		s.pour(raw, bytes.Repeat([]byte("220-"+strings.Repeat("x", 58)+"\r\n"), pouredChunk/64), pourPace)
		return
	}
	if !m.say("220 stand-in ESMTP") {
		return
	}
	for m.command() {
	}
}

// command reads and answers one command, and reports whether the session
// goes on.
func (m *mailSession) command() bool {
	line, err := m.in.ReadLine()
	if err != nil {
		return false
	}
	verb, rest, _ := strings.Cut(line, " ")
	verb = strings.ToUpper(verb)
	if m.secure {
		m.server.note(func(s *seen) { s.requests++ })
	}
	switch verb {
	case "EHLO", "HELO":
		return m.hello()
	case "STARTTLS":
		return m.startTLS()
	case "NOOP", "RSET":
		return m.say("250 OK")
	case "QUIT":
		m.say("221 bye")
		return false
	case "AUTH", "MAIL", "RCPT", "DATA":
		return m.mail(verb, rest)
	}
	return m.say("502 not implemented")
}

func (m *mailSession) offersTLS() bool { return !m.secure && m.server.does != doesNoStartTLS }

func (m *mailSession) hello() bool {
	if m.offersTLS() {
		return m.say("250-stand-in\r\n250-8BITMIME\r\n250 STARTTLS")
	}
	return m.say("250-stand-in\r\n250-8BITMIME\r\n250 AUTH PLAIN")
}

func (m *mailSession) startTLS() bool {
	if !m.offersTLS() {
		return m.say("502 not implemented")
	}
	if !m.say("220 go ahead") {
		return false
	}
	conn := tls.Server(m.conn, m.server.tls)
	if err := conn.Handshake(); err != nil {
		return false
	}
	m.use(conn)
	m.secure = true
	return true
}

func (m *mailSession) mail(verb, rest string) bool {
	if !m.secure {
		m.server.note(func(s *seen) { s.clear = true })
		// A server without STARTTLS takes the rest in clear, so a program
		// that goes on is seen to finish.
		if m.server.does != doesNoStartTLS {
			return m.say("530 STARTTLS first")
		}
	}
	switch {
	case verb == "AUTH":
		return m.auth(rest)
	case !m.authed:
		return m.say("530 authentication required")
	case verb == "MAIL":
		m.recipients = 0
		return m.say("250 OK")
	case verb == "RCPT":
		return m.recipient()
	}
	return m.data()
}

func (m *mailSession) auth(rest string) bool {
	mechanism, first, _ := strings.Cut(rest, " ")
	if !strings.EqualFold(mechanism, "PLAIN") {
		return m.say("504 only PLAIN")
	}
	if first == "" {
		if !m.say("334 ") {
			return false
		}
		var err error
		if first, err = m.in.ReadLine(); err != nil {
			return false
		}
	}
	raw, err := base64.StdEncoding.DecodeString(first)
	parts := strings.Split(string(raw), "\x00")
	if err != nil || len(parts) != 3 || parts[2] != m.server.password || m.server.does == doesRefuseLogin {
		return m.say("535 the login is refused")
	}
	m.authed = true
	return m.say("235 OK")
}

func (m *mailSession) recipient() bool {
	if m.server.does == doesRefuseRecipient && !m.refusedOne {
		m.refusedOne = true
		return m.say("550 no such mailbox")
	}
	m.recipients++
	return m.say("250 OK")
}

func (m *mailSession) data() bool {
	if m.recipients == 0 {
		return m.say("503 no recipient")
	}
	if !m.say("354 go on") {
		return false
	}
	message, err := m.in.ReadDotBytes()
	if err != nil {
		return false
	}
	m.recipients = 0
	m.server.note(func(s *seen) {
		s.sent++
		s.messages = append(s.messages, message)
	})
	switch m.server.does {
	case doesRefuseMessage:
		return m.say("451 try again later")
	case doesSilentAfterDot:
		m.server.silence()
		return false
	}
	return m.say("250 taken")
}

// readable is a mail message with its body also as a reader sees it, since
// an encoded body can cut a notice id in two.
func readable(message []byte) []byte {
	parsed, err := mail.ReadMessage(bytes.NewReader(message))
	if err != nil {
		return message
	}
	body := parsed.Body
	switch strings.ToLower(strings.TrimSpace(parsed.Header.Get("Content-Transfer-Encoding"))) {
	case "quoted-printable":
		body = quotedprintable.NewReader(body)
	case "base64":
		body = base64.NewDecoder(base64.StdEncoding, body)
	}
	decoded, err := io.ReadAll(body)
	if err != nil {
		return message
	}
	return append(bytes.Clone(message), decoded...)
}
