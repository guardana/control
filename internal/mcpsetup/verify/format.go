package verify

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"

	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/pkg/contract"
)

// Kind is the format a report names.
const Kind = "mcp-setup-report/v1alpha1"

// The bounds of a report.
const (
	MaxBytes = 1 << 20
	// MaxChains bounds the chains listed. The rest are counted.
	MaxChains = 64
	// maxChainBytes bounds one chain as it is written, so that MaxChains of them
	// and the rest of a report are within MaxBytes.
	maxChainBytes = 14 << 10
	// maxTextBytes bounds each text beside the chains but the paths, whose bytes
	// quoting may escape to four each.
	maxTextBytes = 4*contract.MaxStringBytes + 2
	maxPathBytes = 4*inventory.MaxPathBytes + 2
)

// Error is a refusal by this package, matched with errors.Is.
type Error string

// Error returns the refusal's text.
func (e Error) Error() string { return string(e) }

// The refusals of a report that is written or read. None quotes a document.
const (
	// ErrTooLarge is a document over MaxBytes.
	ErrTooLarge  Error = "verify: the report is too large"
	ErrKind      Error = "verify: another kind of document than " + Kind
	ErrMalformed Error = "verify: malformed report"
)

// Caller is the sentence every report carries.
const Caller = "Evidence cannot show which program made a call: it records the principal of the plane's listener, or of the token the caller sent."

// Report is what an export shows of an applied plan. Every text in it that
// comes from a file has been through keytext.Printable.
type Report struct {
	Kind string `json:"kind"`
	// PlanSHA256 is the digest of the plan's file, byte for byte.
	PlanSHA256 string `json:"plan_sha256"`
	Export     Export `json:"export"`
	// Path is the client's file, and Server the entry the plan changes in it.
	Path   string `json:"path"`
	Server string `json:"server"`
	// AppliedAt is when the plan was first applied, as the backup says.
	AppliedAt time.Time `json:"applied_at"`
	// CountedFrom is the time after which a call has to be proposed to be looked
	// at, and CountedFromTimeOf whose time it is.
	CountedFrom       time.Time     `json:"counted_from"`
	CountedFromTimeOf TimeOf        `json:"counted_from_time_of"`
	Plane             Plane         `json:"plane"`
	File              FileState     `json:"file"`
	Shadow            change.Shadow `json:"shadow"`
	Result            Result        `json:"result"`
	// Because is why the result is not shown, and empty when it is.
	Because []Missing `json:"because,omitempty"`
	Caller  string    `json:"caller"`
	// Chains is at most MaxChains of the plane's calls, in the order the export
	// has their proposals in, and NotListed counts the others.
	Chains     []Chain    `json:"chains"`
	NotListed  int        `json:"chains_not_listed"`
	PassedOver PassedOver `json:"passed_over"`
	// Gaps is never empty: no report says anything of the export's integrity.
	Gaps []Gap `json:"gaps"`
}

// Export is the evidence export the report was made from.
type Export struct {
	SHA256 string `json:"sha256"`
	Events int    `json:"events"`
}

// Plane is the plane's configuration as the report was made from it.
type Plane struct {
	Config string `json:"config"`
	SHA256 string `json:"config_sha256"`
	// PlannedSHA256 is the digest of the configuration the plan was made from.
	PlannedSHA256 string `json:"planned_config_sha256"`
	Tenant        string `json:"tenant_id"`
	Project       string `json:"project_id"`
	Upstream      string `json:"upstream"`
}

// PassedOver counts the chains the report does not look at.
type PassedOver struct {
	// BeforeApplied is a chain proposed no later than the time counted from.
	BeforeApplied int `json:"before_applied"`
	// OtherPlane is a chain of another tenant, project or upstream.
	OtherPlane int `json:"of_another_plane"`
	// NoProposal is a request whose first events in the export precede any
	// proposal.
	NoProposal int `json:"without_proposal"`
}

// Chain is one proposed call and what became of it.
type Chain struct {
	RequestID string `json:"request_id"`
	// ProposedAt is the plane's time of the proposal, and absent when it has
	// none.
	ProposedAt time.Time `json:"proposed_at,omitzero"`
	State      State     `json:"state"`
	// Shows is what the chain counts as, and Because why it counts as nothing.
	// Exactly one of them is there.
	Shows   Shows  `json:"shows,omitempty"`
	Because Reason `json:"because,omitempty"`
	// Tool is the tool called. It is withheld when what was asked for is no tool
	// or its name holds more than a name does.
	Tool         string `json:"tool,omitempty"`
	ToolWithheld bool   `json:"tool_withheld,omitempty"`
	Effect       string `json:"effect"`
	Mode         string `json:"mode"`
	Events       Events `json:"events"`
	// Decision is the policy's, and Block the plane's own where it blocked the
	// call by another one.
	Decision *Decision `json:"decision,omitempty"`
	Block    *Decision `json:"block,omitempty"`
	Policy   *Policy   `json:"policy,omitempty"`
	// Status is the recorded status of the call's result.
	Status string `json:"result_status,omitempty"`
	Next   Next   `json:"next_step,omitempty"`
}

// Events is the chain's events: how many, and the ids of those that say what
// became of the call. Held is the last request for an approval.
type Events struct {
	Count    int    `json:"count"`
	Proposed string `json:"proposed"`
	Decided  string `json:"decided,omitempty"`
	Held     string `json:"held,omitempty"`
	Started  string `json:"started,omitempty"`
	Ended    string `json:"ended,omitempty"`
}

// Decision is one recorded decision.
type Decision struct {
	ID      string   `json:"id"`
	Verdict string   `json:"verdict"`
	Codes   []string `json:"codes,omitempty"`
	RuleIDs []string `json:"rule_ids,omitempty"`
}

// Policy is the bundle the policy's decision names, with the version an event
// of the export gives it.
type Policy struct {
	Digest  string `json:"digest"`
	Version string `json:"version,omitempty"`
}

// Gap is something the report cannot say, and Detail its cause where it has
// one.
type Gap struct {
	Code   GapCode `json:"code"`
	Detail string  `json:"detail,omitempty"`
}

// Encode is the report as a document Read reads, refused when it is not one
// Build makes. The bounds of its parts keep it within MaxBytes.
func Encode(r Report) ([]byte, error) {
	if err := r.check(); err != nil {
		return nil, err
	}
	return encode(r, "")
}

func encode(document any, prefix string) ([]byte, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	enc.SetIndent(prefix, "  ")
	if err := enc.Encode(document); err != nil {
		return nil, malformed("a value no document can hold")
	}
	return out.Bytes(), nil
}

// size is how many bytes the chain takes in a report.
func (c Chain) size() (int, error) {
	raw, err := encode(c, "    ")
	return len(raw), err
}

// Read reads one report and refuses any that Encode would not write: a member
// it does not have, one named twice or in another case, one of another kind, a
// text a terminal would obey, and a result, a reason or a next step that does
// not follow from the rest. That its digests and ids are those of a plan and an
// export is for who holds them to check.
func Read(raw []byte) (Report, error) {
	if len(raw) > MaxBytes {
		return Report{}, fmt.Errorf("%w: over %d bytes", ErrTooLarge, MaxBytes)
	}
	if _, err := mcpsetup.ParseDocument(raw, MaxBytes); err != nil {
		return Report{}, fmt.Errorf("%w: %w", ErrMalformed, err)
	}
	if err := checkKind(raw); err != nil {
		return Report{}, err
	}
	var r Report
	if err := json.Unmarshal(raw, &r); err != nil {
		return Report{}, malformed("a value of another kind than its member takes")
	}
	if same, err := saysAll(raw, r); err != nil || !same {
		return Report{}, malformed("a member the format does not have, or one missing, in another case or with no value")
	}
	if err := r.check(); err != nil {
		return Report{}, err
	}
	return r, nil
}

// checkKind refuses a document of another kind, naming the kind when it is
// spelled as one.
func checkKind(raw []byte) error {
	var head map[string]json.RawMessage
	if err := json.Unmarshal(raw, &head); err != nil {
		return malformed("not an object")
	}
	var kind string
	if json.Unmarshal(head["kind"], &kind) != nil || kind == "" {
		return malformed("no kind")
	}
	switch {
	case kind == Kind:
		return nil
	case len(kind) > 64 || !only(kind, "abcdefghijklmnopqrstuvwxyz0123456789-/."):
		return ErrKind
	}
	return fmt.Errorf("%w: it is %s", ErrKind, kind)
}

// saysAll reports whether raw holds the members r is written with and no
// other. The decoder alone passes over a member it does not know and takes a
// name in another case, null for any value and an absent member for an empty
// one.
func saysAll(raw []byte, r Report) (bool, error) {
	written, err := json.Marshal(r)
	if err != nil {
		return false, err
	}
	var given, own any
	if err := errors.Join(json.Unmarshal(raw, &given), json.Unmarshal(written, &own)); err != nil {
		return false, err
	}
	return reflect.DeepEqual(given, own), nil
}
