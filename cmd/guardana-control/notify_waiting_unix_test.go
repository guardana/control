//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	findingv1 "github.com/guardana/control/api/gen/go/guardana/control/finding/v1"
	"github.com/guardana/control/internal/findinglog"
	"github.com/guardana/control/internal/notify"
)

// ntSecondID is a second alert's finding id; the first and third are
// ntAlertID and ntThirdID.
const ntSecondID = "fnd-33333333333333333333333333333333"

// newWaitingRig is a findings log of three alerts and no inform finding.
func newWaitingRig(t *testing.T) notifyRig {
	t.Helper()
	r := notifyRig{findings: ntOwnerDir(t), state: ntOwnerDir(t), record: ntOwnerDir(t)}
	l, err := findinglog.Open(findinglog.Config{Dir: r.findings, Tenant: "tenant-a", Project: "project-a"})
	if err != nil {
		t.Fatal(err)
	}
	var alerts []*findingv1.FindingRecord
	for _, id := range []string{ntAlertID, ntSecondID, ntThirdID} {
		alerts = append(alerts, ntFinding(id, findingv1.Escalation_ESCALATION_ALERT))
	}
	_, err = l.Write(t.Context(), alerts, ntReport())
	if err := errors.Join(err, l.Close()); err != nil {
		t.Fatal(err)
	}
	return r
}

// deliverTo runs notify under ctx, delivering to what sink names.
func (r notifyRig) deliverTo(ctx context.Context, sink ...string) (status int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	status = runNotify(ctx, append([]string{"--findings", r.findings, "--state", r.state}, sink...), &out, &errOut)
	return status, out.String(), errOut.String()
}

// TestNotifyInterruptedSaysHowManyAlertsWait: of three alerts the first is
// taken and the interrupt comes while the second is with its receiver, which
// never answers it: two wait. The next run delivers both and prints no line.
func TestNotifyInterruptedSaysHowManyAlertsWait(t *testing.T) {
	ctx, interrupt := context.WithCancel(t.Context())
	defer interrupt()
	var posts atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		// The server sees the sender leave only once the body is read.
		_, _ = io.Copy(io.Discard, req.Body)
		if posts.Add(1) == 2 {
			interrupt()
			<-req.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(srv.Close)
	r := newWaitingRig(t)
	status, stdout, stderr := r.deliverTo(ctx, "--init", "--webhook", srv.URL)
	wantNotify(t, "an interrupt in the second delivery", status, stdout, stderr, exitFail,
		"waiting: 2 alert(s) of the log not delivered\n1 delivered, 0 already delivered, 0 failed, 0 inform left\n")
	if !strings.Contains(stderr, context.Canceled.Error()) {
		t.Errorf("stderr = %q, want the interrupt named", stderr)
	}
	status, stdout, stderr = r.deliverTo(t.Context(), "--webhook", srv.URL)
	wantNotify(t, "the run after it", status, stdout, stderr, exitOK,
		"2 delivered, 1 already delivered, 0 failed, 0 inform left\n")
}

// TestNotifySaysHowManyAlertsAProgramLeftWaiting: an alert the program
// exited 1 or 2 on, or did not finish within the timeout, waits, beside the
// failed line of its own; the alerts it took do not.
func TestNotifySaysHowManyAlertsAProgramLeftWaiting(t *testing.T) {
	const key = ":FINDING_VERDICT_CONFIRMED: "
	for name, c := range map[string]struct {
		sink []string
		want string
	}{
		"exit 1 on the second": {
			[]string{"--", "/bin/sh", "-c", `case "$(cat)" in *` + ntSecondID + `*) exit 1;; esac`},
			"failed " + ntSecondID + key + "exit status 1\n" +
				"waiting: 1 alert(s) of the log not delivered\n2 delivered, 0 already delivered, 1 failed, 0 inform left\n",
		},
		"exit 2 on each": {
			[]string{"--", "/bin/sh", "-c", "cat >/dev/null; exit 2"},
			"failed " + ntAlertID + key + "exit status 2\nfailed " + ntSecondID + key + "exit status 2\nfailed " + ntThirdID + key + "exit status 2\n" +
				"waiting: 3 alert(s) of the log not delivered\n0 delivered, 0 already delivered, 3 failed, 0 inform left\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newWaitingRig(t)
			status, stdout, stderr := r.deliverTo(t.Context(), append([]string{"--init"}, c.sink...)...)
			wantNotify(t, name, status, stdout, stderr, exitFail, c.want)
		})
	}
	r := newWaitingRig(t)
	status, stdout, stderr := r.deliverTo(t.Context(), "--init", "--timeout", "1ns", "--", "/bin/cat")
	if status != exitFail || !strings.HasSuffix(stdout, "\nwaiting: 3 alert(s) of the log not delivered\n0 delivered, 0 already delivered, 3 failed, 0 inform left\n") {
		t.Errorf("a 1ns timeout: status %d, stdout %q (stderr %q); want %d and three waiting", status, stdout, stderr, exitFail)
	}
}

// TestNotifySaysTheWaitingCountIsUnknown: a run interrupted before it read
// the log, and one whose findings source was refused beside held calls that
// were judged, know no count, and say so in place of a number or of silence.
func TestNotifySaysTheWaitingCountIsUnknown(t *testing.T) {
	const unknown = "waiting: unknown, the alerts of the log were not counted\n"
	ctx, interrupt := context.WithCancel(t.Context())
	interrupt()
	r := newWaitingRig(t)
	status, stdout, stderr := r.deliverTo(ctx, "--init", "--", "/bin/cat")
	wantNotify(t, "an interrupt before the log was read", status, stdout, stderr, exitFail,
		unknown+"0 delivered, 0 already delivered, 0 failed, 0 inform left\n")
	if got := strings.Join(notifyLines(notify.Summary{HeldRead: true}), "\n"); !strings.HasPrefix(got, unknown) {
		t.Errorf("held calls judged beside a refused log print %q, want %q first", got, unknown)
	}
}
