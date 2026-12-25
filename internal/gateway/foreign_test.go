package gateway_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
)

// heldBy holds one refund of tenant and project as req-1 on a plane of theirs
// over j, which then stops, and returns that plane.
func heldBy(t *testing.T, j gateway.HoldJournal, tenant, project string) *harness {
	t.Helper()
	h := build(t, modeEnforce, snapshot(t, approveRefunds), func(cfg *gateway.Config) {
		cfg.Journal, cfg.TenantID, cfg.ProjectID = j, tenant, project
	})
	env := refundEnvelope(t, refundArgs())
	env.TenantId, env.ProjectId = tenant, project
	env.Principal.TenantId, env.Resource.TenantId = tenant, tenant
	if d := h.admit(env, refundArgs()); d.Action != core.AwaitApproval {
		t.Fatalf("the hold of %s/%s: Action = %d, codes %v, want a hold", tenant, project, d.Action, d.Decision.GetReasonCodes())
	}
	return h
}

// restartedOver is the plane of tenant and project that starts over j and the
// store, ledger and evidence of first.
func restartedOver(t *testing.T, j gateway.HoldJournal, first *harness, tenant, project string) *harness {
	t.Helper()
	next := build(t, modeApprove, snapshot(t, approveRefunds), func(cfg *gateway.Config) {
		cfg.Journal, cfg.TenantID, cfg.ProjectID = j, tenant, project
		cfg.Approvals, cfg.Ledger, cfg.Sink = first.store, first.ledger, first.sink
		cfg.NewID = restartIDs()
	})
	next.clock.set(base().Add(time.Minute))
	return next
}

// expectEntryLeft asserts the journal holds requestID exactly as before did.
func expectEntryLeft(t *testing.T, j *journalDouble, before map[string]gateway.HoldEntry, requestID string) {
	t.Helper()
	was, held := before[requestID]
	if !held || was.State != gateway.HoldHeld {
		t.Fatalf("the journal held %s in %d before the pass, present %t; the test needs it held", requestID, was.State, held)
	}
	got, kept := j.Entries()[requestID]
	if !kept || got.State != gateway.HoldHeld || got.LastEventID != was.LastEventID || !proto.Equal(got.Approval, was.Approval) {
		t.Errorf("the entry of %s is %+v, kept %t; want it left as it was", requestID, got, kept)
	}
}

// TestTheReconciliationLeavesAnotherPlanesHoldAlone: a hold of another
// project, of another tenant, or of any where the plane names no project or no
// tenant, is left in the journal. The pass writes no event, asks the ledger
// for no mark, forgets no record and counts the entry as foreign alone. The
// plane's own hold is the control: the same pass closes it.
func TestTheReconciliationLeavesAnotherPlanesHoldAlone(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		tenant, project           string
		entryTenant, entryProject string
		foreign                   bool
	}{
		{"the plane's own", "tenant-1", "proj-1", "tenant-1", "proj-1", false},
		{"another project", "tenant-1", "proj-1", "tenant-1", "proj-2", true},
		{"another tenant", "tenant-1", "proj-1", "tenant-2", "proj-1", true},
		{"a project spelled in another case", "tenant-1", "proj-1", "tenant-1", "Proj-1", true},
		{"tenant and project swapped", "tenant-1", "proj-1", "proj-1", "tenant-1", true},
		{"a plane that names no project", "tenant-1", "", "tenant-1", "proj-1", true},
		{"a plane that names no tenant", "", "proj-1", "tenant-1", "proj-1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := &journalDouble{}
			first := heldBy(t, j, tc.entryTenant, tc.entryProject)
			next := restartedOver(t, j, first, tc.tenant, tc.project)
			if !tc.foreign {
				r := next.p.Reconcile(context.Background())
				if s := next.p.Stats(); (r != gateway.Reconciliation{Closed: 1, Complete: true}) || s.HoldsClosed != 1 || s.HoldsForeign != 0 {
					t.Errorf("Reconcile = %+v, Stats = %+v; want the plane's own hold closed", r, s)
				}
				expectClosedLostHold(t, first, kindApprovalExpired, verdictDeny, codeApprovalExpired)
				return
			}
			expectLeftForeign(t, j, first, next)
		})
	}
}

// expectLeftForeign reconciles on next and asserts the hold first left as
// req-1 is untouched in the journal, on its trail, in the ledger and in the
// store, and counted as foreign alone.
func expectLeftForeign(t *testing.T, j *journalDouble, first, next *harness) {
	t.Helper()
	before, events := j.Entries(), len(first.events())
	if r := next.p.Reconcile(context.Background()); (r != gateway.Reconciliation{Foreign: 1, Complete: true}) {
		t.Errorf("Reconcile = %+v; want the one entry counted foreign and nothing else", r)
	}
	expectEntryLeft(t, j, before, "req-1")
	if got := len(first.events()); got != events {
		t.Errorf("%d event(s) were written about another plane's hold", got-events)
	}
	if spends, settles := first.ledger.asked(); spends != 0 || settles != 0 {
		t.Errorf("the ledger was asked for %d spend(s) and %d give-up(s); want none", spends, settles)
	}
	if _, err := first.store.Find(ctx(), before["req-1"].Binding, base()); err != nil {
		t.Errorf("the record of the hold is gone: %v", err)
	}
	if s := next.p.Stats(); s.HoldsForeign != 1 || s.HoldsUnmeasured != 0 || s.HoldsClosed != 0 || len(s.Blocks) != 0 || s.ReconcileIncomplete {
		t.Errorf("Stats = %+v; want the entry in HoldsForeign alone", s)
	}
}

// TestAnEmptyNameOwnsNoEntryThatLacksItToo: two empty names are not one
// project or one tenant, so an entry that names none is foreign to a plane
// that names none.
func TestAnEmptyNameOwnsNoEntryThatLacksItToo(t *testing.T) {
	for _, tc := range []struct{ name, tenant, project string }{
		{"no project", "tenant-1", ""},
		{"no tenant", "", "proj-1"},
		{"neither", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := &journalDouble{}
			first := heldBy(t, j, "tenant-1", "proj-1")
			entry := j.Entries()["req-1"]
			entry.IDs.TenantID, entry.IDs.ProjectID = tc.tenant, tc.project
			if err := j.Forget(ctx(), "req-1"); err != nil {
				t.Fatal(err)
			}
			if err := j.Record(ctx(), entry); err != nil {
				t.Fatal(err)
			}
			next := restartedOver(t, j, first, tc.tenant, tc.project)
			before := j.Entries()
			if r := next.p.Reconcile(context.Background()); (r != gateway.Reconciliation{Foreign: 1, Complete: true}) {
				t.Errorf("Reconcile = %+v; want the entry left as foreign", r)
			}
			expectEntryLeft(t, j, before, "req-1")
		})
	}
}

// TestAForeignEntryTheJournalToldApartIsReported: what a journal opened for
// this plane left out itself is carried into the report and the counter beside
// what the pipeline refused, and a pass the foreign bound stopped is
// incomplete.
func TestAForeignEntryTheJournalToldApartIsReported(t *testing.T) {
	j := &journalDouble{foreign: 3, foreignBound: true}
	first := heldBy(t, j, "tenant-1", "proj-2")
	next := restartedOver(t, j, first, "tenant-1", "proj-1")
	r := next.p.Reconcile(context.Background())
	if (r != gateway.Reconciliation{Foreign: 4, ForeignBound: true}) {
		t.Errorf("Reconcile = %+v; want four foreign entries and an incomplete pass", r)
	}
	if s := next.p.Stats(); s.HoldsForeign != 4 || !s.ReconcileIncomplete || s.HoldsUnmeasured != 0 {
		t.Errorf("Stats = %+v; want four foreign holds and the pass incomplete", s)
	}
}

// TestACallUnderAForeignEntrysRequestIDLeavesTheEntry: the plane takes calls
// after a pass that left another project's hold. A call of its own under that
// request id cannot be journalled, so it is blocked rather than held, and the
// entry it met is neither flipped nor forgotten.
func TestACallUnderAForeignEntrysRequestIDLeavesTheEntry(t *testing.T) {
	j := &journalDouble{}
	first := heldBy(t, j, "tenant-1", "proj-2")
	next := restartedOver(t, j, first, "tenant-1", "proj-1")
	if r := next.p.Reconcile(context.Background()); r.Foreign != 1 {
		t.Fatalf("Reconcile = %+v; the test needs the entry left", r)
	}
	before := maps.Clone(j.Entries())
	env := refundEnvelope(t, refundArgs())
	env.RequestId = "req-1"
	expectBlock(t, next.admit(env, refundArgs()), verdictIndeterminate, codeEvidenceUnavailable, gateway.PDPType)
	expectEntryLeft(t, j, before, "req-1")
	if s := next.p.Stats(); s.Executed != 0 || s.Held != 0 || s.JournalRefusals != 1 {
		t.Errorf("Stats = %+v; want the call blocked by the journal's refusal and nothing held", s)
	}
	own := refundEnvelope(t, refundArgs())
	own.RequestId = "req-own"
	if d := next.admit(own, refundArgs()); d.Action != core.AwaitApproval {
		t.Errorf("a call under a free id: Action = %d, want a hold", d.Action)
	}
}
