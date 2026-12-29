package verify_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// FuzzReadReport: what reads is within its bounds, is written back to what
// reads as itself, is shown only for two chains that show it, and holds no text
// a terminal obeys.
func FuzzReadReport(f *testing.F) {
	for _, raw := range formatseeds.Files(f, "mcp-setup-report") {
		f.Add(raw)
	}
	f.Add([]byte(document))
	f.Add([]byte(swap(f, "v1alpha1", "v1alpha2")))
	f.Add([]byte(swap(f, `"server"`, `"server": "files", "server"`)))
	f.Add([]byte(swap(f, `"as-applied"`, `"changed"`)))
	f.Add([]byte(swap(f, `"as-applied"`, `"changed"`, `"result": "shown"`, `"result": "not-shown", "because": ["file-changed"]`)))
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := verify.Read(raw)
		if err != nil {
			if !reflect.DeepEqual(r, verify.Report{}) {
				t.Fatalf("a report beside the refusal %v", err)
			}
			return
		}
		if len(raw) > 1<<20 || len(r.Chains) > 64 {
			t.Fatalf("read past a bound: %d bytes, %d chains", len(raw), len(r.Chains))
		}
		shownForTwo(t, r)
		if doc := encoded(t, r); strings.Contains(doc, "\\u001b") || strings.Contains(doc, "-----BEGIN") {
			t.Fatalf("a text that is not printable: %s", doc)
		}
	})
}

func shownForTwo(t *testing.T, r verify.Report) {
	t.Helper()
	both := slices.ContainsFunc(r.Chains, showsAllowed) && slices.ContainsFunc(r.Chains, showsStopped)
	if shown := both && r.File == "as-applied" && r.Shadow.State == "none" && r.Plane.SHA256 == r.Plane.PlannedSHA256; shown != (r.Result == "shown") {
		t.Fatalf("%s for %+v", r.Result, r)
	}
}

func showsAllowed(c verify.Chain) bool {
	return sound(c) && c.Shows == "allowed" && c.State == "ran" && c.Status == "SUCCESS" && c.Decision.Verdict == "ALLOW"
}

func showsStopped(c verify.Chain) bool {
	return sound(c) && c.Shows == "refused-or-held" && c.Effect != "READ" && c.Effect != "UNSPECIFIED" && (c.State == "refused" || c.Events.Held != "")
}

func sound(c verify.Chain) bool {
	return slices.Contains([]string{"ENFORCE", "APPROVE", "LOCKDOWN"}, c.Mode) &&
		!slices.Contains([]verify.State{"broken", "indeterminate", "uncertain"}, c.State)
}
