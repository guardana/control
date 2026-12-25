package mcp_test

import (
	"encoding/json"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/guardana/control/adapters/mcp"
	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
)

// deleteWith calls delete_file with args byte for byte, as an agent that
// writes its own numbers does.
func deleteWith(t *testing.T, agent *sdk.ClientSession, args string) *sdk.CallToolResult {
	t.Helper()
	res, err := agent.CallTool(ctxT(t), &sdk.CallToolParams{Name: "delete_file", Arguments: json.RawMessage(args)})
	if err != nil {
		t.Fatalf("delete_file with %s: %v", args, err)
	}
	return res
}

// TestAnApprovalCoversANumbersValueNotItsSpelling: a call approved with 0 is
// covered when it comes back with -0.0, which has the same value, and the
// upstream receives the spelling that was sent, not the one that was
// approved. A 1 is another value: it is held anew and never runs.
func TestAnApprovalCoversANumbersValueNotItsSpelling(t *testing.T) {
	for _, tc := range []struct {
		name, resumed string
		covered       bool
	}{
		{"negative zero as a fraction", `{"path":"/x","n":-0.0}`, true},
		{"one", `{"path":"/x","n":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t, mcp.KindStdio, rigOptions{mode: modeApprove, rules: []string{allowDeletes}})
			agent := r.connect(t, "agent-a")
			if res := deleteWith(t, agent, `{"path":"/x","n":0}`); res.Meta[metaAnswer] != "pending" {
				t.Fatalf("the first call was not held: %+v", res)
			}
			id := r.lastOf(t, kindRequested).GetApproval().GetApprovalId()
			if err := r.approvals.Answer(id, controlv1.ApprovalState_APPROVAL_STATE_APPROVED, "alice", "", time.Now()); err != nil {
				t.Fatal(err)
			}
			res := deleteWith(t, agent, tc.resumed)
			got := r.victim.args("delete_file")
			if !tc.covered {
				if res.Meta[metaAnswer] != "pending" || len(got) != 0 {
					t.Errorf("the approval of 0 let %s through: %+v, upstream received %q", tc.resumed, res, got)
				}
				return
			}
			if res.IsError || len(got) != 1 || string(got[0]) != tc.resumed {
				t.Errorf("the resumed call: %+v, upstream received %q, want %s once", res, got, tc.resumed)
			}
		})
	}
}
