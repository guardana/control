package listenerauth_test

import (
	"bytes"
	"encoding/json"
	"os"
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

// conformanceFile is the token file the cases' about member describes.
func conformanceFile() []byte {
	return file(
		line("alice", "alice-first", "2026-07-01T00:00:00Z"),
		line("alice", "alice-second", "2026-08-01T00:00:00Z"),
		line("bob", "bob-only", "2026-06-01T12:00:01Z"),
	)
}

func TestTheTokenFileKindPassesTheConformanceCases(t *testing.T) {
	states := map[string]listenerauth.State{"unavailable": listenerauth.Unavailable, "refused": listenerauth.Refused, "authenticated": listenerauth.Authenticated}
	for _, c := range readConformance(t) {
		t.Run(c.Rule+"/"+c.Case, func(t *testing.T) {
			now, err := time.Parse(time.RFC3339, c.Now)
			if err != nil {
				t.Fatal(err)
			}
			want, ok := states[c.State]
			if !ok {
				t.Fatalf("state %q", c.State)
			}
			got := authenticator(t, conformanceFile(), fixed(now)).Authenticate(t.Context(), c.Token)
			if got.State != want || got.PrincipalID != c.Principal {
				t.Errorf("%+v, want %s naming %q", got, c.State, c.Principal)
			}
		})
	}
}
