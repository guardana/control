package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/notifiersuite"
)

// TestMailPassesTheNotifierSuite holds the built binary to every case of the
// port for a mail server, and to ending by itself in each.
func TestMailPassesTheNotifierSuite(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "notifier")
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".").CombinedOutput(); err != nil { //nolint:gosec // G204: a path of this test's own
		t.Fatalf("go build: %v\n%s", err, out)
	}
	report, err := notifiersuite.Run(t.Context(), notifiersuite.Options{
		Dir: "../../testdata/ports/notifier", Service: notifiersuite.SMTP, Program: binary, MustEnd: true, MustSendOnce: true,
		Args: []string{"mail", "--server", "{server}", "--password-file", "{password_file}", "--ca-file", "{ca_file}",
			"--tls", "starttls", "--username", "u", "--from", "a@example.test", "--to", "b@example.test", "--timeout", "10s"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	if err := report.Write(&b); err != nil {
		t.Fatal(err)
	}
	t.Log(b.String())
	if !report.Passed() {
		t.Error("the program does not pass the suite")
	}
	if report.Planned != 373 {
		t.Errorf("%d case(s), want 373", report.Planned)
	}
}
