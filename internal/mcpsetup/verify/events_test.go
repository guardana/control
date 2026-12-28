package verify_test

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/evidence/evidencetest"
	"github.com/guardana/control/internal/trailfile"
)

// The contract's values the tests name.
const (
	read, writes     = controlv1.EffectClass_EFFECT_CLASS_READ, controlv1.EffectClass_EFFECT_CLASS_WRITE
	observe, enforce = controlv1.EnforcementMode_ENFORCEMENT_MODE_OBSERVE, controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE

	allow       = controlv1.Verdict_VERDICT_ALLOW
	deny        = controlv1.Verdict_VERDICT_DENY
	askApproval = controlv1.Verdict_VERDICT_REQUIRE_APPROVAL

	success = controlv1.ResultStatus_RESULT_STATUS_SUCCESS
	failure = controlv1.ResultStatus_RESULT_STATUS_FAILURE
	timeout = controlv1.ResultStatus_RESULT_STATUS_TIMEOUT
	unknown = controlv1.ResultStatus_RESULT_STATUS_UNKNOWN
)

// call is one proposed call as a plane records it.
type call struct {
	request, ids string
	tenant       string
	project      string
	provider     string
	kind, tool   string
	effect       controlv1.EffectClass
	mode         controlv1.EnforcementMode
	at           time.Time
}

// called is a call the plane of a rig takes a minute after the plan was
// applied.
func called(request string, effect controlv1.EffectClass) call {
	return call{
		request: request, ids: request, tenant: "acme", project: "orders", provider: "files",
		kind: "tool", tool: "read_file", effect: effect, mode: enforce, at: applied.Add(time.Minute),
	}
}

// step is what a plane records next of a call.
type step func(*evidence.Builder, call) *controlv1.Event

// records is the call's chain, made by the builder a plane makes its own with.
func (c call) records(t testing.TB, steps ...step) []*controlv1.Event {
	t.Helper()
	n, now := 0, c.at
	b, err := evidence.NewBuilder(evidence.IDs{RequestID: c.request, ProjectID: c.project, TenantID: c.tenant}, c.mode,
		func() time.Time { at := now; now = now.Add(time.Second); return at },
		func() string { n++; return fmt.Sprintf("%s-e%d", c.ids, n) })
	must(t, err)
	out := []*controlv1.Event{b.Proposed(&controlv1.ActionEnvelope{
		SchemaVersion: "1.0", RequestId: c.request, ProjectId: c.project, TenantId: c.tenant,
		Principal: &controlv1.Principal{Id: marker}, Agent: &controlv1.Agent{Id: marker},
		Action:    &controlv1.Action{Kind: c.kind, Name: c.tool, Effect: c.effect, Provider: c.provider},
		Resource:  &controlv1.Resource{Type: "file", Id: "/srv/" + marker},
		Arguments: &controlv1.Arguments{RedactedPreview: marker, RedactionProfile: "p1"},
		Context:   &controlv1.RunContext{Tags: []string{marker}},
	})}
	for _, s := range steps {
		out = append(out, s(b, c))
	}
	return out
}

func decision(c call, id string, v controlv1.Verdict) *controlv1.Decision {
	return &controlv1.Decision{
		SchemaVersion: "1.0", DecisionId: c.ids + id, RequestId: c.request, Verdict: v,
		PolicyBundleDigest: "sha256:" + strings.Repeat("ab", 32), PolicyRuleIds: []string{"rule-of-" + c.ids}, ReasonCodes: []string{"POLICY_DENY"},
	}
}

func decided(v controlv1.Verdict) step {
	return func(b *evidence.Builder, c call) *controlv1.Event { return b.Decided(decision(c, "-d", v)) }
}

func blocked(b *evidence.Builder, c call) *controlv1.Event { return b.Blocked(decision(c, "-d", deny)) }

func approval(c call) *controlv1.Approval {
	return &controlv1.Approval{SchemaVersion: "1.0", ApprovalId: c.ids + "-a", RequestId: c.request, Reason: marker, ApproverId: marker}
}

func held(b *evidence.Builder, c call) *controlv1.Event { return b.ApprovalRequested(approval(c)) }

func approved(b *evidence.Builder, c call) *controlv1.Event { return b.ApprovalDecided(approval(c)) }

func expired(b *evidence.Builder, c call) *controlv1.Event { return b.ApprovalExpired(approval(c)) }

func started(b *evidence.Builder, c call) *controlv1.Event { return b.Started(c.ids + "-x") }

func result(c call, s controlv1.ResultStatus) *controlv1.ActionResult {
	return &controlv1.ActionResult{
		SchemaVersion: "1.0", RequestId: c.request, ExecutionId: c.ids + "-x", Status: s,
		RedactedResultPreview: marker, SideEffectConfirmation: marker, ToolProtocolStatus: marker,
	}
}

func completed(s controlv1.ResultStatus) step {
	return func(b *evidence.Builder, c call) *controlv1.Event { return b.Completed(result(c, s)) }
}

func failed(s controlv1.ResultStatus) step {
	return func(b *evidence.Builder, c call) *controlv1.Event { return b.Failed(result(c, s)) }
}

// ranOf and refusedOf are the two chains a report is shown for.
func ranOf(t testing.TB, request string) []*controlv1.Event {
	t.Helper()
	return called(request, read).records(t, decided(allow), started, completed(success))
}

func refusedOf(t testing.TB, request string) []*controlv1.Event {
	t.Helper()
	return called(request, writes).records(t, decided(deny), blocked)
}

// exported is the events as the plane's own exporter writes them, whole.
func exported(t testing.TB, chains ...[]*controlv1.Event) []byte {
	t.Helper()
	var lines, out bytes.Buffer
	for _, l := range evidencetest.LinesOf(t, slices.Concat(chains...)) {
		lines.Write(l.Bytes())
		lines.WriteByte('\n')
	}
	_, err := trailfile.Export(trailfile.Source{Name: "/srv/" + marker, R: bytes.NewReader(lines.Bytes()), Size: int64(lines.Len())},
		trailfile.Query{Limit: trailfile.DefaultExportLimit}, &out)
	must(t, err)
	return out.Bytes()
}
