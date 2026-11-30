package mcp_test

import (
	"testing"
)

// TestAListenerWithoutAnAuthenticatorMarksNoCallAuthenticated: the
// configured principal is the envelope's, and no admission names an
// authenticated principal, so a plane over it matches the configured one.
func TestAListenerWithoutAnAuthenticatorMarksNoCallAuthenticated(t *testing.T) {
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			r := newRig(t, k.kind, rigOptions{})
			if _, err := callTool(t, r.connect(t, "agent-a"), "read_file", map[string]any{"path": "/x"}); err != nil {
				t.Fatal(err)
			}
			adm := r.pipe.admitted()
			if len(adm) != 1 {
				t.Fatalf("%d admissions", len(adm))
			}
			if adm[0].a.Authenticated != "" || adm[0].a.Envelope.GetPrincipal().GetId() == "" {
				t.Errorf("authenticated %q, principal %v", adm[0].a.Authenticated, adm[0].a.Envelope.GetPrincipal())
			}
		})
	}
}
