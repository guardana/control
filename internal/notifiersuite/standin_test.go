package notifiersuite

import (
	"bytes"
	"context"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestACaseIsStagedOnLoopbackAndWritesNoKey reads all a program is handed.
func TestACaseIsStagedOnLoopbackAndWritesNoKey(t *testing.T) {
	certs, err := newCertificates(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for i, service := range []Service{HTTP, SMTP} {
		r := &runner{Options: Options{Service: service, Answer: Answer{200, "ok"}}, certs: certs, dir: t.TempDir()}
		s, err := r.set(context.Background(), i, planned{does: doesRedirect, status: 302}, func() {})
		if err != nil {
			t.Fatal(err)
		}
		listensOnLoopback(t, s.service)
		if service == HTTP {
			listensOnLoopback(t, s.elsewhere)
		}
		if n := filesWithoutAKey(t, r.dir); n != 2 {
			t.Errorf("%s: %d file(s), want the authority and the secret", service, n)
		}
	}
}

func listensOnLoopback(t *testing.T, s *standIn) {
	t.Helper()
	if a, ok := s.listener.Addr().(*net.TCPAddr); !ok || !a.IP.IsLoopback() || a.Port == 0 {
		t.Errorf("a stand-in listens on %s", s.listener.Addr())
	}
	if _, err := s.stop(context.Background()); err != nil {
		t.Error(err)
	}
}

func filesWithoutAKey(t *testing.T, dir string) int {
	t.Helper()
	files := 0
	err := filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		files++
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under this test's own directory
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		if bytes.Contains(raw, []byte("PRIVATE")) || info.Mode().Perm() != 0o600 {
			t.Errorf("%s, mode %s, holds a key or is open to others", e.Name(), info.Mode())
		}
		return nil
	})
	if err != nil {
		t.Error(err)
	}
	return files
}

// TestAStandInCountsWhoeverConnectedBeforeItStopped: the connections wait to
// be accepted, and their peer is gone, when the stand-in is stopped.
func TestAStandInCountsWhoeverConnectedBeforeItStopped(t *testing.T) {
	s, err := newStandIn(context.Background(), func() {})
	if err != nil {
		t.Fatal(err)
	}
	for range 50 {
		conn, err := net.Dial("tcp", s.address())
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Close(); err != nil {
			t.Fatal(err)
		}
	}
	s.start(func(net.Conn) {})
	got, err := s.stop(context.Background())
	if err != nil || got.connections != 50 {
		t.Errorf("%d connection(s) counted, %v; want 50", got.connections, err)
	}
}

func TestAnEncodedMailIsReadAsItsReaderDoes(t *testing.T) {
	const id = "ntc-0123456789abcdef0123456789abcdef"
	for name, message := range map[string]string{
		"plain":            "Subject: x\n\n" + id + "\n",
		"no mail at all":   id,
		"quoted-printable": "Content-Transfer-Encoding: Quoted-Printable\n\nntc-0123456789abcdef=\n0123456789abcdef\n",
		"base64":           "Content-Transfer-Encoding: base64\n\nbnRjLTAxMjM0NTY3ODlhYmNkZWYw\nMTIzNDU2Nzg5YWJjZGVm\n",
	} {
		if !bytes.Contains(readable([]byte(message)), []byte(id)) {
			t.Errorf("%s: the notice id is not found", name)
		}
	}
}
