package signedruns_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// operatorsOfA is a roster at serial in which each of names operates A.
func operatorsOfA(t *testing.T, serial int64, names ...string) []byte {
	t.Helper()
	var keys []any
	for _, name := range names {
		keys = append(keys, rosterEntry(name, "A", "operate"))
	}
	body, err := canon.Canonicalize(map[string]any{
		"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": serial,
		"issuedAt": "2026-10-30T00:00:00Z", "expiresAt": "2026-10-31T00:00:00Z", "keys": keys,
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// daveLeft is a run below a root that dave closed, the open record his close
// replaced, a child of the run never admitted and another open run, on a plane
// whose roster names dave until leave is called.
type daveLeft struct {
	w           *world
	a           authority
	p           *runs.Plane
	run         runs.Record
	token       string
	open        []byte
	child       string
	other       string
	leave       func(t *testing.T)
	meetClosed  func(t *testing.T, cause error)
	fillDoubts  func(t *testing.T, n int)
	beginOutage func(t *testing.T) (end func())
}

func newDaveLeft(t *testing.T) daveLeft {
	t.Helper()
	w, a := newWorld(t), newAuthority(t)
	writeRoster(t, a.roster, operatorsOfA(t, 2, "alice", "dave"))
	d := daveLeft{w: w, a: a, p: a.plane(t, w.dir)}
	root, _ := w.open(t, "alice", "A")
	d.run, d.token = w.childOf(t, root.ID)
	d.open = readFile(t, recordFile(w, d.run.ID))
	_, d.child = w.childOf(t, d.run.ID)
	w.closeAs(t, "dave", d.run.ID)
	_, d.other = w.open(t, "alice", "A")
	d.leave = func(t *testing.T) { t.Helper(); writeRoster(t, a.roster, operatorsOfA(t, 3, "alice")) }
	d.meetClosed = func(t *testing.T, cause error) {
		t.Helper()
		wantRefused(t, "the run dave closed", d.p, d.token, runs.CauseUnreadable, cause)
	}
	d.fillDoubts = func(t *testing.T, n int) {
		t.Helper()
		for range n {
			rec, token := w.open(t, "alice", "A")
			w.closeAs(t, "mallory", rec.ID)
			wantRefused(t, "a close mallory signs, with no authority", d.p, token, runs.CauseUnreadable, runs.ErrAuthority)
		}
	}
	d.beginOutage = func(t *testing.T) func() { t.Helper(); return outages["a floor that cannot be read"](t, a) }
	return d
}

// inDoubt has the plane meet dave's close while no roster answers, and dave
// leave before one does.
func (d daveLeft) inDoubt(t *testing.T) {
	t.Helper()
	end := d.beginOutage(t)
	d.meetClosed(t, runs.ErrAuthority)
	d.leave(t)
	end()
}

// TestARunClosedByAnOperatorWhoLeftStaysRefused: dave closes a run, the plane
// meets his close while the authority gives no answer, and he leaves the
// roster before it answers again, however the plane then comes to judge the
// close: at the bound of closes in doubt, at the run's own next call, over the
// closed record read again, or at a call for a child of the run. The open
// record put back never resolves, and another open run does.
func TestARunClosedByAnOperatorWhoLeftStaysRefused(t *testing.T) {
	for name, judged := range map[string]func(*testing.T, daveLeft){
		"at the bound": func(t *testing.T, d daveLeft) {
			t.Helper()
			end := d.beginOutage(t)
			d.meetClosed(t, runs.ErrAuthority)
			d.fillDoubts(t, 63)
			d.leave(t)
			end()
			write(t, recordFile(d.w, d.run.ID), d.open)
			_, _ = d.p.Resolve(t.Context(), d.other, who("A"), later)
		},
		"at the next call of its open record": func(t *testing.T, d daveLeft) { t.Helper(); d.inDoubt(t) },
		"over its closed record read again": func(t *testing.T, d daveLeft) {
			t.Helper()
			d.inDoubt(t)
			d.meetClosed(t, runs.ErrUnauthenticated)
		},
		"at a call for its child": func(t *testing.T, d daveLeft) {
			t.Helper()
			d.inDoubt(t)
			write(t, recordFile(d.w, d.run.ID), d.open)
			wantRefused(t, "the child of the run dave closed", d.p, d.child, runs.CauseClosed, runs.ErrCloseInDoubt)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDaveLeft(t)
			judged(t, d)
			write(t, recordFile(d.w, d.run.ID), d.open)
			for range 2 {
				wantRefused(t, "the open record of the run dave closed", d.p, d.token, runs.CauseClosed, runs.ErrCloseInDoubt)
			}
			wantCarried(t, "a close whose signer the roster does not name", d.w, d.run.ID, false)
			if _, err := d.p.Resolve(t.Context(), d.other, who("A"), later); err != nil {
				t.Errorf("another open run = %v, want it resolved", err)
			}
			if n := d.p.SignedCounts()["closes_in_doubt_now"]; n != 0 {
				t.Errorf("closes_in_doubt_now = %d, want 0: a signer the roster does not name takes no room under the bound", n)
			}
		})
	}
}

// TestACloseByAKeyTheRosterLacksEndsNoRun: the same close is first met while
// the authority answers, at a call, at a start, at both, or at the first call
// of a child of the run. It is judged not an operator's there and then: the
// plane holds nothing for it, the open record put back resolves, its child
// too, and the plane stops without an error.
func TestACloseByAKeyTheRosterLacksEndsNoRun(t *testing.T) {
	call := func(t *testing.T, d daveLeft) { t.Helper(); d.meetClosed(t, runs.ErrUnauthenticated) }
	start := func(t *testing.T, d daveLeft) {
		t.Helper()
		if s, err := d.p.CarryCloses(t.Context(), 100, later); err != nil || s.Refused["unauthenticated"] != 1 || s.Carried != 0 {
			t.Fatalf("CarryCloses over the close = %+v, %v; want it counted and the start gone on", s, err)
		}
	}
	for name, met := range map[string]func(*testing.T, daveLeft){
		"at a call":             call,
		"at a start":            start,
		"at a start and a call": func(t *testing.T, d daveLeft) { t.Helper(); start(t, d); call(t, d) },
		"at its child's call": func(t *testing.T, d daveLeft) {
			t.Helper()
			wantRefused(t, "the child below the close", d.p, d.child, runs.CauseUnreadable, runs.ErrUnauthenticated)
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDaveLeft(t)
			d.leave(t)
			met(t, d)
			wantUnowned(t, "a close judged not an operator's at first sight", d.p, 0)
			write(t, recordFile(d.w, d.run.ID), d.open)
			wantResolved(t, "the open record put back", d.p, d.token, d.run.ID)
			if _, err := d.p.Resolve(t.Context(), d.child, who("A"), later); err != nil {
				t.Errorf("the child of the run = %v, want it resolved", err)
			}
			wantCarried(t, "a close whose signer the roster does not name", d.w, d.run.ID, false)
			if err := d.p.Close(); err != nil {
				t.Errorf("Close = %v, want nil: nothing is held", err)
			}
		})
	}
}

// TestAnotherCloseByAKeyTheRosterLacksLeavesTheDoubt: alice's close is in
// doubt when the authority answers again and a close mallory signs is met in
// its place. Mallory's holds nothing of its own, and alice's is carried at the
// open record's call.
func TestAnotherCloseByAKeyTheRosterLacksLeavesTheDoubt(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	rec, token, open := w.closed(t)
	p := a.plane(t, w.dir)
	end := outages["a floor that cannot be read"](t, a)
	wantRefused(t, "alice's close with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
	end()
	write(t, recordFile(w, rec.ID), open)
	w.closeAs(t, "mallory", rec.ID)
	wantRefused(t, "mallory's close", p, token, runs.CauseUnreadable, runs.ErrUnauthenticated)
	wantUnowned(t, "mallory's close, first met with an answer", p, 0)
	write(t, recordFile(w, rec.ID), open)
	wantRefused(t, "the open record put back", p, token, runs.CauseClosed, runs.ErrReplayed)
	wantCarried(t, "alice's close", w, rec.ID, true)
}

// TestAnOperatorNamedAgainEndsTheRefusal: dave is back on the roster when his
// closed record is read again. His close is carried, and the plane keeps
// nothing more for the run.
func TestAnOperatorNamedAgainEndsTheRefusal(t *testing.T) {
	d := newDaveLeft(t)
	d.inDoubt(t)
	d.meetClosed(t, runs.ErrUnauthenticated)
	wantUnowned(t, "dave's close once he left", d.p, 1)
	writeRoster(t, d.a.roster, operatorsOfA(t, 4, "alice", "dave"))
	wantRefused(t, "the run dave closed", d.p, d.token, runs.CauseClosed, nil)
	wantCarried(t, "dave's close", d.w, d.run.ID, true)
	wantUnowned(t, "a close carried", d.p, 0)
	if err := d.p.Close(); err != nil {
		t.Errorf("Close = %v, want nil: nothing is forgotten", err)
	}
}

// wantUnowned requires p to refuse n runs for a close whose signer the roster
// does not name.
func wantUnowned(t *testing.T, what string, p *runs.Plane, n uint64) {
	t.Helper()
	if got := p.SignedCounts()["closes_signer_unknown_now"]; got != n {
		t.Errorf("%s: closes_signer_unknown_now = %d, want %d", what, got, n)
	}
}

// TestAStopSaysItForgetsTheCloseOfAnOperatorWhoLeft: the stop's own pass is
// the first to judge dave's close. The next plane starts without the refusal,
// so the stop says so.
func TestAStopSaysItForgetsTheCloseOfAnOperatorWhoLeft(t *testing.T) {
	d := newDaveLeft(t)
	d.inDoubt(t)
	if err := d.p.Close(); !errors.Is(err, runs.ErrDoubtsForgotten) || !strings.Contains(err.Error(), "0 that nothing could judge and 1 whose signer the roster does not name: "+strconv.Quote(d.run.ID)) {
		t.Errorf("Close = %v, want ErrDoubtsForgotten for the one close, with %s in it", err, d.run.ID)
	}
}

// TestAnotherProjectsUnknownSignerHoldsNothing: a closed record of project B
// under a key A's roster lacks is met at a call with no authority, and at a
// call and a start with one. It closes no run of A, so the plane keeps nothing
// and stops without an error.
func TestAnotherProjectsUnknownSignerHoldsNothing(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	rec, token := w.open(t, "mallory", "B")
	w.closeAs(t, "mallory", rec.ID)
	p := a.plane(t, w.dir)
	end := outages["a floor that cannot be read"](t, a)
	wantRefused(t, "B's closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrScopeUnproven)
	end()
	wantRefused(t, "B's closed record", p, token, runs.CauseUnreadable, runs.ErrUnauthenticated)
	if s, err := p.CarryCloses(t.Context(), 100, later); err != nil || s.Refused["unauthenticated"] != 1 {
		t.Fatalf("CarryCloses = %+v, %v; want B's record counted and the start gone on", s, err)
	}
	wantUnowned(t, "another project's close", p, 0)
	if err := p.Close(); err != nil {
		t.Errorf("Close = %v, want nil", err)
	}
}

// TestBothJudgesTellAForgedRecordFromAnUnknownSigner: only a signature that is
// not that of the key the roster names proves a record forged. A key the
// roster lacks proves nothing, and neither does an envelope refused before its
// signature is checked.
func TestBothJudgesTellAForgedRecordFromAnUnknownSigner(t *testing.T) {
	w := newWorld(t)
	asForged := func(rec runs.Record) string {
		donor, _ := w.open(t, "alice", "A")
		path := recordFile(w, rec.ID)
		write(t, path, withSignatureOf(t, readFile(t, path), readFile(t, recordFile(w, donor.ID))))
		return rec.ID
	}
	opened := func(by, project string) runs.Record {
		rec, _ := w.open(t, by, project)
		return rec
	}
	scoped := signedruns.Roster{Document: w.roster.Document, Tenant: "t1", Project: "A"}
	asIs := func(*runs.SignedRecord) {}
	for name, c := range map[string]struct {
		id              string
		edit            func(*runs.SignedRecord)
		forged, unknown bool
	}{
		"alice's record under another signature": {asForged(opened("alice", "A")), asIs, true, false},
		"a key the roster lacks":                 {opened("mallory", "A").ID, asIs, false, true},
		"a key the roster lacks, for project B":  {opened("mallory", "B").ID, asIs, false, true},
		"alice's record signed twice": {opened("alice", "A").ID, func(r *runs.SignedRecord) {
			r.Envelope.Signatures = append(slices.Clone(r.Envelope.Signatures), r.Envelope.Signatures...)
		}, false, true},
		"alice's record under another payload type": {opened("alice", "A").ID, func(r *runs.SignedRecord) {
			r.Envelope.PayloadType = operators.PausePayloadType
		}, false, true},
	} {
		sr := w.stored(t, c.id)
		c.edit(&sr)
		for judge, j := range map[string]runs.Judge{"ports": w.ports, "roster": scoped} {
			_, err := j.Judge(t.Context(), sr)
			if !errors.Is(err, runs.ErrUnauthenticated) || errors.Is(err, runs.ErrForged) != c.forged || errors.Is(err, runs.ErrSignerUnknown) != c.unknown {
				t.Errorf("%s, %s: %v; want unauthenticated, forged %v and signer unknown %v", name, judge, err, c.forged, c.unknown)
			}
		}
	}
}
