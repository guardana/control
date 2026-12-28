package change_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/guardana/control/internal/formatseeds"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
)

// FuzzReadPlan: what reads is within its bound, is written back to what reads
// as itself, sends the client to a loopback address and nowhere else, is
// applicable only when nothing shadows the entry, and holds nothing a
// redaction withholds.
func FuzzReadPlan(f *testing.F) {
	for _, raw := range formatseeds.Files(f, "mcp-setup-plan") {
		f.Add(raw)
	}
	f.Add([]byte(document(f)))
	f.Add([]byte(swap(f, document(f), "v1alpha1", "v1alpha2")))
	f.Add([]byte(swap(f, document(f), `"server"`, `"server": "files", "server"`)))
	s := newSetup(f, file)
	f.Add([]byte(readsBack(f, build(f, s.options(f, plane(f))))))
	write(f, s.path(f, s.home, clients.HomeStateJSON), `{"projects":{"`+s.project+`/":{},"/x":{}}}`)
	o := s.options(f, plane(f, stdioUpstream, httpUpstream, "mode: OBSERVE", "mode: ENFORCE", "  agent:\n", tokenFile+"  agent:\n"))
	o.AnotherServer, o.TokenVariable, o.Managed = true, "T", ""
	f.Add([]byte(readsBack(f, build(f, o))))
	f.Fuzz(func(t *testing.T, raw []byte) {
		p, err := change.Read(raw)
		if err != nil {
			if !reflect.DeepEqual(p, change.Plan{}) {
				t.Fatalf("a plan beside the refusal %v", err)
			}
			return
		}
		if len(raw) > 1<<20 {
			t.Fatalf("read %d bytes", len(raw))
		}
		leadsToLoopback(t, p)
		if p.Applicable != (p.Shadow.State == "none") || p.Applicable != (p.Shadow.Because == nil) || p.Applicable && p.Managed != "absent" {
			t.Fatalf("applicable %v with %+v and a managed file %s", p.Applicable, p.Shadow, p.Managed)
		}
		withholds(t, p)
		readsBack(t, p)
	})
}

func leadsToLoopback(t *testing.T, p change.Plan) {
	t.Helper()
	if p.New.Type != "http" || !strings.HasPrefix(p.New.URL, "http://127.") && !strings.HasPrefix(p.New.URL, "http://[::1]:") {
		t.Fatalf("the new entry is %+v", p.New)
	}
	if p.New.Headers != nil && p.New.Headers.Authorization != "Bearer ${"+p.TokenVariable+"}" {
		t.Fatalf("the new entry sends %q", p.New.Headers.Authorization)
	}
}

func withholds(t *testing.T, p change.Plan) {
	t.Helper()
	up := p.Plane.Upstream
	words := strings.Join(append(append([]string{p.Server, up.Name, up.Command, p.TokenVariable}, up.Variables...), p.NotPassed...), "")
	host := strings.TrimPrefix(strings.TrimPrefix(up.Endpoint, "http://"), "https://")
	if strings.ContainsAny(words, "=:/@?#\n\x1b") || strings.ContainsAny(host, "/@?#\n") {
		t.Fatalf("a part that is withheld is read: %+v", p)
	}
}
