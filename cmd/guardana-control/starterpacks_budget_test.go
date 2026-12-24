package main

import (
	"slices"
	"testing"
	"time"

	"github.com/guardana/control/internal/core"
)

// TestStarterPacksYieldToANarrowerBudget: an operator's budget below the hour
// a pack states is the one in force: a call is judged by its rule at that age
// and blocked as stale a nanosecond past it, still inside the pack's hour.
func TestStarterPacksYieldToANarrowerBudget(t *testing.T) {
	for _, c := range []struct {
		pack, class, code string
		action            core.EnforcementAction
	}{
		{"read-only", "EFFECT_CLASS_READ", "RULE_ALLOW", core.Execute},
		{"approval-for-writes", "EFFECT_CLASS_READ", "RULE_ALLOW", core.Execute},
		{"approval-for-writes", "EFFECT_CLASS_WRITE", "APPROVAL_REQUIRED", core.AwaitApproval},
	} {
		for _, budget := range []time.Duration{time.Minute, 3599 * time.Second} {
			envelope, args := starterCall(t, c.class, "staging")
			if got := decideStarterWithin(t, c.pack, envelope, args, budget, budget, false); got.action != c.action || !slices.Equal(got.codes, []string{c.code}) {
				t.Errorf("%s: %s at a budget of %s: %s, want its rule's %s", c.pack, c.class, budget, got, c.code)
			}
			if got := decideStarterWithin(t, c.pack, envelope, args, budget+1, budget, false); got.action != core.Block || !slices.Equal(got.codes, []string{"POLICY_STALE", c.code}) {
				t.Errorf("%s: %s a nanosecond past a budget of %s: %s, want it blocked as POLICY_STALE", c.pack, c.class, budget, got)
			}
		}
	}
}
