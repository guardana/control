package signedruns_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// gatedRoster says on asked that a lookup came and answers none until gate
// is closed.
type gatedRoster struct {
	trust.Roster
	asked, gate chan struct{}
}

func (r gatedRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	select {
	case <-r.gate:
	default:
		r.asked <- struct{}{}
		<-r.gate
	}
	return r.Roster.Lookup(ctx, keyID)
}

// busyPlane is a plane of t1/A whose authenticator has every slot taken, by
// questions about the open record sr, and gives up the wait for one after a
// millisecond. free ends those questions and gives the plane ports held to the
// default bounds, which a slow machine meets.
func busyPlane(t *testing.T, w *world, a authority, sr runs.SignedRecord) (p *runs.Plane, free func()) {
	t.Helper()
	roster := a.port(t, a.roster)
	gated := gatedRoster{roster, make(chan struct{}, operators.DefaultInFlight), make(chan struct{})}
	busy, idle := judgeOver(t, gated, roster, operators.Bounds{Timeout: time.Millisecond}), judgeOver(t, roster, roster, operators.Bounds{})
	var freed atomic.Bool
	var asking sync.WaitGroup
	for range operators.DefaultInFlight {
		asking.Go(func() { _, _ = busy.Judge(context.Background(), sr) })
		<-gated.asked
	}
	free = sync.OnceFunc(func() {
		close(gated.gate)
		asking.Wait()
		freed.Store(true)
	})
	t.Cleanup(free)
	return planeOf(t, w.dir, judgeAsked(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if freed.Load() {
			return idle.Judge(ctx, r)
		}
		return busy.Judge(ctx, r)
	})), free
}

// forgedRun is a run of alice's whose record is replaced by a close that
// names her key under a signature that is not its.
type forgedRun struct {
	id, token string
	open      []byte
}

func (w *world) forged(t *testing.T) forgedRun {
	t.Helper()
	rec, token, open := w.closed(t)
	path := recordFile(w, rec.ID)
	write(t, path, withSignatureOf(t, readFile(t, path), open))
	return forgedRun{rec.ID, token, open}
}

// presentAtOnce presents each token from a goroutine of its own. A caller
// the bound refuses, since a record under judgement counts beside the doubt it
// leaves, is left to the next round.
func presentAtOnce(p *runs.Plane, all []forgedRun) {
	var wg sync.WaitGroup
	for _, r := range all {
		wg.Go(func() { _, _ = p.Resolve(context.Background(), r.token, who("A"), later) })
	}
	wg.Wait()
}

// TestForgedClosesAtTheBoundAreDroppedByOnePass: forged closed records are
// presented while the ports are busy, one after another or all at once. At 64
// an open run is refused while the ports stay busy, and the first call after
// they are free drops all 64 and resolves. At 63 the bound is not met: the
// open run resolves and the doubts stay. No forged close is written, and a
// genuine open record put back runs either way, since its own call has the
// forged close judged that a pass has not dropped yet.
func TestForgedClosesAtTheBoundAreDroppedByOnePass(t *testing.T) {
	for name, c := range map[string]struct {
		forged uint64
		atOnce bool
		left   uint64
	}{
		"64, one after another": {64, false, 0},
		"64 at once":            {64, true, 0},
		"63, below the bound":   {63, false, 63},
	} {
		t.Run(name, func(t *testing.T) {
			w, a := newWorld(t), newAuthority(t)
			mine, mineToken := w.open(t, "alice", "A")
			var all []forgedRun
			for range c.forged {
				all = append(all, w.forged(t))
			}
			p, free := busyPlane(t, w, a, w.stored(t, mine.ID))
			if c.atOnce {
				presentAtOnce(p, all)
			}
			for _, r := range all {
				if p.SignedCounts()["closes_in_doubt_now"] < 64 {
					wantRefused(t, "a forged close while the ports are busy", p, r.token, runs.CauseUnreadable, runs.ErrAuthority)
				}
			}
			if n := p.SignedCounts()["closes_in_doubt_now"]; n != c.forged {
				t.Fatalf("closes_in_doubt_now = %d with the ports busy, want %d", n, c.forged)
			}
			if c.forged == 64 {
				wantRefused(t, "an open run at the bound while the ports are busy", p, mineToken, runs.CauseUnreadable, runs.ErrUncarried)
			}
			free()
			wantResolved(t, "an open run once the ports are free", p, mineToken, mine.ID)
			if n := p.SignedCounts()["closes_in_doubt_now"]; n != c.left {
				t.Errorf("closes_in_doubt_now = %d after that call, want %d", n, c.left)
			}
			for _, r := range all {
				wantCarried(t, "a forged close", w, r.id, false)
			}
			write(t, recordFile(w, all[0].id), all[0].open)
			wantResolved(t, "the genuine open record put back", p, all[0].token, all[0].id)
			if n := p.SignedCounts()["closes_in_doubt_now"]; n != max(c.left, 1)-1 {
				t.Errorf("closes_in_doubt_now = %d after the run's own call, want %d", n, max(c.left, 1)-1)
			}
		})
	}
}

// TestClosesWhoseRecordsWerePrunedAreCarried: 64 of alice's closes are in
// doubt and their records gone when the authority answers again. The next
// call carries every one and resolves, and an open record put back is refused
// as replayed.
func TestClosesWhoseRecordsWerePrunedAreCarried(t *testing.T) {
	eachOutage(t, func(t *testing.T, begin func(*testing.T, authority) func()) {
		w, a := newWorld(t), newAuthority(t)
		mine, mineToken := w.open(t, "alice", "A")
		tokens, open := map[string]string{}, map[string][]byte{}
		for range 64 {
			rec, token, raw := w.closed(t)
			tokens[rec.ID], open[rec.ID] = token, raw
		}
		p := a.plane(t, w.dir)
		end := begin(t, a)
		for id, token := range tokens {
			wantRefused(t, "a closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
			if err := os.Remove(recordFile(w, id)); err != nil {
				t.Fatal(err)
			}
		}
		wantRefused(t, "an open run at the bound with no authority", p, mineToken, runs.CauseUnreadable, runs.ErrUncarried)
		end()
		wantResolved(t, "an open run once the authority answers", p, mineToken, mine.ID)
		for id := range tokens {
			wantCarried(t, "a close whose record is gone", w, id, true)
		}
		for id, token := range tokens {
			write(t, recordFile(w, id), open[id])
			wantRefused(t, "the open record put back", p, token, runs.CauseClosed, runs.ErrReplayed)
			break
		}
	})
}

// withSignatureOf is the record file raw under the signature of other.
func withSignatureOf(t *testing.T, raw, other []byte) []byte {
	t.Helper()
	var to, from map[string]json.RawMessage
	if err := errors.Join(json.Unmarshal(raw, &to), json.Unmarshal(other, &from)); err != nil {
		t.Fatal(err)
	}
	to["signatures"] = from["signatures"]
	out, err := json.Marshal(to)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestAForgedDoubtNeverEndsAGenuineOne: alice's closed record and a forged
// one of the same run are both met while the authority gives no answer,
// whichever comes first. The forged one is then refused; the run's open
// record put back is refused all the same, and alice's close is carried.
func TestAForgedDoubtNeverEndsAGenuineOne(t *testing.T) {
	forgeries := map[string]func(t *testing.T, w *world, id string, open, closed []byte) []byte{
		"a close mallory signs": func(t *testing.T, w *world, id string, open, _ []byte) []byte {
			t.Helper()
			write(t, recordFile(w, id), open)
			w.closeAs(t, "mallory", id)
			return readFile(t, recordFile(w, id))
		},
		"alice's own closed body under another signature": func(t *testing.T, _ *world, _ string, open, closed []byte) []byte {
			t.Helper()
			return withSignatureOf(t, closed, open)
		},
	}
	for name, forge := range forgeries {
		for _, forgedFirst := range []bool{true, false} {
			order := ", met after the genuine one"
			if forgedFirst {
				order = ", met before the genuine one"
			}
			t.Run(name+order, func(t *testing.T) {
				w, a := newWorld(t), newAuthority(t)
				rec, token, open := w.closed(t)
				genuine := readFile(t, recordFile(w, rec.ID))
				forged := forge(t, w, rec.ID, open, genuine)
				met := [][]byte{genuine, forged}
				if forgedFirst {
					met = [][]byte{forged, genuine}
				}
				p := a.plane(t, w.dir)
				end := outages["a floor that cannot be read"](t, a)
				for _, raw := range met {
					write(t, recordFile(w, rec.ID), raw)
					wantRefused(t, "a closed record with no authority", p, token, runs.CauseUnreadable, runs.ErrAuthority)
				}
				end()
				write(t, recordFile(w, rec.ID), forged)
				wantRefused(t, "the forged close once the authority answers", p, token, runs.CauseUnreadable, runs.ErrUnauthenticated)
				write(t, recordFile(w, rec.ID), open)
				wantCarried(t, "a close no authority judged", w, rec.ID, false)
				wantRefused(t, "the open record put back over the forged close", p, token, runs.CauseClosed, runs.ErrReplayed)
				wantCarried(t, "alice's close, kept", w, rec.ID, true)
				write(t, recordFile(w, rec.ID), genuine)
				wantRefused(t, "alice's closed record", p, token, runs.CauseClosed, nil)
				wantCarried(t, "alice's close", w, rec.ID, true)
			})
		}
	}
}

// TestBothJudgesAuthenticateBeforeTheyAnswerForTheScope: a record that names
// another project or tenant is another scope's only under an operator's
// signature; forged, both judges refuse the signature and say nothing of the
// scope.
func TestBothJudgesAuthenticateBeforeTheyAnswerForTheScope(t *testing.T) {
	w := newWorld(t)
	otherTenant := who("A")
	otherTenant.TenantID = "t2"
	genuine, _ := w.openAs(t, "carol", who("B"))
	resigned, _ := w.openAs(t, "carol", who("B"))
	path := recordFile(w, resigned.ID)
	write(t, path, withSignatureOf(t, readFile(t, path), readFile(t, recordFile(w, genuine.ID))))
	byMallory, _ := w.openAs(t, "mallory", who("B"))
	ofTenant, _ := w.openAs(t, "mallory", otherTenant)
	scoped := signedruns.Roster{Document: w.roster.Document, Tenant: "t1", Project: "A"}
	for name, c := range map[string]struct {
		id        string
		want, not error
	}{
		"carol's record of B":                          {genuine.ID, runs.ErrOtherScope, runs.ErrUnauthenticated},
		"carol's record of B under another signature":  {resigned.ID, runs.ErrUnauthenticated, runs.ErrOtherScope},
		"a record of B by a key the roster lacks":      {byMallory.ID, runs.ErrUnauthenticated, runs.ErrOtherScope},
		"a record of tenant t2 by a key it lacks also": {ofTenant.ID, runs.ErrUnauthenticated, runs.ErrOtherScope},
	} {
		sr := w.stored(t, c.id)
		for judge, j := range map[string]runs.Judge{"ports": w.ports, "roster": scoped} {
			if _, err := j.Judge(t.Context(), sr); !errors.Is(err, c.want) || errors.Is(err, c.not) || errors.Is(err, runs.ErrScopeUnproven) {
				t.Errorf("%s, %s: %v; want %v alone", name, judge, err, c.want)
			}
		}
	}
}
