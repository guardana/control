//go:build unix

package main

import (
	"crypto/ed25519"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/pause/signedpause"
	"github.com/guardana/control/internal/policykey"
	"github.com/guardana/control/internal/policystate"
	"github.com/guardana/control/internal/reaction"
	"github.com/guardana/control/internal/reaction/stopwrite"
	"github.com/guardana/control/internal/runs"
	"github.com/guardana/control/internal/runs/signedruns"
	"github.com/guardana/control/internal/trust"
)

// actAnswer is what a plane made of an act: the three answers of the
// operator ports, whatever kind serves them, or none of them.
type actAnswer string

const (
	actTaken       actAnswer = "authenticated"
	actRefused     actAnswer = "refused"
	actUnavailable actAnswer = "unavailable"
	actNone        actAnswer = "no answer of the ports"
)

// ordersRun and billingRun are the identities of the runs alice and bob
// open, each in the project it operates.
var (
	ordersRun  = who
	billingRun = besideWho["another project"]
)

// twoOperatorsTree is signedTree over a roster in which alice operates
// orders, bob operates billing and reads orders, and dave administers both,
// with the ports of the plane of orders over it.
type twoOperatorsTree struct {
	signedTree
	floor  string
	serial int64
	authn  operators.Authenticator
	authz  operators.Authorizer
}

// levels is a roster's operators: each one's level by "tenant project".
type levels map[string]map[string]string

func bothOperators() levels {
	return levels{
		"alice": {"acme orders": "operate", "tenant-1 proj-1": "operate"},
		"bob":   {"acme billing": "operate", "acme orders": "read", "tenant-1 proj-1": "read"},
		"dave":  {"acme orders": "admin", "acme billing": "admin"},
	}
}

func promotedBob() levels {
	g := bothOperators()
	g["bob"]["acme orders"] = "operate"
	return g
}

func newTwoOperators(t *testing.T) *twoOperatorsTree {
	t.Helper()
	tr := &twoOperatorsTree{signedTree: newSignedTree(t), floor: newFloor(t, "roster-a"), serial: 1}
	tr.enroll(t, bothOperators())
	r, err := trust.Open(t.Context(), trust.Config{Kind: trust.KindFile, Root: seeded(0x7e).Public().(ed25519.PublicKey),
		RosterID: "roster-a", Path: tr.judge[1], FloorDir: tr.floor, Clock: time.Now})
	if err != nil {
		t.Fatal(err)
	}
	if tr.authn, err = operators.NewAuthenticator(operators.AuthenticatorRoster, r, operators.Bounds{}); err != nil {
		t.Fatal(err)
	}
	if tr.authz, err = operators.NewAuthorizer(operators.AuthorizerRoster, r, operators.Bounds{}); err != nil {
		t.Fatal(err)
	}
	return tr
}

// enroll puts a roster of g at the next serial in place.
func (tr *twoOperatorsTree) enroll(t *testing.T, g levels) {
	t.Helper()
	tr.serial++
	tr.writeRoster(t, g, time.Now().UTC().Truncate(time.Second))
}

func (tr *twoOperatorsTree) writeRoster(t *testing.T, g levels, issued time.Time) {
	t.Helper()
	var keys []any
	for name, over := range g {
		var held []any
		for scope, level := range over {
			tenant, project, _ := strings.Cut(scope, " ")
			held = append(held, map[string]any{"tenant": tenant, "project": project, "level": level})
		}
		pub := signedKey(name).Public().(ed25519.PublicKey)
		keys = append(keys, map[string]any{"keyId": policykey.KeyID(pub), "alg": "ed25519", "role": "operator", "subject": name,
			"publicKey": policykey.FormatPublic(pub), "grants": held})
	}
	source, err := canon.Canonicalize(map[string]any{"kind": trust.DocumentKind, "rosterId": "roster-a", "serial": tr.serial, "keys": keys})
	if err != nil {
		t.Fatal(err)
	}
	env, _, err := trust.SignDocument(source, issued, time.Hour, seeded(0x7e))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := trust.MarshalFile(env)
	if err != nil {
		t.Fatal(err)
	}
	writeFixture(t, tr.judge[1], string(raw))
}

// withhold leaves the commands and the plane without a roster to judge by:
// the file is gone, and the floor stands above the roster the plane holds.
func (tr *twoOperatorsTree) withhold(t *testing.T) {
	t.Helper()
	tr.serial++
	if _, err := policystate.RaiseAuthority(t.Context(), tr.floor, "roster-a", tr.serial, "sha256:"+strings.Repeat("0", 64)); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(tr.judge[1]); err != nil {
		t.Fatal(err)
	}
}

// as is the flags of a command name signs, judging with the tree's roster.
func (tr *twoOperatorsTree) as(name string) []string {
	return append([]string{"--key", tr.keys[name]}, tr.judge...)
}

// refusesAndLeaves runs a command that has to fail and to leave dir as it was.
func refusesAndLeaves(t *testing.T, what, dir string, args ...string) {
	t.Helper()
	before := snapshot(t, dir)
	if code, stdout, stderr := invoke(t, args...); code == exitOK || stderr == "" {
		t.Errorf("%s answered %d, %q, %q; want it refused, saying why", what, code, stdout, stderr)
	}
	if after := snapshot(t, dir); after != before {
		t.Errorf("%s was refused and yet changed the directory:\n%s\nwas\n%s", what, after, before)
	}
}

// done runs a command that has to succeed and returns what it printed.
func done(t *testing.T, what string, args ...string) string {
	t.Helper()
	code, stdout, stderr := invoke(t, args...)
	if code != exitOK {
		t.Fatalf("%s answered %d, %q, %q; want it done", what, code, stdout, stderr)
	}
	return stdout
}

// runsPlane is the plane of orders over the signed runs directory dir.
func (tr *twoOperatorsTree) runsPlane(t *testing.T, dir string) *runs.Plane {
	t.Helper()
	j, err := signedruns.New(tr.authn, tr.authz, "acme", "orders")
	if err != nil {
		t.Fatal(err)
	}
	p, err := runs.OpenSignedPlane(dir, runs.SignedOptions{Judge: j, PlaneOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	return p
}

// presents expects the plane of orders to read token as want, and to give no
// run for a token it does not take.
func presents(t *testing.T, p *runs.Plane, what, token string, want actAnswer) {
	t.Helper()
	run, err := p.Resolve(t.Context(), token, ordersRun, time.Now())
	got := actNone
	switch {
	case err == nil:
		got = actTaken
	case errors.Is(err, runs.ErrAuthority):
		got = actUnavailable
	case errors.Is(err, runs.ErrUnauthenticated), errors.Is(err, runs.ErrUnauthorized), errors.Is(err, runs.ErrOtherScope):
		got = actRefused
	}
	if got != want || (want != actTaken && run != (runs.Run{})) {
		t.Errorf("%s = %s, %+v (%v); want %s", what, got, run, err, want)
	}
}

// pausePlane is the plane of orders' reader of the pause file at path, which
// has to be one it takes.
func (tr *twoOperatorsTree) pausePlane(t *testing.T, path string) *pause.Poller {
	t.Helper()
	floor := filepath.Join(t.TempDir(), "pausefloor")
	if err := policystate.InitPause(t.Context(), floor, "acme", "orders"); err != nil {
		t.Fatal(err)
	}
	j, err := signedpause.New(tr.authn, tr.authz, "plane-a", "acme", "orders", path, floor)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pause.Open(pause.Options{Path: path, Interval: 5 * time.Second, Clock: time.Now, Judge: j, PlaneOwned: true})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// reads expects the plane to read its pause file as want now, and as state
// where it takes the file; one it does not take is unknown, never clear.
func reads(t *testing.T, p *pause.Poller, what string, want actAnswer, state pause.State) {
	t.Helper()
	s := p.Poll()
	got := actNone
	switch {
	case s.State() != pause.Unknown:
		got = actTaken
	case s.Cause() == pause.CauseAuthority:
		got = actUnavailable
	case s.Cause() == pause.CauseUnauthenticated, s.Cause() == pause.CauseUnauthorized, s.Cause() == pause.CauseOtherScope:
		got = actRefused
	}
	if got != want || s.State() != state {
		t.Errorf("%s reads %s, %s, %q: %s; want %s, %s", what, got, s.State(), s.Cause(), s.Detail(), want, state)
	}
}

// appendRouteStop stops the tree's open run under its route.
func (tr stopTree) appendRouteStop(t *testing.T) {
	t.Helper()
	at := func(now time.Time) (reaction.Stop, error) {
		created := now.UTC().Truncate(time.Second)
		return reaction.Stop{EntryID: reaction.EntryID("f-1"), TenantID: "acme", ProjectID: "orders", Scope: reaction.ScopeRun,
			Subject: tr.open, RunID: tr.open, FindingID: "f-1", ProcedureID: "refund", ProcedureVersion: "1", ProcedureDigest: stopProcDigest,
			RuleID: "REPEATED_DENIAL", RuleVersion: "2", CreatedAt: created, ExpiresAt: created.Add(10 * time.Minute)}, nil
	}
	if _, _, covered, err := stopwrite.AppendFinding(t.Context(), tr.stops, tr.parsed, time.Now, at); err != nil || covered {
		t.Fatalf("stopping the run: covered %v, %v", covered, err)
	}
}
