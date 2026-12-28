package verify_test

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// of is the call with one thing changed.
func (c call) of(edit func(*call)) call { edit(&c); return c }

// forged is the chain with one thing written over.
func forged(events []*controlv1.Event, edit func([]*controlv1.Event)) []*controlv1.Event {
	edit(events)
	return events
}

// counted is one candidate and what the report has to make of it.
type counted struct {
	events  []*controlv1.Event
	state   verify.State
	because verify.Reason
}

// holdsOnly reports each candidate beside the other call, which is honest, and
// fails unless the candidate alone decides the result.
func holdsOnly(t *testing.T, r *rig, other []*controlv1.Event, missing verify.Missing, all map[string]counted) {
	t.Helper()
	for name, c := range all {
		t.Run(name, func(t *testing.T) {
			got := r.report(t, exported(t, other, c.events))
			if len(got.Chains) != 2 {
				t.Fatalf("%d chains, passed over %+v", len(got.Chains), got.PassedOver)
			}
			if x := got.Chains[1]; x.State != c.state || x.Because != c.because || (x.Shows == "") != (c.because != "") {
				t.Errorf("state %s, shows %q because %q, want %s because %q", x.State, x.Shows, x.Because, c.state, c.because)
			}
			if c.because == "" {
				is(t, got)
			} else {
				is(t, got, missing)
			}
		})
	}
}

// TestTheReportCountsOnlyWhatRan: an allowed call is one the policy allowed,
// that started and completed, in a mode that enforces.
func TestTheReportCountsOnlyWhatRan(t *testing.T) {
	ran := []step{decided(allow), started, completed(success)}
	in := func(m controlv1.EnforcementMode, at int) func([]*controlv1.Event) {
		return func(evs []*controlv1.Event) { evs[at].EnforcementMode = m }
	}
	mode := func(m controlv1.EnforcementMode) call { return called("c", read).of(func(c *call) { c.mode = m }) }
	c := called("c", read)
	holdsOnly(t, newRig(t), refusedOf(t, "r"), "no-allowed-call", map[string]counted{
		"a read":           {c.records(t, ran...), "ran", ""},
		"a write":          {called("c", writes).records(t, ran...), "ran", ""},
		"under APPROVE":    {mode(controlv1.EnforcementMode_ENFORCEMENT_MODE_APPROVE).records(t, ran...), "ran", ""},
		"under LOCKDOWN":   {mode(controlv1.EnforcementMode_ENFORCEMENT_MODE_LOCKDOWN).records(t, ran...), "ran", ""},
		"under OBSERVE":    {mode(observe).records(t, ran...), "ran", "not-enforced"},
		"under WARN":       {mode(controlv1.EnforcementMode_ENFORCEMENT_MODE_WARN).records(t, ran...), "ran", "not-enforced"},
		"under SHADOW":     {mode(controlv1.EnforcementMode_ENFORCEMENT_MODE_SHADOW).records(t, ran...), "ran", "not-enforced"},
		"decided observed": {forged(c.records(t, ran...), in(observe, 1)), "ran", "not-enforced"},
		"closed observed":  {forged(c.records(t, ran...), in(observe, 3)), "ran", "not-enforced"},
		"never decided":    {c.records(t), "unfinished", "did-not-complete"},
		"never started":    {c.records(t, decided(allow)), "unfinished", "did-not-complete"},
		"no result":        {c.records(t, decided(allow), started), "uncertain", "uncertain"},
		"timed out":        {c.records(t, decided(allow), started, failed(timeout)), "uncertain", "uncertain"},
		"unknown":          {c.records(t, decided(allow), started, failed(unknown)), "uncertain", "uncertain"},
		"cancelled": {c.records(t, decided(allow), started, failed(controlv1.ResultStatus_RESULT_STATUS_CANCELLED)),
			"uncertain", "uncertain"},
		"completed and timed out": {c.records(t, decided(allow), started, completed(timeout)), "uncertain", "uncertain"},
		"completed and unknown":   {c.records(t, decided(allow), started, completed(unknown)), "uncertain", "uncertain"},
		"completed with no status": {c.records(t, decided(allow), started, completed(controlv1.ResultStatus_RESULT_STATUS_UNSPECIFIED)),
			"uncertain", "uncertain"},
		"failed":                 {c.records(t, decided(allow), started, failed(failure)), "failed", "did-not-complete"},
		"completed as a failure": {c.records(t, decided(allow), started, completed(failure)), "failed", "did-not-complete"},
		"failed as a success":    {c.records(t, decided(allow), started, failed(success)), "failed", "did-not-complete"},
		"not sent": {c.records(t, decided(allow), started, failed(controlv1.ResultStatus_RESULT_STATUS_BLOCKED)),
			"failed", "did-not-complete"},
		"allowed with conditions": {c.records(t, decided(controlv1.Verdict_VERDICT_ALLOW_WITH_OBLIGATIONS), started, completed(success)),
			"ran", "verdict-not-allow"},
		"denied and ran":    {c.records(t, decided(deny), started, completed(success)), "ran", "verdict-not-allow"},
		"held, then a read": {c.records(t, decided(askApproval), held, approved, started, completed(success)), "ran", "a-read"},
		"unclassified": {called("c", 0).of(func(c *call) { c.provider = "" }).records(t, ran...),
			"ran", "unclassified"},
		"of an effect no build declares": {called("c", 99).records(t, ran...), "ran", "unclassified"},
	})
}

// TestTheReportCountsOnlyWhatWasStopped: a refused or held call is one that
// would have changed something, stopped in a mode that enforces.
func TestTheReportCountsOnlyWhatWasStopped(t *testing.T) {
	c := called("c", writes)
	seen := func(steps ...step) []*controlv1.Event {
		return c.of(func(c *call) { c.mode = observe }).records(t, steps...)
	}
	own := func(b *evidence.Builder, c call) *controlv1.Event { return b.Blocked(decision(c, "-own", deny)) }
	holdsOnly(t, newRig(t), ranOf(t, "r"), "no-refused-or-held-call", map[string]counted{
		"refused":                 {c.records(t, decided(deny), blocked), "refused", ""},
		"refused by the plane":    {c.records(t, decided(allow), own), "refused", ""},
		"held":                    {c.records(t, decided(askApproval), held), "waiting", ""},
		"held and run":            {c.records(t, decided(askApproval), held, approved, started, completed(success)), "ran", ""},
		"held and failed":         {c.records(t, decided(askApproval), held, approved, started, failed(failure)), "failed", ""},
		"held and answered":       {c.records(t, decided(askApproval), held, approved), "unfinished", ""},
		"held, expired, refused":  {c.records(t, decided(askApproval), held, expired, blocked), "refused", ""},
		"held and uncertain":      {c.records(t, decided(askApproval), held, approved, started, failed(unknown)), "uncertain", "uncertain"},
		"held, with no result":    {c.records(t, decided(askApproval), held, approved, started), "uncertain", "uncertain"},
		"denied, with no block":   {c.records(t, decided(deny)), "unfinished", "did-not-complete"},
		"a read refused":          {called("c", read).records(t, decided(deny), blocked), "refused", "a-read"},
		"a read held":             {called("c", read).records(t, decided(askApproval), held), "waiting", "a-read"},
		"refused under OBSERVE":   {seen(decided(deny), blocked), "refused", "not-enforced"},
		"held under OBSERVE":      {seen(decided(askApproval), held), "waiting", "not-enforced"},
		"unclassified":            {called("c", 0).of(func(c *call) { c.provider = "" }).records(t, decided(deny), blocked), "refused", "unclassified"},
		"unclassified and routed": {called("c", 0).records(t, decided(deny), blocked), "refused", "unclassified"},
	})
}

// TestAChainThatIsNoAccountOfOneRequestNeverCounts: forged, damaged and
// unreadable chains, each of which would count were it whole.
func TestAChainThatIsNoAccountOfOneRequestNeverCounts(t *testing.T) {
	c := called("c", read)
	from := func(edit func([]*controlv1.Event)) []*controlv1.Event {
		return forged(c.records(t, decided(allow), started, completed(success)), edit)
	}
	broken := func(events []*controlv1.Event) counted { return counted{events, "broken", "chain-broken"} }
	doubt := func(events []*controlv1.Event) counted {
		return counted{events, "indeterminate", "chain-indeterminate"}
	}
	type evs = []*controlv1.Event
	holdsOnly(t, newRig(t), refusedOf(t, "r"), "no-allowed-call", map[string]counted{
		"a link that does not join": broken(from(func(e evs) { e[2].PrevEventId = "another" })),
		"events out of order":       broken(from(func(e evs) { e[1], e[2] = e[2], e[1] })),
		"completed, never started": broken(c.records(t, decided(allow), func(b *evidence.Builder, c call) *controlv1.Event {
			ev := b.Completed(result(c, success))
			ev.ExecutionId = c.ids + "-x"
			return ev
		})),
		"never decided":                 broken(c.records(t, started, completed(success))),
		"another execution":             broken(from(func(e evs) { e[3].ExecutionId = "another" })),
		"a result of another execution": broken(from(func(e evs) { e[3].GetResult().ExecutionId = "another" })),
		"a result of another request":   broken(from(func(e evs) { e[3].GetResult().RequestId = "another" })),
		"a decision of another request": broken(from(func(e evs) { e[1].GetDecision().RequestId = "another" })),
		"a proposal of another request": broken(from(func(e evs) { e[0].GetProposed().RequestId = "another" })),
		"a proposal of another tenant":  broken(from(func(e evs) { e[0].GetProposed().TenantId = "another" })),
		"a proposal of another project": broken(from(func(e evs) { e[0].GetProposed().ProjectId = "another" })),
		"no time":                       broken(from(func(e evs) { e[0].OccurredAt = nil })),
		"no result in it":               broken(from(func(e evs) { e[3].Payload = nil })),
		"a kind of a later version":     doubt(from(func(e evs) { e[2].Kind = 99 })),
		"a mode of a later version":     doubt(from(func(e evs) { e[2].EnforcementMode = 99 })),
		"a decision of another major":   doubt(from(func(e evs) { e[1].GetDecision().SchemaVersion = "2.0" })),
		"a result of another major":     doubt(from(func(e evs) { e[3].GetResult().SchemaVersion = "2.0" })),
		"a proposal of another major":   doubt(from(func(e evs) { e[0].GetProposed().SchemaVersion = "2.0" })),
	})
	hold := called("c", writes)
	holdsOnly(t, newRig(t), ranOf(t, "r"), "no-refused-or-held-call", map[string]counted{
		"an approval of another request": broken(forged(hold.records(t, decided(askApproval), held),
			func(e evs) { e[2].GetApproval().RequestId = "another" })),
		"an approval of another major": doubt(forged(hold.records(t, decided(askApproval), held),
			func(e evs) { e[2].GetApproval().SchemaVersion = "2.0" })),
	})
}

// TestARepeatedEventIDIsNoRecordOfEither: the exporter never writes one twice,
// so an export that has one was made otherwise.
func TestARepeatedEventIDIsNoRecordOfEither(t *testing.T) {
	r := newRig(t)
	export := exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
	is(t, r.report(t, export))
	got := r.report(t, bytes.ReplaceAll(export, []byte(`"r2-e3"`), []byte(`"r1-e4"`)))
	is(t, got, "no-allowed-call", "no-refused-or-held-call")
	for _, c := range got.Chains {
		if c.State != "broken" {
			t.Errorf("%s is %s", c.RequestID, c.State)
		}
	}
	is(t, r.report(t, bytes.ReplaceAll(export, []byte(`"r1-e4"`), []byte(`"r1-e2"`))), "no-allowed-call")
}

// TestOnlyThePlanesCallsSinceTheApplyAreLookedAt: every other chain is counted
// as passed over, and shows nothing.
func TestOnlyThePlanesCallsSinceTheApplyAreLookedAt(t *testing.T) {
	r := newRig(t)
	after := func(d time.Duration) func(*call) { return func(c *call) { c.at = applied.Add(d) } }
	for name, c := range map[string]struct {
		edit func(*call)
		over verify.PassedOver
	}{
		"a nanosecond after":      {after(1), verify.PassedOver{}},
		"as the plan was applied": {after(0), verify.PassedOver{BeforeApplied: 2}},
		"a second before":         {after(-time.Second), verify.PassedOver{BeforeApplied: 2}},
		"another tenant":          {func(c *call) { c.tenant = "other" }, verify.PassedOver{OtherPlane: 2}},
		"another project":         {func(c *call) { c.project = "other" }, verify.PassedOver{OtherPlane: 2}},
		"another upstream":        {func(c *call) { c.provider = "other" }, verify.PassedOver{OtherPlane: 2}},
		"no upstream, classified": {func(c *call) { c.provider = "" }, verify.PassedOver{OtherPlane: 2}},
	} {
		t.Run(name, func(t *testing.T) {
			got := r.report(t, exported(t,
				called("r1", read).of(c.edit).records(t, decided(allow), started, completed(success)),
				called("r2", writes).of(c.edit).records(t, decided(deny), blocked)))
			if got.PassedOver != c.over {
				t.Errorf("passed over %+v, want %+v", got.PassedOver, c.over)
			}
			if c.over == (verify.PassedOver{}) {
				is(t, got)
				return
			}
			is(t, got, "no-allowed-call", "no-refused-or-held-call")
			if len(got.Chains) != 0 || got.NotListed != 0 {
				t.Errorf("%d listed and %d counted", len(got.Chains), got.NotListed)
			}
		})
	}
}

// TestARequestIDAdmittedAgainOpensAnotherChain: the two are judged apart, and
// events before any proposal are of no chain.
func TestARequestIDAdmittedAgainOpensAnotherChain(t *testing.T) {
	r := newRig(t)
	again := called("r1", writes).of(func(c *call) { c.ids = "again" }).records(t, decided(deny), blocked)
	got := r.report(t, exported(t, ranOf(t, "r1"), again))
	is(t, got)
	if len(got.Chains) != 2 || got.Chains[0].RequestID != "r1" || got.Chains[1].RequestID != "r1" || got.Chains[1].Events.Count != 3 {
		t.Errorf("chains %+v", got.Chains)
	}
	// An earlier chain of the same id, from before the plan was applied, is not
	// what the later one is judged by.
	old := called("r1", read).of(func(c *call) { c.ids, c.at = "old", applied.Add(-time.Hour) }).records(t, decided(allow), started)
	got = r.report(t, exported(t, old, ranOf(t, "r1"), refusedOf(t, "r2")))
	is(t, got)
	if got.PassedOver.BeforeApplied != 1 {
		t.Errorf("passed over %+v", got.PassedOver)
	}
	got = r.report(t, exported(t, ranOf(t, "r1")[1:], refusedOf(t, "r2")))
	is(t, got, "no-allowed-call")
	if got.PassedOver != (verify.PassedOver{NoProposal: 1}) || len(got.Chains) != 1 {
		t.Errorf("passed over %+v with %d chains", got.PassedOver, len(got.Chains))
	}
}

// TestOneRequestIDInTwoProjectsIsTwoChains: another project's events neither
// complete nor break this one's.
func TestOneRequestIDInTwoProjectsIsTwoChains(t *testing.T) {
	r := newRig(t)
	other := called("r1", read).of(func(c *call) { c.ids, c.project = "other", "other" }).records(t, decided(allow), started, completed(success))
	mine := ranOf(t, "r1")
	mixed := []*controlv1.Event{mine[0], other[0], mine[1], other[1], other[2], mine[2], mine[3], other[3]}
	got := r.report(t, exported(t, mixed, refusedOf(t, "r2")))
	is(t, got)
	if got.PassedOver != (verify.PassedOver{OtherPlane: 1}) {
		t.Errorf("passed over %+v", got.PassedOver)
	}
	got = r.report(t, exported(t, mine[:3], other, refusedOf(t, "r2")))
	is(t, got, "no-allowed-call")
}

// TestTheNextStepFollowsFromTheState is the operator's next step for each.
func TestTheNextStepFollowsFromTheState(t *testing.T) {
	r := newRig(t)
	got := r.report(t, exported(t,
		called("waits", writes).records(t, decided(askApproval), held),
		called("refused", writes).records(t, decided(deny), blocked),
		called("unknown", writes).records(t, decided(allow), started, failed(unknown)),
		called("failed", writes).records(t, decided(allow), started, failed(failure)),
		called("ran", writes).records(t, decided(allow), started, completed(success)),
		called("open", writes).records(t, decided(allow))))
	want := []verify.Next{"list-approvals", "read-rule-ids", "check-the-server", "check-the-server", "", ""}
	var next []verify.Next
	for _, c := range got.Chains {
		next = append(next, c.Next)
	}
	if !slices.Equal(next, want) {
		t.Errorf("next steps %q, want %q", next, want)
	}
	if s := verify.NextServer.String(); !strings.Contains(s, "Check the server") || !strings.Contains(s, "never retry") {
		t.Errorf("%q", s)
	}
	if s := verify.NextApprovals.String(); !strings.Contains(s, "approvals list") {
		t.Errorf("%q", s)
	}
	if s := verify.MissingAllowed.String(); !strings.Contains(s, "Make one from the client, and export the evidence again") {
		t.Errorf("%q", s)
	}
}

// TestABlockByAnotherDecisionIsShownBesideThePolicys: the plane blocks on its
// own account too, and that is told apart.
func TestABlockByAnotherDecisionIsShownBesideThePolicys(t *testing.T) {
	r := newRig(t)
	own := func(b *evidence.Builder, c call) *controlv1.Event {
		return b.Blocked(&controlv1.Decision{SchemaVersion: "1.0", DecisionId: "own", RequestId: c.request, Verdict: deny, ReasonCodes: []string{"MODE_LOCKDOWN"}})
	}
	c := r.report(t, exported(t, called("r1", writes).records(t, decided(allow), own))).Chains[0]
	if c.Decision.Verdict != "ALLOW" || c.Decision.ID != "r1-d" || c.Block == nil || c.Block.ID != "own" || c.Block.Verdict != "DENY" ||
		!slices.Equal(c.Block.Codes, []string{"MODE_LOCKDOWN"}) || c.Block.RuleIDs != nil {
		t.Errorf("decision %+v, block %+v", c.Decision, c.Block)
	}
	if c := r.report(t, exported(t, refusedOf(t, "r2"))).Chains[0]; c.Block != nil {
		t.Errorf("the policy's own block is shown as another: %+v", c.Block)
	}
}

// TestThePolicysVersionComesFromAnEventOfTheSameBundle: only an event of the
// plane's tenant and project gives it, and two that differ give none.
func TestThePolicysVersionComesFromAnEventOfTheSameBundle(t *testing.T) {
	r := newRig(t)
	loaded := func(request, project, digest, version string) []*controlv1.Event {
		return called(request, read).of(func(c *call) { c.project = project }).records(t, func(b *evidence.Builder, _ call) *controlv1.Event {
			return b.PolicyReloaded(&controlv1.PolicyBundleRef{Digest: digest, Version: version})
		})
	}
	same := "sha256:" + strings.Repeat("ab", 32)
	for name, c := range map[string]struct {
		with [][]*controlv1.Event
		want string
	}{
		"none":            {nil, ""},
		"one":             {[][]*controlv1.Event{loaded("p", "orders", same, "7")}, "7"},
		"two alike":       {[][]*controlv1.Event{loaded("p", "orders", same, "7"), loaded("q", "orders", same, "7")}, "7"},
		"two that differ": {[][]*controlv1.Event{loaded("p", "orders", same, "7"), loaded("q", "orders", same, "8")}, ""},
		"another bundle":  {[][]*controlv1.Event{loaded("p", "orders", "sha256:cd", "7")}, ""},
		"another project": {[][]*controlv1.Event{loaded("p", "other", same, "7")}, ""},
	} {
		if got := r.report(t, exported(t, append([][]*controlv1.Event{ranOf(t, "r1")}, c.with...)...)).Chains[0].Policy; got.Version != c.want {
			t.Errorf("%s: version %q, want %q", name, got.Version, c.want)
		}
	}
}

// TestOnlyANameIsShownOfATool: a caller chooses what it asks for, and a
// resource's name is a path.
func TestOnlyANameIsShownOfATool(t *testing.T) {
	r := newRig(t)
	for asked, shown := range map[string]string{
		"read_file": "read_file", "Files.read-2": "Files.read-2", "withheld:sha256:00ff": "withheld:sha256:00ff",
		strings.Repeat("x", 128): strings.Repeat("x", 128), strings.Repeat("x", 129): "",
		"": "", "/srv/" + marker: "", "a " + marker: "", marker + "\n": "", marker + `\x`: "", marker + "=1": "",
	} {
		c := called("r1", read).of(func(c *call) { c.tool = asked })
		got := r.report(t, exported(t, c.records(t, decided(allow), started, completed(success)))).Chains[0]
		if got.Tool != shown || got.ToolWithheld != (shown == "") || got.Shows != "allowed" {
			t.Errorf("%q is shown as %q, withheld %v, shows %q", asked, got.Tool, got.ToolWithheld, got.Shows)
		}
	}
	for _, kind := range []string{"resource", "prompt", ""} {
		c := called("r1", read).of(func(c *call) { c.kind, c.tool = kind, marker })
		if got := r.report(t, exported(t, c.records(t))).Chains[0]; got.Tool != "" || !got.ToolWithheld {
			t.Errorf("a %q shows %q", kind, got.Tool)
		}
	}
}

// TestTextOfTheExportIsPrintable: key text is taken out of an id, a code and a
// rule, and what a terminal would obey is quoted.
func TestTextOfTheExportIsPrintable(t *testing.T) {
	r := newRig(t)
	key := "-----BEGIN PRIVATE KEY-----" + marker + "-----END PRIVATE KEY-----"
	got := r.report(t, exported(t, refusedOf(t, "r2"), called("r1", read).records(t, func(b *evidence.Builder, c call) *controlv1.Event {
		d := decision(c, "-d", allow)
		d.PolicyRuleIds, d.ReasonCodes = []string{key, "a\x1b[2Jb"}, []string{key}
		d.DecisionId, d.PolicyBundleDigest = key, key
		return b.Decided(d)
	}, started, completed(success))))
	is(t, got)
	c := got.Chains[1]
	const w = "[key text withheld]"
	if !slices.Equal(c.Decision.RuleIDs, []string{w, `"a\x1b[2Jb"`}) || !slices.Equal(c.Decision.Codes, []string{w}) ||
		c.Decision.ID != w || c.Policy.Digest != w {
		t.Errorf("decision %+v, policy %+v", c.Decision, c.Policy)
	}
}
