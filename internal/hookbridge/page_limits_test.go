package hookbridge_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"

	"github.com/guardana/control/adapters/enforce"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/classify"
	"github.com/guardana/control/internal/hookbridge"
)

// pageSays fails the test unless the suite's page holds text, so a limit a
// test here shows is one a reader is told.
func (s *profileSuite) pageSays(t *testing.T, text string) {
	t.Helper()
	page, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(s.profile.Claims.Page)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(strings.Fields(string(page)), " "), text) {
		t.Errorf("%s does not say %q", s.profile.Claims.Page, text)
	}
}

// approveHeld approves the call out holds.
func (e *env) approveHeld(out hookbridge.PreOutcome) {
	e.t.Helper()
	id, _, held := strings.Cut(strings.TrimPrefix(out.Reason, "held for approval "), ";")
	if out.Allow || !held {
		e.t.Fatalf("%+v; want a call held for approval", out)
	}
	if err := e.pl.store.Answer(id, controlv1.ApprovalState_APPROVAL_STATE_APPROVED, "approver-1", "", e.pl.clock.read()); err != nil {
		e.t.Fatal(err)
	}
}

// The command's one approval is spent when it first runs, and that run ends
// at its patch, which waits for an approval of its own.
func TestACommandWhosePatchWasHeldDoesNotRunAgain(t *testing.T) {
	const spent = "blocked by policy (APPROVAL_ALREADY_USED)"
	s := patchSuite(t)
	s.pageSays(t, "Where a command and the patch inside it both need approval, the retried command is denied: its approval is spent (`APPROVAL_ALREADY_USED`).")
	e := s.under(t, planeOptions{rules: []string{`{"id":"hold-execute","effect":"REQUIRE_APPROVAL","when":{"action":{"effect":["EXECUTE"]}}}`}})
	e.approveHeld(s.admitOf(t, e, "pre-shell", "shell-1"))
	if out := s.admitOf(t, e, "pre-shell", "shell-2"); !out.Allow {
		t.Fatalf("the approved command: %+v", out)
	}
	patch := s.admitOf(t, e, "pre-intercepted-patch", "patch-1")
	if out := s.admitOf(t, e, "pre-shell", "shell-3"); out.Allow || out.Reason != spent {
		t.Errorf("the command again, its patch held: %+v; want %q", out, spent)
	}
	e.approveHeld(patch)
	if out := s.admitOf(t, e, "pre-shell", "shell-4"); out.Allow || out.Reason != spent {
		t.Errorf("the command again, its patch approved: %+v; want %q", out, spent)
	}
	if out := s.admitOf(t, e, "pre-patch", "patch-2"); !out.Allow {
		t.Errorf("the approved patch, called directly: %+v", out)
	}
}

// callOf is the suite's shell call as a call of another tool.
func (s *profileSuite) callOf(t *testing.T, tool string, input map[string]string) string {
	t.Helper()
	event := map[string]any{}
	if err := json.NewDecoder(bytes.NewReader(s.fixture(t, "pre-shell"))).Decode(&event); err != nil {
		t.Fatal(err)
	}
	event[s.profile.Members.Tool], event[s.profile.Members.Input] = tool, input
	raw, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// reads is a plane that lets every READ call run but one of the resource
// denied, with the two tools the page names a resource for.
func (s *profileSuite) reads(t *testing.T, denied string) *env {
	t.Helper()
	read := func(name, kind, from string) enforce.Tool {
		return enforce.Tool{Name: name, Provider: "runtime", Classification: classify.Classification{Effect: controlv1.EffectClass_EFFECT_CLASS_READ, ResourceType: kind, ResourceFrom: from}}
	}
	return s.under(t, planeOptions{
		tools: []enforce.Tool{read("view_image", "file", "/path"), read("read_mcp_resource", "resource", "/uri")},
		rules: []string{
			`{"id":"allow-read","effect":"ALLOW","when":{"action":{"effect":["READ"]}}}`,
			`{"id":"deny-one","effect":"DENY","when":{"resource":{"id":["` + denied + `"]}}}`,
		},
	})
}

func TestAResourceOver1024BytesIsDenied(t *testing.T) {
	s := patchSuite(t)
	s.pageSays(t, "over 1024 bytes is denied (`LIMIT_EXCEEDED`)")
	for tool, member := range map[string]string{"view_image": "path", "read_mcp_resource": "uri"} {
		s.pageSays(t, fmt.Sprintf("`%s` | `READ`, `resource_from: /%s`", tool, member))
		for n, want := range map[int]string{1024: "", 1025: "blocked by policy (LIMIT_EXCEEDED)"} {
			e := s.reads(t, "file:///other")
			out, err := e.pre(s.callOf(t, tool, map[string]string{"server": "files", member: "/" + strings.Repeat("a", n-1)}))
			if err != nil || out.Allow != (want == "") || out.Reason != want {
				t.Errorf("%s of a resource of %d bytes: %+v, %v; want %q", tool, n, out, err, want)
			}
		}
	}
}

// Two servers' resources of one URI are one resource to the plane, so a rule
// meant for one server's takes both.
func TestAResourceReadNamesNoServer(t *testing.T) {
	const uri = "file:///notes.txt"
	s := patchSuite(t)
	s.pageSays(t, "a rule on the URI cannot tell MCP servers apart")
	read := func(denied, server string) (bool, *controlv1.Resource) {
		e := s.reads(t, denied)
		out, err := e.pre(s.callOf(t, "read_mcp_resource", map[string]string{"server": server, "uri": uri}))
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range e.pl.sink.Events() {
			if p := ev.GetProposed(); p != nil {
				return out.Allow, p.GetResource()
			}
		}
		t.Fatal("no proposed call in the trail")
		return false, nil
	}
	for _, server := range []string{"files", "tickets"} {
		if allowed, _ := read(uri, server); allowed {
			t.Errorf("%s: a read of the denied URI ran", server)
		}
		if allowed, _ := read("file:///other.txt", server); !allowed {
			t.Errorf("%s: a read of another URI than the denied one was blocked", server)
		}
	}
	_, one := read(uri, "files")
	_, other := read(uri, "tickets")
	if one.GetId() != uri || !proto.Equal(one, other) {
		t.Errorf("the resources of two servers: %v and %v; want one, of the URI", one, other)
	}
}
