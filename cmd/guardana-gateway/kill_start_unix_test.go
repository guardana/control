//go:build unix

package main

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/types/known/timestamppb"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/core/approval"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/gateway"
)

const (
	leftRequest  = "req-left-1"
	leftApproval = "apr-left-1"
	leftTTL      = 15 * time.Minute
)

// leaveHeld leaves in p's directories what a plane killed inside a resume of
// admitTransfer's call does: its record, minted at requested, and its journal
// entry, held still. It returns the binding of that call.
func leaveHeld(t *testing.T, p *plane, requested time.Time) approval.Binding {
	t.Helper()
	return leaveHeldAs(t, p, leftRequest, leftApproval, requested)
}

// leaveHeldAs is leaveHeld for a call under a request and an approval of the
// case's choosing.
func leaveHeldAs(t *testing.T, p *plane, req, appr string, requested time.Time) approval.Binding {
	t.Helper()
	envelope := transferEnvelope(t, req)
	bundle := approval.BundleDigest(p.holder.Current().Ref().GetDigest())
	digest, binding, err := approval.Bind(envelope, transferArgs, bundle)
	if err != nil {
		t.Fatalf("Bind: %v", err)
	}
	expires := requested.Add(leftTTL)
	minted := &controlv1.Approval{
		SchemaVersion: "1.0", ApprovalId: appr, RequestId: req,
		ActionDigest: string(digest), PolicyBundleDigest: string(bundle),
		State:       controlv1.ApprovalState_APPROVAL_STATE_PENDING,
		RequestedAt: timestamppb.New(requested), ExpiresAt: timestamppb.New(expires),
	}
	if err := p.store.Hold(context.Background(), gateway.Held{
		Approval: minted, Binding: binding, Envelope: envelope, Decision: &controlv1.Decision{RequestId: req},
	}, requested); err != nil {
		t.Fatalf("holding the record: %v", err)
	}
	if err := p.holds.Record(context.Background(), gateway.HoldEntry{
		SchemaVersion: "1.0", State: gateway.HoldHeld,
		IDs:         evidence.IDs{RequestID: req, ProjectID: envelope.GetProjectId(), TenantID: envelope.GetTenantId()},
		LastEventID: "evt-" + req, Binding: binding, Approval: minted, Expires: expires,
	}); err != nil {
		t.Fatalf("recording the entry: %v", err)
	}
	return binding
}

// spendAt marks approval appr of req spent at a time of the case's choosing,
// under an approval that lives one lifetime from then.
func spendAt(t *testing.T, p *plane, binding approval.Binding, req, appr string, at time.Time) {
	t.Helper()
	if _, err := planeLedger(p.holds).Spend(context.Background(), binding, req, appr, "approver-1", at.Add(leftTTL), at); err != nil {
		t.Fatalf("spending %s: %v", appr, err)
	}
}

// spentMarks counts the spent marks in the ledger beside tr's journal, and
// givenUpMarks the marks of approvals given up.
func spentMarks(t *testing.T, tr tree) int {
	t.Helper()
	return marksNamed(t, tr, "*.consumed")
}

func givenUpMarks(t *testing.T, tr tree) int {
	t.Helper()
	return marksNamed(t, tr, "*.not-resumed")
}

func marksNamed(t *testing.T, tr tree, pattern string) int {
	t.Helper()
	marks, err := filepath.Glob(filepath.Join(tr.dir, holdsDir, "ledger", pattern))
	if err != nil {
		t.Fatal(err)
	}
	return len(marks)
}

// startOver stops first, unless it is stopped already, and settles a plane that comes back over its
// directories, whose start closes the one hold it reads with code alone.
// unsettle, when there is one, runs between the build and the settle.
func startOver(t *testing.T, tr tree, first *plane, code string, unsettle func()) *plane {
	t.Helper()
	if first != nil {
		if err := first.close(); err != nil {
			t.Fatalf("stopping the first plane: %v", err)
		}
	}
	again := tr.plane(t)
	if unsettle != nil {
		unsettle()
	}
	var said bytes.Buffer
	again.settle(context.Background(), &said)
	if line, _, _ := strings.Cut(said.String(), "\n"); line != lostHeld {
		t.Errorf("the start says %q, want %q", line, lostHeld)
	}
	if got := again.pipeline.Stats().Blocks; !maps.Equal(got, map[string]uint64{code: 1}) {
		t.Errorf("the start closed with %v, want %s once", got, code)
	}
	return again
}

// expectNext holds the identical call sent to p after a start: refused as used
// where the approval lives still, and held under an approval of its own where
// not. Nothing has run either way.
func expectNext(t *testing.T, p *plane, used bool) {
	t.Helper()
	action, code := core.AwaitApproval, "APPROVAL_REQUIRED"
	if used {
		action, code = core.Block, "APPROVAL_ALREADY_USED"
	}
	next := admitTransfer(t, p, "req-next-1")
	if codes := next.Decision.GetReasonCodes(); next.Action != action || !slices.Equal(codes, []string{code}) {
		t.Errorf("the identical call is %v with %v, want %v with %s", next.Action, codes, action, code)
	}
	if next.Pending != nil && next.Pending.ApprovalID == leftApproval {
		t.Error("the identical call is held under the approval of the lost hold")
	}
	if ran := p.pipeline.Stats().Executed; ran != 0 {
		t.Errorf("%d call(s) ran", ran)
	}
}

// TestAStartClosesALostHoldFromItsSpentMark: an approval was spent and its
// plane killed with the entry held still. The start says the call was approved
// and not resumed whether it comes inside the approval's lifetime or after it,
// since a mark an entry names is kept however old. Once the hold is closed the
// next sweep forgets the mark older than the lifetime, and only that one.
func TestAStartClosesALostHoldFromItsSpentMark(t *testing.T) {
	for _, c := range []struct {
		name  string
		ago   time.Duration
		swept int
		used  bool
	}{
		{"inside the lifetime", 5 * time.Minute, 1, true},
		{"after the lifetime", 20 * time.Minute, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
			requested := time.Now().Add(-c.ago)
			binding := leaveHeld(t, first, requested)
			answerFromAt(t, filepath.Join(tr.dir, recordsDir), leftApproval, true, requested.Add(time.Second))
			spendAt(t, first, binding, leftRequest, leftApproval, requested.Add(2*time.Second))

			again := startOver(t, tr, first, "APPROVAL_NOT_RESUMED", nil)
			if got := spentMarks(t, tr); got != 1 {
				t.Errorf("after the start the ledger holds %d spent mark(s), want the one it closed by", got)
			}
			again.sweepStores(context.Background(), time.Now())
			if got := spentMarks(t, tr); got != c.swept {
				t.Errorf("after the next sweep the ledger holds %d spent mark(s), want %d", got, c.swept)
			}
			expectNext(t, again, c.used)
		})
	}
}

// startLeaving is a start over tr that leaves a spent hold open: its first
// line is says, it closes with blocks, and the plane is stopped.
func startLeaving(t *testing.T, tr tree, says string, blocks map[string]uint64, unsettle func()) {
	t.Helper()
	p := tr.plane(t)
	unsettle()
	var said bytes.Buffer
	p.settle(context.Background(), &said)
	if line, _, _ := strings.Cut(said.String(), "\n"); line != says {
		t.Errorf("the start that leaves the hold says %q, want %q", line, says)
	}
	if got := p.pipeline.Stats().Blocks; !maps.Equal(got, blocks) {
		t.Errorf("the start that leaves the hold closed with %v, want %v", got, blocks)
	}
	if err := p.close(); err != nil {
		t.Fatalf("stopping it: %v", err)
	}
}

// TestASpentMarkOutlivesAStartThatLeavesItsHold: a plane was killed between an
// approval's spend and its resume, and the start after it leaves the hold's
// entry held: the journal takes no flip, the bound on the pass is reached, or
// the plane is another project's. The start after that one still closes the
// hold from its spent mark, however old the mark is. The identical call is
// refused as used while the approval lives; past that its record is forgotten
// and the call is held under an approval of its own.
func TestASpentMarkOutlivesAStartThatLeavesItsHold(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser writes a directory whatever its mode")
	}
	const read = "0 interrupted, 0 unreadable; the pass read every entry"
	leaves := map[string]func(t *testing.T, tr tree){
		"the flip fails": func(t *testing.T, tr tree) {
			journal := filepath.Join(tr.dir, holdsDir)
			startLeaving(t, tr, "lost holds: 0 closed, 1 left open, "+read, nil, func() { chmodTo(t, journal, 0o500) })
			chmodTo(t, journal, 0o700)
		},
		"the bound on the pass": func(t *testing.T, tr tree) {
			startLeaving(t, tr, "lost holds: 1 closed, 0 left open, 0 interrupted, 0 unreadable; "+
				"the pass did not read every entry, so these are a floor and not a total",
				map[string]uint64{"APPROVAL_NOT_RESUMED": 1}, func() {})
		},
		"another project's plane": func(t *testing.T, tr tree) {
			setEnv(t, "project_id", "billing")
			startLeaving(t, tr, "lost holds: 0 closed, 0 left open, "+read, nil, func() {})
			setEnv(t, "project_id", "orders")
		},
	}
	for name, leave := range leaves {
		for when, ago := range map[string]time.Duration{"inside the lifetime": 5 * time.Minute, "after the lifetime": 20 * time.Minute} {
			t.Run(name+", "+when, func(t *testing.T) {
				tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
				requested := time.Now().Add(-ago)
				spendAt(t, first, leaveHeld(t, first, requested), leftRequest, leftApproval, requested.Add(time.Second))
				if name == "the bound on the pass" {
					// Both holds are spent, so the case holds whichever the pass reads.
					binding := leaveHeldAs(t, first, "req-left-2", "apr-left-2", requested)
					spendAt(t, first, binding, "req-left-2", "apr-left-2", requested.Add(time.Second))
					setEnv(t, "approvals.reconcile_max", "1")
				}
				if err := first.close(); err != nil {
					t.Fatal(err)
				}
				leave(t, tr)
				last := startOver(t, tr, nil, "APPROVAL_NOT_RESUMED", nil)
				expectNext(t, last, ago < leftTTL)
			})
		}
	}
}

func chmodTo(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// TestAStartOverUnreadableRecordsClosesByTheMark: the records directory cannot
// be read as the hold is closed. Its spent mark decides the close all the same,
// and stands after it.
func TestAStartOverUnreadableRecordsClosesByTheMark(t *testing.T) {
	tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
	requested := time.Now().Add(-20 * time.Minute)
	spendAt(t, first, leaveHeld(t, first, requested), leftRequest, leftApproval, requested.Add(time.Second))

	records := filepath.Join(tr.dir, recordsDir)
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	startOver(t, tr, first, "APPROVAL_NOT_RESUMED", func() { move(records, records+".moved") })
	move(records+".moved", records)
	if got := spentMarks(t, tr); got != 1 {
		t.Errorf("after a start that could not read the records the ledger holds %d spent mark(s), want the one", got)
	}
}

// TestAStartOverAFullLedger: the ledger holds approvals.max_records marks of
// other approvals. Old ones are forgotten before the lost hold is closed, so its
// give-up mark lands and its record is no longer offered, whether its approval
// lives still or not. Marks of the current lifetime stay, and leave no room:
// the hold is closed without its mark, which is counted. The identical call is
// held under an approval of its own either way.
func TestAStartOverAFullLedger(t *testing.T) {
	for _, c := range []struct {
		name            string
		marks, hold     time.Duration
		code            string
		unheld          uint64
		spent, givenUps int
	}{
		{"old marks, an approved hold that lives", 20 * time.Minute, 5 * time.Minute, "APPROVAL_NOT_RESUMED", 0, 0, 1},
		{"old marks, an expired hold", 20 * time.Minute, 20 * time.Minute, "APPROVAL_EXPIRED", 0, 0, 1},
		{"fresh marks, an expired hold", 5 * time.Minute, 20 * time.Minute, "APPROVAL_EXPIRED", 1, 2, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
			records := filepath.Join(tr.dir, recordsDir)
			requested := time.Now().Add(-c.hold)
			leaveHeld(t, first, requested)
			if c.hold < leftTTL {
				answerFromAt(t, records, leftApproval, true, requested.Add(time.Second))
			}
			for _, id := range []string{"other-1", "other-2"} {
				spendAt(t, first, approval.Binding("sha256:"+id), "req-"+id, "apr-"+id, time.Now().Add(-c.marks))
			}
			setEnv(t, "approvals.max_records", "2")
			setEnv(t, "approvals.max_held", "2")

			again := startOver(t, tr, first, c.code, nil)
			if got := again.pipeline.Stats().UnheldRecords; got != c.unheld {
				t.Errorf("%d record(s) counted without their mark, want %d", got, c.unheld)
			}
			if spent, givenUps := spentMarks(t, tr), givenUpMarks(t, tr); spent != c.spent || givenUps != c.givenUps {
				t.Errorf("after the start the ledger holds %d spent and %d given up, want %d and %d", spent, givenUps, c.spent, c.givenUps)
			}
			if got := recordsUnder(t, records); len(got) != 0 {
				t.Errorf("after the start an approver is offered %v, want nothing", got)
			}
			expectNext(t, again, false)
		})
	}
}

// TestAStartReadsAnExpiredRecordBeforeItForgetsIt: a lost hold's approval
// expired, and its record names an approver the claim rule refuses. The start
// closes the hold as one it cannot speak for, which only the record shows, and
// the record is gone after it. The same record under a plain claim is an expiry.
func TestAStartReadsAnExpiredRecordBeforeItForgetsIt(t *testing.T) {
	for approver, code := range map[string]string{
		"night-officer":    "APPROVAL_EXPIRED",
		"authn:okta:alice": "APPROVAL_STATE_UNKNOWN",
	} {
		t.Run(approver, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
			records := filepath.Join(tr.dir, recordsDir)
			requested := time.Now().Add(-20 * time.Minute)
			leaveHeld(t, first, requested)
			answerFromAt(t, records, leftApproval, true, requested.Add(time.Second))
			rewriteApprover(t, filepath.Join(records, leftApproval+".1-answered.rec"), "approver-1", approver)

			startOver(t, tr, first, code, nil)
			if got := namesUnder(t, records); slices.ContainsFunc(got, func(name string) bool { return strings.HasPrefix(name, leftApproval) }) {
				t.Errorf("after the start the records directory holds %v, want nothing of the lost hold", got)
			}
		})
	}
}

// TestAStartThatCannotForgetMarksServesAndSaysSo: the ledger takes no removal,
// or an entry of the journal cannot be read. The start forgets no mark, counts
// and logs one failed pass, and goes on to close the hold it can read.
func TestAStartThatCannotForgetMarksServesAndSaysSo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the superuser writes a directory whatever its mode")
	}
	for name, spoil := range map[string]func(t *testing.T, journal string){
		"the ledger takes no removal": func(t *testing.T, journal string) {
			ledger := filepath.Join(journal, "ledger")
			chmodTo(t, ledger, 0o500)
			t.Cleanup(func() { chmodTo(t, ledger, 0o700) })
		},
		"an entry cannot be read": func(t *testing.T, journal string) {
			// The name is what the journal files the request "torn" under.
			if err := os.WriteFile(filepath.Join(journal, "ORXXE3Q.hold"), []byte("half an entry"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
			leaveHeld(t, first, time.Now().Add(-5*time.Minute))
			spendAt(t, first, approval.Binding("sha256:another-call"), "req-old", "apr-old", time.Now().Add(-20*time.Minute))
			if err := first.close(); err != nil {
				t.Fatal(err)
			}
			p := tr.plane(t)
			var log bytes.Buffer
			p.logger = slog.New(slog.NewTextHandler(&log, nil))
			spoil(t, filepath.Join(tr.dir, holdsDir))
			p.settle(context.Background(), io.Discard)
			if got := p.sweeps.counters(); got["marks_failed"] != uint64(1) || got["marks_forgotten"] != uint64(0) {
				t.Errorf("the start counted %v, want one failed pass over the marks and none forgotten", got)
			}
			if n := strings.Count(log.String(), "the sweep of ledger marks stopped early"); n != 1 {
				t.Errorf("the start logged the failed pass %d time(s), want once:\n%s", n, log.String())
			}
			if got := spentMarks(t, tr); got != 1 {
				t.Errorf("the ledger holds %d spent mark(s), want the old one kept", got)
			}
			if got := p.pipeline.Stats().HoldsClosed; got != 1 {
				t.Errorf("the start closed %d hold(s), want the one it can read", got)
			}
		})
	}
}

// TestAPlaneDoesNotStartOverMarksWithNoLedgerMarker: ledger.meta is gone and a
// spent mark stands beside its place. No plane is built over it, so nothing is
// decided by a ledger that may have lost more than its marker.
func TestAPlaneDoesNotStartOverMarksWithNoLedgerMarker(t *testing.T) {
	tr, first := holdingPlane(t, fileProviderOf(t), leftTTL)
	spendAt(t, first, approval.Binding("sha256:another-call"), "req-old", "apr-old", time.Now())
	if err := first.close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(tr.dir, holdsDir, "ledger", "ledger.meta")); err != nil {
		t.Fatal(err)
	}
	p, err := build(tr.load(t), slog.New(slog.DiscardHandler), time.Now(), roleServe, "")
	if err == nil {
		_ = p.close()
	}
	if err == nil || !strings.Contains(err.Error(), "the ledger holds no ledger.meta") {
		t.Errorf("a plane over a ledger with no marker: %v, want a refusal naming ledger.meta", err)
	}
}
