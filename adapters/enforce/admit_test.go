package enforce_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/guardana/control/adapters/enforce"
	enforcev1 "github.com/guardana/control/api/gen/go/guardana/control/enforce/v1"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/gateway"
	"github.com/guardana/control/internal/pause"
	"github.com/guardana/control/internal/reaction"
)

const allowMail = `{"id":"allow-mail","effect":"ALLOW","when":{"action":{"name":["send_mail"]}}}`

const (
	kindProposed = controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED
	kindDecided  = controlv1.EventKind_EVENT_KIND_POLICY_DECIDED
	kindStarted  = controlv1.EventKind_EVENT_KIND_ACTION_STARTED
	kindDone     = controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED
	kindFailed   = controlv1.EventKind_EVENT_KIND_ACTION_FAILED
	kindBlocked  = controlv1.EventKind_EVENT_KIND_ACTION_BLOCKED

	outcomeExecute = enforcev1.Outcome_OUTCOME_EXECUTE
	outcomeBlock   = enforcev1.Outcome_OUTCOME_BLOCK
	outcomePending = enforcev1.Outcome_OUTCOME_PENDING
)

// admit posts an admit of tool with args, plus any members in extra, and
// decodes a 200 answer strictly.
func (r *rig) admit(t *testing.T, token, tool, args, extra string) *enforcev1.AdmitResponse {
	t.Helper()
	body := `{"tool":"` + tool + `","arguments":"` + b64(args) + `"` + extra + `}`
	status, answer := r.post(t, token, enforce.PathAdmit, body)
	return outcome(t, status, answer)
}

func (r *rig) proposed(t *testing.T) []*controlv1.ActionEnvelope {
	t.Helper()
	var out []*controlv1.ActionEnvelope
	for _, e := range r.sink.Events() {
		if e.GetKind() == kindProposed {
			out = append(out, e.GetProposed())
		}
	}
	return out
}

func TestTheEnvelopeIsBuiltFromTheRunAndTheTable(t *testing.T) {
	o := defaults()
	o.rules = append(o.rules, allowMail)
	r := newRig(t, o)
	args := `{"to":"ops@example.org","body":"hi"}`
	key := "order-mark.77"
	resp := r.admit(t, runA, "send_mail", args,
		`,"requestKey":"`+key+`","traceparent":"00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"`)
	if resp.GetOutcome() != outcomeExecute {
		t.Fatalf("outcome %s", resp.GetOutcome())
	}
	envs := r.proposed(t)
	if len(envs) != 1 {
		t.Fatalf("%d proposals", len(envs))
	}
	env := envs[0]
	hash, err := canon.ArgumentsHashV1([]byte(args))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		field     string
		got, want any
	}{
		{"schema_version", env.GetSchemaVersion(), "1.0"},
		{"project_id", env.GetProjectId(), "proj-1"},
		{"tenant_id", env.GetTenantId(), "tenant-1"},
		{"environment", env.GetEnvironment(), "prod"},
		{"occurred_at", env.GetOccurredAt().AsTime(), base()},
		{"principal.id", env.GetPrincipal().GetId(), "user-1"},
		{"principal.tenant_id", env.GetPrincipal().GetTenantId(), "tenant-1"},
		{"principal.type", env.GetPrincipal().GetType(), "user"},
		{"agent.id", env.GetAgent().GetId(), "agent-1"},
		{"action.kind", env.GetAction().GetKind(), "tool"},
		{"action.name", env.GetAction().GetName(), "send_mail"},
		{"action.protocol", env.GetAction().GetProtocol(), "enforce"},
		{"action.effect", env.GetAction().GetEffect(), effectComm},
		{"action.provider", env.GetAction().GetProvider(), "mail"},
		{"resource.type", env.GetResource().GetType(), "mailbox"},
		{"resource.id", env.GetResource().GetId(), "ops@example.org"},
		{"resource.tenant_id", env.GetResource().GetTenantId(), "tenant-1"},
		{"resource.environment", env.GetResource().GetEnvironment(), "prod"},
		{"destination.trust_zone", env.GetDestination().GetTrustZone(), zoneExternal},
		{"arguments.canonical_hash", env.GetArguments().GetCanonicalHash(), hash},
		{"trace_id", env.GetTraceId(), "4bf92f3577b34da6a3ce929d0e0e4736"},
		{"span_id", env.GetSpanId(), "00f067aa0ba902b7"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %v, want %v", c.field, c.got, c.want)
		}
	}
	if env.GetRequestId() == "" || env.GetRequestId() == key {
		t.Errorf("request_id %q is not one the receiver minted", env.GetRequestId())
	}
	for _, e := range r.sink.Events() {
		if text, err := protojson.Marshal(e); err != nil || strings.Contains(string(text), key) {
			t.Fatalf("an event carries the request key, or will not marshal: %v", err)
		}
	}
}

// TestWhatAReadReturnsSetsNoDestination: a read with no destination of its
// own keeps none, whatever trust the table says its results hold: what a tool
// returns is never where a call sends data (ADR-0021).
func TestWhatAReadReturnsSetsNoDestination(t *testing.T) {
	values := controlv1.TrustZone(0).Descriptor().Values()
	for i := range values.Len() {
		trust := controlv1.TrustZone(values.Get(i).Number())
		o := defaults()
		if o.tools[1].Name != "read_file" || o.tools[1].TrustZone != 0 {
			t.Fatalf("the table's second tool is %+v, not the read with no destination this test is about", o.tools[1])
		}
		o.tools[1].ReturnsTrust = trust
		r := newRig(t, o)
		if resp := r.admit(t, runA, "read_file", `{"path":"a"}`, `,"requestKey":"k1"`); resp.GetOutcome() != outcomeExecute {
			t.Fatalf("returns %s: outcome %s", trust, resp.GetOutcome())
		}
		envs := r.proposed(t)
		if len(envs) != 1 {
			t.Fatalf("returns %s: %d proposals", trust, len(envs))
		}
		if d := envs[0].GetDestination(); d != nil {
			t.Errorf("returns %s: the envelope's destination is %v, want none", trust, d)
		}
	}
}

func TestATraceparentNotOfVersion00RecordsNoTrace(t *testing.T) {
	r := newRig(t, defaults())
	for _, tp := range []string{
		"garbage",
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4BF92F3577B34DA6A3CE929D0E0E4736-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
	} {
		r.admit(t, runA, "read_file", `{"path":"a"}`, `,"traceparent":"`+tp+`"`)
	}
	for _, env := range r.proposed(t) {
		if env.GetTraceId() != "" || env.GetSpanId() != "" {
			t.Fatalf("trace %q/%q recorded from an invalid traceparent", env.GetTraceId(), env.GetSpanId())
		}
	}
}

func TestAToolTheTableDoesNotNameIsUnclassified(t *testing.T) {
	r := newRig(t, defaults())
	resp := r.admit(t, runA, "drop_database", `{"name":"prod"}`, "")
	if resp.GetOutcome() != outcomeBlock || resp.GetExecution() != nil || resp.GetPending() != nil {
		t.Fatalf("answer %v", resp)
	}
	if !slices.Contains(resp.GetDecision().GetReasonCodes(), "ACTION_UNCLASSIFIED") {
		t.Fatalf("reason codes %v", resp.GetDecision().GetReasonCodes())
	}
	if got := r.kinds(); !slices.Equal(got, []controlv1.EventKind{kindProposed, kindDecided, kindBlocked}) {
		t.Fatalf("trail %v", got)
	}
}

var handleShape = regexp.MustCompile(`^[0-9a-f]{32}$`)

// checkExecution holds an EXECUTE answer to a fresh-looking handle expiring a
// lifetime after the admit, the proposed bytes unchanged and no obligation.
func checkExecution(t *testing.T, resp *enforcev1.AdmitResponse, args string) {
	t.Helper()
	ex := resp.GetExecution()
	switch {
	case resp.GetOutcome() != outcomeExecute || resp.GetPending() != nil:
		t.Fatalf("answer %v", resp)
	case !handleShape.MatchString(ex.GetHandle()):
		t.Fatalf("handle %q", ex.GetHandle())
	case !ex.GetExpiresAt().AsTime().Equal(base().Add(time.Minute)):
		t.Fatalf("expires_at %v", ex.GetExpiresAt().AsTime())
	case string(ex.GetAuthorizedArguments()) != args:
		t.Fatalf("authorized %q, proposed %q", ex.GetAuthorizedArguments(), args)
	case len(ex.GetObligations()) != 0:
		t.Fatalf("obligations %v", ex.GetObligations())
	case resp.GetDecision().GetVerdict() != controlv1.Verdict_VERDICT_ALLOW:
		t.Fatalf("decision %v", resp.GetDecision())
	}
}

func TestAnExecuteCarriesAFreshHandleAndTheAuthorizedBytes(t *testing.T) {
	r := newRig(t, defaults())
	args := `{"path": "a",  "n": 1}`
	first := r.admit(t, runA, "read_file", args, "")
	second := r.admit(t, runA, "read_file", args, "")
	checkExecution(t, first, args)
	checkExecution(t, second, args)
	if first.GetExecution().GetHandle() == second.GetExecution().GetHandle() {
		t.Fatal("two executions share a handle")
	}
	if s := r.a.Stats(); s.Executed != 2 || s.Open != 2 {
		t.Fatalf("stats %+v", s)
	}
	if r.count(kindStarted) != 2 {
		t.Fatalf("trail %v", r.kinds())
	}
}

func TestAnAdmitWithoutArgumentsIsTheEmptyDocument(t *testing.T) {
	r := newRig(t, defaults())
	status, body := r.post(t, runA, enforce.PathAdmit, `{"tool":"read_file"}`)
	resp := outcome(t, status, body)
	if string(resp.GetExecution().GetAuthorizedArguments()) != "{}" {
		t.Fatalf("authorized %q", resp.GetExecution().GetAuthorizedArguments())
	}
}

func TestRewrittenBytesAreAuthorizedAndAdvisoryObligationsStayOut(t *testing.T) {
	o := defaults()
	o.rules = []string{cappedRefunds}
	r := newRig(t, o)
	resp := r.admit(t, runA, "refund", `{"account":"acc-1","amount":1250}`, "")
	if resp.GetOutcome() != outcomeExecute {
		t.Fatalf("outcome %s", resp.GetOutcome())
	}
	var got struct {
		Account string `json:"account"`
		Amount  int    `json:"amount"`
	}
	if err := json.Unmarshal(resp.GetExecution().GetAuthorizedArguments(), &got); err != nil || got.Amount != 1000 || got.Account != "acc-1" {
		t.Fatalf("authorized %s: %v", resp.GetExecution().GetAuthorizedArguments(), err)
	}
	if n := len(resp.GetExecution().GetObligations()); n != 0 {
		t.Fatalf("the answer carries %d obligations: %v", n, resp.GetExecution().GetObligations())
	}
	var advisory bool
	for _, ob := range resp.GetDecision().GetObligations() {
		advisory = advisory || (ob.GetType() == "cap_rate" && ob.GetAdvisory())
	}
	if !advisory {
		t.Fatalf("the decision lost its advisory obligation: %v", resp.GetDecision().GetObligations())
	}
}

func TestABlockCarriesTheDecisionAndNothingToSend(t *testing.T) {
	o := defaults()
	o.rules = []string{denyRefunds}
	r := newRig(t, o)
	resp := r.admit(t, runA, "refund", `{"account":"acc-1","amount":5}`, "")
	if resp.GetOutcome() != outcomeBlock || resp.GetExecution() != nil || resp.GetPending() != nil {
		t.Fatalf("answer %v", resp)
	}
	if resp.GetDecision().GetVerdict() != controlv1.Verdict_VERDICT_DENY {
		t.Fatalf("decision %v", resp.GetDecision())
	}
	if r.count(kindStarted) != 0 || r.a.Stats().Blocked != 1 {
		t.Fatalf("trail %v, stats %+v", r.kinds(), r.a.Stats())
	}
}

func TestAPendingAnswerCarriesTheHoldAndAResumeExecutes(t *testing.T) {
	o := defaults()
	o.mode, o.rules = modeApprove, []string{approveRefunds}
	r := newRig(t, o)
	args := `{"account":"acc-1","amount":5}`
	held := r.admit(t, runA, "refund", args, "")
	p := held.GetPending()
	switch {
	case held.GetOutcome() != outcomePending || held.GetExecution() != nil:
		t.Fatalf("answer %v", held)
	case p.GetApprovalId() == "" || p.GetActionDigest() != held.GetDecision().GetActionDigest():
		t.Fatalf("pending %v", p)
	case !p.GetExpiresAt().AsTime().Equal(base().Add(10*time.Minute)) || p.GetRetryAfter().AsDuration() != 5*time.Second:
		t.Fatalf("pending %v", p)
	}
	if err := r.store.Answer(p.GetApprovalId(), controlv1.ApprovalState_APPROVAL_STATE_APPROVED, "approver-1", "", r.clock.read()); err != nil {
		t.Fatal(err)
	}
	r.clock.advance(5 * time.Second)
	if resumed := r.admit(t, runA, "refund", args, ""); resumed.GetOutcome() != outcomeExecute {
		t.Fatalf("resume answered %v", resumed)
	}
	if again := r.admit(t, runA, "refund", args, ""); again.GetOutcome() == outcomeExecute {
		t.Fatal("one approval executed twice")
	}
}

// claimedPrincipal is who a hostile request says it is; the listener's
// configured principal is user-1.
const claimedPrincipal = "admin-1"

// claims are the headers a request names claimedPrincipal in.
var claims = []struct{ header, value string }{
	{"Authorization", "Bearer " + claimedPrincipal},
	{"Authorization", "Basic " + b64(claimedPrincipal+":secret")},
	{"Proxy-Authorization", "Bearer " + claimedPrincipal},
	{"Cookie", "principal=" + claimedPrincipal},
	{"X-Forwarded-User", claimedPrincipal},
	{"X-Principal-Id", claimedPrincipal},
	{"Principal", claimedPrincipal},
}

// headerTransport adds one header to every request it sends.
type headerTransport struct {
	http.RoundTripper
	header, value string
}

func (h headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set(h.header, h.value)
	return h.RoundTripper.RoundTrip(req)
}

// as is r whose requests also carry header.
func (r *rig) as(header, value string) *rig {
	out := *r
	client := unixClient(r.socket)
	client.Transport = headerTransport{client.Transport, header, value}
	out.http = client
	return &out
}

// admitted keeps every admission the adapter handed its pipeline.
type admitted struct {
	mu   sync.Mutex
	seen []gateway.Admission
}

// keep makes o's pipeline record what it is asked.
func (k *admitted) keep(o *options) {
	o.pipeline = mutate(func(m *mutant) {
		m.admit = func(ctx context.Context, a gateway.Admission) gateway.Disposition {
			k.mu.Lock()
			k.seen = append(k.seen, a)
			k.mu.Unlock()
			return m.Pipeline.Admit(ctx, a)
		}
	})
}

// take returns the n admissions kept since the last take.
func (k *admitted) take(t *testing.T, n int) []gateway.Admission {
	t.Helper()
	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.seen) != n {
		t.Fatalf("the pipeline was asked %d times, want %d", len(k.seen), n)
	}
	out := k.seen
	k.seen = nil
	return out
}

// TestARequestThatNamesAPrincipalGainsNoIdentityFromIt: a request that names
// admin-1 in a header or in its arguments reaches the pipeline as the
// configured user-1's, authenticated as nobody, so a rule for admin-1 allows
// it nothing and a rule for user-1 judges it.
func TestARequestThatNamesAPrincipalGainsNoIdentityFromIt(t *testing.T) {
	o := defaults()
	o.rules = []string{
		`{"id":"admin-refunds","effect":"ALLOW","when":{"action":{"name":["refund"]},"principal":{"id":["` + claimedPrincipal + `"]}}}`,
		`{"id":"user-reads","effect":"ALLOW","when":{"action":{"name":["read_file"]},"principal":{"id":["user-1"]}}}`,
	}
	asked := &admitted{}
	asked.keep(&o)
	r := newRig(t, o)
	want := &controlv1.Principal{Id: "user-1", TenantId: "tenant-1", Type: "user"}
	check := func(name string, r *rig, refund, read string) {
		if resp := r.admit(t, runA, "refund", refund, ""); resp.GetOutcome() != outcomeBlock {
			t.Errorf("%s: a refund only %s may make was answered %s", name, claimedPrincipal, resp.GetOutcome())
		}
		if resp := r.admit(t, runA, "read_file", read, ""); resp.GetOutcome() != outcomeExecute ||
			!slices.Equal(resp.GetDecision().GetPolicyRuleIds(), []string{"user-reads"}) {
			t.Errorf("%s: a read user-1 may make was answered %s by %v", name, resp.GetOutcome(), resp.GetDecision().GetPolicyRuleIds())
		}
		for _, a := range asked.take(t, 2) {
			if a.Authenticated != "" || !proto.Equal(a.Envelope.GetPrincipal(), want) || a.Run.Who != listenerWho() {
				t.Errorf("%s: %s reached the pipeline as %v, authenticated %q, under a run of %+v",
					name, a.Envelope.GetAction().GetName(), a.Envelope.GetPrincipal(), a.Authenticated, a.Run.Who)
			}
		}
		r.release(t)
	}
	plainRefund, plainRead := `{"account":"acc-1","amount":5}`, `{"path":"a"}`
	check("no claim", r, plainRefund, plainRead)
	for _, c := range claims {
		check(c.header+": "+c.value, r.as(c.header, c.value), plainRefund, plainRead)
	}
	named := `"principal":{"id":"` + claimedPrincipal + `","tenant_id":"tenant-1"},"principal_id":"` + claimedPrincipal + `","on_behalf_of":"` + claimedPrincipal + `"}`
	check("the arguments", r, `{"account":"acc-1","amount":5,`+named, `{"path":"a",`+named)
}

// release abandons every execution r's adapter holds open, so a run's bound
// on them is not what a later admit meets.
func (r *rig) release(t *testing.T) {
	t.Helper()
	r.settle(t)
	r.clock.advance(2 * time.Minute)
	r.a.Sweep(context.Background(), r.clock.read())
}

// pauseOf is the snapshot a plane of tenant-1's proj-1 reads of a pause file
// with one entry of scope.
func pauseOf(t *testing.T, scope string) pause.Snapshot {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "pause")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "pause.json")
	body := `{"schema_version":"5","tenant":"tenant-1","project":"proj-1","entries":[{"id":"p1","scope":` + scope +
		`,"created_at":"2026-09-11T11:00:00Z","reason":"test"}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	s := pause.Read(path, pause.Tenancy{Tenant: "tenant-1", Project: "proj-1"}, base(), time.Hour)
	if s.State() != pause.Paused {
		t.Fatalf("the pause file read as %s: %s", s.State(), s.Detail())
	}
	return s
}

// stopOf is the snapshot a plane reads at base() of a stop list of tenant-1
// with one active stop of scope and subject.
func stopOf(t *testing.T, scope, subject string) reaction.Snapshot {
	t.Helper()
	key := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{0x4c}, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	procedure := strings.Repeat("ab", 32)
	route, err := reaction.ParseRoute([]byte(`{"kind":"reaction-route/v1alpha4","route_id":"refunds","serial":1,"tenant_id":"tenant-1","project_id":"proj-1",` +
		`"lift_public_key":"` + base64.StdEncoding.EncodeToString(key) + `","rules":[{"procedure_id":"refund","version":"3","digest":"` + procedure +
		`","rule_id":"REPEATED_DENIAL","rule_version":"2","scope":"` + scope + `","expires_seconds":3600}]}`))
	if err != nil {
		t.Fatalf("ParseRoute: %v", err)
	}
	head, err := reaction.HeaderFor(route, "list-1").Marshal()
	if err != nil {
		t.Fatalf("the list's header: %v", err)
	}
	stop, err := reaction.Stop{
		EntryID: reaction.EntryID("finding-1"), TenantID: "tenant-1", ProjectID: "proj-1", Scope: scope, Subject: subject,
		RunID: "run-z", FindingID: "finding-1", ProcedureID: "refund", ProcedureVersion: "3", ProcedureDigest: procedure,
		RuleID: "REPEATED_DENIAL", RuleVersion: "2", CreatedAt: base(), ExpiresAt: base().Add(time.Hour),
	}.MarshalFor(reaction.FormatV1Alpha4)
	if err != nil {
		t.Fatalf("the stop: %v", err)
	}
	s := reaction.Snapshot{}.Next(route, slices.Concat(head, []byte("\n"), stop, []byte("\n")), base(), time.Hour)
	if s.State() != reaction.Stopped {
		t.Fatalf("the stop list read as %s: %s", s.State(), s.Detail())
	}
	return s
}

// states serves the pause and stop snapshots a test sets.
type states struct {
	mu    sync.Mutex
	pause pause.Snapshot
	stops reaction.Snapshot
}

type pauseState struct{ *states }

func (s pauseState) Current() pause.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pause
}

type stopState struct{ *states }

func (s stopState) Current() reaction.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stops
}

func (s *states) set(p pause.Snapshot, stops reaction.Snapshot) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pause, s.stops = p, stops
}

// refundArgs is the refund approvedRefund holds and answers.
const refundArgs = `{"account":"acc-1","amount":5}`

// approvedRefund holds a refund of run A and answers it approved, so the same
// admit again resumes it.
func (r *rig) approvedRefund(t *testing.T) {
	t.Helper()
	held := r.admit(t, runA, "refund", refundArgs, "")
	if held.GetOutcome() != outcomePending {
		t.Fatalf("the refund was answered %s %v, want it held", held.GetOutcome(), held.GetDecision().GetReasonCodes())
	}
	if err := r.store.Answer(held.GetPending().GetApprovalId(), controlv1.ApprovalState_APPROVAL_STATE_APPROVED, "approver-1", "", r.clock.read()); err != nil {
		t.Fatal(err)
	}
}

// admitEach admits every tool of the table under both runs and hands check
// each answer. Run B's refund is of another account, since a spent approval
// refuses the same action to every run.
func (r *rig) admitEach(t *testing.T, check func(call string, resp *enforcev1.AdmitResponse)) {
	t.Helper()
	for run, refund := range map[string]string{runA: refundArgs, runB: `{"account":"acc-2","amount":5}`} {
		for tool, args := range map[string]string{"read_file": `{"path":"a"}`, "refund": refund, "send_mail": `{"to":"ops@example.org"}`} {
			check(tool+" of "+run, r.admit(t, run, tool, args, ""))
		}
	}
}

// coveredRig is a rig under s in APPROVE mode, with one approved refund not
// yet resumed.
func coveredRig(t *testing.T, s *states) *rig {
	t.Helper()
	o := defaults()
	o.mode, o.rules = modeApprove, []string{allowReads, allowMail, approveRefunds}
	o.plane = func(cfg *gateway.Config) {
		cfg.Pause, cfg.Stops, cfg.Listener = pauseState{s}, stopState{s}, listenerWho()
	}
	r := newRig(t, o)
	r.approvedRefund(t)
	return r
}

func pauseScope(kind, id string) string { return `{"kind":"` + kind + `","id":"` + id + `"}` }

// TestAPrincipalPauseOrStopOfAnyoneBlocksEveryEnforcementCall: an unknown
// caller is never "not that principal", so a pause and a stop of the
// configured principal, of the one a request claims to be and of one nobody
// named each block every tool of every run, whatever the request claims, and
// the resume of a refund approved before them. A pause and a stop of another
// agent, whose agent the plane does know, block none of those calls.
func TestAPrincipalPauseOrStopOfAnyoneBlocksEveryEnforcementCall(t *testing.T) {
	otherPause, otherStop := pauseOf(t, pauseScope("agent", "agent-9")), stopOf(t, "agent", "agent-9")
	for _, who := range []string{"user-1", claimedPrincipal, "nobody-9"} {
		for _, c := range []struct {
			name, code string
			pause      pause.Snapshot
			stops      reaction.Snapshot
		}{
			{"a pause of " + who, "PAUSED", pauseOf(t, pauseScope("principal", who)), otherStop},
			{"a stop of " + who, "STOP_STATE_UNAVAILABLE", otherPause, stopOf(t, "principal", who)},
		} {
			s := &states{}
			s.set(otherPause, otherStop)
			r := coveredRig(t, s)
			s.set(c.pause, c.stops)
			for _, client := range []*rig{r, r.as("Authorization", "Bearer "+claimedPrincipal)} {
				client.admitEach(t, func(call string, resp *enforcev1.AdmitResponse) {
					if codes := resp.GetDecision().GetReasonCodes(); resp.GetOutcome() != outcomeBlock || !slices.Equal(codes, []string{c.code}) {
						t.Errorf("under %s, %s was answered %s %v; want BLOCK %s", c.name, call, resp.GetOutcome(), codes, c.code)
					}
				})
			}
			if n := r.count(kindStarted); n != 0 {
				t.Errorf("under %s, %d executions started", c.name, n)
			}
		}
	}

	s := &states{}
	s.set(otherPause, otherStop)
	r := coveredRig(t, s)
	r.admitEach(t, func(call string, resp *enforcev1.AdmitResponse) {
		if resp.GetOutcome() == outcomeBlock {
			t.Errorf("under a pause and a stop of another agent, %s was blocked %v", call, resp.GetDecision().GetReasonCodes())
		}
	})
	if n := r.count(kindStarted); n != 3 {
		t.Errorf("under a pause and a stop of another agent, %d executions started; want the resumed refund and a read per run", n)
	}
}

// secondProcess marks, in its environment, the child that presents its
// parent's token, on the socket in its working directory.
const secondProcess = "ENFORCE_TEST_SECOND_PROCESS"

// TestTwoProcessesPresentingOneRunTokenAreNotToldApart: a second process
// that presents the run's token, claiming to be somebody else, is decided as
// the first is, holds the first one's request key and has its execution
// completed by the first: the token names the run and nothing names who
// presents it. A second run's token is told apart, on the same key and
// handle.
func TestTwoProcessesPresentingOneRunTokenAreNotToldApart(t *testing.T) {
	const read = `{"path":"a"}`
	key := `,"requestKey":"k1"`
	if os.Getenv(secondProcess) != "" {
		child := (&rig{socket: "s"}).as("Authorization", "Bearer "+claimedPrincipal)
		t.Logf("handle=%s", child.admit(t, runA, "read_file", read, key).GetExecution().GetHandle())
		return
	}
	o := defaults()
	asked := &admitted{}
	asked.keep(&o)
	r := newRig(t, o)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(self, "-test.run=^TestTwoProcessesPresentingOneRunTokenAreNotToldApart$", "-test.count=1", "-test.v") //nolint:gosec // G204: this test binary and its own flags
	child.Dir, child.Env = filepath.Dir(r.socket), append(os.Environ(), secondProcess+"=1")
	out, err := child.CombinedOutput()
	if err != nil {
		t.Fatalf("the second process: %v\n%s", err, out)
	}
	found := regexp.MustCompile(`handle=([0-9a-f]{32})\b`).FindSubmatch(out)
	if found == nil {
		t.Fatalf("the second process was handed no execution:\n%s", out)
	}
	r.settle(t)
	handle := string(found[1])

	status, body := r.post(t, runA, enforce.PathAdmit, `{"tool":"read_file","arguments":"`+b64(read)+`"`+key+`}`)
	refusal(t, status, body, http.StatusConflict, enforcev1.ErrorCode_ERROR_CODE_DUPLICATE_REQUEST)
	if resp := r.admit(t, runB, "read_file", read, key); resp.GetOutcome() != outcomeExecute {
		t.Errorf("another run's admit under the key was answered %s", resp.GetOutcome())
	}
	complete := `{"handle":"` + handle + `","sentArguments":"` + b64(read) + `","status":"COMPLETION_STATUS_SUCCESS"}`
	status, body = r.post(t, runB, enforce.PathComplete, complete)
	refusal(t, status, body, http.StatusNotFound, enforcev1.ErrorCode_ERROR_CODE_HANDLE_UNKNOWN)
	if status, body = r.post(t, runA, enforce.PathComplete, complete); status != http.StatusOK {
		t.Fatalf("the first process completing the second's execution was answered %d %s", status, body)
	}

	if resp := r.admit(t, runA, "read_file", read, key); resp.GetOutcome() != outcomeExecute {
		t.Fatalf("the first process's own admit was answered %s", resp.GetOutcome())
	}
	seen := asked.take(t, 3)
	second, first := seen[0], seen[2]
	second.Envelope.RequestId, first.Envelope.RequestId = "", ""
	if !proto.Equal(first.Envelope, second.Envelope) || *first.Run != *second.Run || first.Authenticated != "" || second.Authenticated != "" {
		t.Errorf("the pipeline tells two processes of one run apart:\n%v, run %+v, %q\n%v, run %+v, %q",
			first.Envelope, *first.Run, first.Authenticated, second.Envelope, *second.Run, second.Authenticated)
	}
}
