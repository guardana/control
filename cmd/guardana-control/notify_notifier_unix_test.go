//go:build unix

package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/guardana/control/internal/brand"
)

// chatService is a stand-in for one of the services on a loopback port, and
// what it took.
type chatService struct {
	// args start the notifier's program for it.
	args []string

	mu    sync.Mutex
	taken []string
}

func (s *chatService) take(message string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.taken = append(s.taken, message)
}

func (s *chatService) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.taken...)
}

// secretPath stands for the part of a webhook's URL that is its credential.
const secretPath = "/hook/secretmarker"

func ownerFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(ntOwnerDir(t), "credential")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// newHook is a webhook that answers as Slack does and as a workflow may.
func newHook(t *testing.T, program string) *chatService {
	t.Helper()
	s := &chatService{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.RequestURI != secretPath {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		s.take(string(body))
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)
	s.args = []string{program, "--url-file", ownerFile(t, srv.URL+secretPath+"\n")}
	return s
}

// newMailbox is a mail server in clear that takes every message.
func newMailbox(t *testing.T) *chatService {
	t.Helper()
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &chatService{args: []string{"mail", "--server", l.Addr().String(), "--tls", "none", "--from", "from@example.test", "--to", "to@example.test"}}
	var sessions sync.WaitGroup
	sessions.Go(func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			sessions.Go(func() { s.session(conn) })
		}
	})
	t.Cleanup(func() { _ = l.Close(); sessions.Wait() })
	return s
}

func (s *chatService) session(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	in := bufio.NewScanner(conn)
	say := func(answer string) { _, _ = io.WriteString(conn, answer+"\r\n") }
	say("220 stand-in")
	for in.Scan() {
		switch verb, _, _ := strings.Cut(in.Text(), " "); verb {
		case "DATA":
			say("354 go on")
			var message strings.Builder
			for in.Scan() && in.Text() != "." {
				message.WriteString(in.Text() + "\n")
			}
			s.take(message.String())
			say("250 taken")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("250 ok")
		}
	}
}

// chatServices are a stand-in for each of the notifier's programs.
func chatServices(t *testing.T) map[string]*chatService {
	t.Helper()
	return map[string]*chatService{"slack": newHook(t, "slack"), "teams": newHook(t, "teams"), "mail": newMailbox(t)}
}

// builtNotifier is the notifier's own binary, which this one never links.
func builtNotifier(t *testing.T) string {
	t.Helper()
	binary := filepath.Join(t.TempDir(), brand.Notifier)
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, "../"+brand.Notifier) //nolint:gosec // G204: a path of this test's own
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return binary
}

// noticesTo are the arguments of notify that hand notices to program.
func noticesTo(binary string, program []string, flags ...string) []string {
	return append(append(append(flags, "--format", "notice"), "--", binary), program...)
}

// TestAnUnreachableServiceIsOwedItsNotice: the program cannot connect, so
// notify exits 1 and marks nothing. The run after the service came back
// sends the notice, and the next one does not.
func TestAnUnreachableServiceIsOwedItsNotice(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	away := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	unreachable := map[string][]string{
		"slack": {"slack", "--url-file", ownerFile(t, "http://"+away+secretPath)},
		"teams": {"teams", "--url-file", ownerFile(t, "http://"+away+secretPath)},
		"mail":  {"mail", "--server", away, "--tls", "none", "--from", "from@example.test", "--to", "to@example.test"},
	}
	binary := builtNotifier(t)
	for name, service := range chatServices(t) {
		r := newNotifyRig(t)
		status, stdout, stderr := r.deliverTo(t.Context(), noticesTo(binary, unreachable[name], "--init")...)
		wantNotify(t, name+", unreachable", status, stdout, stderr, exitFail,
			"failed "+ntAlertKey+": exit status 1\nwaiting: 1 alert(s) of the log not delivered\n0 delivered, 0 already delivered, 1 failed, 1 inform left\n")
		if !strings.Contains(stderr, away) || strings.Contains(stderr, "marker") {
			t.Errorf("%s: stderr %q, want the address and nothing of the URL's path", name, stderr)
		}
		for run, want := range []string{"\n1 delivered, 0 already delivered, 0 failed, 1 inform left\n", "0 delivered, 1 already delivered, 0 failed, 1 inform left\n"} {
			status, stdout, stderr = r.deliverTo(t.Context(), noticesTo(binary, service.args)...)
			if status != exitOK || !strings.HasSuffix(stdout, want) || len(service.messages()) != 1 {
				t.Errorf("%s, run %d after it came back: status %d, stdout %q, stderr %q, %d message(s)", name, run+1, status, stdout, stderr, len(service.messages()))
			}
		}
	}
}

// TestAFullOutputResendsNoTakenMessage: nobody drains the output notify and
// the program share, and the program's own limit is above notify's. The
// notice is marked all the same, and the next run sends nothing.
func TestAFullOutputResendsNoTakenMessage(t *testing.T) {
	binary := builtNotifier(t)
	for name, service := range chatServices(t) {
		r := newNotifyRig(t)
		out, full := fullOutput(t)
		ended := make(chan int, 1)
		go func() {
			args := append([]string{"--findings", r.findings, "--state", r.state, "--timeout", "10s"},
				noticesTo(binary, append(service.args, "--timeout", "1m"), "--init")...)
			ended <- runNotify(t.Context(), args, full, io.Discard)
		}()
		marked := false
		for end := time.Now().Add(20 * time.Second); !marked && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			raw, err := os.ReadFile(filepath.Join(r.state, "delivered.jsonl"))
			marked = err == nil && strings.Contains(string(raw), ntAlertID)
		}
		// notify's own summary waits for room too, so it is given now.
		go func() { _, _ = io.Copy(io.Discard, out) }()
		if status := <-ended; status != exitOK || !marked || len(service.messages()) != 1 {
			t.Errorf("%s: status %d, marked %t while the output was full, %d message(s); want 0, true and one", name, status, marked, len(service.messages()))
		}
		status, stdout, stderr := r.deliverTo(t.Context(), noticesTo(binary, service.args)...)
		wantNotify(t, name+", again", status, stdout, stderr, exitOK, "0 delivered, 1 already delivered, 0 failed, 1 inform left\n")
		if n := len(service.messages()); n != 1 {
			t.Errorf("%s: %d message(s) after the second run, want one", name, n)
		}
	}
}

// fullOutput is a pipe with no room left in it.
func fullOutput(t *testing.T) (r, w *os.File) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = r.Close(), w.Close() })
	for _, chunk := range []int{1 << 20, 1} {
		if err := w.SetWriteDeadline(time.Now().Add(200 * time.Millisecond)); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(make([]byte, chunk)); !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Fatalf("the pipe took %d byte(s) more: %v", chunk, err)
		}
	}
	if err := w.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	return r, w
}
