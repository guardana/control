package signedruns_test

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// slowRoster takes a millisecond over each lookup, so callers past the slots
// meet a busy port.
type slowRoster struct{ trust.Roster }

func (r slowRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	time.Sleep(time.Millisecond)
	return r.Roster.Lookup(ctx, keyID)
}

// TestCallersPastTheSlotsRaiseNoDoubt: the roster answers throughout, and more
// callers than an operator port has slots present closes mallory signs, over
// many runs or over one, at the longest port timeout and at the default one.
// Each close is judged and holds nothing, so each run resolves once its open
// record is back.
func TestCallersPastTheSlotsRaiseNoDoubt(t *testing.T) {
	for name, c := range map[string]struct {
		runs, callers, rounds int
		timeout               time.Duration
	}{
		"40 callers over 120 runs":                         {120, 40, 5, operators.MaxTimeout},
		"60 callers over one run":                          {1, 60, 20, operators.MaxTimeout},
		"40 callers over 120 runs, at the default timeout": {120, 40, 5, operators.DefaultTimeout},
		"60 callers over one run, at the default timeout":  {1, 60, 20, operators.DefaultTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			w, a := newWorld(t), newAuthority(t)
			var all []forgedRun
			for range c.runs {
				rec, token := w.open(t, "alice", "A")
				all = append(all, forgedRun{rec.ID, token, readFile(t, recordFile(w, rec.ID))})
				w.closeAs(t, "mallory", rec.ID)
			}
			roster := slowRoster{a.port(t, a.roster)}
			p := planeOf(t, w.dir, judgeOver(t, roster, roster, operators.Bounds{Timeout: c.timeout}))
			for round := range c.rounds {
				var some []forgedRun
				for i := range c.callers {
					some = append(some, all[(round*c.callers+i)%len(all)])
				}
				presentAtOnce(p, some)
			}
			if n := p.SignedCounts(); n["refused_authority"] != 0 || n["closes_in_doubt"] != 0 || n["closes_signer_unknown_now"] != 0 {
				t.Errorf("SignedCounts = %v, want no record without an answer, none in doubt and no run refused", n)
			}
			for _, r := range all {
				write(t, recordFile(w, r.id), r.open)
				wantResolved(t, "the open record put back", p, r.token, r.id)
			}
		})
	}
}

// TestAGenuineCloseMetByABusyPortIsCarried: every slot is taken when alice's
// closed record is read. The call waits for one and carries the close, while
// her open record is refused at once.
func TestAGenuineCloseMetByABusyPortIsCarried(t *testing.T) {
	w, a := newWorld(t), newAuthority(t)
	_, token, _ := w.closed(t)
	mine, mineToken := w.open(t, "alice", "A")
	roster := a.port(t, a.roster)
	gated := gatedRoster{roster, make(chan struct{}, 1), make(chan struct{})}
	judge := judgeOver(t, gated, roster, operators.Bounds{Timeout: operators.MaxTimeout, InFlight: 1})
	sr := w.stored(t, mine.ID)
	var asking sync.WaitGroup
	asking.Go(func() { _, _ = judge.Judge(context.Background(), sr) })
	<-gated.asked
	var waits atomic.Bool
	reached := make(chan struct{})
	p := planeOf(t, w.dir, judgeAsked(func(ctx context.Context, r runs.SignedRecord) (runs.SignedBy, error) {
		if r.Record.Closed() && waits.CompareAndSwap(false, true) {
			close(reached)
		}
		return judge.Judge(ctx, r)
	}))
	called := make(chan error, 1)
	go func() { _, err := p.Resolve(context.Background(), token, who("A"), later); called <- err }()
	<-reached
	wantRefused(t, "an open record while the port is busy", p, mineToken, runs.CauseUnreadable, runs.ErrAuthority)
	close(gated.gate)
	asking.Wait()
	if err := <-called; !causeIs(err, runs.CauseClosed, nil) {
		t.Errorf("alice's closed record at a busy port = %v, want closed", err)
	}
	if n := p.SignedCounts(); n["closes_in_doubt"] != 0 || n["closes_carried"] != 1 {
		t.Errorf("SignedCounts = %v, want no doubt and one close carried", n)
	}
}

// sharedPorts are the ports a gateway gives its runs and every other reader of
// the roster, at the default bounds over the roster file.
type sharedPorts struct {
	who operators.Authenticator
	may operators.Authorizer
}

func newSharedPorts(t *testing.T, a authority) (sharedPorts, runs.Judge) {
	t.Helper()
	roster := a.port(t, a.roster)
	who, err := operators.NewAuthenticator("", roster, operators.Bounds{})
	if err != nil {
		t.Fatal(err)
	}
	may, err := operators.NewAuthorizer("", roster, operators.Bounds{})
	if err != nil {
		t.Fatal(err)
	}
	judge, err := signedruns.New(who, may, "t1", "A")
	if err != nil {
		t.Fatal(err)
	}
	return sharedPorts{who, may}, judge
}

// ask puts one question to each port as a reader that does not wait does.
func (s sharedPorts) ask(env operators.Envelope) error {
	who := s.who.Authenticate(context.Background(), operators.ActRun, env)
	if who.State() != operators.AuthAuthenticated {
		return fmt.Errorf("the authenticator: %s", who.Cause())
	}
	perm := s.may.Authorize(context.Background(), who, operators.Request{Act: operators.ActRun, Tenant: "t1", Project: "A"})
	if perm.State() != operators.PermPermitted {
		return fmt.Errorf("the authorizer: %s", perm.Cause())
	}
	return nil
}

// floodRounds is how many times each other caller is tried under the flood.
const floodRounds = 200

// TestCallersOfClosedRunsLeaveThePortsToOthers: callers present closed runs
// without a pause, one run alice closed or many mallory did. Meanwhile
// another open run resolves, and another reader of the same ports is answered,
// in every round.
func TestCallersOfClosedRunsLeaveThePortsToOthers(t *testing.T) {
	for name, c := range map[string]struct {
		callers, runs int
		by            string
	}{
		"40 callers of one run alice closed":     {40, 1, "alice"},
		"60 callers of one run alice closed":     {60, 1, "alice"},
		"20 callers over 20 runs mallory closed": {20, 20, "mallory"},
	} {
		t.Run(name, func(t *testing.T) {
			w, a := newWorld(t), newAuthority(t)
			mine, token := w.open(t, "alice", "A")
			var closed []string
			for range c.runs {
				rec, runToken := w.open(t, "alice", "A")
				w.closeAs(t, c.by, rec.ID)
				closed = append(closed, runToken)
			}
			ports, judge := newSharedPorts(t, a)
			p := planeOf(t, w.dir, judge)
			stop := flood(p, closed, c.callers, 0)
			defer stop()
			env := w.stored(t, mine.ID).Envelope
			var refused, unanswered int
			var lastRefusal, lastUnanswered error
			for range floodRounds {
				if _, err := p.Resolve(context.Background(), token, who("A"), later); err != nil {
					refused, lastRefusal = refused+1, err
				}
				if err := ports.ask(env); err != nil {
					unanswered, lastUnanswered = unanswered+1, err
				}
			}
			stop()
			if refused != 0 || unanswered != 0 {
				t.Errorf("of %d rounds, the open run was refused in %d (%v) and another reader unanswered in %d (%v); want none",
					floodRounds, refused, lastRefusal, unanswered, lastUnanswered)
			}
			if n := p.SignedCounts(); n["closes_in_doubt"] != 0 || n["refused_authority"] != 0 {
				t.Errorf("SignedCounts = %v, want no close in doubt and no record without an answer", n)
			}
		})
	}
}

// flood has callers present tokens in turn without a pause until stop is
// called, each gone after patience unless that is zero. It returns once each
// caller has been answered once.
func flood(p *runs.Plane, tokens []string, callers int, patience time.Duration) (stop func()) {
	var ended atomic.Bool
	var under, first sync.WaitGroup
	first.Add(callers)
	for i := range callers {
		under.Go(func() {
			for n := 0; !ended.Load(); n++ {
				ctx, leave := context.Background(), func() {}
				if patience > 0 {
					ctx, leave = context.WithTimeout(ctx, patience)
				}
				_, _ = p.Resolve(ctx, tokens[i%len(tokens)], who("A"), later)
				leave()
				if n == 0 {
					first.Done()
				}
			}
		})
	}
	first.Wait()
	return func() { ended.Store(true); under.Wait() }
}
