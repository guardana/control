package signedruns_test

import (
	"errors"
	"testing"

	"github.com/guardana/control/internal/runs"
)

// foreignClosed opens and closes a run of project B, carol's, and returns its
// token.
func (w *world) foreignClosed(t *testing.T) string {
	t.Helper()
	rec, token := w.open(t, "carol", "B")
	w.closeAs(t, "carol", rec.ID)
	return token
}

// TestAStartIsNotRefusedOverAnotherProjectsClose: every close of A is in
// state/, and the one other closed record is project B's. A plane of A
// started while the authority gives no answer counts it as another scope's,
// holds no close in doubt and goes on.
func TestAStartIsNotRefusedOverAnotherProjectsClose(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		w.closed(t)
		w.foreignClosed(t)
		if s, err := a.plane(t, w.dir).CarryCloses(t.Context(), 100, later); err != nil || s.Carried != 1 || s.Refused["other_scope"] != 1 {
			t.Fatalf("CarryCloses with an authority = %+v, %v; want A's close carried and B's record counted", s, err)
		}
		begin(t, a)
		p := a.plane(t, w.dir)
		s, err := p.CarryCloses(t.Context(), 100, later)
		if err != nil || s.Refused["authority"] != 1 || s.Refused["other_scope"] != 1 {
			t.Fatalf("CarryCloses with no authority = %+v, %v; want B's record counted as other_scope and the start gone on", s, err)
		}
		if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
			t.Errorf("closes_in_doubt = %d, want 0", n)
		}
	})
}

// TestAnotherProjectsClosesLeaveTheBoundFree: 64 closed runs of project B
// are presented to A's plane while the authority gives no answer, and A's own
// open run resolves once it answers again.
func TestAnotherProjectsClosesLeaveTheBoundFree(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	mine, token := w.open(t, "alice", "A")
	var foreign []string
	for range 64 {
		foreign = append(foreign, w.foreignClosed(t))
	}
	p := a.plane(t, w.dir)
	end := outages["a floor that cannot be read"](t, a)
	for _, f := range foreign {
		wantRefused(t, "a closed record of B with no authority", p, f, runs.CauseUnreadable, runs.ErrOtherScope)
	}
	end()
	wantResolved(t, "A's open run once the authority answers", p, token, mine.ID)
}

// TestARecordOfAnotherScopeIsNamedSoWithNoAuthority: an open and a closed
// record of another project, and of another tenant with a project of the same
// name, answer other scope while the authority gives no answer; the control,
// A's own open record, answers that nothing could judge it. The answer says
// that nobody authenticated the scope, and it is never that of a record
// nothing could judge, which would hold the close in doubt.
func TestARecordOfAnotherScopeIsNamedSoWithNoAuthority(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		otherTenant := who("A")
		otherTenant.TenantID = "t2"
		tokens := map[string]string{}
		for name, id := range map[string]runs.Identity{"project B": who("B"), "tenant t2": otherTenant} {
			_, tokens["an open record of "+name] = w.openAs(t, "alice", id)
			rec, token := w.openAs(t, "alice", id)
			w.closeAs(t, "alice", rec.ID)
			tokens["a closed record of "+name] = token
		}
		_, mine := w.open(t, "alice", "A")
		p := a.plane(t, w.dir)
		begin(t, a)
		for name, token := range tokens {
			wantRefused(t, name, p, token, runs.CauseUnreadable, runs.ErrOtherScope)
			if _, err := p.Resolve(t.Context(), token, who("A"), later); !errors.Is(err, runs.ErrScopeUnproven) || errors.Is(err, runs.ErrAuthority) {
				t.Errorf("%s: Resolve = %v, want ErrScopeUnproven and never ErrAuthority", name, err)
			}
		}
		wantRefused(t, "the control, A's open record", p, mine, runs.CauseUnreadable, runs.ErrAuthority)
	})
}
