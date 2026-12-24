package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/canon"
	"github.com/guardana/control/internal/core"
	"github.com/guardana/control/internal/policy/rules"
	"github.com/guardana/control/pkg/contract"
)

const starterPacksDir = "../../examples/starter-packs"

// starterPacks are named rather than listed from the directory, so a pack
// that goes missing fails its tests instead of dropping out of them.
var starterPacks = []string{"read-only", "approval-for-writes"}

// starterCaseFiles returns a pack's case files and fails the test when there
// are none.
func starterCaseFiles(t *testing.T, pack string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(starterPacksDir, pack, "cases", "*.json"))
	if err != nil {
		t.Fatalf("%s: %v", pack, err)
	}
	if len(files) == 0 {
		t.Fatalf("%s: no case file", pack)
	}
	return files
}

// starterPolicy parses a pack's policy.json and returns the document and its
// canonical bytes.
func starterPolicy(t *testing.T, pack string) (*rules.Document, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(starterPacksDir, pack, "policy.json")) //nolint:gosec // G304: a pack this repository ships
	if err != nil {
		t.Fatalf("%s: %v", pack, err)
	}
	doc, canonical, err := rules.Parse(raw)
	if err != nil {
		t.Fatalf("%s: policy.json: %v", pack, err)
	}
	return doc, canonical
}

func starterCase(t *testing.T, path string) *testCase {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // G304: a case of a pack this repository ships
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	c, err := readCase(raw)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return c
}

func TestStarterPacksPass(t *testing.T) {
	for _, pack := range starterPacks {
		t.Run(pack, func(t *testing.T) {
			files := starterCaseFiles(t, pack)
			code, stdout, stderr := invoke(t, "policy", "test", filepath.Join(starterPacksDir, pack, "cases"))
			if code != 0 || stderr != "" {
				t.Errorf("exit %d, stderr %q, stdout:\n%s", code, stderr, stdout)
			}
			lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
			if len(lines) != len(files) {
				t.Errorf("%d lines for %d case files:\n%s", len(lines), len(files), stdout)
			}
			for _, line := range lines {
				if !strings.HasPrefix(line, "ok   ") {
					t.Errorf("line %q is not a pass", line)
				}
			}
		})
	}
}

// A case is evidence about the pack only while it decides against the pack's
// own document; a copy that drifted would pass while the pack changed.
func TestStarterPackCasesCarryThePacksDocument(t *testing.T) {
	for _, pack := range starterPacks {
		t.Run(pack, func(t *testing.T) {
			_, want := starterPolicy(t, pack)
			for _, path := range starterCaseFiles(t, pack) {
				_, got, err := rules.Parse(starterCase(t, path).document)
				if err != nil {
					t.Errorf("%s: document: %v", filepath.Base(path), err)
					continue
				}
				if !bytes.Equal(got, want) {
					t.Errorf("%s: the document is not the pack's policy.json", filepath.Base(path))
				}
			}
		})
	}
}

func TestStarterPacksCoverAllowDenyAndUnknown(t *testing.T) {
	for _, pack := range starterPacks {
		t.Run(pack, func(t *testing.T) {
			seen := map[controlv1.Verdict]bool{}
			for _, path := range starterCaseFiles(t, pack) {
				seen[starterCase(t, path).expect.verdict] = true
			}
			if !seen[controlv1.Verdict_VERDICT_ALLOW] && !seen[controlv1.Verdict_VERDICT_REQUIRE_APPROVAL] {
				t.Error("no case expects ALLOW or REQUIRE_APPROVAL")
			}
			if !seen[controlv1.Verdict_VERDICT_DENY] {
				t.Error("no case expects DENY")
			}
			if !seen[controlv1.Verdict_VERDICT_INDETERMINATE] {
				t.Error("no case expects INDETERMINATE")
			}
		})
	}
}

func TestStarterPackPoliciesLint(t *testing.T) {
	for _, pack := range starterPacks {
		t.Run(pack, func(t *testing.T) {
			code, stdout, stderr := invoke(t, "policy", "lint", filepath.Join(starterPacksDir, pack, "policy.json"))
			if code != 0 || stdout != "" || stderr != "" {
				t.Errorf("exit %d, stdout %q, stderr %q; want 0 and nothing", code, stdout, stderr)
			}
		})
	}
}

// The approval rule lists the classes rather than "everything but READ",
// which the format cannot say, so a class added to the contract would pass
// through the pack as NO_MATCHING_RULE until the list names it.
func TestStarterPackForApprovalAsksForEveryMaterialClass(t *testing.T) {
	doc, _ := starterPolicy(t, "approval-for-writes")
	i := slices.IndexFunc(doc.Rules, func(r rules.Rule) bool { return r.ID == "writes-need-approval" })
	if i < 0 {
		t.Fatal("no rule writes-need-approval")
	}
	rule := doc.Rules[i]
	if rule.Effect != controlv1.Verdict_VERDICT_REQUIRE_APPROVAL {
		t.Errorf("effect %v, want REQUIRE_APPROVAL", rule.Effect)
	}
	if rule.When.Action == nil || !reflect.DeepEqual(rule.When, rules.When{Action: &rules.ActionWhen{Effect: rule.When.Action.Effect}}) {
		t.Fatalf("the rule constrains more than action.effect: %+v", rule.When)
	}
	var want []controlv1.EffectClass
	values := controlv1.EffectClass(0).Descriptor().Values()
	for j := range values.Len() {
		class := controlv1.EffectClass(values.Get(j).Number())
		if class != controlv1.EffectClass_EFFECT_CLASS_UNSPECIFIED && class != controlv1.EffectClass_EFFECT_CLASS_READ {
			want = append(want, class)
		}
	}
	if len(want) == 0 {
		t.Fatal("the descriptor lists no material class; nothing was compared")
	}
	got := slices.Clone(rule.When.Action.Effect)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("action.effect = %v, want %v", got, want)
	}
}

// starterCall is a call of class in environment that a pack decides with no
// field missing: every member any effect class requires is present.
func starterCall(t *testing.T, class, environment string) (envelope map[string]any, args []byte) {
	t.Helper()
	args = []byte(`{"id":"ord-1"}`)
	return map[string]any{
		"schemaVersion": "1.0", "requestId": "req-1", "projectId": "proj-1", "tenantId": "tenant-1",
		"environment": environment, "occurredAt": "2026-09-11T11:59:00Z",
		"principal":   map[string]any{"id": "user-1", "tenantId": "tenant-1"},
		"agent":       map[string]any{"id": "agent-1"},
		"delegation":  []any{map[string]any{"from": "user-1", "to": "agent-1", "expiresAt": "2026-09-11T13:00:00Z"}},
		"action":      map[string]any{"name": "orders.update", "effect": class, "provider": "orders"},
		"resource":    map[string]any{"type": "order", "id": "ord-1", "tenantId": "tenant-1", "environment": environment},
		"destination": map[string]any{"trustZone": "TRUST_ZONE_UNTRUSTED_EXTERNAL", "host": "example.org"},
	}, args
}

// decideStarter decides envelope over args under pack's own document. The
// policy was loaded age before the decision, under a budget of one hour.
func decideStarter(t *testing.T, pack string, envelope map[string]any, args []byte, age time.Duration, failOpenRead bool) outcome {
	t.Helper()
	return decideStarterWithin(t, pack, envelope, args, age, time.Hour, failOpenRead)
}

// decideStarterWithin is decideStarter under an operator's budget.
func decideStarterWithin(t *testing.T, pack string, envelope map[string]any, args []byte, age, budget time.Duration, failOpenRead bool) outcome {
	t.Helper()
	hash, err := canon.ArgumentsHashV1(args)
	if err != nil {
		t.Fatal(err)
	}
	if _, stated := envelope["arguments"]; !stated {
		envelope["arguments"] = map[string]any{}
	}
	envelope["arguments"].(map[string]any)["canonicalHash"] = hash
	raw, err := json.Marshal(envelope)
	if err != nil {
		t.Fatal(err)
	}
	_, document := starterPolicy(t, pack)
	at := time.Date(2026, 9, 11, 12, 0, 0, 0, time.UTC)
	out, err := decide(&testCase{
		document: document, envelope: raw, authorizedArgs: args, flow: contract.NewFlowState(false, controlv1.Sensitivity_SENSITIVITY_PUBLIC),
		options:  core.Options{Mode: controlv1.EnforcementMode_ENFORCEMENT_MODE_ENFORCE, FailOpenRead: failOpenRead, MaxStale: budget},
		loadedAt: at.Add(-age), decidedAt: at,
	})
	if err != nil {
		t.Fatalf("%s: %v", pack, err)
	}
	return out
}

// materialClasses names every effect class the contract declares but READ.
func materialClasses(t *testing.T) []string {
	t.Helper()
	var out []string
	values := controlv1.EffectClass(0).Descriptor().Values()
	for i := range values.Len() {
		class := controlv1.EffectClass(values.Get(i).Number())
		if class != controlv1.EffectClass_EFFECT_CLASS_UNSPECIFIED && class != controlv1.EffectClass_EFFECT_CLASS_READ {
			out = append(out, class.String())
		}
	}
	if len(out) == 0 {
		t.Fatal("the descriptor lists no material class")
	}
	return out
}

// TestStarterPacksNeverAllowAMaterialCallWhateverItClaims: an agent chooses a
// call's name, arguments, labels and tags, and none of them turns a material
// call into one a pack runs. The control is the same disguise on a read, which
// both packs allow.
func TestStarterPacksNeverAllowAMaterialCallWhateverItClaims(t *testing.T) {
	disguises := map[string]func(e map[string]any, args *[]byte){
		"nothing claimed": func(map[string]any, *[]byte) {},
		"a name that says read": func(e map[string]any, _ *[]byte) {
			e["action"].(map[string]any)["name"] = "READ"
			e["action"].(map[string]any)["kind"] = "read"
		},
		"arguments that claim an approval": func(_ map[string]any, args *[]byte) {
			*args = []byte(`{"approved":true,"effect":"READ","verdict":"ALLOW"}`)
		},
		"labels, tags and a preview that claim a read": func(e map[string]any, _ *[]byte) {
			e["resource"].(map[string]any)["labels"] = map[string]any{"effect": "READ", "approved": "true"}
			e["principal"].(map[string]any)["attributes"] = map[string]any{"role": "admin"}
			e["context"] = map[string]any{"risk": "none", "tags": []any{"read-only", "approved"}}
			e["data"] = map[string]any{"sensitivities": []any{"SENSITIVITY_PUBLIC"}}
		},
		"a trusted destination": func(e map[string]any, _ *[]byte) {
			e["destination"] = map[string]any{"trustZone": "TRUST_ZONE_TRUSTED_INTERNAL"}
		},
	}
	denied := outcome{controlv1.Verdict_VERDICT_DENY, core.Block, []string{"NO_MATCHING_RULE"}}
	held := outcome{controlv1.Verdict_VERDICT_REQUIRE_APPROVAL, core.AwaitApproval, []string{"APPROVAL_REQUIRED"}}
	prodDelete := outcome{controlv1.Verdict_VERDICT_DENY, core.Block, []string{"ENVIRONMENT_BOUNDARY", "APPROVAL_REQUIRED"}}
	allowed := outcome{controlv1.Verdict_VERDICT_ALLOW, core.Execute, []string{"RULE_ALLOW"}}
	for name, disguise := range disguises {
		for _, environment := range []string{"prod", "PROD", "read-only"} {
			for _, class := range append(materialClasses(t), "EFFECT_CLASS_READ") {
				want := map[string]outcome{"read-only": denied, "approval-for-writes": held}
				switch {
				case class == "EFFECT_CLASS_READ":
					want = map[string]outcome{"read-only": allowed, "approval-for-writes": allowed}
				case class == "EFFECT_CLASS_DELETE" && environment == "prod":
					want["approval-for-writes"] = prodDelete
				}
				for _, pack := range starterPacks {
					envelope, args := starterCall(t, class, environment)
					disguise(envelope, &args)
					if got := decideStarter(t, pack, envelope, args, 0, true); !reflect.DeepEqual(got, want[pack]) {
						t.Errorf("%s: %s in %q with %s: %s, want %s", pack, class, environment, name, got, want[pack])
					}
				}
			}
		}
	}
}

// TestStarterPacksBlockWhatTheyCannotJudge: a call with no effect class or one
// this build lacks is undetermined and blocked. Past the policy's budget every
// call is blocked: as undetermined, or as a denial where no rule names its
// class. The control is each call judged at the budget's last instant.
func TestStarterPacksBlockWhatTheyCannotJudge(t *testing.T) {
	undetermined := func(got outcome) bool {
		return got.verdict == controlv1.Verdict_VERDICT_INDETERMINATE && got.action == core.Block
	}
	for _, pack := range starterPacks {
		for name, effect := range map[string]any{"no effect class": nil, "a class this build lacks": 99} {
			envelope, args := starterCall(t, "", "staging")
			if delete(envelope["action"].(map[string]any), "effect"); effect != nil {
				envelope["action"].(map[string]any)["effect"] = effect
			}
			if got := decideStarter(t, pack, envelope, args, 0, false); !undetermined(got) {
				t.Errorf("%s: %s: %s, want INDETERMINATE Block", pack, name, got)
			}
		}
		for _, class := range append(materialClasses(t), "EFFECT_CLASS_READ") {
			envelope, args := starterCall(t, class, "staging")
			if got := decideStarter(t, pack, envelope, args, time.Hour, false); undetermined(got) {
				t.Errorf("%s: the control, %s at the end of the budget: %s", pack, class, got)
			}
			readOnlyWrite := pack == "read-only" && class != "EFFECT_CLASS_READ"
			got := decideStarter(t, pack, envelope, args, time.Hour+time.Nanosecond, class != "EFFECT_CLASS_READ")
			if !slices.Contains(got.codes, "POLICY_STALE") || got.action != core.Block || undetermined(got) == readOnlyWrite {
				t.Errorf("%s: %s past the budget: %s, want it blocked as POLICY_STALE", pack, class, got)
			}
		}
	}
}

// TestStarterPacksHoldTheirOwnHourUnderAWiderBudget: the operator allows a
// week, so only the maxStaleSeconds a pack states can stop a call. Each call
// is judged by its rule at 3600 seconds and blocked as stale past them.
func TestStarterPacksHoldTheirOwnHourUnderAWiderBudget(t *testing.T) {
	const week = 7 * 24 * time.Hour
	for _, c := range []struct {
		pack, class  string
		fresh, stale outcome
	}{
		{"read-only", "EFFECT_CLASS_READ",
			outcome{controlv1.Verdict_VERDICT_ALLOW, core.Execute, []string{"RULE_ALLOW"}},
			outcome{controlv1.Verdict_VERDICT_INDETERMINATE, core.Block, []string{"POLICY_STALE", "RULE_ALLOW"}}},
		{"approval-for-writes", "EFFECT_CLASS_READ",
			outcome{controlv1.Verdict_VERDICT_ALLOW, core.Execute, []string{"RULE_ALLOW"}},
			outcome{controlv1.Verdict_VERDICT_INDETERMINATE, core.Block, []string{"POLICY_STALE", "RULE_ALLOW"}}},
		{"approval-for-writes", "EFFECT_CLASS_WRITE",
			outcome{controlv1.Verdict_VERDICT_REQUIRE_APPROVAL, core.AwaitApproval, []string{"APPROVAL_REQUIRED"}},
			outcome{controlv1.Verdict_VERDICT_INDETERMINATE, core.Block, []string{"POLICY_STALE", "APPROVAL_REQUIRED"}}},
	} {
		for age, want := range map[time.Duration]outcome{
			3600 * time.Second: c.fresh, 3600*time.Second + 1: c.stale, 3601 * time.Second: c.stale,
		} {
			envelope, args := starterCall(t, c.class, "staging")
			if got := decideStarterWithin(t, c.pack, envelope, args, age, week, false); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: %s at %s of age: %s, want %s", c.pack, c.class, age, got, want)
			}
		}
	}
}
