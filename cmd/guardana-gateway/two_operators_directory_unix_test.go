//go:build unix

package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stoplist"
	"github.com/guardana/control/internal/reaction/stopwrite"
	"github.com/guardana/control/internal/runs"
)

// directoryTwoPlanes is the two planes under the directory authority, which
// authenticates nobody: one runs directory between them, and each its own
// approvals, pause file, and stop list, whose lifts alice's key signs on
// orders and bob's on billing.
func directoryTwoPlanes(t *testing.T) *twoPlanes {
	t.Helper()
	home := newTree(t)
	shared := filepath.Join(home.dir, "runs")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	admin, err := runs.InitAdmin(t.Context(), shared)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	return &twoPlanes{admin: admin, a: directorySide(t, home, projectA, "alice", shared), b: directorySide(t, newTree(t), projectB, "bob", shared)}
}

func directorySide(t *testing.T, tr tree, project, who, runsAt string) *side {
	t.Helper()
	s := &side{tree: tr, project: project,
		pauseFile: filepath.Join(tr.dir, "pause", "pause.json"), list: filepath.Join(tr.dir, "stops", stoplist.FileName)}
	for _, sub := range []string{recordsDir, holdsDir, "pause", "stops"} {
		if err := os.Mkdir(filepath.Join(tr.dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	s.initPause(t, project)
	route := readRouteDocument(t, `{"kind":"reaction-route/v1alpha4","route_id":"`+fixtureRouteID+`","serial":1,"tenant_id":"acme","project_id":"`+project+
		`","lift_public_key":"`+base64.StdEncoding.EncodeToString(signedTestPublic(who))+`","rules":[{"procedure_id":"refund","version":"3","digest":"`+
		fixtureProcedure+`","rule_id":"`+fixtureRule+`","rule_version":"1","scope":"run","expires_seconds":3600}]}`)
	writeRouteFile(t, tr.dir, route, routeSigningKey(), routeSigningKey().Public().(ed25519.PublicKey))
	if err := policystate.InitRoute(t.Context(), filepath.Join(tr.dir, "routefloor"), fixtureRouteID); err != nil {
		t.Fatal(err)
	}
	if _, err := stopwrite.Init(t.Context(), filepath.Dir(s.list), route, time.Now()); err != nil {
		t.Fatal(err)
	}
	s.configure(t, [][2]string{{"project_id: orders", "project_id: " + project},
		{"authority: memory\n", "authority: directory\n  dir: " + recordsDir + "\n  hold_journal_dir: " + holdsDir + "\n"}},
		"pause:\n  file: pause/pause.json\n  poll_interval: 5s\nruns:\n  dir: "+runsAt+"\nreaction:\n  route: route.json\n"+
			"  public_key: route.pub\n  floor_dir: routefloor\n  stops: stops\n  poll_interval: 5s\n")
	s.build(t)
	return s
}

// initPause starts s's unsigned pause file anew, pausing nothing in project.
func (s *side) initPause(t *testing.T, project string) {
	t.Helper()
	if err := os.RemoveAll(s.pauseFile); err != nil {
		t.Fatal(err)
	}
	if _, err := pause.Init(t.Context(), s.pauseFile, pause.Tenancy{Tenant: "acme", Project: project}); err != nil {
		t.Fatal(err)
	}
}

// openClaim opens an unsigned run of s's listener naming project.
func (r *twoPlanes) openClaim(t *testing.T, s *side, project string) (runs.Record, string) {
	t.Helper()
	l := s.p.cfg.Listener
	rec, token, err := r.admin.Open(t.Context(), runs.OpenRequest{TTL: time.Hour, Now: time.Now(), Who: runs.Identity{ProjectID: project,
		TenantID: "acme", PrincipalType: l.PrincipalType, PrincipalID: l.PrincipalID, AgentID: l.AgentID}})
	if err != nil {
		t.Fatal(err)
	}
	return rec, token
}

// claims files who's approval of the held call in s's approvals directory,
// where any who may write is taken at its word, and returns the record.
func (s *side) claims(t *testing.T, held gateway.Disposition, who string) string {
	t.Helper()
	records := filepath.Join(s.dir, recordsDir)
	a, err := approvals.OpenApprover(records)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Answer(t.Context(), held.Pending.ApprovalID, controlv1.ApprovalState_APPROVAL_STATE_APPROVED, who, "", time.Now())
	if err := errors.Join(err, a.Close()); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(records, held.Pending.ApprovalID+".1-answered.rec")
}

// TestUnderDirectoryAClaimOfTheOtherProjectAnswersNoHold: a claim naming
// billing in the place of the one orders' hold waits for, and one that
// cannot be read, run nothing; the claim naming orders runs the call once.
// Who made that claim is not judged: this authority takes what the
// directory's writer says, so one under bob's name runs it too.
func TestUnderDirectoryAClaimOfTheOtherProjectAnswersNoHold(t *testing.T) {
	for _, c := range []struct {
		name  string
		spoil func(t *testing.T, record string)
		want  portAnswer
	}{
		{"naming billing", func(t *testing.T, record string) {
			rewriteRecord(t, record, [2]string{`"project":"orders"`, `"project":"billing"`})
		}, portRefused},
		{"not readable", func(t *testing.T, record string) { writeTestFile(t, record, []byte("junk")) }, portNone},
	} {
		for _, who := range []string{"alice", "bob"} {
			t.Run(c.name+", by "+who, func(t *testing.T) {
				r := directoryTwoPlanes(t)
				_, token := r.openClaim(t, r.a, projectA)
				run := r.a.mustResolve(t, token)
				held := r.a.hold(t, &run)
				record := r.a.claims(t, held, who)
				own := readTestFile(t, record)
				c.spoil(t, record)
				if d, got := r.a.call(t, &run); got != c.want || d.Action != core.Block {
					t.Errorf("the claim = %s, the call %v %v; want %s and the call blocked", got, d.Action, d.Decision.GetReasonCodes(), c.want)
				}
				writeTestFile(t, record, own)
				d, got := r.a.call(t, &run)
				if got != portTaken {
					t.Fatalf("the claim naming orders = %s, %v %v; want the call run", got, d.Action, d.Decision.GetReasonCodes())
				}
				closeExecution(t, r.a.p, d)
				if again, _ := r.a.call(t, &run); again.Action == core.Execute {
					t.Error("one claim ran the call twice")
				}
			})
		}
	}
}

// TestUnderDirectoryAPauseFileOfTheOtherProjectLiftsNothing: orders is
// paused. Billing's file in its place, copied from there or started here,
// and no file at all leave every call blocked; the lift made in orders' own
// file lets them on.
func TestUnderDirectoryAPauseFileOfTheOtherProjectLiftsNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(*testing.T, *twoPlanes)
		want portAnswer
	}{
		{"billing's copied over it", func(t *testing.T, r *twoPlanes) { writeTestFile(t, r.a.pauseFile, readTestFile(t, r.b.pauseFile)) }, portRefused},
		{"one naming billing", func(t *testing.T, r *twoPlanes) { r.a.initPause(t, projectB) }, portRefused},
		{"none", func(t *testing.T, r *twoPlanes) { removeTestFile(t, r.a.pauseFile) }, portUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := directoryTwoPlanes(t)
			_, token := r.openClaim(t, r.a, projectA)
			run := r.a.mustResolve(t, token)
			r.a.hold(t, &run)
			global := pause.Entry{ID: "g", Scope: pause.Scope{Kind: pause.ScopeGlobal}, CreatedAt: time.Now().UTC()}
			if err := pause.Add(t.Context(), r.a.pauseFile, global); err != nil {
				t.Fatal(err)
			}
			r.a.blocked(t, &run)
			paused := readTestFile(t, r.a.pauseFile)
			c.act(t, r)
			if s := r.a.p.poller.Poll(); pauseAnswerOf(s) != c.want {
				t.Errorf("the pause file reads %s, %q: %s; want %s", s.State(), s.Cause(), s.Detail(), c.want)
			}
			r.a.blocked(t, &run)
			writeTestFile(t, r.a.pauseFile, paused)
			r.a.blocked(t, &run)
			if err := pause.Remove(t.Context(), r.a.pauseFile, "g"); err != nil {
				t.Fatal(err)
			}
			r.a.hold(t, &run)
		})
	}
}

// TestUnderDirectoryATokenCountsForItsOwnProjectAlone: over one unsigned runs
// directory each plane takes the token of a record naming its project and
// refuses the other's. A record that cannot be read counts on neither.
func TestUnderDirectoryATokenCountsForItsOwnProjectAlone(t *testing.T) {
	r := directoryTwoPlanes(t)
	rec, alices := r.openClaim(t, r.a, projectA)
	_, bobs := r.openClaim(t, r.b, projectB)
	for _, c := range []struct {
		s     *side
		what  string
		token string
		cause gateway.RunCause
	}{
		{r.a, "alice's run", alices, ""}, {r.b, "bob's run", bobs, ""},
		{r.a, "bob's token", bobs, gateway.RunOtherIdentity}, {r.b, "alice's token", alices, gateway.RunOtherIdentity},
	} {
		c.s.refusesFor(t, c.what, c.token, c.cause)
	}
	path := filepath.Join(filepath.Dir(r.a.config), "runs", rec.ID+".run.json")
	own := readTestFile(t, path)
	writeTestFile(t, path, []byte("junk"))
	r.a.refusesFor(t, "alice's run, its record not readable", alices, gateway.RunUnreadable)
	r.b.refusesFor(t, "alice's token, its record not readable", alices, gateway.RunUnreadable)
	writeTestFile(t, path, own)
	r.a.refusesFor(t, "alice's run, its record put back", alices, "")
	if err := r.admin.CloseRun(t.Context(), rec.ID, runs.Scope{TenantID: "acme", ProjectID: projectB}, time.Now()); !errors.Is(err, runs.ErrOtherScope) {
		t.Errorf("closing alice's run as billing's = %v; want it refused as another scope's", err)
	}
	r.a.refusesFor(t, "alice's run after that close", alices, "")
	if err := r.admin.CloseRun(t.Context(), rec.ID, runs.Scope{TenantID: "acme", ProjectID: projectA}, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.a.refusesFor(t, "alice's run once closed as orders'", alices, gateway.RunClosed)
}

// refusesFor expects s's plane to refuse token for cause, or with an empty
// cause to take it.
func (s *side) refusesFor(t *testing.T, what, token string, cause gateway.RunCause) {
	t.Helper()
	run, err := s.resolve(t, token)
	var refusal *gateway.RunRefusal
	switch {
	case cause == "":
		if err != nil || run.ID == "" {
			t.Errorf("%s on %s = %v; want it taken", what, s.project, err)
		}
	case !errors.As(err, &refusal) || refusal.Cause != cause || run != (gateway.OpenedRun{}):
		t.Errorf("%s on %s = %+v, %v; want no run and the cause %q", what, s.project, run, err, cause)
	}
}

// liftClaim appends to s's list a lift of run id by who's key, past the
// checks of the writer.
func (s *side) liftClaim(t *testing.T, id, who string) {
	t.Helper()
	list := s.p.stops.poller.Current().AcceptedList()
	through := list.Usage().Lines
	env, err := reaction.SignLift(reaction.Lift{ListID: list.Header().ListID, RouteDigest: s.p.stops.route.Digest(),
		Scope: reaction.ScopeRun, Subject: id, ThroughLine: through}, signedTestKey(who))
	if err != nil {
		t.Fatal(err)
	}
	line, err := reaction.LiftLine{Scope: reaction.ScopeRun, Subject: id, ThroughLine: through, Envelope: env}.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, s.list, append(append(readTestFile(t, s.list), line...), '\n'))
}

// TestUnderDirectoryTheOtherProjectsLiftEndsNoStop: alice's run is stopped
// on orders. A lift by the key billing's route names, billing's own list in
// the place of orders' and no list at all leave every call blocked; the lift
// by the key orders' route names ends the stop.
func TestUnderDirectoryTheOtherProjectsLiftEndsNoStop(t *testing.T) {
	for _, c := range []struct {
		name string
		act  func(t *testing.T, r *twoPlanes, run string)
		want portAnswer
	}{
		{"bob's lift", func(t *testing.T, r *twoPlanes, run string) { r.a.liftClaim(t, run, "bob") }, portRefused},
		{"billing's list", func(t *testing.T, r *twoPlanes, _ string) { writeTestFile(t, r.a.list, readTestFile(t, r.b.list)) }, portRefused},
		{"no list", func(t *testing.T, r *twoPlanes, _ string) { removeTestFile(t, r.a.list) }, portUnavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := directoryTwoPlanes(t)
			rec, token := r.openClaim(t, r.a, projectA)
			run := r.a.mustResolve(t, token)
			r.a.stopRun(t, rec.ID)
			r.a.blocked(t, &run)
			stopped := readTestFile(t, r.a.list)
			c.act(t, r, rec.ID)
			r.a.blocked(t, &run)
			got := stopsAnswerOf(r.a.p.stops.poller.Current())
			if c.want == portRefused {
				got = stopsAnswerOf(reaction.Snapshot{}.Next(r.a.p.stops.route, readTestFile(t, r.a.list), time.Now(), time.Second))
			}
			if got != c.want {
				t.Errorf("the list reads %s; want %s", got, c.want)
			}
			writeTestFile(t, r.a.list, stopped)
			r.a.blocked(t, &run)
			r.a.liftClaim(t, rec.ID, "alice")
			r.a.hold(t, &run)
		})
	}
}
