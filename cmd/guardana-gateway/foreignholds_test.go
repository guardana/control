package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// foreignHold leaves in the tree's directories the hold a stopped plane of
// tenant and project was keeping under requestID.
func foreignHold(t *testing.T, records, holds, tenant, project, requestID string) {
	t.Helper()
	env := readEnvelope()
	env.TenantId, env.ProjectId = tenant, project
	env.Principal.TenantId, env.Resource.TenantId = tenant, tenant
	env.Resource.Id = "ord-" + requestID
	lostHoldOf(t, records, holds, time.Now().Add(10*time.Minute), lostCall{"apr-" + requestID, requestID, "evt-" + requestID, env})
}

// filesUnder is the content of every regular file in dir, by name.
func filesUnder(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	for _, name := range namesUnder(t, dir) {
		path := filepath.Join(dir, name)
		if info, err := os.Lstat(path); err != nil {
			t.Fatal(err)
		} else if !info.Mode().IsRegular() {
			continue
		}
		raw, err := os.ReadFile(path) //nolint:gosec // G304: a path this test composed under its own temporary directory
		if err != nil {
			t.Fatal(err)
		}
		out[name] = string(raw)
	}
	return out
}

// TestAStartLeavesTheHoldsOfOtherPlanes: the journal holds an entry of another
// project and one of another tenant, both sorting before the plane's own, and
// the bound is one entry. The start closes its own hold and leaves the two
// files and their records byte for byte, prints how many and where, and health
// counts them apart from what it could not measure. Doctor says the same
// before the start.
func TestAStartLeavesTheHoldsOfOtherPlanes(t *testing.T) {
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	foreignHold(t, records, holds, "acme", "billing", "a-req-project")
	foreignHold(t, records, holds, "globex", "orders", "b-req-tenant")
	foreign := filesUnder(t, holds)
	foreignRecords := recordsUnder(t, records)
	lostHold(t, records, holds, time.Now().Add(10*time.Minute))
	setEnv(t, "approvals.reconcile_max", "1")

	line := doctorLine(t, tr, "ok      approvals ")
	for _, want := range []string{"would close 1 lost hold(s)", "2 entry(ies) of another tenant or project would be left as they are", filepath.ToSlash(holds)} {
		if !strings.Contains(line, want) {
			t.Errorf("the approvals line is %q, want it to say %q", line, want)
		}
	}

	p := tr.plane(t)
	var out bytes.Buffer
	p.settle(context.Background(), &out)
	for _, want := range []string{
		"lost holds: 1 closed, 0 left open, 0 interrupted, 0 unreadable; the pass read every entry\n",
		"holds of another tenant or project: 2 left as they were in " + filepath.ToSlash(holds) + "\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("the start printed %q, want it to hold %q", out.String(), want)
		}
	}
	after := filesUnder(t, holds)
	if len(after) != len(foreign) {
		t.Errorf("the journal holds %d file(s) after the start, want the %d there before the plane's own hold", len(after), len(foreign))
	}
	for name, was := range foreign {
		if after[name] != was {
			t.Errorf("%s changed across the start", name)
		}
	}
	if got := recordsUnder(t, records); !slices.Equal(got, foreignRecords) {
		t.Errorf("the records after the start are %v, want the other planes' %v", got, foreignRecords)
	}
	_, body := ask(t, p, "/healthz")
	answer := approvalsAnswer(t, body)
	for key, want := range map[string]any{
		"holds_foreign": float64(2), "holds_closed": float64(1), "holds_unmeasured": float64(0),
		"reconcile_incomplete": false, "give_ups_unconfirmed": float64(0),
	} {
		if answer[key] != want {
			t.Errorf("approvals.%s is %v, want %v", key, answer[key], want)
		}
	}
}

// TestAStartOverTooManyForeignHoldsSaysItsOwnMayStand: more entries of another
// project than approvals.max_records, all sorting first. The pass stops at
// them, and doctor and the start each name that as why the plane's own hold
// was not reached; its entry stands for a later pass.
func TestAStartOverTooManyForeignHoldsSaysItsOwnMayStand(t *testing.T) {
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	for _, id := range []string{"a-req-1", "a-req-2", "a-req-3"} {
		foreignHold(t, records, holds, "acme", "billing", id)
	}
	lostHold(t, records, holds, time.Now().Add(10*time.Minute))
	setEnv(t, "approvals.max_records", "2")
	setEnv(t, "approvals.max_held", "1")
	const cause = "more entries of another tenant or project than approvals.max_records stopped the pass, so a hold of this plane's own may stand unread"

	if line := doctorLine(t, tr, "unknown approvals "); !strings.Contains(line, cause) || !strings.Contains(line, "would close 0 lost hold(s)") {
		t.Errorf("the approvals line is %q, want it to close nothing and say %q", line, cause)
	}
	before := filesUnder(t, holds)
	p := tr.plane(t)
	var out bytes.Buffer
	p.settle(context.Background(), &out)
	if !strings.Contains(out.String(), "lost holds: 0 closed") || !strings.Contains(out.String(), "a floor and not a total") || !strings.Contains(out.String(), cause) {
		t.Errorf("the start printed %q, want nothing closed, a floor and %q", out.String(), cause)
	}
	after := filesUnder(t, holds)
	for name, was := range before {
		if after[name] != was {
			t.Errorf("%s changed across a start that did not reach it", name)
		}
	}
	if s := p.pipeline.Stats(); !s.ReconcileIncomplete || s.HoldsForeign != 2 || s.HoldsClosed != 0 {
		t.Errorf("Stats = %+v; want an incomplete pass, two foreign holds and none closed", s)
	}
}

// TestAStartWithNoForeignHoldSaysNothingOfOne: the line about other planes'
// holds is printed only where there is one.
func TestAStartWithNoForeignHoldSaysNothingOfOne(t *testing.T) {
	tr := newTree(t)
	records, holds := tr.fileProvider(t)
	lostHold(t, records, holds, time.Now().Add(10*time.Minute))
	var out bytes.Buffer
	tr.plane(t).settle(context.Background(), &out)
	if !strings.Contains(out.String(), "lost holds: 1 closed") || strings.Contains(out.String(), "another tenant") {
		t.Errorf("the start printed %q, want its own hold closed and no other plane named", out.String())
	}
}
