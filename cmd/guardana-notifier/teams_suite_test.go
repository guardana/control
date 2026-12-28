package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/notifiersuite"
)

// TestTeamsPassesTheNotifierSuite holds the built program, with its own time
// limit, to every case of the port, against a stand-in that answers as a
// workflow with no response of its own is said to: 202 and no body.
func TestTeamsPassesTheNotifierSuite(t *testing.T) {
	t.Parallel()
	binary := filepath.Join(t.TempDir(), "notifier")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".") //nolint:gosec // G204: this package, built into the test's own directory
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	report, err := notifiersuite.Run(t.Context(), notifiersuite.Options{
		Dir: "../../testdata/ports/notifier", Service: notifiersuite.HTTP, Answer: notifiersuite.Answer{Status: 202},
		Program: binary, Args: []string{"teams", "--url-file", "{url_file}", "--ca-file", "{ca_file}"}, MustEnd: true, MustSendOnce: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	if err := report.Write(&text); err != nil {
		t.Fatal(err)
	}
	if !report.Passed() || report.Planned != 378 {
		t.Fatalf("the suite, which has 378 cases for it:\n%s", text.String())
	}
	t.Log("\n" + text.String())
}
