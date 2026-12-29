package verify_test

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// document is a report with one of everything, written by hand: Build is not
// what it is held to.
const document = `{
  "kind": "mcp-setup-report/v1alpha1",
  "plan_sha256": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
  "export": {"sha256": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", "events": 12},
  "path": "/srv/work/servers.json",
  "server": "files",
  "applied_at": "2030-01-01T00:00:00Z",
  "counted_from": "2030-01-02T03:04:05Z",
  "counted_from_time_of": "client-file",
  "plane": {
    "config": "/srv/plane/plane.yaml",
    "config_sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
    "planned_config_sha256": "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
    "tenant_id": "acme", "project_id": "orders", "upstream": "files"
  },
  "file": "as-applied",
  "shadow": {"state": "none"},
  "result": "shown",
  "caller": "Evidence cannot show which program made a call: it records the principal of the plane's listener, or of the token the caller sent.",
  "chains": [
    {
      "request_id": "r1", "proposed_at": "2030-01-02T03:05:05Z", "state": "ran", "shows": "allowed",
      "tool": "read_file", "effect": "READ", "mode": "ENFORCE",
      "events": {"count": 4, "proposed": "e1", "decided": "e2", "started": "e3", "ended": "e4"},
      "decision": {"id": "d1", "verdict": "ALLOW", "rule_ids": ["reads"]},
      "policy": {"digest": "sha256:ab", "version": "7"},
      "result_status": "SUCCESS"
    },
    {
      "request_id": "r2", "proposed_at": "2030-01-02T03:06:05Z", "state": "waiting", "shows": "refused-or-held",
      "tool": "write_file", "effect": "WRITE", "mode": "APPROVE",
      "events": {"count": 3, "proposed": "e5", "decided": "e6", "held": "e7"},
      "decision": {"id": "d2", "verdict": "ALLOW", "codes": ["C"]},
      "next_step": "list-approvals"
    },
    {
      "request_id": "r3", "proposed_at": "2030-01-02T03:07:05Z", "state": "refused", "because": "not-enforced",
      "tool_withheld": true, "effect": "WRITE", "mode": "OBSERVE",
      "events": {"count": 3, "proposed": "e8", "decided": "e9", "ended": "e10"},
      "decision": {"id": "d3", "verdict": "ALLOW"}, "block": {"id": "d4", "verdict": "DENY"},
      "next_step": "read-rule-ids"
    },
    {
      "request_id": "r4", "state": "broken", "because": "chain-broken", "tool_withheld": true,
      "effect": "UNSPECIFIED", "mode": "ENFORCE", "events": {"count": 1, "proposed": "e11"}
    }
  ],
  "chains_not_listed": 2,
  "passed_over": {"before_applied": 1, "of_another_plane": 1, "without_proposal": 1},
  "gaps": [{"code": "export-not-verified"}, {"code": "export-not-whole", "detail": "it holds a gap"}]
}
`

func swap(t testing.TB, pairs ...string) string {
	t.Helper()
	out := document
	for pair := range slices.Chunk(pairs, 2) {
		if !strings.Contains(out, pair[0]) {
			t.Fatalf("no %q to replace", pair[0])
		}
		out = strings.Replace(out, pair[0], pair[len(pair)-1], 1)
	}
	return out
}

func TestAReportReadsAsItWasWritten(t *testing.T) {
	for name, doc := range map[string]string{
		"with one of everything":                 document,
		"of a whole export":                      swap(t, `, {"code": "export-not-whole", "detail": "it holds a gap"}`, ""),
		"counted from the backup":                swap(t, `"2030-01-01T00:00:00Z"`, `"2030-01-02T03:04:05Z"`, `"client-file"`, `"backup"`),
		"counted from the plane's configuration": swap(t, `"client-file"`, `"plane-config"`),
		"counted from the configuration for a file that is gone": swap(t, `"client-file"`, `"plane-config"`,
			`"as-applied"`, `"changed"`, `"result": "shown"`, `"result": "not-shown", "because": ["file-changed"]`),
		"of a file that is gone": swap(t, `"2030-01-01T00:00:00Z"`, `"2030-01-02T03:04:05Z"`, `"client-file"`, `"backup-alone"`,
			`"as-applied"`, `"changed"`, `"result": "shown"`, `"result": "not-shown", "because": ["file-changed"]`),
		"of a project path not judged": swap(t, `{"state": "none"}`, `{"state": "unknown", "because": ["project-path-not-judged"]}`,
			`"result": "shown"`, `"result": "not-shown", "because": ["shadow-unknown"]`),
		"shadowed": swap(t, `{"state": "none"}`, `{"state": "shadowed", "because": ["local-server", "managed-file"]}`,
			`"result": "shown"`, `"result": "not-shown", "because": ["shadowed"]`),
		"of a plane that changed": swap(t, `"config_sha256": "cccc`, `"config_sha256": "dddd`,
			`"result": "shown"`, `"result": "not-shown", "because": ["plane-config-changed"]`),
	} {
		r, err := verify.Read([]byte(doc))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		encoded(t, r)
	}
}

// TestAReportThatDoesNotFollowIsRefused: each document says more than its own
// records do, or holds what no report does.
func TestAReportThatDoesNotFollowIsRefused(t *testing.T) {
	const wasShown, notShown = `"result": "shown"`, `"result": "not-shown", "because": `
	for name, pairs := range map[string][]string{
		"a member it does not have":         {`"server"`, `"serves": 1, "server"`},
		"a member in another case":          {`"server"`, `"Server"`},
		"a member twice":                    {`"server"`, `"server": "files", "server"`},
		"a member missing":                  {`"chains_not_listed": 2,`, ``},
		"null for a value":                  {`"events": 12`, `"events": null`},
		"another kind of value":             {`"events": 12`, `"events": "12"`},
		"no chains":                         {`"chains": [`, `"chains": null, "x": [`},
		"a digest in upper case":            {`"aaaa`, `"AAAA`},
		"an empty path":                     {`"/srv/work/servers.json"`, `""`},
		"a path a terminal obeys":           {`"/srv/work/servers.json"`, `"/srv/\u001b[2J"`},
		"key text":                          {`"orders"`, `"-----BEGIN PRIVATE KEY-----"`},
		"a time that is not in UTC":         {`"2030-01-02T03:04:05Z"`, `"2030-01-02T04:04:05+01:00"`},
		"an apply that is not in UTC":       {`"2030-01-01T00:00:00Z"`, `"2030-01-01T00:00:00+01:00"`},
		"another word on who called":        {`Evidence cannot show which`, `Evidence shows which`},
		"another state of the file":         {`"as-applied"`, `"fine"`},
		"a changed file that is shown":      {`"as-applied"`, `"changed"`},
		"a shadow that is shown":            {`{"state": "none"}`, `{"state": "unknown", "because": ["managed-file"]}`},
		"a shadow with no reason":           {`{"state": "none"}`, `{"state": "unknown"}`, wasShown, notShown + `["shadow-unknown"]`},
		"a shadow of none, with one":        {`{"state": "none"}`, `{"state": "none", "because": ["managed-file"]}`},
		"a reason twice":                    {`{"state": "none"}`, `{"state": "unknown", "because": ["managed-file", "managed-file"]}`, wasShown, notShown + `["shadow-unknown"]`},
		"a reason nobody knows":             {`{"state": "none"}`, `{"state": "unknown", "because": ["else"]}`, wasShown, notShown + `["shadow-unknown"]`},
		"a found shadow called unknown":     {`{"state": "none"}`, `{"state": "unknown", "because": ["local-server"]}`, wasShown, notShown + `["shadow-unknown"]`},
		"shown for a reason":                {wasShown, wasShown + `, "because": ["plane-config-changed"]`},
		"a changed plane that is shown":     {`"config_sha256": "cccc`, `"config_sha256": "dddd`},
		"another plane that is shown":       {`"planned_config_sha256": "cccc`, `"planned_config_sha256": "dddd`},
		"a plane that did not change":       {wasShown, notShown + `["plane-config-changed"]`},
		"no digest of the plan's":           {`"planned_config_sha256": "cccc`, `"planned_config_sha256": "cc`},
		"counted from before the backup":    {`"2030-01-02T03:04:05Z"`, `"2029-01-02T03:04:05Z"`},
		"counted from another time":         {`"client-file"`, `"backup"`},
		"counted from the backup's alone":   {`"2030-01-01T00:00:00Z"`, `"2030-01-02T03:04:05Z"`, `"client-file"`, `"backup-alone"`},
		"counted from nobody's time":        {`"client-file"`, `"else"`},
		"a configuration as the backup":     {`"2030-01-01T00:00:00Z"`, `"2030-01-02T03:04:05Z"`, `"client-file"`, `"plane-config"`},
		"a configuration before the backup": {`"2030-01-02T03:04:05Z"`, `"2029-01-02T03:04:05Z"`, `"client-file"`, `"plane-config"`},
		"counted from no time":              {`"2030-01-02T03:04:05Z"`, `"0001-01-01T00:00:00Z"`},
		"not shown for none":                {wasShown, `"result": "not-shown"`},
		"a gap nobody knows":                {`"code": "export-not-whole"`, `"code": "else"`},
		"a gap twice":                       {`{"code": "export-not-verified"}`, `{"code": "export-not-verified"}, {"code": "export-not-verified"}`},
		"the standing gap left out":         {`{"code": "export-not-verified"}, `, ``},
		"no gap":                            {`[{"code": "export-not-verified"}, {"code": "export-not-whole", "detail": "it holds a gap"}]`, `[]`},
		"gaps out of order":                 {`{"code": "export-not-verified"}, `, ``, `"it holds a gap"}`, `"it holds a gap"}, {"code": "export-not-verified"}`},
		"a gap with no cause":               {`, "detail": "it holds a gap"`, ``},
		"a gap with a cause it has none":    {`{"code": "export-not-verified"}`, `{"code": "export-not-verified", "detail": "x"}`},
		"fewer than none":                   {`"chains_not_listed": 2`, `"chains_not_listed": -1`},
		"a chain of no known state":         {`"state": "ran"`, `"state": "fine"`},
		"a chain that shows both":           {`"shows": "allowed"`, `"shows": "refused-or-held"`},
		"an observed chain that shows":      {`"because": "not-enforced"`, `"shows": "refused-or-held"`},
		"a broken chain that shows":         {`"because": "chain-broken"`, `"shows": "allowed"`},
		"an uncertain chain that ran":       {`"result_status": "SUCCESS"`, `"result_status": "TIMEOUT"`},
		"a chain that ran with no start":    {`"started": "e3", `, ``},
		"a chain that ran with no end":      {`, "ended": "e4"`, ``},
		"a wait with no request":            {`, "held": "e7"`, ``},
		"a decision with no event":          {`"decided": "e2", `, ``},
		"an event with no decision":         {`"decision": {"id": "d2", "verdict": "ALLOW", "codes": ["C"]},`, ``},
		"a block of a call that waits":      {`"next_step": "list-approvals"`, `"block": {"id": "d9", "verdict": "DENY"}, "next_step": "list-approvals"`},
		"a refused chain that waits":        {`"state": "refused"`, `"state": "waiting"`, `"read-rule-ids"`, `"list-approvals"`},
		"more events than are counted":      {`"count": 4`, `"count": 3`},
		"a chain with no request":           {`"request_id": "r1"`, `"request_id": ""`},
		"a chain with no time":              {`"proposed_at": "2030-01-02T03:05:05Z", `, ``},
		"a chain as old as is counted from": {`"2030-01-02T03:05:05Z"`, `"2030-01-02T03:04:05Z"`},
		"another next step":                 {`"list-approvals"`, `"read-rule-ids"`},
		"a tool that is a path":             {`"read_file"`, `"/srv/read"`},
		"a tool and no tool":                {`"tool": "read_file"`, `"tool": "read_file", "tool_withheld": true`},
		"a rule a terminal obeys":           {`"reads"`, `"\u001b[2J"`},
		"an effect that is a sentence":      {`"effect": "READ"`, `"effect": "read it"`},
	} {
		r, err := verify.Read([]byte(swap(t, pairs...)))
		if !errors.Is(err, verify.ErrMalformed) || !reflect.DeepEqual(r, verify.Report{}) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, doc := range map[string]string{"nothing": "", "a list": "[]", "two documents": document + document, "a comment": "//\n" + document,
		"no kind": swap(t, `"kind"`, `"kinds"`)} {
		if _, err := verify.Read([]byte(doc)); !errors.Is(err, verify.ErrMalformed) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestAnotherKindIsRefusedByName(t *testing.T) {
	_, err := verify.Read([]byte(swap(t, "report/v1alpha1", "report/v1alpha2")))
	if !errors.Is(err, verify.ErrKind) || !strings.Contains(err.Error(), "mcp-setup-report/v1alpha2") {
		t.Errorf("%v", err)
	}
	_, err = verify.Read([]byte(swap(t, "mcp-setup-report/v1alpha1", "a "+marker)))
	if !errors.Is(err, verify.ErrKind) || strings.Contains(err.Error(), marker) {
		t.Errorf("%v", err)
	}
	r, err := verify.Read([]byte(document))
	must(t, err)
	r.Kind = "mcp-setup-report/v1alpha2"
	if raw, err := verify.Encode(r); !errors.Is(err, verify.ErrKind) || raw != nil {
		t.Errorf("written: %v", err)
	}
}

// TestAReportHoldsItsBounds: a document of 1 MiB and 64 chains read, and one
// byte or chain more does not.
func TestAReportHoldsItsBounds(t *testing.T) {
	full := document + strings.Repeat(" ", 1<<20-len(document))
	if _, err := verify.Read([]byte(full)); err != nil {
		t.Errorf("a document of 1 MiB: %v", err)
	}
	if _, err := verify.Read([]byte(full + " ")); !errors.Is(err, verify.ErrTooLarge) {
		t.Errorf("a byte more: %v", err)
	}
	r, err := verify.Read([]byte(document))
	must(t, err)
	r.Chains = append(r.Chains, slices.Repeat(r.Chains[3:], 60)...)
	encoded(t, r)
	r.Chains = append(r.Chains, r.Chains[3])
	if _, err := verify.Encode(r); !errors.Is(err, verify.ErrMalformed) {
		t.Errorf("65 chains: %v", err)
	}
}

// TestTheLargestReportIsWithinItsBound: every text at its bound in what JSON
// spells longest, and 64 chains of the largest size.
func TestTheLargestReportIsWithinItsBound(t *testing.T) {
	r, err := verify.Read([]byte(document))
	must(t, err)
	quoted := func(n int) string { return strings.Repeat(`\`, n) }
	r.Path, r.Plane.Config = quoted(4*4096+2), quoted(4*4096+2)
	r.Server, r.Plane.Tenant, r.Plane.Project, r.Plane.Upstream = quoted(4*1024+2), quoted(4*1024+2), quoted(4*1024+2), quoted(4*1024+2)
	r.Gaps[1].Detail = quoted(4*1024 + 2)
	r.Shadow = change.Shadow{State: "shadowed", Because: []change.Reason{
		"local-server", "home-file-not-looked-for", "home-file-refused", "home-file-maybe-moved", "project-spelled-another-way", "project-path-not-judged",
		"managed-file", "managed-file-not-looked-for"}}
	r.Result, r.Because = "not-shown", []verify.Missing{"no-allowed-call", "no-refused-or-held-call", "shadowed"}
	big := r.Chains[3]
	n, err := big.Size()
	must(t, err)
	big.RequestID += strings.Repeat("x", 14<<10-n)
	r.Chains = slices.Repeat([]verify.Chain{big}, 64)
	if doc := encoded(t, r); len(doc) > 1<<20 {
		t.Errorf("%d bytes", len(doc))
	}
	r.Chains[63].RequestID += "x"
	if _, err := verify.Encode(r); !errors.Is(err, verify.ErrMalformed) {
		t.Errorf("a chain over its bound: %v", err)
	}
}

// TestEachTextHasItsBound: the texts beside the chains at their bounds, and one
// byte more.
func TestEachTextHasItsBound(t *testing.T) {
	for name, c := range map[string]struct {
		at    func(*verify.Report) *string
		bound int
	}{
		"path":     {func(r *verify.Report) *string { return &r.Path }, 4*4096 + 2},
		"config":   {func(r *verify.Report) *string { return &r.Plane.Config }, 4*4096 + 2},
		"server":   {func(r *verify.Report) *string { return &r.Server }, 4*1024 + 2},
		"tenant":   {func(r *verify.Report) *string { return &r.Plane.Tenant }, 4*1024 + 2},
		"project":  {func(r *verify.Report) *string { return &r.Plane.Project }, 4*1024 + 2},
		"upstream": {func(r *verify.Report) *string { return &r.Plane.Upstream }, 4*1024 + 2},
		"detail":   {func(r *verify.Report) *string { return &r.Gaps[1].Detail }, 4*1024 + 2},
	} {
		r, err := verify.Read([]byte(document))
		must(t, err)
		*c.at(&r) = strings.Repeat("x", c.bound)
		encoded(t, r)
		*c.at(&r) += "x"
		if _, err := verify.Encode(r); !errors.Is(err, verify.ErrMalformed) {
			t.Errorf("%s of %d bytes: %v", name, c.bound+1, err)
		}
	}
}

// TestEveryCodeHasItsSentence: a code a report can hold is never printed as
// nothing.
func TestEveryCodeHasItsSentence(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range []interface{ String() string }{
		verify.ReasonBroken, verify.ReasonIndeterminate, verify.ReasonUnclassified, verify.ReasonNotEnforced,
		verify.ReasonUncertain, verify.ReasonRead, verify.ReasonNotRun, verify.ReasonNotAllow,
		verify.MissingAllowed, verify.MissingStopped, verify.MissingFileChanged, verify.MissingFileNotRead,
		verify.MissingShadowed, verify.MissingShadowUnknown, verify.MissingPlaneChanged,
		verify.NextApprovals, verify.NextRules, verify.NextServer, verify.GapExportNotWhole, verify.GapExportNotVerified,
	} {
		if text := s.String(); !strings.HasSuffix(text, ".") || seen[text] {
			t.Errorf("%#v says %q", s, text)
		} else {
			seen[text] = true
		}
	}
}
