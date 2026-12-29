package main

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/notifiersuite"
)

// TestSlackPassesTheNotifierSuite holds the built program to the port's cases
// against a local stand-in that answers as Slack's documentation says.
func TestSlackPassesTheNotifierSuite(t *testing.T) {
	t.Parallel()
	binary := filepath.Join(t.TempDir(), brand.Notifier)
	build := exec.CommandContext(t.Context(), "go", "build", "-o", binary, ".") //nolint:gosec // G204: a path this test made
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	report, err := notifiersuite.Run(t.Context(), notifiersuite.Options{
		Dir: "../../testdata/ports/notifier", Service: notifiersuite.HTTP,
		Answer:  notifiersuite.Answer{Status: slackAnswers(t).Taken.Status, Body: slackAnswers(t).Taken.Body},
		Program: binary, Args: []string{"slack", "--url-file", "{url_file}", "--ca-file", "{ca_file}", "--timeout", "10s"},
		MustEnd: true, MustSendOnce: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	var summary strings.Builder
	if err := report.Write(&summary); err != nil {
		t.Fatal(err)
	}
	t.Log("\n" + summary.String())
	if !report.Passed() {
		t.Error("the program fails the suite")
	}
	if report.Planned != 378 {
		t.Errorf("%d case(s), want 378", report.Planned)
	}
}
