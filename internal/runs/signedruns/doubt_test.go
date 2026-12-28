package signedruns_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// authority is the roster file and the floor a plane's operator ports read,
// which a test takes away and gives back while the plane runs.
type authority struct{ roster, floor string }

func newAuthority(t *testing.T) authority {
	t.Helper()
	base := t.TempDir()
	a := authority{roster: filepath.Join(base, "roster.json"), floor: filepath.Join(base, "floor")}
	if err := policystate.InitAuthority(t.Context(), a.floor, "roster-a"); err != nil {
		t.Fatal(err)
	}
	writeRoster(t, a.roster, aliceRoster(t, 1))
	return a
}

// aliceRoster is a roster at serial in which alice operates A, bob only reads
// it and carol operates B.
func aliceRoster(t *testing.T, serial int64) []byte {
	t.Helper()
	body, err := canon.Canonicalize(map[string]any{
		"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": serial,
		"issuedAt": "2026-10-30T00:00:00Z", "expiresAt": "2026-10-31T00:00:00Z",
		"keys": []any{rosterEntry("alice", "A", "operate"), rosterEntry("bob", "A", "read"), rosterEntry("carol", "B", "operate")},
	})
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func (a authority) port(t *testing.T, path string) trust.Roster {
	t.Helper()
	r, err := trust.Open(t.Context(), trust.Config{Root: public("root"), RosterID: "roster-a", Path: path, FloorDir: a.floor,
		Clock: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// plane opens a plane of t1/A over dir with ports of its own, as a process
// start does.
func (a authority) plane(t *testing.T, dir string) *runs.Plane {
	t.Helper()
	return planeOf(t, dir, a.judge(t))
}

func (a authority) judge(t *testing.T) runs.Judge {
	t.Helper()
	roster := a.port(t, a.roster)
	return judgeOver(t, roster, roster, operators.Bounds{})
}

// judgeOver is the judge of t1/A whose authenticator reads authn and whose
// authorizer reads authz.
func judgeOver(t *testing.T, authn, authz trust.Roster, b operators.Bounds) runs.Judge {
	t.Helper()
	who, err := operators.NewAuthenticator("", authn, b)
	if err != nil {
		t.Fatal(err)
	}
	may, err := operators.NewAuthorizer("", authz, b)
	if err != nil {
		t.Fatal(err)
	}
	judge, err := signedruns.New(who, may, "t1", "A")
	if err != nil {
		t.Fatal(err)
	}
	return judge
}

// planeOf is a plane whose settling of the closes in doubt no slow disk ends.
func planeOf(t *testing.T, dir string, judge runs.Judge) *runs.Plane {
	t.Helper()
	p, err := runs.OpenSignedPlane(dir, runs.SignedOptions{Judge: judge, PlaneOwned: true, SettleBudget: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

// outages are the ways the authority stops answering a plane that holds a
// good roster; each returns what makes it answer again.
var outages = map[string]func(*testing.T, authority) (end func()){
	"a floor another port raised": func(t *testing.T, a authority) func() {
		t.Helper()
		second := filepath.Join(t.TempDir(), "second.json")
		writeRoster(t, second, aliceRoster(t, 2))
		if s := a.port(t, second).Status(t.Context()); s.Serial != 2 {
			t.Fatalf("the port that raises the floor = %+v, want serial 2", s)
		}
		return func() { t.Helper(); writeRoster(t, a.roster, aliceRoster(t, 2)) }
	},
	"a floor that cannot be read": func(t *testing.T, a authority) func() {
		t.Helper()
		away := filepath.Join(t.TempDir(), "floor")
		if err := os.Rename(a.floor, away); err != nil {
			t.Fatal(err)
		}
		return func() {
			t.Helper()
			if err := os.Rename(away, a.floor); err != nil {
				t.Fatal(err)
			}
		}
	},
}

func recordFile(w *world, id string) string {
	return filepath.Join(w.dir, runs.RecordsDir, id+".run.json")
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's own directory
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func write(t *testing.T, path string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

// closed opens a run of alice's and closes it, and returns it with its token
// and the open record the close replaced.
func (w *world) closed(t *testing.T) (rec runs.Record, token string, open []byte) {
	t.Helper()
	rec, token = w.open(t, "alice", "A")
	open = readFile(t, recordFile(w, rec.ID))
	w.closeAs(t, "alice", rec.ID)
	return rec, token, open
}

// closeAs closes the run id with by's signature, whoever by is.
func (w *world) closeAs(t *testing.T, by, id string) {
	t.Helper()
	if _, _, err := w.admin.CloseSigned(t.Context(), id, now.Add(time.Minute), signer(by), judgeFunc(func(runs.SignedRecord) {})); err != nil {
		t.Fatal(err)
	}
}

// later is after every close of these tests and before any expiry.
var later = now.Add(2 * time.Minute)

func wantRefused(t *testing.T, what string, p *runs.Plane, token string, cause runs.Cause, target error) {
	t.Helper()
	_, err := p.Resolve(t.Context(), token, who("A"), later)
	var r *runs.Refusal
	if !errors.As(err, &r) || r.Cause != cause || target != nil && !errors.Is(err, target) {
		t.Fatalf("%s: Resolve = %v, want %s and %v", what, err, cause, target)
	}
}

func wantResolved(t *testing.T, what string, p *runs.Plane, token, id string) {
	t.Helper()
	if run, err := p.Resolve(t.Context(), token, who("A"), later); err != nil || run.ID != id {
		t.Fatalf("%s: Resolve = %+v, %v; want the run %s", what, run, err, id)
	}
}

func eachOutage(t *testing.T, f func(t *testing.T, begin func(*testing.T, authority) func())) {
	t.Helper()
	for name, begin := range outages {
		t.Run(name, func(t *testing.T) { f(t, begin) })
	}
}

// wantCarried holds state/ to having the close of id, or to not having it.
func wantCarried(t *testing.T, what string, w *world, id string, want bool) {
	t.Helper()
	_, err := os.Lstat(filepath.Join(w.dir, runs.StateDir, id+".closed"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	if got := err == nil; got != want {
		t.Fatalf("%s: state/ holds the close = %v, want %v", what, got, want)
	}
}

// TestACloseMetAtACallWithNoAuthorityIsHeldInDoubt: a call meets the closed
// record while the authority gives no answer, and the open record is put
// back once it answers again. The run's next call has the record the plane
// kept judged, and its close is carried across a restart.
func TestACloseMetAtACallWithNoAuthorityIsHeldInDoubt(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token, open := w.closed(t)
		closed := readFile(t, recordFile(w, rec.ID))
		other, otherToken := w.open(t, "alice", "A")
		p := a.plane(t, w.dir)
		end := begin(t, a)
		for range 2 {
			wantRefused(t, "the closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
		}
		end()
		write(t, recordFile(w, rec.ID), open)
		wantResolved(t, "the control, an open run once the authority answers", p, otherToken, other.ID)
		if n := p.SignedCounts(); n["closes_in_doubt"] != 1 || n["closes_in_doubt_now"] != 1 || n["closes_carried"] != 0 {
			t.Errorf("SignedCounts = %v, want one close in doubt still and none carried: another run's call settles none below the bound", n)
		}
		wantCarried(t, "a close no authority judged", w, rec.ID, false)
		for range 2 {
			wantRefused(t, "the open record put back", p, token, runs.CauseClosed, runs.ErrReplayed)
		}
		if n := p.SignedCounts(); n["refused_replayed"] != 2 || n["refused_close_in_doubt"] != 0 || n["closes_carried"] != 1 {
			t.Errorf("SignedCounts = %v, want two refusals for a close carried once", n)
		}
		wantCarried(t, "the close the run's call had judged", w, rec.ID, true)
		write(t, recordFile(w, rec.ID), closed)
		wantRefused(t, "the closed record once the authority answers", p, token, runs.CauseClosed, nil)
		wantCarried(t, "the close once taken", w, rec.ID, true)
		if n := p.SignedCounts(); n["closes_in_doubt"] != 1 || n["closes_in_doubt_now"] != 0 {
			t.Errorf("SignedCounts = %v, want one close once in doubt and none now", n)
		}
		write(t, recordFile(w, rec.ID), open)
		wantRefused(t, "the open record put back after the close was taken", p, token, runs.CauseClosed, runs.ErrReplayed)
		wantRefused(t, "the same after a restart", a.plane(t, w.dir), token, runs.CauseClosed, runs.ErrReplayed)
	})
}

// TestAForgedCloseInDoubtIsDroppedOnceItIsJudged: a close that names alice's
// key under another signature is met while the authority gives no answer. Her
// open record put back resolves once it answers, before and after the forged
// one is read again. Nothing of the forged close is written, at the stop
// either, so the next plane runs her run too.
func TestAForgedCloseInDoubtIsDroppedOnceItIsJudged(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token := w.open(t, "alice", "A")
		open := readFile(t, recordFile(w, rec.ID))
		w.closeAs(t, "alice", rec.ID)
		forged := withSignatureOf(t, readFile(t, recordFile(w, rec.ID)), open)
		write(t, recordFile(w, rec.ID), forged)
		p := a.plane(t, w.dir)
		end := begin(t, a)
		wantRefused(t, "the forged close with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
		end()
		write(t, recordFile(w, rec.ID), open)
		wantResolved(t, "the genuine open record, whose call has the forged close judged", p, token, rec.ID)
		write(t, recordFile(w, rec.ID), forged)
		wantRefused(t, "the forged close once the authority answers", p, token, runs.CauseUnreadable, runs.ErrUnauthenticated)
		write(t, recordFile(w, rec.ID), open)
		wantResolved(t, "the genuine open record put back", p, token, rec.ID)
		if n := p.SignedCounts(); n["closes_in_doubt"] != 1 || n["closes_in_doubt_now"] != 0 {
			t.Errorf("SignedCounts = %v, want one close once in doubt and none now", n)
		}
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
		wantCarried(t, "a forged close after the stop", w, rec.ID, false)
		next := a.plane(t, w.dir)
		if s, err := next.CarryCloses(t.Context(), 100, later); err != nil || s.Open != 1 {
			t.Fatalf("CarryCloses of the next plane = %+v, %v; want the run open", s, err)
		}
		wantResolved(t, "the genuine open record on the next plane", next, token, rec.ID)
	})
}

// TestAStartThatCannotJudgeACloseRefuses: the authority stops answering
// between the ports' start and the carry; the start refuses and writes
// nothing, at its stop either, whose error says the close is forgotten. Once
// the authority answers, the next one carries the close, and a plane that
// refused to start and still runs refuses the open record put back.
func TestAStartThatCannotJudgeACloseRefuses(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token, open := w.closed(t)
		closed := readFile(t, recordFile(w, rec.ID))
		p := a.plane(t, w.dir)
		end := begin(t, a)
		s, err := p.CarryCloses(t.Context(), 100, later)
		if err == nil || !errors.Is(err, runs.ErrAuthority) || !strings.Contains(err.Error(), "the close of "+rec.ID+" could not be judged") {
			t.Fatalf("CarryCloses with no authority = %+v, %v; want an error naming %s and the authority", s, err, rec.ID)
		}
		kept := a.plane(t, w.dir)
		if _, err := kept.CarryCloses(t.Context(), 100, later); !errors.Is(err, runs.ErrAuthority) {
			t.Fatalf("CarryCloses of the plane kept open = %v, want ErrAuthority", err)
		}
		if err := p.Close(); !errors.Is(err, runs.ErrDoubtsForgotten) {
			t.Fatalf("Close with no authority = %v, want ErrDoubtsForgotten", err)
		}
		wantCarried(t, "a refused start", w, rec.ID, false)
		end()
		write(t, recordFile(w, rec.ID), open)
		wantRefused(t, "the open record put back under the plane that refused to start", kept, token, runs.CauseClosed, runs.ErrReplayed)
		if err := os.Remove(filepath.Join(w.dir, runs.StateDir, rec.ID+".closed")); err != nil {
			t.Fatal(err)
		}
		write(t, recordFile(w, rec.ID), closed)
		next := a.plane(t, w.dir)
		if s, err := next.CarryCloses(t.Context(), 100, later); err != nil || s.Carried != 1 {
			t.Fatalf("CarryCloses once the authority answers = %+v, %v; want the close carried", s, err)
		}
		write(t, recordFile(w, rec.ID), open)
		wantRefused(t, "the open record put back", next, token, runs.CauseClosed, runs.ErrReplayed)
		wantRefused(t, "the same after a restart", a.plane(t, w.dir), token, runs.CauseClosed, runs.ErrReplayed)
	})
}

// TestAStartGoesOnOverACarriedCloseNothingCanJudge: a plane restarted while
// the authority gives no answer finds a closed record whose close state/
// holds. Nothing is in doubt, so the start counts the record and goes on, and
// the open record put back is refused as replayed.
func TestAStartGoesOnOverACarriedCloseNothingCanJudge(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token, open := w.closed(t)
		if s, err := a.plane(t, w.dir).CarryCloses(t.Context(), 100, later); err != nil || s.Carried != 1 {
			t.Fatalf("CarryCloses of the first plane = %+v, %v; want the close carried", s, err)
		}
		end := begin(t, a)
		p := a.plane(t, w.dir)
		if s, err := p.CarryCloses(t.Context(), 100, later); err != nil || s.Refused["authority"] != 1 || s.Carried != 0 {
			t.Fatalf("CarryCloses over a carried close with no authority = %+v, %v; want it counted and the start gone on", s, err)
		}
		if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
			t.Errorf("closes_in_doubt = %d, want 0: state/ holds the close", n)
		}
		end()
		write(t, recordFile(w, rec.ID), open)
		wantRefused(t, "the open record put back", p, token, runs.CauseClosed, runs.ErrReplayed)
	})
}

// TestAStartThatCannotReadACarriedCloseRefuses: nothing can judge the closed
// record, and what stands at its close in state/ is no file of the plane's,
// so the start cannot tell whether the close is safe.
func TestAStartThatCannotReadACarriedCloseRefuses(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, _, _ := w.closed(t)
		p := a.plane(t, w.dir)
		begin(t, a)
		if err := os.Mkdir(filepath.Join(w.dir, runs.StateDir, rec.ID+".closed"), 0o700); err != nil {
			t.Fatal(err)
		}
		s, err := p.CarryCloses(t.Context(), 100, later)
		if !errors.Is(err, runs.ErrForeignFile) || errors.Is(err, runs.ErrAuthority) || !strings.Contains(err.Error(), rec.ID) {
			t.Fatalf("CarryCloses over a close state/ cannot give = %+v, %v; want ErrForeignFile naming %s", s, err, rec.ID)
		}
	})
}

// TestAnOpenRecordUnjudgedAtTheStartIsJudgedAtItsCall: an open record the
// start cannot judge neither refuses the start nor closes the run.
func TestAnOpenRecordUnjudgedAtTheStartIsJudgedAtItsCall(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		rec, token := w.open(t, "alice", "A")
		p := a.plane(t, w.dir)
		end := begin(t, a)
		if s, err := p.CarryCloses(t.Context(), 100, later); err != nil || s.Refused["authority"] != 1 || s.Carried != 0 {
			t.Fatalf("CarryCloses over an open record with no authority = %+v, %v; want it counted and the start gone on", s, err)
		}
		wantRefused(t, "the open record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
		end()
		wantResolved(t, "the open record once the authority answers", p, token, rec.ID)
		if n := p.SignedCounts()["closes_in_doubt"]; n != 0 {
			t.Errorf("closes_in_doubt = %d, want 0: no record said closed", n)
		}
	})
}

// TestAForgedCloseUnderAWorkingAuthorityIsNotCarried: the closed record
// bears the signature alice made over the open one; neither a call nor a
// start carries it, and her open record put back resolves.
func TestAForgedCloseUnderAWorkingAuthorityIsNotCarried(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	rec, token, open := w.closed(t)
	path := recordFile(w, rec.ID)
	write(t, path, withSignatureOf(t, readFile(t, path), open))
	p := a.plane(t, w.dir)
	if s, err := p.CarryCloses(t.Context(), 100, later); err != nil || s.Refused["unauthenticated"] != 1 || s.Carried != 0 {
		t.Fatalf("CarryCloses over the forged close = %+v, %v; want it refused and not carried", s, err)
	}
	wantRefused(t, "the forged close", p, token, runs.CauseUnreadable, runs.ErrUnauthenticated)
	if n := p.SignedCounts(); n["closes_carried"] != 0 || n["closes_in_doubt"] != 0 {
		t.Errorf("SignedCounts = %v, want no close carried or in doubt", n)
	}
	write(t, path, open)
	wantResolved(t, "the genuine open record put back", p, token, rec.ID)
}
