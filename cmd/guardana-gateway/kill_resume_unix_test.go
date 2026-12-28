//go:build unix

package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/gatewayconfig"
)

// planeCutAt names, in the environment of a plane this file starts, the point
// of a resume at which that process kills itself.
const planeCutAt = "INLINE_PLANE_CUT_AT"

// The points of a resume a plane is killed at, in the order it reaches them.
const (
	cutBeforeSpend   = "before the spend"
	cutSpent         = "after the spend"
	cutMarked        = "after the resuming mark"
	cutDecided       = "after APPROVAL_DECIDED"
	cutStarted       = "after ACTION_STARTED"
	cutMidCall       = "with the upstream mid-call"
	cutBeforeClosing = "before the closing record"
	cutBeforeForget  = "before the entry is forgotten"
)

// cutPoint is the point a plane is killed at.
type cutPoint string

// reach kills this process with SIGKILL when at is the point: nothing is
// flushed, no deferred call runs and no lock is released by the process. The
// line written first is how the parent knows which point it died at.
func (c cutPoint) reach(at string) {
	if string(c) != at {
		return
	}
	_, _ = fmt.Fprintln(os.Stdout, "killed "+at)
	_ = syscall.Kill(os.Getpid(), syscall.SIGKILL)
	select {}
}

type cutLedger struct {
	*spentLedger
	cut cutPoint
}

func (l cutLedger) Spend(ctx context.Context, b approval.Binding, req, appr, proof string, expires, now time.Time) (gateway.Resolution, error) {
	l.cut.reach(cutBeforeSpend)
	res, err := l.spentLedger.Spend(ctx, b, req, appr, proof, expires, now)
	if err == nil {
		l.cut.reach(cutSpent)
	}
	return res, err
}

type cutJournal struct {
	gateway.HoldJournal
	cut cutPoint
}

func (j cutJournal) Mark(ctx context.Context, requestID string, state gateway.HoldState) error {
	err := j.HoldJournal.Mark(ctx, requestID, state)
	if err == nil && state == gateway.HoldResuming {
		j.cut.reach(cutMarked)
	}
	return err
}

func (j cutJournal) Forget(ctx context.Context, requestID string) error {
	j.cut.reach(cutBeforeForget)
	return j.HoldJournal.Forget(ctx, requestID)
}

type cutSink struct {
	evidence.Sink
	cut cutPoint
}

func (s cutSink) Append(ctx context.Context, line evidence.Line) error {
	kind := line.Event().GetKind()
	if kind == controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED {
		s.cut.reach(cutBeforeClosing)
	}
	if err := s.Sink.Append(ctx, line); err != nil {
		return err
	}
	switch kind {
	case controlv1.EventKind_EVENT_KIND_APPROVAL_DECIDED:
		s.cut.reach(cutDecided)
	case controlv1.EventKind_EVENT_KIND_ACTION_STARTED:
		s.cut.reach(cutStarted)
	default:
	}
	return nil
}

// serveToACut is this process as a gateway that kills itself at cut: the plane
// `run` builds, starts and serves, by the calls `run` makes, over the real
// directories. Only its pipeline is made again, from the configuration the
// build made it from, with the ledger, the journal and the sink each watched
// for the point.
func serveToACut(t *testing.T, cut cutPoint) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := gatewayconfig.LoadPlane(os.Getenv(helperConfig), os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	p, err := build(cfg, newLogger(cfg.LogLevel, os.Stderr), time.Now(), roleServe, "")
	if err != nil {
		t.Fatal(err)
	}
	mode, err := cfg.Mode()
	if err != nil {
		t.Fatal(err)
	}
	pc := p.pipelineConfig(p.adapter, mode, p.pdp)
	ledger, ok := pc.Ledger.(*spentLedger)
	if !ok {
		t.Fatalf("the plane's ledger is %T, not the one beside its journal", pc.Ledger)
	}
	pc.Ledger, pc.Journal, pc.Sink = cutLedger{ledger, cut}, cutJournal{pc.Journal, cut}, cutSink{pc.Sink, cut}
	if p.pipeline, err = gateway.New(pc); err != nil {
		t.Fatal(err)
	}
	if p, err = startBuilt(ctx, p, nil); err != nil {
		t.Fatal(err)
	}
	if status := p.serveStarted(ctx, os.Stdout, os.Stderr); status != exitOK {
		t.Fatalf("the plane answered %d", status)
	}
}

// planeCut is one point a plane is killed at and what must hold after: how
// often the upstream ran, what the restarted plane says of the lost hold, and
// whether the identical retry finds the approval used rather than being held
// under a new one.
type planeCut struct {
	at   string
	ran  int
	lost string
	used bool
}

const (
	lostHeld        = "lost holds: 1 closed, 0 left open, 0 interrupted, 0 unreadable; the pass read every entry"
	lostInterrupted = "lost holds: 0 closed, 0 left open, 1 interrupted, 0 unreadable; the pass read every entry"
)

func planeCuts() []planeCut {
	return []planeCut{
		{cutBeforeSpend, 0, lostHeld, false},
		{cutSpent, 0, lostHeld, true},
		{cutMarked, 0, lostInterrupted, true},
		{cutDecided, 0, lostInterrupted, true},
		{cutStarted, 0, lostInterrupted, true},
		{cutMidCall, 1, lostInterrupted, true},
		{cutBeforeClosing, 1, lostInterrupted, true},
		{cutBeforeForget, 1, lostInterrupted, true},
	}
}

// TestAPlaneKilledInsideAResumeRunsItsCallAtMostOnce kills a plane process
// with SIGKILL at each point of resuming an approved call, starts another over
// the same directories and sends the identical call to it. The upstream, which
// lives in this process, counts its own runs: what ran before the kill is all
// that ever runs, whether the plane came back, reconciled or was asked again.
// An approval not spent yet is given up with its hold, and the retry is held
// under another; a spent one stays spent.
func TestAPlaneKilledInsideAResumeRunsItsCallAtMostOnce(t *testing.T) {
	if cut := os.Getenv(planeCutAt); cut != "" {
		serveToACut(t, cutPoint(cut))
		return
	}
	for _, c := range planeCuts() {
		t.Run(c.at, c.run)
	}
}

func (c planeCut) run(t *testing.T) {
	tr := newTree(t)
	records, _ := tr.fileProvider(t)
	up := tr.approveConfiguration(t, newAcceptingCollector(t).url)
	// The kill, and never this bound, ends the call the upstream holds open.
	setEnv(t, "upstream.call_timeout", cutBound.String())

	first := tr.startCutPlane(t, c.at)
	agent := first.agent(t)
	held := pendingApproval(t, first.transfer(t, agent))
	answerFrom(t, records, held, true)
	c.killInside(t, first, agent, up)
	if ran := up.count(); ran != c.ran {
		t.Fatalf("killed %s, the upstream ran %d times, want %d", c.at, ran, c.ran)
	}

	second := tr.startAfterCut(t)
	if line := second.line(t, "lost holds:"); line != c.lost {
		t.Errorf("the restarted plane reports %q, want %q", line, c.lost)
	}
	c.expectRetry(t, second.transfer(t, second.agent(t)), held)
	second.stop(t)
	if ran := up.count(); ran != c.ran {
		t.Errorf("after the restart and an identical call the upstream ran %d times, want the %d from before the kill", ran, c.ran)
	}
}

// killInside sends the approved retry and returns once first is dead of
// SIGKILL at the point c names and the agent was told nothing.
func (c planeCut) killInside(t *testing.T, first *cutPlane, agent *sdk.ClientSession, up *counted) {
	t.Helper()
	running, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	if c.at == cutMidCall {
		up.mu.Lock()
		up.ranHook = func() {
			select {
			case running <- struct{}{}:
			default:
			}
			<-release
		}
		up.mu.Unlock()
	}
	bound := waitBound(t, "the plane to die "+c.at)
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	answered := make(chan error, 1)
	go func() {
		_, err := agent.CallTool(ctx, transferParams())
		answered <- err
	}()
	if c.at == cutMidCall {
		await(t, running, "the upstream to be inside the approved call", first.log)
		if err := first.cmd.Process.Kill(); err != nil {
			t.Fatalf("killing the plane: %v", err)
		}
	}
	// A plane that never reaches the point answers instead of dying. Each
	// channel holds one value, so what is taken here is put back.
	select {
	case err := <-first.ended:
		first.ended <- err
	case err := <-answered:
		if ctx.Err() != nil {
			t.Fatal(ranOut(bound, "the plane to die "+c.at, first.log))
		}
		if err == nil {
			t.Fatalf("the plane answered the agent and was never killed %s:\n%s", c.at, first.log)
		}
		answered <- err
	}
	first.diedKilled(t, c.at)
	cancel()
	if err := await(t, answered, "the agent's call to end after its plane died", first.log); err == nil {
		t.Errorf("killed %s, the plane still answered the agent", c.at)
	}
}

// expectRetry holds the restarted plane's answer to the identical call: the
// spent approval reads used, and one never spent is not the approval the call
// is held under now.
func (c planeCut) expectRetry(t *testing.T, retry *sdk.CallToolResult, held string) {
	t.Helper()
	if !c.used {
		if id := pendingApproval(t, retry); id == held {
			t.Errorf("the retry is held under the approval of the lost hold, %s", id)
		}
		return
	}
	body := planeFields(retry.Meta)
	codes, _ := body["reason_codes"].([]any)
	if !retry.IsError || body["answer"] != "blocked" || !slices.Equal(codes, []any{"APPROVAL_ALREADY_USED"}) {
		t.Errorf("the retry answered %v, want a block with APPROVAL_ALREADY_USED alone", body)
	}
}

// TestASpendThatMayStandRunsNothing: the ledger's directory cannot be forced
// to disk after the mark is linked, so whether the approval is spent is not
// known. The approved retry is blocked with nothing run, and so is every retry
// on that plane; on the one that comes back the approval reads used.
func TestASpendThatMayStandRunsNothing(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser opens a directory whatever its mode")
	}
	tr, first := holdingPlane(t, fileProviderOf(t), 15*time.Minute)
	held := admitTransfer(t, first, "req-may-1")
	if held.Action != core.AwaitApproval {
		t.Fatalf("the first call is %v, want a hold: %v", held.Action, held.Decision.GetReasonCodes())
	}
	answerFrom(t, filepath.Join(tr.dir, recordsDir), held.Pending.ApprovalID, true)

	ledger := filepath.Join(tr.dir, holdsDir, "ledger")
	chmod := func(mode os.FileMode) {
		t.Helper()
		if err := os.Chmod(ledger, mode); err != nil {
			t.Fatal(err)
		}
	}
	// Write and search without read: the mark is linked, and only the open
	// that syncs the directory fails.
	chmod(0o300)
	unsure := admitTransfer(t, first, "req-may-2")
	chmod(0o700)
	expectBlockedAs(t, "the retry whose spend may stand", unsure, "EVIDENCE_UNAVAILABLE")
	expectBlockedAs(t, "the retry after it", admitTransfer(t, first, "req-may-3"), "EVIDENCE_UNAVAILABLE")
	if s := first.pipeline.Stats(); s.Executed != 0 {
		t.Errorf("%d call(s) executed on a spend that may stand", s.Executed)
	}
	if err := first.close(); err != nil {
		t.Fatalf("stopping the first plane: %v", err)
	}

	again := tr.plane(t)
	if r := again.pipeline.Reconcile(context.Background()); r.Closed != 1 || !r.Complete {
		t.Errorf("the plane that came back reconciled %+v, want the one hold closed", r)
	}
	expectBlockedAs(t, "the retry after a restart", admitTransfer(t, again, "req-may-4"), "APPROVAL_ALREADY_USED")
	if s := again.pipeline.Stats(); s.Executed != 0 {
		t.Errorf("%d call(s) executed after the restart", s.Executed)
	}
}

func expectBlockedAs(t *testing.T, what string, d gateway.Disposition, code string) {
	t.Helper()
	if codes := d.Decision.GetReasonCodes(); d.Action != core.Block || !slices.Equal(codes, []string{code}) {
		t.Errorf("%s is %v with %v, want a block with %s alone", what, d.Action, codes, code)
	}
}

// diedKilled waits for the process to end and holds that SIGKILL ended it, at
// the point at names.
func (c *cutPlane) diedKilled(t *testing.T, at string) {
	t.Helper()
	err := await(t, c.ended, "the plane to die "+at, c.log)
	c.dead = true
	status, ok := c.cmd.ProcessState.Sys().(syscall.WaitStatus)
	if !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatalf("the plane ended with %v, want SIGKILL %s:\n%s", err, at, c.log)
	}
	if at != cutMidCall && !slices.Contains(strings.Split(c.log.String(), "\n"), "killed "+at) {
		t.Fatalf("the plane was killed, and not %s:\n%s", at, c.log)
	}
}

// stop asks the plane to stop as a service manager would and holds that it
// ends cleanly.
func (c *cutPlane) stop(t *testing.T) {
	t.Helper()
	if err := c.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("stopping the plane: %v", err)
	}
	err := await(t, c.ended, "the restarted plane to stop", c.log)
	c.dead = true
	if err != nil {
		t.Fatalf("the plane did not stop cleanly: %v\n%s", err, c.log)
	}
}
