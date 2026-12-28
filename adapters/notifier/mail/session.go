package mail

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/smtp"
	"net/textproto"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/guardana/control/adapters/notifier"
	"github.com/guardana/control/internal/transportcause"
)

const (
	// ErrServer is a server this package does not dial.
	ErrServer notifier.Refusal = "the server is not a host:port, with a DNS name or an IP address as the host and a port from 1 to 65535"
	// ErrMode is a mode this package does not know.
	ErrMode notifier.Refusal = "the TLS mode is not starttls, implicit or none"
	// ErrRecipients is a mail to nobody or to more than MaxRecipients.
	ErrRecipients notifier.Refusal = "a mail goes to 1 to 10 recipients"
	// ErrLogin is a login that is half given, would leave outside TLS or
	// cannot be spelled as AUTH PLAIN.
	ErrLogin notifier.Refusal = "the login is refused"

	// ErrNotTaken is a session that did not end in the server's clean answer
	// to the whole message.
	ErrNotTaken notifier.Failure = "the mail server did not say it took the message"

	errTooMuch notifier.Failure = "the server sent more than 262144 bytes"
	errNoTLS   notifier.Failure = "the server does not offer it, so no login and no mail was sent"
	errNoPlain notifier.Failure = "the server does not offer PLAIN, so no login was sent"
)

const (
	// MaxRecipients bounds how many addresses one mail goes to.
	MaxRecipients = 10
	// maxServerBytes bounds what a server sends in one session, as it comes
	// off the connection: net/textproto bounds no line and no answer.
	maxServerBytes = 256 << 10
	// quitPatience bounds the wait for a goodbye. The mail is taken by then,
	// and a program killed while it waits would have it sent again.
	quitPatience = 3 * time.Second
)

// Mode is how a session is protected.
type Mode string

// The modes. None sends in clear and takes no login.
const (
	StartTLS Mode = "starttls"
	Implicit Mode = "implicit"
	None     Mode = "none"
)

// Server is the address of a mail server ParseServer took.
type Server struct{ host, port string }

// ParseServer reads host:port, and refuses with ErrServer without quoting
// what it was given.
func ParseServer(s string) (Server, error) {
	host, port, err := net.SplitHostPort(s)
	if err != nil {
		return Server{}, ErrServer
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return Server{}, ErrServer
	}
	if ip, err := netip.ParseAddr(host); (err != nil || ip.Zone() != "") && !hostName(host) {
		return Server{}, ErrServer
	}
	return Server{host: host, port: port}, nil
}

// Settings say where a mail goes and how.
type Settings struct {
	Server Server
	Mode   Mode
	// Roots replaces the system's roots; nil keeps them.
	Roots *x509.CertPool
	// Username and Password are the login, both or neither.
	Username string
	Password []byte
	From     Address
	To       []Address
}

// Sender hands mails to one server.
type Sender struct{ settings Settings }

// NewSender refuses settings that would send nothing, or a login outside TLS.
func NewSender(s Settings) (*Sender, error) {
	switch {
	case s.Server == Server{}:
		return nil, ErrServer
	case !slices.Contains([]Mode{StartTLS, Implicit, None}, s.Mode):
		return nil, ErrMode
	case s.From == Address{}, slices.Contains(s.To, Address{}):
		return nil, ErrAddress
	case len(s.To) == 0 || len(s.To) > MaxRecipients:
		return nil, ErrRecipients
	case (s.Username == "") != (len(s.Password) == 0):
		return nil, fmt.Errorf("%w: it needs a user name and a password", ErrLogin)
	case s.Username != "" && s.Mode == None:
		return nil, fmt.Errorf("%w: it would leave in clear", ErrLogin)
	case strings.ContainsRune(s.Username+string(s.Password), 0):
		return nil, fmt.Errorf("%w: it holds a NUL", ErrLogin)
	}
	return &Sender{settings: s}, nil
}

// Send hands m to the server once. A nil error means that the server answered
// the whole message with 250. ctx must have a deadline, which bounds it all.
func (s *Sender) Send(ctx context.Context, m notifier.Message) error {
	deadline, limited := ctx.Deadline()
	if !limited {
		return notifier.ErrNoDeadline
	}
	mail, err := Compose(m, s.settings.From, s.settings.To, time.Now())
	if err != nil {
		return err
	}
	var dialer net.Dialer
	raw, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(s.settings.Server.host, s.settings.Server.port))
	if err != nil {
		return failed(ctx, "connecting", err)
	}
	defer func() { _ = raw.Close() }()
	// net/smtp takes no context, and waits for the greeting before it returns
	// a client.
	stop := context.AfterFunc(ctx, func() { _ = raw.SetDeadline(time.Unix(1, 0)) })
	defer stop()
	x := &exchange{Settings: s.settings, ctx: ctx, conn: &countedConn{Conn: raw}}
	for _, part := range []func() error{x.open, x.login, x.envelope, func() error { return x.message(mail) }} {
		if err := part(); err != nil {
			return err
		}
	}
	stop()
	goodbye := time.Now().Add(quitPatience)
	if deadline.Before(goodbye) {
		goodbye = deadline
	}
	if err := raw.SetDeadline(goodbye); err == nil {
		// The mail is taken whatever becomes of the goodbye.
		_ = x.client.Quit()
	}
	return nil
}

// exchange is one session with the server.
type exchange struct {
	Settings
	ctx    context.Context
	conn   *countedConn
	client *smtp.Client
	// answers is what the client reads the server's answers from, once open
	// returned.
	answers *answerReader
}

// ended is the failure of a step, or nil when err is and neither the
// connection nor the answers read off it failed: net/textproto takes a line
// cut short for a whole one.
func (x *exchange) ended(step string, err error) error {
	if err == nil {
		err = x.conn.failure
	}
	if err == nil && x.answers != nil {
		err = x.answers.failure
	}
	if err == nil {
		return nil
	}
	if brokenOff(err) {
		err = io.ErrUnexpectedEOF
	}
	return failed(x.ctx, step, err)
}

// brokenOff reports whether err is the system's error on an open connection,
// but for a timeout. A server that hangs up leaves a reset, a broken pipe or a
// plain end, whichever the system delivers first.
func brokenOff(err error) bool {
	var op *net.OpError
	var number syscall.Errno
	return errors.As(err, &op) && errors.As(op.Err, &number) && !number.Timeout()
}

// open brings the session to where a login or a mail may leave: inside TLS,
// but for None. From there on it notes where the answers end: a server that
// closes TLS in order fails no read of the connection below it.
func (x *exchange) open() error {
	if err := x.secure(); err != nil {
		return err
	}
	x.answers = &answerReader{from: x.client.Text.R}
	x.client.Text.R = bufio.NewReader(x.answers)
	return nil
}

func (x *exchange) secure() error {
	config := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: x.Server.host, RootCAs: x.Roots}
	var conn net.Conn = x.conn
	if x.Mode == Implicit {
		secure := tls.Client(conn, config)
		if err := x.ended("the TLS handshake", secure.HandshakeContext(x.ctx)); err != nil {
			return err
		}
		conn = secure
	}
	var err error
	x.client, err = smtp.NewClient(conn, x.Server.host)
	if err := x.ended("the greeting", err); err != nil {
		return err
	}
	// The other methods say hello by themselves, and some of them hide why it
	// failed.
	if err := x.ended("EHLO", x.client.Hello("localhost")); err != nil || x.Mode != StartTLS {
		return err
	}
	if offered, _ := x.client.Extension("STARTTLS"); !offered {
		return x.ended("STARTTLS", errNoTLS)
	}
	return x.ended("STARTTLS", x.client.StartTLS(config))
}

// login logs in with AUTH PLAIN, when there is a login, and only when the
// server offers it.
func (x *exchange) login() error {
	if x.Username == "" {
		return nil
	}
	if _, offered := x.client.Extension("AUTH"); !slices.Contains(strings.Fields(strings.ToUpper(offered)), "PLAIN") {
		return x.ended("AUTH", errNoPlain)
	}
	return x.ended("AUTH", x.client.Auth(smtp.PlainAuth("", x.Username, string(x.Password), x.Server.host)))
}

// envelope names the sender and every recipient, and fails over the first the
// server refuses.
func (x *exchange) envelope() error {
	if err := x.ended("MAIL FROM", x.client.Mail(x.From.String())); err != nil {
		return err
	}
	for i, to := range x.To {
		if err := x.ended(fmt.Sprintf("RCPT TO, recipient %d of %d", i+1, len(x.To)), x.client.Rcpt(to.String())); err != nil {
			return err
		}
	}
	return nil
}

func (x *exchange) message(mail []byte) error {
	w, err := x.client.Data()
	if err := x.ended("DATA", err); err != nil {
		return err
	}
	_, err = w.Write(mail)
	if err := x.ended("the message", err); err != nil {
		return err
	}
	// Close writes the final dot, and from there on the server may have it.
	if err := x.ended("the message", w.Close()); err != nil {
		return fmt.Errorf("%w; %s", err, notifier.MayHaveBeenTaken)
	}
	return nil
}

// causes word a session's failure by its type.
var causes = transportcause.Words{
	Withheld: "the exchange failed; its text is withheld, since it can quote the server",
	Deadline: "no answer within the time limit",
}

// failed names the step a session ended in and why: the server's code, or
// this program's own words. The server's text can echo the login.
func failed(ctx context.Context, step string, err error) error {
	var answer *textproto.Error
	var malformed textproto.ProtocolError
	var own notifier.Failure
	why := ""
	switch {
	case errors.As(err, &own):
		why = own.Error()
	case errors.As(err, &answer):
		why = "the server answered with code " + strconv.Itoa(answer.Code)
	case errors.As(err, &malformed):
		why = "the server's answer is not one of SMTP"
	case errors.Is(ctx.Err(), context.Canceled):
		why = transportcause.Canceled
	default:
		why = causes.Of(err)
	}
	return fmt.Errorf("%w: %s: %s", ErrNotTaken, step, why)
}

// answerReader keeps the failure that ended the answers. One that came with
// the last bytes is left for the next read, as a whole line may precede it.
type answerReader struct {
	from    io.Reader
	failure error
}

func (a *answerReader) Read(p []byte) (int, error) {
	n, err := a.from.Read(p)
	if n > 0 {
		return n, nil
	}
	if err != nil {
		a.failure = err
	}
	return n, err
}

// countedConn fails for good once the server sent more than maxServerBytes,
// and keeps the last failure of a read.
type countedConn struct {
	net.Conn
	read    int
	failure error
}

func (c *countedConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.read += n
	if c.read > maxServerBytes {
		n, err = 0, errTooMuch
	}
	if err != nil {
		c.failure = err
	}
	return n, err
}
