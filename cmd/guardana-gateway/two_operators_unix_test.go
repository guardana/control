//go:build unix

package main

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policykey"
)

// fileOn files a, signed by signer, into s's inbox for the held call.
func (s *side) fileOn(t *testing.T, held gateway.Disposition, signer string, a approvals.Answer) string {
	t.Helper()
	name := held.Pending.ApprovalID + "." + policykey.KeyID(signedTestPublic(signer)) + "-" + a.Decision + ".answer"
	fileSigned(t, s.tree, name, signer, signer, a)
	return filepath.Join(s.dir, "inbox", name)
}

// runsOnce expects who's approval to run the held call, and no retry after
// it to run it again.
func (s *side) runsOnce(t *testing.T, run *gateway.OpenedRun, held gateway.Disposition, who string) {
	t.Helper()
	s.fileOn(t, held, who, s.approval(held, who))
	d, got := s.call(t, run)
	if got != portTaken {
		t.Fatalf("%s's own approval of the hold on %s = %s, %v %v; want the call run", who, s.project, got, d.Action, d.Decision.GetReasonCodes())
	}
	closeExecution(t, s.p, d)
	if again, _ := s.call(t, run); again.Action == core.Execute {
		t.Errorf("one approval of %s's ran the call twice", who)
	}
}

// TestTwoOperatorsAnswerEachOthersHolds: a call is held on orders. No answer
// of bob's runs it, whether it names the hold or his own project's, nor one
// by a key in no roster, nor one naming billing by dave, who may answer on
// both; an answer that cannot be judged runs nothing, even alice's. Alice's
// own runs it once, and bob's his project's.
func TestTwoOperatorsAnswerEachOthersHolds(t *testing.T) {
	naming := func(project, who string) func(*side, gateway.Disposition) approvals.Answer {
		return func(s *side, held gateway.Disposition) approvals.Answer {
			a := s.approval(held, who)
			a.Project = project
			return a
		}
	}
	for _, c := range []struct {
		name, signer string
		answer       func(*side, gateway.Disposition) approvals.Answer
		withheld     bool
		want         portAnswer
	}{
		{"bob names the hold", "bob", naming(projectA, "bob"), false, portRefused},
		{"bob names his own project", "bob", naming(projectB, "bob"), false, portRefused},
		{"dave names the other project", "dave", naming(projectB, "dave"), false, portRefused},
		{"mallory names the hold", "mallory", naming(projectA, "mallory"), false, portRefused},
		{"alice, and no roster answers", "alice", naming(projectA, "alice"), true, portUnavailable},
		{"bob, and no roster answers", "bob", naming(projectA, "bob"), true, portUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := signedTwoPlanes(t)
			_, token := r.open(t, r.a, projectA, "alice")
			run := r.a.mustResolve(t, token)
			held := r.a.hold(t, &run)
			file := r.a.fileOn(t, held, c.signer, c.answer(r.a, held))
			if c.withheld {
				r.withhold(t)
			}
			for range 2 {
				if d, got := r.a.propose(t, &run); got != c.want || d.Action == core.Execute {
					t.Errorf("the answer = %s, the call %v %v; want %s and the call not run", got, d.Action, d.Decision.GetReasonCodes(), c.want)
				}
			}
			if d, _ := r.a.call(t, &run); d.Action == core.Execute {
				t.Error("the call ran once the pause file and the stop list were read again")
			}
			r.enroll(t, twoOperators())
			if c.signer == "mallory" {
				removeTestFile(t, file)
			}
			r.a.runsOnce(t, &run, held, "alice")
		})
	}
}

// TestEachOperatorAnswersAtHome: bob's approval runs the call held on
// billing, and the same answer put before orders' hold runs nothing there.
func TestEachOperatorAnswersAtHome(t *testing.T) {
	r := signedTwoPlanes(t)
	_, tokenA := r.open(t, r.a, projectA, "alice")
	_, tokenB := r.open(t, r.b, projectB, "bob")
	runA, runB := r.a.mustResolve(t, tokenA), r.b.mustResolve(t, tokenB)
	heldA, heldB := r.a.hold(t, &runA), r.b.hold(t, &runB)
	copied := r.a.fileOn(t, heldA, "bob", r.b.approval(heldB, "bob"))
	if d, got := r.a.call(t, &runA); got != portRefused || d.Action == core.Execute {
		t.Errorf("bob's answer to his own hold, on orders = %s, %v; want it refused and the call not run", got, d.Action)
	}
	removeTestFile(t, copied)
	r.b.runsOnce(t, &runB, heldB, "bob")
	r.a.runsOnce(t, &runA, heldA, "alice")
}

// TestAPromotionThatEndedAnswersNothing: bob is promoted to operate orders
// while a call is held there. His answer runs it only while he may: once he
// is revoked it runs nothing, the hold waits for alice, and putting the
// roster of his promotion back changes nothing.
func TestAPromotionThatEndedAnswersNothing(t *testing.T) {
	setup := func(t *testing.T) (*twoPlanes, gateway.OpenedRun, gateway.Disposition) {
		t.Helper()
		r := signedTwoPlanes(t)
		_, token := r.open(t, r.a, projectA, "alice")
		run := r.a.mustResolve(t, token)
		held := r.a.hold(t, &run)
		r.enroll(t, bobOver("operate"))
		return r, run, held
	}
	t.Run("while it stands", func(t *testing.T) {
		r, run, held := setup(t)
		r.a.runsOnce(t, &run, held, "bob")
	})
	gone := twoOperators()
	delete(gone, "bob")
	for name, after := range map[string]grants{"revoked to a reader": twoOperators(), "out of the roster": gone} {
		t.Run(name, func(t *testing.T) {
			r, run, held := setup(t)
			// The plane takes the promotion's roster before it ends.
			r.a.p.poller.Poll()
			promoted := readTestFile(t, r.roster)
			answer := r.a.fileOn(t, held, "bob", r.a.approval(held, "bob"))
			r.enroll(t, after)
			for _, when := range []string{"revoked", "the promotion's roster put back"} {
				if d, got := r.a.call(t, &run); got != portRefused || d.Action == core.Execute {
					t.Errorf("%s: bob's answer = %s, the call %v; want it refused and not run", when, got, d.Action)
				}
				writeTestFile(t, r.roster, promoted)
			}
			removeTestFile(t, answer)
			r.a.runsOnce(t, &run, held, "alice")
		})
	}
	t.Run("another plane took the revocation", func(t *testing.T) {
		r, run, held := setup(t)
		r.a.fileOn(t, held, "bob", r.a.approval(held, "bob"))
		r.withhold(t)
		if d, got := r.a.propose(t, &run); got != portUnavailable || d.Action == core.Execute {
			t.Errorf("bob's answer under a roster below its floor = %s, the call %v; want unavailable and not run", got, d.Action)
		}
		r.enroll(t, twoOperators())
		if d, got := r.a.call(t, &run); got != portRefused || d.Action != core.AwaitApproval {
			t.Errorf("bob's answer once the plane took the revocation = %s, the call %v; want it refused, the hold standing", got, d.Action)
		}
		r.a.runsOnce(t, &run, held, "alice")
	})
}

// TestTwoOperatorsPauseEachOther: alice has paused orders. Neither bob's
// pause file copied over hers, nor a lift by him, by a key in no roster or
// by dave naming billing ends the pause, nor alice's own while no roster
// answers: every call stays blocked. Alice's lift does, from the file those
// were written over.
func TestTwoOperatorsPauseEachOther(t *testing.T) {
	lift := func(who string) func(*testing.T, *twoPlanes) {
		return func(t *testing.T, r *twoPlanes) {
			t.Helper()
			if _, err := pause.RemoveSigned(t.Context(), r.a.pauseFile, "g", signerOf(who)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, c := range []struct {
		name string
		act  func(*testing.T, *twoPlanes)
		want portAnswer
	}{
		{"bob's file copied over it", func(t *testing.T, r *twoPlanes) { writeTestFile(t, r.a.pauseFile, readTestFile(t, r.b.pauseFile)) }, portRefused},
		{"a file for this plane and path of billing, by dave", func(t *testing.T, r *twoPlanes) { writeSignedPause(t, r.a, "dave", projectB) }, portRefused},
		{"bob's lift", lift("bob"), portRefused},
		{"mallory's lift", lift("mallory"), portRefused},
		{"alice's lift, and no roster answers", func(t *testing.T, r *twoPlanes) {
			lift("alice")(t, r)
			r.withhold(t)
		}, portUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := signedTwoPlanes(t)
			_, token := r.open(t, r.a, projectA, "alice")
			run := r.a.mustResolve(t, token)
			paused := pauseAll(t, r.a, "alice")
			r.a.blocked(t, &run)
			c.act(t, r)
			if s := r.a.p.poller.Poll(); pauseAnswerOf(s) != c.want {
				t.Errorf("the pause file reads %s, %q: %s; want %s", s.State(), s.Cause(), s.Detail(), c.want)
			}
			r.a.blocked(t, &run)
			r.enroll(t, twoOperators())
			writeTestFile(t, r.a.pauseFile, paused)
			if s := r.a.p.poller.Poll(); s.State() != pause.Paused {
				t.Fatalf("alice's pause put back reads %s, %q: %s", s.State(), s.Cause(), s.Detail())
			}
			lift("alice")(t, r)
			r.a.hold(t, &run)
		})
	}
}

// TestEachOperatorPausesAtHome: bob pauses billing and lifts it, and orders'
// calls go on throughout.
func TestEachOperatorPausesAtHome(t *testing.T) {
	r := signedTwoPlanes(t)
	_, tokenA := r.open(t, r.a, projectA, "alice")
	_, tokenB := r.open(t, r.b, projectB, "bob")
	runA, runB := r.a.mustResolve(t, tokenA), r.b.mustResolve(t, tokenB)
	pauseAll(t, r.b, "bob")
	r.b.blocked(t, &runB)
	r.a.hold(t, &runA)
	if _, err := pause.RemoveSigned(t.Context(), r.b.pauseFile, "g", signerOf("bob")); err != nil {
		t.Fatal(err)
	}
	r.b.hold(t, &runB)
}

// pauseAll has who pause every call of s, and returns the file, once s's
// plane has read it.
func pauseAll(t *testing.T, s *side, who string) []byte {
	t.Helper()
	global := pause.Entry{ID: "g", Scope: pause.Scope{Kind: pause.ScopeGlobal}, CreatedAt: time.Now().UTC()}
	if _, err := pause.AddSigned(t.Context(), s.pauseFile, global, signerOf(who)); err != nil {
		t.Fatal(err)
	}
	if got := s.p.poller.Poll(); got.State() != pause.Paused {
		t.Fatalf("%s's pause of %s reads %s, %q: %s", who, s.project, got.State(), got.Cause(), got.Detail())
	}
	return readTestFile(t, s.pauseFile)
}
