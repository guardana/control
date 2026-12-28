//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/notify"
)

// TestNotifySaysHowManyAlertsAFullListLeavesWaitingOnEveryRun: a list with
// room for one mark takes the first of three alerts. A full list stays full,
// so every later run is refused before a delivery, and still names the count.
func TestNotifySaysHowManyAlertsAFullListLeavesWaitingOnEveryRun(t *testing.T) {
	r := newWaitingRig(t)
	refuses := []string{"--", "/bin/sh", "-c", "cat >/dev/null; exit 1"}
	if status, stdout, stderr := r.deliverTo(t.Context(), append([]string{"--init"}, refuses...)...); status != exitFail {
		t.Fatalf("starting the state: status %d, stdout %q, stderr %q", status, stdout, stderr)
	}
	const mark = `"fnd-44444444444444444444444444444444:FINDING_VERDICT_CONFIRMED"` + "\n"
	marks := strings.Repeat(mark, notify.MaxDeliveredBytes/len(mark)-1)
	if err := os.WriteFile(filepath.Join(r.state, "delivered.jsonl"), []byte(marks), 0o600); err != nil {
		t.Fatal(err)
	}
	takes := []string{"--", "/bin/sh", "-c", "cat >/dev/null"}
	status, stdout, stderr := r.deliverTo(t.Context(), takes...)
	wantNotify(t, "the run that fills the list", status, stdout, stderr, exitFail,
		"waiting: 2 alert(s) of the log not delivered\n1 delivered, 0 already delivered, 0 failed, 0 inform left\n")
	const said = brand.CLI + ": notify: "
	for _, run := range []string{"the second run", "the third run"} {
		status, stdout, stderr = r.deliverTo(t.Context(), takes...)
		wantNotify(t, run, status, stdout, stderr, exitUsage, "")
		lines := strings.Split(stderr, "\n")
		if len(lines) != 3 || !strings.HasPrefix(lines[0], said+"notify: the delivered list is past its bound: ") ||
			lines[1] != said+"waiting: 2 alert(s) of the log not delivered" || lines[2] != "" {
			t.Errorf("%s: stderr %q, want why it was refused and then the two alerts that wait", run, stderr)
		}
	}
}
