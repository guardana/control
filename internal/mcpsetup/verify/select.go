package verify

import (
	"errors"
	"slices"
	"strings"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/channel"
	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/policy/strictjson"
	"github.com/guardana/control/internal/trailchain"
)

// maxToolBytes bounds a tool's name as it is shown.
const maxToolBytes = 128

// scope is whose request an event belongs to: a request id is unique within a
// project of a tenant.
type scope struct{ tenant, project, request string }

// trails are an export's events as chains, in the order the chains open in.
type trails struct {
	chains [][]*controlv1.Event
	// orphans counts the requests whose first events precede any proposal, which
	// say nothing of whose call they are.
	orphans int
	// repeated holds each event id that more than one event carries.
	repeated map[string]bool
	events   []*controlv1.Event
}

// split takes the events as the export orders them. Each proposal opens a
// chain, since a request id may be admitted again.
func split(events []*controlv1.Event) trails {
	t := trails{repeated: map[string]bool{}, events: events}
	open, seen := map[scope]int{}, map[string]bool{}
	for _, ev := range events {
		t.repeated[ev.GetEventId()] = seen[ev.GetEventId()]
		seen[ev.GetEventId()] = true
		key := scope{ev.GetTenantId(), ev.GetProjectId(), ev.GetRequestId()}
		at, opened := open[key]
		switch {
		case ev.GetKind() == controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED:
			open[key] = len(t.chains)
			t.chains = append(t.chains, []*controlv1.Event{ev})
		case !opened:
			open[key] = -1
			t.orphans++
		case at >= 0:
			t.chains[at] = append(t.chains[at], ev)
		}
	}
	return t
}

// wanted is the plane whose chains are looked at, and from when on.
type wanted struct {
	tenant, project, upstream string
	from                      time.Time
}

// of is the plane's chains proposed after the time they are counted from, and
// how many were passed over.
func (w wanted) of(t trails) ([]Chain, PassedOver) {
	over := PassedOver{NoProposal: t.orphans}
	var out []Chain
	for _, events := range t.chains {
		switch at := events[0].GetOccurredAt(); {
		case !w.sent(events[0]):
			over.OtherPlane++
		case at.IsValid() && !at.AsTime().After(w.from):
			over.BeforeApplied++
		default:
			out = append(out, t.chain(events))
		}
	}
	return out, over
}

// sent reports whether the proposal is the plane's. A call to a tool nobody
// classified names no upstream, and the plane has only one.
func (w wanted) sent(proposal *controlv1.Event) bool {
	a := proposal.GetProposed().GetAction()
	unclassified := a.GetProvider() == "" && a.GetEffect() == controlv1.EffectClass_EFFECT_CLASS_UNSPECIFIED
	return proposal.GetTenantId() == w.tenant && proposal.GetProjectId() == w.project &&
		(a.GetProvider() == w.upstream || unclassified)
}

// chain is what the events say, which open with a proposal.
func (t trails) chain(events []*controlv1.Event) Chain {
	first := events[0]
	a := first.GetProposed().GetAction()
	c := Chain{
		RequestID: text(first.GetRequestId()),
		Effect:    word(a.GetEffect().String(), "EFFECT_CLASS_"), Mode: modeOf(events),
		Events: Events{Count: len(events), Proposed: text(first.GetEventId())},
	}
	if first.GetOccurredAt().IsValid() {
		c.ProposedAt = first.GetOccurredAt().AsTime()
	}
	if a.GetKind() == channel.KindTool && isToolName(a.GetName()) {
		c.Tool = a.GetName()
	} else {
		c.ToolWithheld = true
	}
	c.State = c.follow(events)
	if s := t.judge(events); s != "" {
		c.State = s
	}
	if c.Policy != nil {
		c.Policy.Version = t.versionOf(first, c.Policy.Digest)
	}
	c.derive()
	return c
}

// judge is the state of a chain that is not one coherent account of a request,
// and empty for one that is.
func (t trails) judge(events []*controlv1.Event) State {
	err := trailchain.Validate(events)
	unsound := func(ev *controlv1.Event) bool { return t.repeated[ev.GetEventId()] || !ofItsRequest(ev) }
	switch {
	case err != nil && !errors.Is(err, trailchain.ErrIndeterminate),
		slices.ContainsFunc(events, unsound), !events[0].GetOccurredAt().IsValid():
		return StateBroken
	case err != nil || slices.ContainsFunc(events, unreadable):
		return StateIndeterminate
	}
	return ""
}

// ofItsRequest reports whether the event carries the record its kind is
// about, and the record is of the event's own request.
func ofItsRequest(ev *controlv1.Event) bool {
	request := ev.GetRequestId()
	switch ev.GetKind() {
	case controlv1.EventKind_EVENT_KIND_ACTION_PROPOSED:
		p := ev.GetProposed()
		return p.GetRequestId() == request && p.GetTenantId() == ev.GetTenantId() && p.GetProjectId() == ev.GetProjectId()
	case controlv1.EventKind_EVENT_KIND_POLICY_DECIDED, controlv1.EventKind_EVENT_KIND_ACTION_BLOCKED:
		return ev.GetDecision().GetRequestId() == request
	case controlv1.EventKind_EVENT_KIND_APPROVAL_REQUESTED, controlv1.EventKind_EVENT_KIND_APPROVAL_DECIDED,
		controlv1.EventKind_EVENT_KIND_APPROVAL_EXPIRED:
		return ev.GetApproval().GetRequestId() == request
	case controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED, controlv1.EventKind_EVENT_KIND_ACTION_FAILED:
		return ev.GetResult().GetRequestId() == request && ev.GetResult().GetExecutionId() == ev.GetExecutionId()
	}
	return true
}

// unreadable reports an event whose record names a version of another major,
// which the event's own version does not vouch for.
func unreadable(ev *controlv1.Event) bool {
	var record interface{ GetSchemaVersion() string }
	switch p := ev.GetPayload().(type) {
	case *controlv1.Event_Proposed:
		record = p.Proposed
	case *controlv1.Event_Decision:
		record = p.Decision
	case *controlv1.Event_Approval:
		record = p.Approval
	case *controlv1.Event_Result:
		record = p.Result
	default:
		return false
	}
	return !strictjson.IsVersion(record.GetSchemaVersion(), contractMajor())
}

// contractMajor is the major of the contract this build was generated from.
func contractMajor() string {
	pkg := string((&controlv1.Event{}).ProtoReflect().Descriptor().ParentFile().Package())
	return strings.TrimPrefix(pkg[strings.LastIndex(pkg, ".")+1:], "v")
}

// modeOf is the mode the chain was decided under, or the first one in it that
// enforces nothing.
func modeOf(events []*controlv1.Event) string {
	mode := ""
	for _, ev := range events {
		m := word(ev.GetEnforcementMode().String(), "ENFORCEMENT_MODE_")
		if !enforces(m) {
			return m
		}
		if mode == "" || ev.GetKind() == controlv1.EventKind_EVENT_KIND_POLICY_DECIDED {
			mode = m
		}
	}
	return mode
}

// follow fills in what each event of the chain adds, and is how far the call
// got. It reads a chain that is not coherent too, which judge names.
func (c *Chain) follow(events []*controlv1.Event) State {
	state := StateUnfinished
	for _, ev := range events {
		id := text(ev.GetEventId())
		switch ev.GetKind() {
		case controlv1.EventKind_EVENT_KIND_POLICY_DECIDED:
			c.Events.Decided, c.Decision = id, decisionOf(ev.GetDecision())
			if digest := ev.GetDecision().GetPolicyBundleDigest(); digest != "" {
				c.Policy = &Policy{Digest: text(digest)}
			}
		case controlv1.EventKind_EVENT_KIND_APPROVAL_REQUESTED:
			c.Events.Held, state = id, StateWaiting
		case controlv1.EventKind_EVENT_KIND_APPROVAL_DECIDED, controlv1.EventKind_EVENT_KIND_APPROVAL_EXPIRED:
			state = StateUnfinished
		case controlv1.EventKind_EVENT_KIND_ACTION_STARTED:
			// Until its end is on record, what a started call did is not known.
			c.Events.Started, state = id, StateUncertain
		case controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED, controlv1.EventKind_EVENT_KIND_ACTION_FAILED:
			c.Events.Ended, c.Status = id, word(ev.GetResult().GetStatus().String(), "RESULT_STATUS_")
			state = ended(ev)
		case controlv1.EventKind_EVENT_KIND_ACTION_BLOCKED:
			c.Events.Ended, state = id, StateRefused
			// The plane also blocks on its own account, by another decision.
			if d := decisionOf(ev.GetDecision()); c.Decision == nil || d.ID != c.Decision.ID {
				c.Block = d
			}
		}
	}
	return state
}

// ended is the state of a call whose end is on record.
func ended(ev *controlv1.Event) State {
	switch ev.GetResult().GetStatus() {
	case controlv1.ResultStatus_RESULT_STATUS_SUCCESS:
		if ev.GetKind() == controlv1.EventKind_EVENT_KIND_ACTION_COMPLETED {
			return StateRan
		}
		return StateFailed
	case controlv1.ResultStatus_RESULT_STATUS_FAILURE, controlv1.ResultStatus_RESULT_STATUS_BLOCKED:
		return StateFailed
	}
	return StateUncertain
}

func decisionOf(d *controlv1.Decision) *Decision {
	out := &Decision{ID: text(d.GetDecisionId()), Verdict: word(d.GetVerdict().String(), "VERDICT_")}
	for _, code := range d.GetReasonCodes() {
		out.Codes = append(out.Codes, text(code))
	}
	for _, id := range d.GetPolicyRuleIds() {
		out.RuleIDs = append(out.RuleIDs, text(id))
	}
	return out
}

// versionOf is the version the export gives the bundle with the digest, in an
// event of the same tenant and project. Two that differ give none.
func (t trails) versionOf(first *controlv1.Event, digest string) string {
	found := ""
	for _, ev := range t.events {
		ref := ev.GetPolicy()
		if ref == nil || ev.GetTenantId() != first.GetTenantId() || ev.GetProjectId() != first.GetProjectId() || text(ref.GetDigest()) != digest {
			continue
		}
		v := text(ref.GetVersion())
		if found != "" && v != found {
			return ""
		}
		found = v
	}
	return found
}

// text is a word of the export as the report repeats it.
func text(s string) string { return keytext.Printable(s) }

// word is an enum's value without the prefix of its kind. A number no build
// declares stays a number.
func word(value, prefix string) string { return strings.TrimPrefix(value, prefix) }

// isToolName reports whether a name can be shown. A caller chooses the name it
// asks for, so one with a character no path, URL or sentence does without is
// withheld.
func isToolName(s string) bool {
	return s != "" && len(s) <= maxToolBytes && !keytext.Holds(s) &&
		only(s, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_-.:")
}
