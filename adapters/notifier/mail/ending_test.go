package mail

import (
	"crypto/tls"
	"io"
	"net"
	"os"
	"syscall"
	"testing"
)

// TestEveryEndBeforeTheAnswerReadsTheSame: whether the server closes the
// connection or resets it, the operator reads one text, which quotes neither
// the system nor an address.
func TestEveryEndBeforeTheAnswerReadsTheSame(t *testing.T) {
	const ended = ": the connection closed before the answer ended"
	for _, c := range []struct {
		name, step string
		// tls is the server's side; mode is what the client believes.
		tls  bool
		mode Mode
		want string
	}{
		{"the greeting", "greeting", false, StartTLS, "the greeting" + ended},
		{"the greeting inside TLS", "greeting", true, Implicit, "the greeting" + ended},
		{"the handshake", "greeting", false, Implicit, "the TLS handshake" + ended},
		{"EHLO", "EHLO", false, StartTLS, "EHLO" + ended},
		{"STARTTLS", "STARTTLS", false, StartTLS, "STARTTLS" + ended},
		{"EHLO inside TLS", "TLS", false, StartTLS, "STARTTLS" + ended},
		{"AUTH", "AUTH", false, StartTLS, "AUTH" + ended},
		{"MAIL", "MAIL", false, StartTLS, "MAIL FROM" + ended},
		{"RCPT", "RCPT", false, StartTLS, "RCPT TO, recipient 1 of 1" + ended},
		{"DATA", "DATA", false, StartTLS, "DATA" + ended},
		{"the message", ".", false, StartTLS, "the message" + ended + mayBe},
		{"the message in clear", ".", false, None, "the message" + ended + mayBe},
	} {
		for _, end := range []string{closes, resets} {
			t.Run(c.name+" "+end, func(t *testing.T) {
				t.Parallel()
				_, err := send(t, script{implicit: c.tls, answers: map[string]string{c.step: end, "HELO": end}}, c.mode)
				failsAs(t, end, err, notTaken+c.want)
			})
		}
	}
}

// TestAStepNamesASystemsErrorInItsOwnWords, returned by the step or only kept
// by the connection below it, and leaves every other cause its own.
func TestAStepNamesASystemsErrorInItsOwnWords(t *testing.T) {
	addr := &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 1}
	on := func(op string, err error) error { return &net.OpError{Op: op, Net: "tcp", Addr: addr, Err: err} }
	for name, c := range map[string]struct {
		err  error
		want string
	}{
		"a reset read":    {on("read", os.NewSyscallError("read", syscall.ECONNRESET)), "the connection closed before the answer ended"},
		"a reset write":   {on("write", os.NewSyscallError("write", syscall.ECONNRESET)), "the connection closed before the answer ended"},
		"a broken pipe":   {on("write", os.NewSyscallError("write", syscall.EPIPE)), "the connection closed before the answer ended"},
		"an abort":        {on("read", os.NewSyscallError("wsarecv", syscall.ECONNABORTED)), "the connection closed before the answer ended"},
		"a bare number":   {on("read", syscall.ECONNRESET), "the connection closed before the answer ended"},
		"an end":          {io.EOF, "the connection closed before the answer ended"},
		"a timeout":       {on("read", os.NewSyscallError("read", syscall.ETIMEDOUT)), "no answer within the time limit"},
		"a time limit":    {on("read", os.ErrDeadlineExceeded), "no answer within the time limit"},
		"a TLS alert":     {&net.OpError{Op: "remote error", Err: tls.AlertError(42)}, "remote error: TLS alert 42"},
		"a closed socket": {on("read", net.ErrClosed), "read tcp 127.0.0.1:1: failed"},
		"no socket's":     {syscall.ECONNRESET, "the exchange failed; its text is withheld, since it can quote the server"},
	} {
		returned := &exchange{ctx: t.Context(), conn: &countedConn{}}
		failsAs(t, name+", returned", returned.ended("AUTH", c.err), notTaken+"AUTH: "+c.want)
		kept := &exchange{ctx: t.Context(), conn: &countedConn{failure: c.err}}
		failsAs(t, name+", kept", kept.ended("AUTH", nil), notTaken+"AUTH: "+c.want)
	}
}
