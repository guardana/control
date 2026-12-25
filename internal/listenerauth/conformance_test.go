package listenerauth_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/listenerauth"
)

const conformanceCases = "../../testdata/ports/listener-authenticator/cases.json"

type conformanceCase struct {
	Rule      string `json:"rule"`
	Case      string `json:"case"`
	Control   bool   `json:"control"`
	Token     string `json:"token"`
	Issuer    string `json:"issuer"`
	Ended     bool   `json:"ended"`
	Now       string `json:"now"`
	State     string `json:"state"`
	Principal string `json:"principal"`
}

func readConformance(t *testing.T) []conformanceCase {
	t.Helper()
	raw, err := os.ReadFile(conformanceCases)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Port   string            `json:"port"`
		Format string            `json:"format"`
		About  string            `json:"about"`
		Cases  []conformanceCase `json:"cases"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		t.Fatal(err)
	}
	if doc.Port != "listener-authenticator" || doc.Format != "0.1" || len(doc.Cases) == 0 {
		t.Fatalf("port %q format %q with %d cases", doc.Port, doc.Format, len(doc.Cases))
	}
	return doc.Cases
}

// conformanceLines are the lines the cases' about member describes: those
// of a token file, and carol's line of the empty token, which no file may
// hold and which is given to the authenticator directly.
func conformanceLines(t *testing.T) []listenerauth.Line {
	t.Helper()
	lines, err := listenerauth.Parse(file(
		line("alice", "alice-first", "2026-07-01T00:00:00Z"),
		line("alice", "alice-second", "2026-08-01T00:00:00Z"),
		line("bob", "bob-only", "2026-06-01T12:00:01Z"),
	))
	if err != nil {
		t.Fatal(err)
	}
	return append(lines, listenerauth.Line{PrincipalID: "carol", Digest: sha256.Sum256(nil), Expires: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)})
}

// issuers are the token files of the other listeners a case may present a
// token of, each naming a principal this listener's file names too.
var issuers = map[string][]byte{
	"tenant-2": file(line("alice", "alice-tenant-2", "2026-08-01T00:00:00Z")),
	"proj-2":   file(line("bob", "bob-proj-2", "2026-08-01T00:00:00Z")),
}

// issuerOf is the listener c's token was issued for, which authenticates it,
// or nil when that is the one under test.
func issuerOf(t *testing.T, c conformanceCase, now time.Time) listenerauth.Authenticator {
	t.Helper()
	if c.Issuer == "" {
		return nil
	}
	raw, ok := issuers[c.Issuer]
	if !ok {
		t.Fatalf("issuer %q", c.Issuer)
	}
	a := authenticator(t, raw, fixed(now))
	if got := a.Authenticate(t.Context(), c.Token); got.State != listenerauth.Authenticated {
		t.Fatalf("the token %s is %s to its own listener, %s", c.Token, got.State, c.Issuer)
	}
	return a
}

// kindUnderTest is the authenticator a case judges, given this listener's own
// and the one that issued the case's token, nil when that is this one.
type kindUnderTest func(own, issuer listenerauth.Authenticator) listenerauth.Authenticator

// caseProblem runs c over the kind and returns how its answer, or whether it
// counted a refusal, differs from what c wants, or "".
func caseProblem(t *testing.T, c conformanceCase, kind kindUnderTest) string {
	t.Helper()
	states := map[string]listenerauth.State{"unavailable": listenerauth.Unavailable, "refused": listenerauth.Refused, "authenticated": listenerauth.Authenticated}
	want, ok := states[c.State]
	if !ok {
		t.Fatalf("state %q", c.State)
	}
	now, err := time.Parse(time.RFC3339, c.Now)
	if err != nil {
		t.Fatal(err)
	}
	own, err := listenerauth.New(conformanceLines(t), fixed(now))
	if err != nil {
		t.Fatal(err)
	}
	a := kind(own, issuerOf(t, c, now))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if c.Ended {
		cancel()
	}
	if got := a.Authenticate(ctx, c.Token); got.State != want || got.PrincipalID != c.Principal {
		return fmt.Sprintf("%+v, want %s naming %q", got, c.State, c.Principal)
	}
	refusals := uint64(0)
	if want == listenerauth.Refused {
		refusals = 1
	}
	if got := a.Status().Refusals; got != refusals {
		return fmt.Sprintf("an answer of %s counts %d refusals, want %d", c.State, got, refusals)
	}
	return ""
}

func TestTheTokenFileKindPassesTheConformanceCases(t *testing.T) {
	for _, c := range readConformance(t) {
		t.Run(c.Rule+"/"+c.Case, func(t *testing.T) {
			if problem := caseProblem(t, c, func(own, _ listenerauth.Authenticator) listenerauth.Authenticator { return own }); problem != "" {
				t.Error(problem)
			}
		})
	}
}

// sharing takes a token this listener refuses where the listener that issued
// it takes it, as a kind keeping one set of verified tokens for every listener
// would.
type sharing struct {
	listenerauth.Authenticator
	issuer listenerauth.Authenticator
}

func (s sharing) Authenticate(ctx context.Context, bearer string) listenerauth.Answer {
	got := s.Authenticator.Authenticate(ctx, bearer)
	if got.State == listenerauth.Refused && s.issuer != nil {
		return s.issuer.Authenticate(ctx, bearer)
	}
	return got
}

// guessing refuses a token it does not know once the call has ended, which
// tells an asker that the tokens it does not refuse are known.
type guessing struct{ listenerauth.Authenticator }

func (g guessing) Authenticate(ctx context.Context, bearer string) listenerauth.Answer {
	got := g.Authenticator.Authenticate(ctx, bearer)
	if got.State != listenerauth.Unavailable {
		return got
	}
	if g.Authenticator.Authenticate(context.WithoutCancel(ctx), bearer).State == listenerauth.Refused {
		return listenerauth.Answer{State: listenerauth.Refused}
	}
	return got
}

// TestTheConformanceCasesRefuseAKindThatIgnoresTheIssuerOrTheEndOfTheCall
// runs the cases over two broken kinds and holds the cases each fails to the
// ones about what it breaks.
func TestTheConformanceCasesRefuseAKindThatIgnoresTheIssuerOrTheEndOfTheCall(t *testing.T) {
	for name, tc := range map[string]struct {
		kind  kindUnderTest
		fails []string
	}{
		"one that takes another listener's tokens": {
			func(own, issuer listenerauth.Authenticator) listenerauth.Authenticator { return sharing{own, issuer} },
			[]string{"alice's token of another tenant's listener", "bob's token of another project's listener", "a token of another tenant's listener, while the call stands"},
		},
		"one that refuses what it cannot judge": {
			func(own, _ listenerauth.Authenticator) listenerauth.Authenticator { return guessing{own} },
			[]string{"the same token, once the call has ended", "a token of another project's listener, once the call has ended"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var failed []string
			for _, c := range readConformance(t) {
				if caseProblem(t, c, tc.kind) != "" {
					failed = append(failed, c.Case)
				}
			}
			if !slices.Equal(failed, tc.fails) {
				t.Errorf("the kind fails %q, want %q", failed, tc.fails)
			}
		})
	}
}
