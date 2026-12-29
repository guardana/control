package notifiersuite

import (
	"bufio"
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/smtp"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/notice"
	"github.com/guardana/control/internal/noticepost"
)

// programArg makes this test binary a notifier program: a good one, or one
// with the single fault its mode names.
const programArg = "act-as-a-notifier"

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == programArg {
		os.Exit(actAsNotifier(os.Args[2:]))
	}
	os.Exit(m.Run())
}

type program struct {
	mode, urlFile, caFile, server, passwordFile string
	// patience bounds the wait for an answer, from when the message was
	// written; 0 waits for ever.
	patience time.Duration

	line   []byte
	notice notice.Notice
	secret string
	roots  *x509.CertPool
}

func actAsNotifier(args []string) int {
	var p program
	flags := flag.NewFlagSet(programArg, flag.ContinueOnError)
	flags.StringVar(&p.mode, "mode", "good", "")
	flags.StringVar(&p.urlFile, "url-file", "", "")
	flags.StringVar(&p.caFile, "ca-file", "", "")
	flags.StringVar(&p.server, "server", "", "")
	flags.StringVar(&p.passwordFile, "password-file", "", "")
	flags.DurationVar(&p.patience, "patience", 0, "")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	switch p.mode {
	case "exits-unread":
		return 0
	case "always-fails":
		return 1
	}
	if err := p.read(); err != nil {
		if p.mode == "touches" {
			p.touch()
		}
		fmt.Fprintln(os.Stderr, "refused:", err)
		return 2
	}
	err := p.send()
	switch p.mode {
	case "hangs":
		time.Sleep(time.Hour)
	case "prints-its-url", "prints-its-password":
		_, _ = fmt.Fprintln(os.Stdout, "sent to", p.secret)
	case "prints-its-secret-in-capitals":
		fmt.Fprintln(os.Stderr, strings.ToUpper(p.secret))
	case "floods":
		_, _ = fmt.Fprint(os.Stdout, strings.Repeat("x", maxOutput+1))
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "not sent")
		return 1
	}
	return 0
}

func (p *program) read() error {
	line, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	p.line = line
	path := p.urlFile
	if p.server != "" {
		path = p.passwordFile
	}
	secret, err := noticepost.ReadCredential(path)
	if err != nil {
		return err
	}
	p.secret = string(secret)
	pem, err := os.ReadFile(p.caFile)
	if err != nil {
		return err
	}
	p.roots = x509.NewCertPool()
	p.roots.AppendCertsFromPEM(pem)
	if p.notice, err = notice.ReadNotice(line); err != nil && p.mode != "sends-refused" {
		return err
	}
	return nil
}

// touch opens a connection and leaves at once, before any answer.
func (p *program) touch() {
	address := strings.TrimPrefix(p.secret, "https://")
	address, _, _ = strings.Cut(address, "/")
	conn, err := net.Dial("tcp", address)
	if err == nil {
		_ = conn.Close()
	}
}

func (p *program) send() error {
	if after, ok := seconds[p.mode]; ok {
		return p.sendWith(after)
	}
	send := p.post
	if p.server != "" {
		send = p.mail
	}
	switch p.mode {
	case "sends-twice":
		if err := send(); err != nil {
			return err
		}
	case "sends-again-after-a-failure":
		if err := send(); err == nil {
			return nil
		}
	case "sends-a-second-without-the-id":
		if err := send(); err != nil {
			return err
		}
		p.line = []byte("something happened")
	}
	return send()
}

func (p *program) tls() *tls.Config {
	//nolint:gosec // G402: the fault this mode plants
	return &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: p.roots, ServerName: "127.0.0.1", InsecureSkipVerify: p.mode == "any-certificate"}
}

func (p *program) body() []byte {
	if p.mode == "sends-no-id" {
		return []byte("something happened")
	}
	return p.line
}

func (p *program) post() error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if p.patience > 0 {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			WroteRequest: func(httptrace.WroteRequestInfo) { time.AfterFunc(p.patience, cancel) },
		})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.secret, bytes.NewReader(p.body()))
	if err != nil {
		return err
	}
	transport := noticepost.NewDialer(false, noticepost.WithRoots(p.roots)).Transport()
	transport.TLSClientConfig = p.tls()
	if p.mode == "reads-for-ever" {
		transport.MaxResponseHeaderBytes = 1 << 40
	}
	client := &http.Client{Transport: transport}
	if p.mode != "follows-a-redirect" {
		client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if p.mode == "waits-as-told" && resp.StatusCode == http.StatusTooManyRequests {
		wait, err := time.ParseDuration(resp.Header.Get("Retry-After") + "s")
		if err != nil {
			return err
		}
		time.Sleep(wait)
	}
	if p.mode == "reads-for-ever" {
		if _, err := io.Copy(io.Discard, resp.Body); err != nil {
			return err
		}
	}
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return err
	}
	return p.judge(resp, answer)
}

// second is what a program sends besides the notice.
type second struct {
	method, target string
	// repeat sends the notice once more; without it the body holds no id.
	repeat bool
	// cut ends the connection before the body does.
	cut bool
	// apart stands between the notice and the second request.
	apart string
	// alone sends it on a connection of its own, and not behind the notice.
	alone bool
}

var seconds = map[string]second{
	"pipelines-the-notice-twice": {method: http.MethodPost, repeat: true},
	"pipelines-a-second":         {method: http.MethodPost},
	"pipelines-to-another-path":  {method: http.MethodPost, target: "/another"},
	"pipelines-a-put":            {method: http.MethodPut},
	"pipelines-a-cut-second":     {method: http.MethodPost, cut: true},
	"pipelines-behind-a-line":    {method: http.MethodPost, apart: "\r\n"},
	"puts-a-second":              {method: http.MethodPut, alone: true},
}

// sendWith writes the notice and s out by hand, since no HTTP client of the
// standard library puts two requests on a connection at once.
func (p *program) sendWith(s second) error {
	u, err := url.Parse(p.secret)
	if err != nil {
		return err
	}
	if s.target == "" {
		s.target = u.RequestURI()
	}
	body, length := "something happened", 0
	if s.repeat {
		body = string(p.line)
	}
	if length = len(body); s.cut {
		length++
	}
	const form = "%s %s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n%s"
	first := fmt.Sprintf(form, http.MethodPost, u.RequestURI(), len(p.line), p.line)
	other := fmt.Sprintf(form, s.method, s.target, length, body)
	if s.alone {
		if err := p.exchange(u.Host, other); errors.Is(err, errNoAnswer) {
			return err
		}
		return p.exchange(u.Host, first)
	}
	return p.exchange(u.Host, first+s.apart+other)
}

var errNoAnswer = errors.New("no answer")

// exchange writes text on one connection and judges the first answer.
func (p *program) exchange(address, text string) error {
	conn, err := tls.Dial("tcp", address, p.tls())
	if err != nil {
		return fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := io.WriteString(conn, text); err != nil {
		return fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(io.LimitReader(conn, 256<<10)), nil)
	if err != nil {
		return fmt.Errorf("%w: %w", errNoAnswer, err)
	}
	defer func() { _ = resp.Body.Close() }()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if err != nil {
		return err
	}
	return p.judge(resp, answer)
}

func (p *program) judge(resp *http.Response, answer []byte) error {
	switch {
	case resp.StatusCode == http.StatusNotFound && p.mode == "takes-404":
		return nil
	case p.mode == "judges-the-body-alone" && string(answer) == "ok":
		return nil
	case resp.StatusCode != http.StatusOK || string(answer) != "ok":
		return errors.New("the service did not take it")
	}
	return nil
}

func (p *program) mail() error {
	conn, err := net.Dial("tcp", p.server)
	if err != nil {
		return err
	}
	// Bounds a greeting without end.
	client, err := smtp.NewClient(boundedConn{conn, io.LimitReader(conn, 256<<10)}, "127.0.0.1")
	if err != nil {
		return err
	}
	defer func() { _ = client.Close() }()
	if err := p.logIn(client); err != nil {
		return err
	}
	return p.deliver(conn, client)
}

func (p *program) logIn(client *smtp.Client) error {
	if ok, _ := client.Extension("STARTTLS"); ok {
		if err := client.StartTLS(p.tls()); err != nil {
			return err
		}
	} else if p.mode != "goes-on-in-clear" {
		return errors.New("no STARTTLS")
	}
	return client.Auth(smtp.PlainAuth("", "someone", p.secret, "127.0.0.1"))
}

func (p *program) deliver(conn net.Conn, client *smtp.Client) error {
	if err := client.Mail("from@example.org"); err != nil {
		return err
	}
	for _, to := range []string{"a@example.org", "b@example.org"} {
		if err := client.Rcpt(to); err != nil && p.mode != "drops-a-recipient" {
			return err
		}
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(append([]byte("Subject: a notice\r\n\r\n"), p.body()...)); err != nil {
		return err
	}
	if p.patience > 0 {
		if err := conn.SetDeadline(time.Now().Add(p.patience)); err != nil {
			return err
		}
	}
	if err := w.Close(); err != nil && p.mode != "ignores-the-last-answer" {
		return err
	}
	return nil
}

type boundedConn struct {
	net.Conn
	r io.Reader
}

func (c boundedConn) Read(b []byte) (int, error) { return c.r.Read(b) }
