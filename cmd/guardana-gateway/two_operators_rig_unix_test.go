//go:build unix

package main

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/approvals"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/policy/bundle"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/signedstops"
	"github.com/guardana/control/internal/reaction/stoplist"
	"github.com/guardana/control/internal/reaction/stopwrite"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/trust"
)

// The two projects of the one tenant acme. Alice operates projectA and bob
// projectB; bob also reads projectA, dave administers both, and mallory is
// in no roster.
const (
	projectA = "orders"
	projectB = "billing"
)

// portAnswer is what a receiver made of an act: the three answers of the
// operator ports, whatever kind serves them, or none of them. Under the
// directory authority no port is asked: the file's own claim is taken or
// refused, and is unavailable where the file cannot be read.
type portAnswer string

const (
	portTaken       portAnswer = "authenticated"
	portRefused     portAnswer = "refused"
	portUnavailable portAnswer = "unavailable"
	portNone        portAnswer = "no answer of the ports"
)

// grants is a roster's operators: each one's level by project.
type grants map[string]map[string]string

func twoOperators() grants {
	return grants{
		"alice": {projectA: "operate"},
		"bob":   {projectB: "operate", projectA: "read"},
		"dave":  {projectA: "admin", projectB: "admin"},
	}
}

// bobOver is twoOperators with bob holding level over projectA.
func bobOver(level string) grants {
	g := twoOperators()
	g["bob"][projectA] = level
	return g
}

// writeGrants writes the roster roster-a of g at serial to path.
func writeGrants(t *testing.T, path string, serial int64, g grants) trust.Document {
	t.Helper()
	var keys []any
	for name, over := range g {
		var held []any
		for project, level := range over {
			held = append(held, map[string]any{"tenant": "acme", "project": project, "level": level})
		}
		k := signedTestPublic(name)
		keys = append(keys, map[string]any{"keyId": policykey.KeyID(k), "alg": "ed25519", "role": "operator", "subject": name,
			"publicKey": policykey.FormatPublic(k), "grants": held})
	}
	now := time.Now().UTC().Truncate(time.Second)
	body, err := canon.Canonicalize(map[string]any{"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": serial,
		"issuedAt": now.Add(-time.Hour).Format(time.RFC3339), "expiresAt": now.Add(time.Hour).Format(time.RFC3339), "keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	env := trust.Envelope{PayloadType: trust.PayloadType, Payload: body, Signatures: []trust.Signature{{
		KeyID: policykey.KeyID(signedTestPublic("root")), Signature: signAs(t, "root", trust.PayloadType, body)}}}
	raw, err := trust.MarshalFile(env)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, raw)
	doc, err := trust.VerifyDocument(env, signedTestPublic("root"))
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func signAs(t *testing.T, name, payloadType string, body []byte) []byte {
	t.Helper()
	sig, err := bundle.SignBytesAs(payloadType, body, signedTestKey(name))
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// stopSigned is a stop list document of payloadType signed by name.
func stopSigned(t *testing.T, name, payloadType string, body []byte) reaction.Envelope {
	t.Helper()
	return reaction.Envelope{PayloadType: payloadType, Payload: body, Signatures: []reaction.Signature{{
		KeyID: policykey.KeyID(signedTestPublic(name)), Signature: signAs(t, name, payloadType, body)}}}
}

// side is one project's plane and the files it reads.
type side struct {
	tree
	p                *plane
	project, planeID string
	pauseFile, list  string
	calls            int
}

// twoPlanes is projectA's plane and projectB's under the signed authority:
// one roster, one authority floor and one runs directory between them.
type twoPlanes struct {
	a, b           *side
	admin          *runs.Admin
	roster, floors string
	serial         int64
}

func signedTwoPlanes(t *testing.T) *twoPlanes {
	t.Helper()
	home := signedPlaneTree(t, "roster-a", nil, "roster-a")
	r := &twoPlanes{roster: filepath.Join(home.dir, "trust", "roster.json"), floors: filepath.Join(home.dir, "trust", "floors"), serial: 1}
	doc := writeGrants(t, r.roster, r.serial, twoOperators())
	shared := filepath.Join(home.dir, "runs")
	if err := os.Mkdir(shared, 0o700); err != nil {
		t.Fatal(err)
	}
	var err error
	if r.admin, err = runs.InitSignedAdmin(t.Context(), shared); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.admin.Close() })
	other := signedPlaneTree(t, "roster-a", nil)
	placedApart(t)
	r.a = signedSide(t, home, doc, projectA, "plane-a", "alice", home.dir)
	r.b = signedSide(t, other, doc, projectB, "plane-b", "bob", home.dir)
	return r
}

// signedSide lays out and builds the plane planeID of project in tr, whose
// pause file and stop list who signed, over the roster and the runs
// directory in home.
func signedSide(t *testing.T, tr tree, doc trust.Document, project, planeID, who, home string) *side {
	t.Helper()
	s := &side{tree: tr, project: project, planeID: planeID,
		pauseFile: filepath.Join(tr.dir, "pause", "pause.json"), list: filepath.Join(tr.dir, "stops", stoplist.FileName)}
	for _, sub := range []string{"pause", "stops"} {
		if err := os.Mkdir(filepath.Join(tr.dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, err := range []error{
		policystate.InitPause(t.Context(), filepath.Join(tr.dir, "pausefloor"), "acme", project),
		policystate.InitRoute(t.Context(), filepath.Join(tr.dir, "routefloor"), fixtureRouteID),
		policystate.InitStops(t.Context(), filepath.Join(tr.dir, "stopsfloor"), "acme", project),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	writeSignedPause(t, s, who, project)
	route := s.signRoute(t, doc)
	if _, err := stopwrite.InitSigned(t.Context(), filepath.Dir(s.list), route, time.Now(),
		stopwrite.Signer(runSigner(who)), 1); err != nil {
		t.Fatal(err)
	}
	s.configure(t, [][2]string{
		{"project_id: orders", "project_id: " + project}, {"plane_id: plane-a", "plane_id: " + planeID},
		{"root_public_key: trust/", "root_public_key: " + home + "/trust/"}, {"roster: trust/", "roster: " + home + "/trust/"},
		{"floor_dir: trust/", "floor_dir: " + home + "/trust/"},
	}, "pause:\n  file: pause/pause.json\n  floor_dir: pausefloor\n  poll_interval: 5s\nruns:\n  dir: "+home+"/runs\n"+
		"reaction:\n  route: route.json\n  floor_dir: routefloor\n  stops: stops\n  stops_floor_dir: stopsfloor\n  poll_interval: 5s\n")
	s.build(t)
	return s
}

// configure rewrites the fixture configuration to hold every transfer under
// ENFORCE, with edits made and more appended.
func (s *side) configure(t *testing.T, edits [][2]string, more string) {
	t.Helper()
	held := filepath.Join(s.dir, "holding.bundle")
	writeBundle(t, held, holdingDocument)
	writeStatement(t, filepath.Join(s.dir, "policy.statement"), held, time.Now().Truncate(time.Second))
	raw, err := os.ReadFile(s.config)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, e := range append(edits, [2]string{"mode: OBSERVE", "mode: ENFORCE"}, [2]string{"bundle_file: policy.bundle", "bundle_file: holding.bundle"}) {
		if strings.Count(doc, e[0]) != 1 {
			t.Fatalf("the configuration names %q %d times, want once", e[0], strings.Count(doc, e[0]))
		}
		doc = strings.Replace(doc, e[0], e[1], 1)
	}
	writeTestFile(t, s.config, []byte(doc+"\n"+more))
}

func (s *side) build(t *testing.T) {
	t.Helper()
	p, err := buildOneAccount(t, s.tree)
	if err != nil {
		t.Fatalf("the plane of %s: %v", s.project, err)
	}
	s.p = p
}

// writeSignedPause starts s's pause file anew at serial 1, pausing nothing,
// signed by who for project.
func writeSignedPause(t *testing.T, s *side, who, project string) {
	t.Helper()
	if err := os.RemoveAll(s.pauseFile); err != nil {
		t.Fatal(err)
	}
	signer := signerOf(who)
	if err := pause.InitSigned(t.Context(), s.pauseFile,
		pause.Header{KeyID: signer.KeyID, PlaneID: s.planeID, Tenant: "acme", Project: project, Serial: 1}, signer); err != nil {
		t.Fatal(err)
	}
}

// signRoute has dave sign s's route, one rule stopping a run, and returns it
// as taken through doc.
func (s *side) signRoute(t *testing.T, doc trust.Document) reaction.Route {
	t.Helper()
	path := filepath.Join(s.dir, "route.json")
	file, err := signedstops.BindingOf(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := reaction.SignedRouteBody([]byte(`{"kind":"reaction-route/v1alpha3","plane_id":"`+s.planeID+`","route_id":"`+fixtureRouteID+
		`","serial":1,"tenant_id":"acme","project_id":"`+s.project+`","rules":[{"procedure_id":"refund","version":"3","digest":"`+fixtureProcedure+
		`","rule_id":"`+fixtureRule+`","rule_version":"1","scope":"run","expires_seconds":3600}]}`), policykey.KeyID(signedTestPublic("dave")), file)
	if err != nil {
		t.Fatal(err)
	}
	env := stopSigned(t, "dave", reaction.SignedRoutePayloadType, body)
	raw, err := reaction.MarshalRouteFile(env)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, path, raw)
	plane, err := signedstops.PlaneOf(s.planeID, "acme", s.project, path, filepath.Dir(s.list), stoplist.FileName)
	if err != nil {
		t.Fatal(err)
	}
	voucher, err := signedstops.NewRoster(doc, plane)
	if err != nil {
		t.Fatal(err)
	}
	route, err := reaction.VerifySignedRoute(env, voucher)
	if err != nil {
		t.Fatal(err)
	}
	return route
}

// withhold leaves the ports of both planes without an answer: the floor they
// share is raised past the roster they hold, as by a plane that took a newer
// one.
func (r *twoPlanes) withhold(t *testing.T) {
	t.Helper()
	r.serial++
	if _, err := policystate.RaiseAuthority(t.Context(), r.floors, "roster-a", r.serial, "sha256:"+strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
}

// enroll puts a roster of g at the next serial in place, which the ports
// take at their next question.
func (r *twoPlanes) enroll(t *testing.T, g grants) {
	t.Helper()
	r.serial++
	writeGrants(t, r.roster, r.serial, g)
}

// open opens a run of s's listener naming project, its record signed by who.
func (r *twoPlanes) open(t *testing.T, s *side, project, who string) (runs.Record, string) {
	t.Helper()
	id := runs.Identity{ProjectID: project, TenantID: "acme", PrincipalType: s.p.cfg.Listener.PrincipalType,
		PrincipalID: s.p.cfg.Listener.PrincipalID, AgentID: s.p.cfg.Listener.AgentID}
	rec, token, err := r.admin.OpenSigned(t.Context(), runs.OpenRequest{Who: id, TTL: time.Hour, Now: time.Now()}, runSigner(who), takesAny{})
	if err != nil {
		t.Fatal(err)
	}
	return rec, token
}

// resolve presents token to s's plane.
func (s *side) resolve(t *testing.T, token string) (gateway.OpenedRun, error) {
	t.Helper()
	return planeRuns(s.p.cfg, s.p.runsDir).Resolve(t.Context(), token, listenerRunIdentity(s.p.cfg), time.Now())
}

// mustResolve is resolve of a run s's plane has to take.
func (s *side) mustResolve(t *testing.T, token string) gateway.OpenedRun {
	t.Helper()
	run, err := s.resolve(t, token)
	if err != nil {
		t.Fatalf("the run of %s's own operator: %v", s.project, err)
	}
	return run
}

// call is propose on what the pause file and the stop list hold now.
func (s *side) call(t *testing.T, run *gateway.OpenedRun) (gateway.Disposition, portAnswer) {
	t.Helper()
	s.p.poller.Poll()
	s.p.stops.poller.Poll()
	return s.propose(t, run)
}

// propose makes the one transfer again within run, on the pause file and the
// stop list as last read, and says what the plane made of the answers to its
// hold.
func (s *side) propose(t *testing.T, run *gateway.OpenedRun) (gateway.Disposition, portAnswer) {
	t.Helper()
	s.calls++
	env := transferEnvelope(t, fmt.Sprintf("req-hold-%d", s.calls))
	env.ProjectId = s.project
	before := maps.Clone(s.p.pipeline.Stats().Answers)
	d := s.p.pipeline.Admit(t.Context(), gateway.Admission{Envelope: env, Arguments: transferArgs, Run: run})
	after := s.p.pipeline.Stats().Answers
	grew := func(causes ...string) bool {
		for _, c := range causes {
			if after[c] > before[c] {
				return true
			}
		}
		return false
	}
	switch {
	case d.Action == core.Execute:
		return d, portTaken
	case grew(gateway.AnswerAuthnUnavailable, gateway.AnswerAuthzUnavailable):
		return d, portUnavailable
	case grew(gateway.AnswerUnauthenticated, gateway.AnswerUnauthorized, gateway.AnswerOtherHold, gateway.AnswerBatchUnjudged):
		return d, portRefused
	}
	return d, portNone
}

// hold is a call that has to be held, as it is only while the plane is
// neither paused nor stopped.
func (s *side) hold(t *testing.T, run *gateway.OpenedRun) gateway.Disposition {
	t.Helper()
	d, _ := s.call(t, run)
	if d.Action != core.AwaitApproval {
		t.Fatalf("the call on %s is %v %v; want it held for approval", s.project, d.Action, d.Decision.GetReasonCodes())
	}
	return d
}

// blocked is a call the plane has to block.
func (s *side) blocked(t *testing.T, run *gateway.OpenedRun) {
	t.Helper()
	if d, _ := s.call(t, run); d.Action != core.Block {
		t.Errorf("the call on %s is %v; want it blocked", s.project, d.Action)
	}
}

// approval is name's signed approval of the held call, naming s's project.
func (s *side) approval(held gateway.Disposition, name string) approvals.Answer {
	a := answerOf(held, name, approvals.DecisionApprove)
	a.RequestID, a.Project = held.Decision.GetRequestId(), s.project
	return a
}

func pauseAnswerOf(s pause.Snapshot) portAnswer {
	if s.State() != pause.Unknown {
		return portTaken
	}
	switch s.Cause() {
	case pause.CauseUnauthenticated, pause.CauseUnauthorized, pause.CauseOtherScope, pause.CauseOtherFile:
		return portRefused
	case pause.CauseAuthority, pause.CauseMissing:
		return portUnavailable
	}
	return portNone
}

func stopsAnswerOf(s reaction.Snapshot) portAnswer {
	if s.State() != reaction.Unknown {
		return portTaken
	}
	switch s.Cause() {
	case reaction.CauseLift, reaction.CauseUnsigned, reaction.CauseOtherPlane, reaction.CauseRoute:
		return portRefused
	case reaction.CauseUnanswered, stoplist.CauseMissing:
		return portUnavailable
	}
	return portNone
}

func runAnswerOf(err error) portAnswer {
	switch {
	case err == nil:
		return portTaken
	case errors.Is(err, runs.ErrAuthority):
		return portUnavailable
	case errors.Is(err, runs.ErrUnauthenticated), errors.Is(err, runs.ErrUnauthorized), errors.Is(err, runs.ErrOtherScope):
		return portRefused
	}
	return portNone
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a file under the test's own temp dir
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func removeTestFile(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}
