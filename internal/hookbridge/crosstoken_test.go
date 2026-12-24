package hookbridge_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/adapters/enforce"
	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/classify"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/enforceclient"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/hookbridge"
)

const runBToken = "run-b.b1"

// twoRuns is run-a and run-b in memory, both open for one identity, each
// under its own token.
type twoRuns struct{ runs }

func (r *twoRuns) Resolve(ctx context.Context, token string, w gateway.RunIdentity, now time.Time) (gateway.OpenedRun, error) {
	if token == runBToken && w == who() {
		return gateway.OpenedRun{ID: "run-b", Root: "run-b", Who: who(), Expires: planeStart().Add(24 * time.Hour)}, nil
	}
	return r.runs.Resolve(ctx, token, w, now)
}

// newTwoRunPlane is a plane as newPlane serves one, allowing refunds, that
// knows both of twoRuns.
func newTwoRunPlane(t *testing.T) *plane {
	t.Helper()
	pl := &plane{sink: &evidence.MemorySink{}, store: &gateway.MemoryApprovals{}, clock: &clock{now: planeStart()}, socket: socketPath(t)}
	var ids atomic.Int64
	newID := func() string { return "id-" + strconv.FormatInt(ids.Add(1), 10) }
	r := &twoRuns{runs{state: gateway.RunState{Trusted: true, MaxRead: controlv1.Sensitivity_SENSITIVITY_PUBLIC}}}
	a, err := enforce.New(enforce.Config{
		Socket: pl.socket, ExecutionLifetime: executionLifetime,
		ProjectID: "proj-1", TenantID: "tenant-1", Environment: "prod",
		Identity: enforce.Identity{
			Principal: &controlv1.Principal{Id: "user-1", TenantId: "tenant-1", Type: "user"},
			Agent:     &controlv1.Agent{Id: "agent-1"},
		},
		Runs:  r,
		Tools: []enforce.Tool{{Name: "refund", Provider: "payments", Classification: classify.Classification{Effect: controlv1.EffectClass_EFFECT_CLASS_TRANSACT, ResourceType: "account", ResourceFrom: "/account"}}},
		Clock: pl.clock.read, NewID: newID,
	})
	if err != nil {
		t.Fatalf("enforce.New: %v", err)
	}
	p, err := gateway.New(gateway.Config{
		ListenerPrincipal: gateway.SourceUnauthenticated,

		Mode: controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE, Adapter: a, KernelOptions: core.Options{MaxStale: time.Hour},
		Policy: fixedPolicy{snapshot(t, allowRefunds)}, Pause: gateway.PauseDisabled(), Stops: gateway.StopsDisabled(),
		Sink: pl.sink, Approvals: pl.store, Authority: pl.store, AuthorityKind: gateway.AuthorityDirectory, Ledger: &gateway.MemoryLedger{}, Runs: r,
		Clock: pl.clock.read, NewID: newID,
		ApprovalTTL: 10 * time.Minute, RetryAfter: 5 * time.Second, MaxHeld: 16, MaxOpen: 16, MaxRuns: 16,
	})
	if err != nil {
		t.Fatalf("gateway.New: %v", err)
	}
	if err := a.Start(p); err != nil {
		t.Fatalf("Start: %v", err)
	}
	ln, err := a.Listen()
	if err != nil {
		t.Fatalf("Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- a.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	pl.a = a
	return pl
}

// twoRunEnvs are the bridges of run A and run B over one plane and one store
// directory, each with its own client, store handle and token.
func twoRunEnvs(t *testing.T) (a, b *env) {
	t.Helper()
	pl, dir := newTwoRunPlane(t), storeDir(t)
	of := func(token string) *env {
		c, err := enforceclient.New(enforceclient.Config{Socket: pl.socket, Token: token, Timeout: 5 * time.Second, Now: pl.clock.read})
		if err != nil {
			t.Fatal(err)
		}
		return &env{t: t, b: reference(), p: neutral(t), pl: pl, c: &recording{inner: c}, s: openStore(t, dir), dir: dir, token: token}
	}
	return of(runToken), of(runBToken)
}

// storeBytes is every file of the store in dir, by name, with its mode and
// bytes.
func storeBytes(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, n := range names(t, dir) {
		path := filepath.Join(dir, n)
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own directory
		if err != nil {
			t.Fatal(err)
		}
		out[n] = info.Mode().String() + " " + string(raw)
	}
	return out
}

// mustPost posts raw through e, failing on an event it cannot read.
func mustPost(t *testing.T, e *env, raw string) hookbridge.PostOutcome {
	t.Helper()
	out, err := e.post(raw)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	return out
}

// requireRecorded fails unless out is one complete the receiver recorded,
// and the last closing record is run's completion.
func requireRecorded(t *testing.T, pl *plane, out hookbridge.PostOutcome, run string) {
	t.Helper()
	if out.Result != hookbridge.PostRecorded || out.Ending != enforcev1.Ending_ENDING_RECORDED || out.Err != nil {
		t.Fatalf("outcome %+v, want recorded", out)
	}
	cs := pl.closings()
	if len(cs) == 0 {
		t.Fatal("no closing record")
	}
	if last := cs[len(cs)-1]; last.GetKind() != kindDone || last.GetRunId() != run {
		t.Errorf("the last closing is %s of %s, want %s's completion", last.GetKind(), last.GetRunId(), run)
	}
}

// TestACompletionWithAnotherRunsTokenTakesNothing: run A's admitted call,
// completed with run B's token under the same session and call ids, is
// unmatched whatever the completion says: nothing is sent, the handle stays
// open and A's entry keeps its name and bytes. The control is the first of
// those completions with A's token, which is recorded.
func TestACompletionWithAnotherRunsTokenTakesNothing(t *testing.T) {
	a, b := twoRunEnvs(t)
	if miss := admitted(a); miss != nil {
		t.Fatal(miss)
	}
	before := storeBytes(t, a.dir)
	if len(before) != 1 {
		t.Fatalf("the admit left %d entries, want 1", len(before))
	}
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	for name, raw := range map[string]string{
		"a success":     completion,
		"a failure":     postEvent("AfterToolFailed", "c-1", refundInput, `,"interrupted":false`),
		"another input": postEvent("AfterTool", "c-1", `{"account":"acct-1","amount":5000}`, ""),
		"no input":      postEvent("AfterTool", "c-1", "", ""),
	} {
		if out := mustPost(t, b, raw); out != (hookbridge.PostOutcome{Result: hookbridge.PostUnmatched}) {
			t.Errorf("%s with B's token: %+v, want unmatched and nothing else", name, out)
		}
		if after := storeBytes(t, a.dir); !maps.Equal(after, before) {
			t.Fatalf("%s with B's token changed the store: %v, was %v", name, after, before)
		}
	}
	admits, completes, aborts := b.c.sent()
	if admits+completes+len(aborts) != 0 {
		t.Errorf("B sent %d admits, %d completes and aborts %v, want nothing", admits, completes, aborts)
	}
	if s := a.pl.a.Stats(); s.Open != 1 || s.Completed != 0 || len(a.pl.closings()) != 0 {
		t.Errorf("the plane holds %d open and %d completed, %d closing records; want A's call open", s.Open, s.Completed, len(a.pl.closings()))
	}

	requireRecorded(t, a.pl, mustPost(t, a, completion), "run-a")
	if len(a.pl.closings()) != 1 || a.entries() != 0 {
		t.Errorf("%d closing records and %d entries after A's own completion", len(a.pl.closings()), a.entries())
	}
}

// TestTwoRunsOfOneSessionAndCallEachCloseTheirOwn: with the same session and
// call ids admitted in both runs, B's completion closes B's execution and
// leaves A's entry as it was, and A's then closes A's.
func TestTwoRunsOfOneSessionAndCallEachCloseTheirOwn(t *testing.T) {
	a, b := twoRunEnvs(t)
	if miss := admitted(a); miss != nil {
		t.Fatal(miss)
	}
	onlyA := storeBytes(t, a.dir)
	if miss := admitted(b); miss != nil {
		t.Fatal(miss)
	}
	if n := a.entries(); n != 2 {
		t.Fatalf("%d entries for two admits, want 2", n)
	}
	completion := postEvent("AfterTool", "c-1", refundInput, "")
	requireRecorded(t, b.pl, mustPost(t, b, completion), "run-b")
	if left := storeBytes(t, a.dir); !maps.Equal(left, onlyA) {
		t.Fatalf("B's completion left %v, want A's entry as it was: %v", left, onlyA)
	}
	requireRecorded(t, a.pl, mustPost(t, a, completion), "run-a")
	if len(a.pl.closings()) != 2 || a.entries() != 0 {
		t.Errorf("%d closing records and %d entries, want 2 and 0", len(a.pl.closings()), a.entries())
	}
}
