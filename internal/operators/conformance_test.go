package operators_test

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/operators"
	"github.com/guardana/control/internal/trust"
)

const (
	authenticatorCases = "../../testdata/ports/operator-authenticator/cases.json"
	authorizerCases    = "../../testdata/ports/operator-authorizer/cases.json"
)

var payloadTypes = map[string]string{
	"answer":     "application/vnd.agent-approval-answer+json",
	"route":      "application/vnd.agent-reaction-route+json",
	"roster":     "application/vnd.agent-trust-roster+json",
	"descriptor": "application/vnd.agent-detector-descriptor.v1alpha1+json",
	"review":     "application/vnd.agent-finding-review.v1alpha1+json",
}

// caseActs are the acts a case may name; the empty act is approve.
var caseActs = map[string]operators.Act{"": operators.ActApprove, "approve": operators.ActApprove, "detector": operators.ActDetector,
	"review": operators.ActReview}

// payloadOf is the payload type a statement for act is signed under.
var payloadOf = map[operators.Act]string{operators.ActApprove: "answer", operators.ActDetector: "descriptor", operators.ActReview: "review"}

func caseAct(t *testing.T, name string) operators.Act {
	t.Helper()
	act, ok := caseActs[name]
	if !ok {
		t.Fatalf("act %q", name)
	}
	return act
}

type caseHeader struct {
	Rule    string `json:"rule"`
	Case    string `json:"case"`
	Control bool   `json:"control"`
}

type authnCase struct {
	caseHeader
	Act       string `json:"act"`
	Roster    string `json:"roster"`
	Statement struct {
		Signer      string `json:"signer"`
		KeyID       string `json:"keyId"`
		PayloadType string `json:"payloadType"`
		Alg         string `json:"alg"`
		BodyKeyID   string `json:"bodyKeyId"`
		Tenant      string `json:"tenant"`
		Project     string `json:"project"`
	} `json:"statement"`
	State   string `json:"state"`
	Cause   string `json:"cause"`
	Subject string `json:"subject"`
}

type authzCase struct {
	caseHeader
	Who           string `json:"who"`
	Act           string `json:"act"`
	SignedFor     string `json:"signedFor"`
	Revoke        string `json:"revoke"`
	Roster        string `json:"roster"`
	Veto          string `json:"veto"`
	OnUnavailable string `json:"on_unavailable"`
	Tenant        string `json:"tenant"`
	Project       string `json:"project"`
	State         string `json:"state"`
	Cause         string `json:"cause"`
	Level         string `json:"level"`
}

// readCases decodes a conformance file strictly into cases, refusing a port
// other than port, and returns each case's header.
func readCases[C any](t *testing.T, path, port string, header func(C) caseHeader) []C {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: the repository's own conformance file
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Port   string `json:"port"`
		Format string `json:"format"`
		About  string `json:"about"`
		Cases  []C    `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	if file.Port != port || file.Format != "0.1" || len(file.Cases) == 0 {
		t.Fatalf("%s names port %q format %q with %d cases", path, file.Port, file.Format, len(file.Cases))
	}
	seen := map[string][2]int{}
	for _, c := range file.Cases {
		h := header(c)
		n := seen[h.Rule]
		if h.Control {
			n[1]++
		} else {
			n[0]++
		}
		seen[h.Rule] = n
	}
	for rule, n := range seen {
		if n[0] == 0 || n[1] == 0 {
			t.Errorf("%s: rule %s has %d cases and %d negative controls", path, rule, n[0], n[1])
		}
	}
	return file.Cases
}

func authnCases(t *testing.T) []authnCase {
	t.Helper()
	return readCases(t, authenticatorCases, "operator-authenticator", func(c authnCase) caseHeader { return c.caseHeader })
}

func authzCases(t *testing.T) []authzCase {
	t.Helper()
	return readCases(t, authorizerCases, "operator-authorizer", func(c authzCase) caseHeader { return c.caseHeader })
}

// caseRoster is the roster a case's port asks and the bounds it asks it
// under. An unavailable one still answers when it is returned, so a port is
// built over a roster it can read, and lose takes its floor away.
func caseRoster(t *testing.T, w *world, name string) (roster trust.Roster, bounds operators.Bounds, lose func()) {
	t.Helper()
	bounds, lose = operators.Bounds{Timeout: 2 * time.Second}, func() {}
	switch name {
	case "":
		return w.roster, bounds, lose
	case "unavailable":
		return w.roster, bounds, func() {
			if err := os.RemoveAll(w.floor); err != nil {
				t.Fatal(err)
			}
		}
	case "silent":
		silent := &fakeRoster{release: make(chan struct{}), deaf: true}
		t.Cleanup(func() { close(silent.release) })
		bounds.Timeout = 50 * time.Millisecond
		return silent, bounds, lose
	}
	t.Fatalf("roster %q", name)
	return nil, bounds, lose
}

func TestEveryAuthenticatorKindPassesTheConformanceCases(t *testing.T) {
	for _, kind := range []operators.AuthenticatorKind{operators.AuthenticatorRoster} {
		for _, c := range authnCases(t) {
			t.Run(string(kind)+"/"+c.Rule+"/"+c.Case, func(t *testing.T) {
				got := runAuthnCase(t, kind, c, statementOf(t, c), func(r trust.Roster) trust.Roster { return r })
				if problem := authnProblem(got, c); problem != "" {
					t.Error(problem)
				}
			})
		}
	}
}

// runAuthnCase authenticates env, the statement of c, over the roster c names
// as through makes the port see it.
func runAuthnCase(t *testing.T, kind operators.AuthenticatorKind, c authnCase, env operators.Envelope, through func(trust.Roster) trust.Roster) operators.Authentication {
	t.Helper()
	roster, bounds, lose := caseRoster(t, newWorld(t, standard()), c.Roster)
	a, err := operators.NewAuthenticator(kind, through(roster), bounds)
	if err != nil {
		t.Fatal(err)
	}
	lose()
	return a.Authenticate(t.Context(), caseAct(t, c.Act), env)
}

// authnProblem is how got differs from what c wants, or "". An authenticated
// body is held to the tenant and project c's statement names, which is where
// a consumer reads that the statement is of another one.
func authnProblem(got operators.Authentication, c authnCase) string {
	states := map[string]operators.AuthState{"unavailable": operators.AuthUnavailable, "refused": operators.AuthRefused, "authenticated": operators.AuthAuthenticated}
	want, ok := states[c.State]
	if !ok || got.State() != want || string(got.Cause()) != c.Cause || got.Subject() != c.Subject {
		return fmt.Sprintf("= state %d cause %q subject %q, want %s %q %q", got.State(), got.Cause(), got.Subject(), c.State, c.Cause, c.Subject)
	}
	if want != operators.AuthAuthenticated {
		if body := got.Body(); len(body) != 0 {
			return fmt.Sprintf("a statement that is %s hands back the body %s", c.State, body)
		}
		return ""
	}
	var scope struct{ Tenant, Project string }
	if err := json.Unmarshal(got.Body(), &scope); err != nil {
		return fmt.Sprintf("the body handed back is %q: %v", got.Body(), err)
	}
	if scope.Tenant != c.Statement.Tenant || scope.Project != c.Statement.Project {
		return fmt.Sprintf("the body handed back names %q/%q, want %q/%q", scope.Tenant, scope.Project, c.Statement.Tenant, c.Statement.Project)
	}
	return ""
}

// guessingRoster is a roster that answers a key it did not name while it was
// up as unknown when it is unavailable, which tells an asker that the others
// are named.
type guessingRoster struct {
	trust.Roster
	stranger string
	unknown  trust.Answer
}

func (g guessingRoster) Lookup(ctx context.Context, keyID string) trust.Answer {
	a := g.Roster.Lookup(ctx, keyID)
	if a.State() == trust.StateUnavailable && keyID == g.stranger {
		return g.unknown
	}
	return a
}

// TestTheAuthenticatorCasesRefuseAKindThatGuesses runs the cases over a kind
// that refuses a stranger while it cannot ask, and holds the cases it fails to
// the foreign one alone.
func TestTheAuthenticatorCasesRefuseAKindThatGuesses(t *testing.T) {
	stranger := idOf("dave")
	unknown := newWorld(t, standard()).roster.Lookup(t.Context(), stranger)
	if unknown.State() != trust.StateUnknownKey {
		t.Fatalf("dave's key is in state %d, want unknown", unknown.State())
	}
	var failed []string
	for _, c := range authnCases(t) {
		got := runAuthnCase(t, operators.AuthenticatorRoster, c, statementOf(t, c), func(r trust.Roster) trust.Roster {
			return guessingRoster{Roster: r, stranger: stranger, unknown: unknown}
		})
		if authnProblem(got, c) != "" {
			failed = append(failed, c.Case)
		}
	}
	if want := []string{"the same answer under a roster that is unavailable"}; !slices.Equal(failed, want) {
		t.Errorf("the guessing kind fails %q, want %q", failed, want)
	}
}

// TestTheAuthenticatorCasesRefuseARunnerThatDropsTheScope signs each
// authenticated statement that names a tenant without it, as a runner that
// ignores the member would, and requires the case to fail.
func TestTheAuthenticatorCasesRefuseARunnerThatDropsTheScope(t *testing.T) {
	ran := 0
	for _, c := range authnCases(t) {
		if c.Statement.Tenant == "" || c.State != "authenticated" {
			continue
		}
		ran++
		bare := c
		bare.Statement.Tenant, bare.Statement.Project = "", ""
		got := runAuthnCase(t, operators.AuthenticatorRoster, c, statementOf(t, bare), func(r trust.Roster) trust.Roster { return r })
		if authnProblem(got, c) == "" {
			t.Errorf("%s: %s passes over a statement naming no tenant", c.Rule, c.Case)
		}
	}
	if ran == 0 {
		t.Fatal("no authenticated case names a tenant")
	}
}

func statementOf(t *testing.T, c authnCase) operators.Envelope {
	t.Helper()
	s := c.Statement
	or := func(v, d string) string {
		if v == "" {
			return d
		}
		return v
	}
	pt, ok := payloadTypes[or(s.PayloadType, "answer")]
	if !ok {
		t.Fatalf("payload type %q", s.PayloadType)
	}
	members := map[string]any{"alg": or(s.Alg, "ed25519"), "keyId": idOf(or(s.BodyKeyID, s.Signer))}
	for name, v := range map[string]string{"tenant": s.Tenant, "project": s.Project} {
		if v != "" {
			members[name] = v
		}
	}
	body := answerWith(t, s.Signer, members).Payload
	return sign(t, pt, body, s.Signer, idOf(or(s.KeyID, s.Signer)))
}

func TestEveryAuthorizerKindPassesTheConformanceCases(t *testing.T) {
	for _, kind := range []operators.AuthorizerKind{operators.AuthorizerRoster} {
		for _, c := range authzCases(t) {
			t.Run(string(kind)+"/"+c.Rule+"/"+c.Case, func(t *testing.T) {
				got := runAuthzCase(t, kind, c, func(z operators.Authorizer) operators.Authorizer { return z })
				if problem := authzProblem(got, c); problem != "" {
					t.Error(problem)
				}
			})
		}
	}
}

// runAuthzCase authorizes c's act by the kind, as through wraps it, under the
// veto c names.
func runAuthzCase(t *testing.T, kind operators.AuthorizerKind, c authzCase, through func(operators.Authorizer) operators.Authorizer) operators.Permission {
	t.Helper()
	w := newWorld(t, standard())
	who := authenticatedFor(t, w, c.Who, caseAct(t, cmp.Or(c.SignedFor, c.Act)))
	roster, bounds, lose := caseRoster(t, w, c.Roster)
	z, err := operators.NewAuthorizer(kind, roster, bounds)
	if err != nil {
		t.Fatal(err)
	}
	z = through(z)
	ctx := t.Context()
	var v *fakeVeto
	if c.Veto != "" {
		z, v, ctx = withCaseVeto(t, z, c)
	}
	if c.Revoke != "" {
		revoke(t, w, c.Revoke)
	}
	lose()
	got := z.Authorize(ctx, who, operators.Request{Act: caseAct(t, c.Act), Tenant: c.Tenant, Project: c.Project})
	if c.Veto == "deadline" {
		askedLive(t, v)
	}
	return got
}

// authzProblem is how got differs from what c wants, or "".
func authzProblem(got operators.Permission, c authzCase) string {
	states := map[string]operators.PermState{"unavailable": operators.PermUnavailable, "denied": operators.PermDenied, "permitted": operators.PermPermitted}
	levels := map[string]trust.Level{"": trust.LevelNone, "read": trust.LevelRead, "operate": trust.LevelOperate, "admin": trust.LevelAdmin}
	want, ok := states[c.State]
	if !ok || got.State() != want || string(got.Cause()) != c.Cause || got.Grant().Level != levels[c.Level] {
		return fmt.Sprintf("= state %d cause %q level %s, want %s %q %q", got.State(), got.Cause(), got.Grant().Level, c.State, c.Cause, c.Level)
	}
	return ""
}

// guessingAuthorizer answers from the roster it held before where the one it
// asks now is unavailable, when that answer is the state it guesses.
type guessingAuthorizer struct {
	operators.Authorizer
	held    operators.Authorizer
	guesses operators.PermState
}

func (g guessingAuthorizer) Authorize(ctx context.Context, who operators.Authentication, req operators.Request) operators.Permission {
	p := g.Authorizer.Authorize(ctx, who, req)
	if p.State() == operators.PermUnavailable {
		if before := g.held.Authorize(ctx, who, req); before.State() == g.guesses {
			return before
		}
	}
	return p
}

// TestTheAuthorizerCasesRefuseAKindThatGuesses runs the cases over a kind that
// denies what the roster it held granted nobody, and one that permits what it
// granted, while the roster is unavailable, and holds the cases each fails to
// the ones that say so.
func TestTheAuthorizerCasesRefuseAKindThatGuesses(t *testing.T) {
	for name, tc := range map[string]struct {
		guesses operators.PermState
		fails   []string
	}{
		"denies": {operators.PermDenied, []string{
			"alice on another tenant, under a roster that is unavailable",
			"alice on another project, under a roster that is unavailable",
			"alice on another tenant, under a roster that never answers",
		}},
		"permits": {operators.PermPermitted, []string{"alice on her project, under a roster that is unavailable"}},
	} {
		t.Run(name, func(t *testing.T) {
			held := authorizer(t, newWorld(t, standard()).roster, operators.Bounds{})
			var failed []string
			for _, c := range authzCases(t) {
				got := runAuthzCase(t, operators.AuthorizerRoster, c, func(z operators.Authorizer) operators.Authorizer {
					return guessingAuthorizer{Authorizer: z, held: held, guesses: tc.guesses}
				})
				if authzProblem(got, c) != "" {
					failed = append(failed, c.Case)
				}
			}
			if !slices.Equal(failed, tc.fails) {
				t.Errorf("the guessing kind fails %q, want %q", failed, tc.fails)
			}
		})
	}
}

// authenticatedFor is signer's statement for act authenticated under w's
// roster.
func authenticatedFor(t *testing.T, w *world, signer string, act operators.Act) operators.Authentication {
	t.Helper()
	members := map[string]any{"alg": "ed25519", "keyId": idOf(signer)}
	body := answerWith(t, signer, members).Payload
	env := sign(t, payloadTypes[payloadOf[act]], body, signer, idOf(signer))
	who := authenticator(t, w.roster, operators.Bounds{}).Authenticate(t.Context(), act, env)
	if who.State() != operators.AuthAuthenticated {
		t.Fatalf("%s's statement for %s was not authenticated: %q", signer, act, who.Cause())
	}
	return who
}

// revoke replaces w's roster by one at serial 2 without subject.
func revoke(t *testing.T, w *world, subject string) {
	t.Helper()
	var keep []any
	for _, e := range standard() {
		if e.(map[string]any)["subject"] != subject {
			keep = append(keep, e)
		}
	}
	w.write(t, 2, keep)
}

// askedLive fails a case whose caller deadline passed before the veto was
// asked, which would test the check before the call instead of the call.
func askedLive(t *testing.T, v *fakeVeto) {
	t.Helper()
	if v.asked.Load() != 1 || !v.live.Load() {
		t.Errorf("the veto was asked %d times, live %t: the caller's deadline did not pass while it was asked", v.asked.Load(), v.live.Load())
	}
}

// withCaseVeto puts the case's veto after z, and returns it and the context
// the case authorizes under: one the veto cancels, or one whose deadline
// passes before the veto's own timeout, when the case says so.
func withCaseVeto(t *testing.T, z operators.Authorizer, c authzCase) (operators.Authorizer, *fakeVeto, context.Context) {
	t.Helper()
	v := &fakeVeto{}
	ctx := t.Context()
	switch c.Veto {
	case "none":
		v.answer = operators.NoObjection()
	case "objects":
		v.answer = operators.Objects()
	case "zero":
	case "silent":
		v.release = make(chan struct{})
		t.Cleanup(func() { close(v.release) })
	case "cancels":
		v.answer = operators.Objects()
		v.release = make(chan struct{})
		t.Cleanup(func() { close(v.release) })
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		v.cancel = cancel
	case "deadline":
		v.answer = operators.Objects()
		v.release = make(chan struct{})
		t.Cleanup(func() { close(v.release) })
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 20*time.Millisecond)
		t.Cleanup(cancel)
	default:
		t.Fatalf("veto %q", c.Veto)
	}
	on, err := operators.ParseOnUnavailable(c.OnUnavailable)
	if err != nil {
		t.Fatal(err)
	}
	out, err := operators.WithVeto(z, v, on, operators.Bounds{Timeout: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	return out, v, ctx
}
