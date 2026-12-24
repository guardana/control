//go:build unix

package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stopwrite"
	"github.com/guardana/control/internal/runs"
)

// presents expects token to read as want on s's plane, a token not taken to
// give no run at all, and a call of no run to be blocked there.
func (s *side) presents(t *testing.T, what, token string, want portAnswer) {
	t.Helper()
	run, err := s.resolve(t, token)
	if got := runAnswerOf(err); got != want {
		t.Errorf("%s on %s = %s (%v); want %s", what, s.project, got, err, want)
	}
	if want != portTaken {
		if run != (gateway.OpenedRun{}) {
			t.Errorf("%s on %s is not taken and yet gives the run %+v", what, s.project, run)
		}
		s.blocked(t, nil)
	}
}

// TestTwoOperatorsOpenRunsOnOneDirectory: both planes read one runs
// directory. A record naming orders counts there only once alice signed it,
// not bob or a key in no roster, and one naming billing never does, not by
// dave, who may open runs in both. While no roster answers, no run of the
// plane's project counts and one of the other's stays refused.
func TestTwoOperatorsOpenRunsOnOneDirectory(t *testing.T) {
	r := signedTwoPlanes(t)
	open := func(s *side, project, who string) string {
		_, token := r.open(t, s, project, who)
		return token
	}
	alices, bobs := open(r.a, projectA, "alice"), open(r.b, projectB, "bob")
	forged, stranger := open(r.a, projectA, "bob"), open(r.a, projectA, "mallory")
	both := open(r.b, projectB, "dave")

	r.a.presents(t, "alice's run", alices, portTaken)
	r.b.presents(t, "bob's run", bobs, portTaken)
	r.b.presents(t, "dave's run of billing", both, portTaken)
	r.a.presents(t, "bob's record naming orders", forged, portRefused)
	r.a.presents(t, "mallory's record naming orders", stranger, portRefused)
	r.a.presents(t, "bob's token of his own run", bobs, portRefused)
	r.a.presents(t, "dave's token of billing", both, portRefused)
	r.b.presents(t, "alice's token", alices, portRefused)

	r.withhold(t)
	r.a.presents(t, "alice's run, and no roster answers", alices, portUnavailable)
	r.a.presents(t, "bob's record naming orders, and no roster answers", forged, portUnavailable)
	r.a.presents(t, "bob's token of his own run, and no roster answers", bobs, portRefused)
	r.b.presents(t, "bob's run, and no roster answers", bobs, portUnavailable)

	r.enroll(t, twoOperators())
	r.a.presents(t, "alice's run once a roster answers", alices, portTaken)
	r.b.presents(t, "bob's run once a roster answers", bobs, portTaken)

	r.enroll(t, bobOver("operate"))
	r.a.presents(t, "bob's record naming orders while he may", forged, portTaken)
	r.enroll(t, twoOperators())
	r.a.presents(t, "bob's record naming orders once he is revoked", forged, portRefused)
}

// closeBy writes who's signed close over the record of run id, whoever may.
func (r *twoPlanes) closeBy(t *testing.T, id, who string) (openRecord []byte, path string) {
	t.Helper()
	path = filepath.Join(filepath.Dir(filepath.Dir(r.roster)), "runs", runs.RecordsDir, id+".run.json")
	openRecord = readTestFile(t, path)
	if _, _, err := r.admin.CloseSigned(t.Context(), id, time.Now(), runSigner(who), takesAny{}); err != nil {
		t.Fatal(err)
	}
	return openRecord, path
}

// TestTwoOperatorsCloseEachOthersRuns: a close over alice's run admits
// nothing, whoever signed it. Alice's own ends the run, and a close read
// while no roster answers holds the run closed, the open record put back
// included. A key in no roster ends no run: its close is refused and the
// open record put back counts.
//
// A roster key that may not operate orders does end the run for good, since
// the plane does not tell a signer who never might from one who no longer
// may; that costs alice her run and admits nothing.
func TestTwoOperatorsCloseEachOthersRuns(t *testing.T) {
	for _, c := range []struct {
		who            string
		withheld, back bool
		want           portAnswer
	}{
		{who: "alice", want: portTaken},
		{who: "alice", withheld: true, want: portUnavailable},
		{who: "mallory", back: true, want: portRefused},
		{who: "bob", want: portRefused},
	} {
		name := c.who
		if c.withheld {
			name += ", and no roster answers"
		}
		t.Run(name, func(t *testing.T) {
			r := signedTwoPlanes(t)
			rec, token := r.open(t, r.a, projectA, "alice")
			r.a.presents(t, "alice's run", token, portTaken)
			open, path := r.closeBy(t, rec.ID, c.who)
			if c.withheld {
				r.withhold(t)
			}
			_, err := r.a.resolve(t, token)
			var refusal *gateway.RunRefusal
			if !errors.As(err, &refusal) {
				t.Fatalf("the run under %s's close = %v; want it refused", c.who, err)
			}
			if c.want == portTaken {
				if refusal.Cause != gateway.RunClosed {
					t.Errorf("the run under alice's close = %v; want closed", err)
				}
			} else if got := runAnswerOf(err); got != c.want {
				t.Errorf("the run under %s's close = %s (%v); want %s", c.who, got, err, c.want)
			}
			r.a.blocked(t, nil)

			r.enroll(t, twoOperators())
			writeTestFile(t, path, open)
			_, err = r.a.resolve(t, token)
			if c.back != (err == nil) {
				t.Errorf("the open record put back over %s's close = %v; want it counted %v", c.who, err, c.back)
			}
		})
	}
}

// stopRun puts a stop of run id in s's list, as a finding does.
func (s *side) stopRun(t *testing.T, id string) {
	t.Helper()
	at := func(now time.Time) (reaction.Stop, error) {
		stop := stopOf(id, fixtureFinding, now)
		stop.ProjectID = s.project
		return stop, nil
	}
	if _, _, covered, err := stopwrite.AppendFinding(t.Context(), filepath.Dir(s.list), s.p.stops.route, time.Now, at); err != nil || covered {
		t.Fatalf("stopping the run: covered %v, %v", covered, err)
	}
	if got := s.p.stops.poller.Poll(); got.State() != reaction.Stopped {
		t.Fatalf("the list of %s with a stop reads %s, %q: %s", s.project, got.State(), got.Cause(), got.Detail())
	}
}

// liftOf appends to s's list who's lift of run id for the plane, list and
// file of s, naming project, past the checks of the writer.
func (s *side) liftOf(t *testing.T, id, who, project string) {
	t.Helper()
	list := s.p.stops.poller.Current().AcceptedList()
	body, err := reaction.SignedLiftV3{KeyID: policykey.KeyID(signedTestPublic(who)), PlaneID: s.planeID, ListHead: list.Header().Signed.Digest,
		Scope: reaction.ScopeRun, Subject: id, ThroughLine: list.Usage().Lines, TenantID: "acme", Project: project,
		File: s.p.stops.route.Plane().ListFile}.Payload()
	if err != nil {
		t.Fatal(err)
	}
	line, err := reaction.LiftLine{Scope: reaction.ScopeRun, Subject: id, ThroughLine: list.Usage().Lines,
		Envelope: stopSigned(t, who, reaction.SignedLiftPayloadType, body)}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, s.list, append(append(readTestFile(t, s.list), line...), '\n'))
}

// TestTwoOperatorsLiftEachOthersStops: alice's run is stopped on orders. No
// lift by bob, by a key in no roster or by dave naming billing ends the
// stop, nor alice's own while no roster answers: every call stays blocked.
// Alice's lift does, from the list those were appended to.
func TestTwoOperatorsLiftEachOthersStops(t *testing.T) {
	for _, c := range []struct {
		who, project string
		withheld     bool
		want         portAnswer
	}{
		{"bob", projectA, false, portRefused},
		{"mallory", projectA, false, portRefused},
		{"dave", projectB, false, portRefused},
		{"alice", projectA, true, portUnavailable},
	} {
		t.Run(c.who+" of "+c.project, func(t *testing.T) {
			r := signedTwoPlanes(t)
			rec, token := r.open(t, r.a, projectA, "alice")
			run := r.a.mustResolve(t, token)
			r.a.hold(t, &run)
			r.a.stopRun(t, rec.ID)
			r.a.blocked(t, &run)
			stopped := readTestFile(t, r.a.list)
			r.a.liftOf(t, rec.ID, c.who, c.project)
			if c.withheld {
				r.withhold(t)
			}
			if s := r.a.p.stops.poller.Poll(); stopsAnswerOf(s) != c.want {
				t.Errorf("the lift reads %s, %q: %s; want %s", s.State(), s.Cause(), s.Detail(), c.want)
			}
			r.a.blocked(t, &run)
			r.enroll(t, twoOperators())
			writeTestFile(t, r.a.list, stopped)
			r.a.blocked(t, &run)
			r.a.liftOf(t, rec.ID, "alice", projectA)
			r.a.hold(t, &run)
		})
	}
}

// headerOver replaces s's list with a new one holding no stop: who's header
// for the plane, route and file of s, next after the list's own and naming
// project.
func (s *side) headerOver(t *testing.T, who, project string) {
	t.Helper()
	h := s.p.stops.poller.Current().AcceptedList().Header()
	h.ListID = "lst-of-" + who
	h.Signed.KeyID, h.Signed.ProjectID = policykey.KeyID(signedTestPublic(who)), project
	h.Signed.Serial, h.Signed.Previous, h.Signed.Digest = h.Signed.Serial+1, h.Signed.Digest, ""
	body, err := reaction.HeaderBody(h)
	if err != nil {
		t.Fatal(err)
	}
	line, err := reaction.SignedHeaderLine(stopSigned(t, who, reaction.SignedHeaderPayloadType, body))
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, s.list, append(line, '\n'))
}

// TestTwoOperatorsStartEachOthersStopLists: orders' list, which stops
// alice's run, is replaced by an empty one bob signed for it, by billing's
// own, by one naming billing that dave signed, or by alice's next while no
// roster answers. The plane that runs keeps every call blocked, a read that
// starts anew takes none of them, and no plane starts on one. Alice's next
// list, once a roster answers, starts a plane whose calls go on.
func TestTwoOperatorsStartEachOthersStopLists(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(*testing.T, *twoPlanes)
		want portAnswer
	}{
		{"bob's for orders", func(t *testing.T, r *twoPlanes) { r.a.headerOver(t, "bob", projectA) }, portRefused},
		{"mallory's for orders", func(t *testing.T, r *twoPlanes) { r.a.headerOver(t, "mallory", projectA) }, portRefused},
		{"billing's own", func(t *testing.T, r *twoPlanes) { writeTestFile(t, r.a.list, readTestFile(t, r.b.list)) }, portRefused},
		{"dave's naming billing", func(t *testing.T, r *twoPlanes) { r.a.headerOver(t, "dave", projectB) }, portRefused},
		{"alice's, and no roster answers", func(t *testing.T, r *twoPlanes) {
			r.a.headerOver(t, "alice", projectA)
			r.withhold(t)
		}, portUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := signedTwoPlanes(t)
			rec, token := r.open(t, r.a, projectA, "alice")
			run := r.a.mustResolve(t, token)
			r.a.stopRun(t, rec.ID)
			stopped := readTestFile(t, r.a.list)
			c.act(t, r)
			r.a.blocked(t, &run)
			fresh := reaction.Snapshot{}.Next(r.a.p.stops.route, readTestFile(t, r.a.list), time.Now(), time.Second)
			if got := stopsAnswerOf(fresh); got != c.want {
				t.Errorf("the list read anew = %s, %s, %q: %s; want %s", got, fresh.State(), fresh.Cause(), fresh.Detail(), c.want)
			}
			if err := r.a.p.close(); err != nil {
				t.Fatal(err)
			}
			if _, err := buildOneAccount(t, r.a.tree); err == nil {
				t.Error("a plane started on the list")
			}
			r.enroll(t, twoOperators())
			writeTestFile(t, r.a.list, stopped)
			r.a.build(t)
			r.a.blocked(t, &run)
			r.a.headerOver(t, "alice", projectA)
			if err := r.a.p.close(); err != nil {
				t.Fatal(err)
			}
			r.a.build(t)
			r.a.hold(t, &run)
		})
	}
}

// TestEachOperatorLiftsAtHome: bob's run on billing is stopped and bob's own
// lift ends the stop.
func TestEachOperatorLiftsAtHome(t *testing.T) {
	r := signedTwoPlanes(t)
	rec, token := r.open(t, r.b, projectB, "bob")
	run := r.b.mustResolve(t, token)
	r.b.stopRun(t, rec.ID)
	r.b.blocked(t, &run)
	r.b.liftOf(t, rec.ID, "bob", projectB)
	r.b.hold(t, &run)
}
