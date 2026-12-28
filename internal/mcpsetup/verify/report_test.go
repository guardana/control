package verify_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	controlv1 "github.com/guardana/control/api/gen/go/guardana/control/v1"
	"github.com/guardana/control/internal/evidence"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/mcpsetup/change"
	"github.com/guardana/control/internal/mcpsetup/clients"
	"github.com/guardana/control/internal/mcpsetup/verify"
)

// TestAReportSaysWhatTheExportHolds holds a whole report to its inputs, spelled
// here.
func TestAReportSaysWhatTheExportHolds(t *testing.T) {
	r := newRig(t)
	export := exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
	got := r.report(t, export)
	policy := &verify.Policy{Digest: "sha256:" + strings.Repeat("ab", 32)}
	plan, err := os.ReadFile(r.PlanFile)
	must(t, err)
	want := verify.Report{
		Kind: "mcp-setup-report/v1alpha1", PlanSHA256: sum(string(plan)),
		Export: verify.Export{SHA256: sum(string(export)), Events: 7},
		Path:   r.client, Server: "files", AppliedAt: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC),
		CountedFrom: time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC), CountedFromTimeOf: "backup",
		Plane:  verify.Plane{Config: r.config, SHA256: sum(planeYAML), PlannedSHA256: sum(planeYAML), Tenant: "acme", Project: "orders", Upstream: "files"},
		File:   "as-applied",
		Shadow: change.Shadow{State: "none"}, Result: "shown",
		Gaps:   []verify.Gap{{Code: "export-not-verified"}},
		Caller: "Evidence cannot show which program made a call: it records the principal of the plane's listener, or of the token the caller sent.",
		Chains: []verify.Chain{
			{
				RequestID: "r1", ProposedAt: time.Date(2030, 1, 2, 3, 5, 5, 0, time.UTC), State: "ran", Shows: "allowed",
				Tool: "read_file", Effect: "READ", Mode: "ENFORCE",
				Events:   verify.Events{Count: 4, Proposed: "r1-e1", Decided: "r1-e2", Started: "r1-e3", Ended: "r1-e4"},
				Decision: &verify.Decision{ID: "r1-d", Verdict: "ALLOW", Codes: []string{"POLICY_DENY"}, RuleIDs: []string{"rule-of-r1"}},
				Policy:   policy, Status: "SUCCESS",
			},
			{
				RequestID: "r2", ProposedAt: time.Date(2030, 1, 2, 3, 5, 5, 0, time.UTC), State: "refused", Shows: "refused-or-held",
				Tool: "read_file", Effect: "WRITE", Mode: "ENFORCE",
				Events:   verify.Events{Count: 3, Proposed: "r2-e1", Decided: "r2-e2", Ended: "r2-e3"},
				Decision: &verify.Decision{ID: "r2-d", Verdict: "DENY", Codes: []string{"POLICY_DENY"}, RuleIDs: []string{"rule-of-r2"}},
				Policy:   policy, Next: "read-rule-ids",
			},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	if doc := encoded(t, got); !strings.Contains(doc, `"caller": "Evidence cannot show which program made a call`) {
		t.Errorf("no sentence on who called in %s", doc)
	}
}

// TestBothCallsAreNeeded: one of the two alone, and none, are not shown, and
// each says which is missing.
func TestBothCallsAreNeeded(t *testing.T) {
	r := newRig(t)
	is(t, r.report(t, exported(t, ranOf(t, "r1"))), "no-refused-or-held-call")
	is(t, r.report(t, exported(t, refusedOf(t, "r1"))), "no-allowed-call")
	is(t, r.report(t, exported(t, nil)), "no-allowed-call", "no-refused-or-held-call")
	// One chain that was held and then ran is one call, and not both.
	once := called("r1", writes).records(t, decided(allow), held, approved, started, completed(success))
	is(t, r.report(t, exported(t, once)), "no-allowed-call")
}

// TestTheResultNeedsTheFileAsApplied: whatever else stands in the place of the
// client's file, two whole chains show nothing of where the client goes now.
func TestTheResultNeedsTheFileAsApplied(t *testing.T) {
	export := func(t *testing.T) []byte { return exported(t, ranOf(t, "r1"), refusedOf(t, "r2")) }
	body := func(t *testing.T, path string) []byte {
		t.Helper()
		raw, err := os.ReadFile(path) //nolint:gosec // G304: the test's own file
		must(t, err)
		return raw
	}
	for name, c := range map[string]struct {
		spoil func(*testing.T, *rig)
		want  []verify.Missing
	}{
		"as applied": {func(*testing.T, *rig) {}, nil},
		"one byte more": {func(t *testing.T, r *rig) { write(t, r.client, string(body(t, r.client))+" ") },
			[]verify.Missing{"file-changed"}},
		"as it was before": {func(t *testing.T, r *rig) { write(t, r.client, file) }, []verify.Missing{"file-changed"}},
		"gone":             {func(t *testing.T, r *rig) { must(t, os.Remove(r.client)) }, []verify.Missing{"file-changed"}},
		"a link to its like": {func(t *testing.T, r *rig) {
			elsewhere := filepath.Join(r.base, "elsewhere")
			must(t, os.Rename(r.client, elsewhere))
			must(t, os.Symlink(elsewhere, r.client))
		}, []verify.Missing{"file-changed"}},
		"over the bound of the file": {func(t *testing.T, r *rig) { write(t, r.client, strings.Repeat(" ", 1<<20+1)) },
			[]verify.Missing{"file-changed"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			c.spoil(t, r)
			is(t, r.report(t, export(t)), c.want...)
		})
	}
}

func TestAFileThatCannotBeReadIsNotAsApplied(t *testing.T) {
	if !files.PermissionBits || os.Geteuid() == 0 {
		t.Skip("no permission bits hold here")
	}
	r := newRig(t)
	must(t, os.Chmod(r.client, 0))
	got := r.report(t, exported(t, ranOf(t, "r1"), refusedOf(t, "r2")))
	is(t, got, "file-not-read")
}

// TestAShadowIsLookedForAgain: a server of the same name the client reads
// first, and one nobody can rule out, each keep the result from being shown.
func TestAShadowIsLookedForAgain(t *testing.T) {
	export := exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
	r := newRig(t)
	home, _ := clients.Find(clients.HomeStateJSON)
	r.env[home.MovedBy] = "/" + marker
	is(t, r.report(t, export), "shadow-unknown")
	delete(r.env, home.MovedBy)
	is(t, r.report(t, export))
	write(t, at(t, r.home, clients.HomeStateJSON), `{"projects":{"`+r.project+`":{"mcpServers":{"files":{"command":"`+marker+`"}}}}}`)
	is(t, r.report(t, export), "shadowed")
}

// TestAnExportThatIsNotWholeIsAGapAndNoResult: neither way does a gap change
// what the chains show.
func TestAnExportThatIsNotWholeIsAGapAndNoResult(t *testing.T) {
	r := newRig(t)
	cut := func(export []byte) []byte { return export[:strings.LastIndex(string(export), `{"type":"trailer"`)] }
	gap := []verify.Gap{{Code: "export-not-verified"}, {Code: "export-not-whole", Detail: "it has no trailer: it was cut short"}}
	got := r.report(t, cut(exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))))
	is(t, got)
	if !slices.Equal(got.Gaps, gap) {
		t.Errorf("gaps %+v", got.Gaps)
	}
	got = r.report(t, cut(exported(t, ranOf(t, "r1"))))
	is(t, got, "no-refused-or-held-call")
	if !slices.Equal(got.Gaps, gap) {
		t.Errorf("gaps %+v", got.Gaps)
	}
	if whole := r.report(t, exported(t, ranOf(t, "r1"))); !slices.Equal(whole.Gaps, gap[:1]) {
		t.Errorf("gaps %+v of a whole export", whole.Gaps)
	}
}

// TestThePlanesConfigurationIsReadAsItIsNow: one that is not the plan's, byte
// for byte, is not shown whatever differs, and the calls are looked for as it
// says now.
func TestThePlanesConfigurationIsReadAsItIsNow(t *testing.T) {
	for name, c := range map[string]struct {
		old, now string
		because  []verify.Missing
	}{
		"another agent":         {"id: my-client", "id: another", []verify.Missing{"plane-config-changed"}},
		"another address":       {"127.0.0.1:8080", "127.0.0.1:8081", []verify.Missing{"plane-config-changed"}},
		"another kind":          {"stateless_http", "stateful_http", []verify.Missing{"plane-config-changed"}},
		"another command":       {"command: /usr/local/bin/npx", "command: /usr/local/bin/uvx", []verify.Missing{"plane-config-changed"}},
		"its directory":         {"command: /usr/local/bin/npx", "command: /opt/other/npx", []verify.Missing{"plane-config-changed"}},
		"another argument":      {"- files-server", "- other-server", []verify.Missing{"plane-config-changed"}},
		"another authenticator": {"  principal:\n", "  authenticator:\n    kind: token_file\n    token_file: tokens\n  principal:\n", []verify.Missing{"plane-config-changed"}},
		"a mode that observes":  {"mode: ENFORCE", "mode: OBSERVE", []verify.Missing{"plane-config-changed"}},
		"a comment":             {"mode: ENFORCE\n", "mode: ENFORCE\n# nothing the plan names\n", []verify.Missing{"plane-config-changed"}},
		"another name":          {"name: files", "name: other", []verify.Missing{"no-allowed-call", "no-refused-or-held-call", "plane-config-changed"}},
		"another project":       {"project_id: orders", "project_id: other", []verify.Missing{"no-allowed-call", "no-refused-or-held-call", "plane-config-changed"}},
		"another tenant":        {"tenant_id: acme", "tenant_id: other", []verify.Missing{"no-allowed-call", "no-refused-or-held-call", "plane-config-changed"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if !strings.Contains(planeYAML, c.old) {
				t.Fatalf("no %q to replace", c.old)
			}
			now := strings.Replace(planeYAML, c.old, c.now, 1)
			write(t, r.config, now)
			got := r.report(t, exported(t, ranOf(t, "r1"), refusedOf(t, "r2")))
			is(t, got, c.because...)
			if got.Plane.SHA256 != sum(now) || got.Plane.PlannedSHA256 != sum(planeYAML) {
				t.Errorf("plane %+v", got.Plane)
			}
			write(t, r.config, planeYAML)
			is(t, r.report(t, r.Export))
		})
	}
}

// TestTheCallsAreCountedFromTheLatestTime: the calls of a rig are a minute
// after its backup, and the client's file and the plane's configuration are
// older than either until they are touched.
func TestTheCallsAreCountedFromTheLatestTime(t *testing.T) {
	call := applied.Add(time.Minute)
	old, just, late := applied.Add(-time.Hour), call.Add(-time.Second), call.Add(time.Hour)
	uncounted := []verify.Missing{"no-allowed-call", "no-refused-or-held-call"}
	for name, c := range map[string]struct {
		file, config time.Time
		from         time.Time
		of           verify.TimeOf
		because      []verify.Missing
	}{
		"both older than the backup":              {old, old, applied, "backup", nil},
		"both as old":                             {applied, applied, applied, "backup", nil},
		"a file just before the calls":            {just, old, just, "client-file", nil},
		"a file as old as the calls":              {call, old, call, "client-file", uncounted},
		"a file written to after them all":        {late, old, late, "client-file", uncounted},
		"a configuration just before the calls":   {old, just, just, "plane-config", nil},
		"a configuration as old as the calls":     {old, call, call, "plane-config", uncounted},
		"a configuration written to after them":   {old, late, late, "plane-config", uncounted},
		"a configuration later than a later file": {just, late, late, "plane-config", uncounted},
		"a file later than a later configuration": {late, just, late, "client-file", uncounted},
		"a file and a configuration as old":       {just, just, just, "client-file", nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			must(t, os.Chtimes(r.client, c.file, c.file))
			must(t, os.Chtimes(r.config, c.config, c.config))
			got := r.report(t, exported(t, ranOf(t, "r1"), refusedOf(t, "r2")))
			is(t, got, c.because...)
			if !got.CountedFrom.Equal(c.from) || got.CountedFromTimeOf != c.of || !got.AppliedAt.Equal(applied) {
				t.Errorf("counted from %v, of %s, applied at %v; want %v of %s", got.CountedFrom, got.CountedFromTimeOf, got.AppliedAt, c.from, c.of)
			}
			if want := len(c.because); got.PassedOver.BeforeApplied != want {
				t.Errorf("%d calls passed over, want %d", got.PassedOver.BeforeApplied, want)
			}
		})
	}
}

// TestAConfigurationWrittenToAsItIsReadIsAsOldAsThat although its bytes are
// the same.
func TestAConfigurationWrittenToAsItIsReadIsAsOldAsThat(t *testing.T) {
	r := newRig(t)
	late := applied.Add(time.Hour)
	verify.SetBetweenReads(t, func() { must(t, os.Chtimes(r.config, late, late)) })
	r.Export = exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
	got, err := verify.Build(r.Request)
	must(t, err)
	is(t, got, "no-allowed-call", "no-refused-or-held-call")
	if !got.CountedFrom.Equal(late) || got.CountedFromTimeOf != "plane-config" {
		t.Errorf("counted from %v, of %s", got.CountedFrom, got.CountedFromTimeOf)
	}
}

// TestAFileWithNoTimeShowsNothing: a link's time is not the client's file's.
func TestAFileWithNoTimeShowsNothing(t *testing.T) {
	r := newRig(t)
	export := exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
	elsewhere := filepath.Join(r.base, "elsewhere")
	must(t, os.Rename(r.client, elsewhere))
	for _, lay := range []func(){func() {}, func() { must(t, os.Symlink(elsewhere, r.client)) }} {
		lay()
		got := r.report(t, export)
		is(t, got, "file-changed")
		if got.CountedFromTimeOf != "backup-alone" || !got.CountedFrom.Equal(applied) {
			t.Errorf("counted from %v, of %s", got.CountedFrom, got.CountedFromTimeOf)
		}
	}
	late := applied.Add(time.Hour)
	must(t, os.Chtimes(r.config, late, late))
	if got := r.report(t, export); got.CountedFromTimeOf != "plane-config" || !got.CountedFrom.Equal(late) {
		t.Errorf("counted from %v, of %s, with a later configuration", got.CountedFrom, got.CountedFromTimeOf)
	}
}

// TestWhatCannotBeLookedAtIsAnErrorAndNoReport: none of them is a result.
func TestWhatCannotBeLookedAtIsAnErrorAndNoReport(t *testing.T) {
	for name, c := range map[string]struct {
		spoil func(*testing.T, *rig)
		want  error
	}{
		"no plan":          {func(_ *testing.T, r *rig) { r.PlanFile += "x" }, change.ErrPlanFile},
		"no backup":        {func(t *testing.T, r *rig) { must(t, os.RemoveAll(r.State)); must(t, os.Mkdir(r.State, 0o700)) }, change.ErrNoBackup},
		"no configuration": {func(t *testing.T, r *rig) { must(t, os.Remove(r.config)) }, fs.ErrNotExist},
		"another upstream": {func(t *testing.T, r *rig) {
			write(t, r.config, planeYAML+"  - name: more\n    command: /usr/local/bin/npx\n")
		}, change.ErrUpstreams},
		"no home directory": {func(t *testing.T, r *rig) { must(t, os.Remove(r.home)) }, fs.ErrNotExist},
		"no export":         {func(_ *testing.T, r *rig) { r.Export = nil }, verify.ErrExport},
		"another document":  {func(_ *testing.T, r *rig) { r.Export = []byte(`{"type":"` + marker + `"}` + "\n") }, verify.ErrExport},
		"a configuration written to as it is read": {func(t *testing.T, r *rig) {
			verify.SetBetweenReads(t, func() { write(t, r.config, planeYAML+"\n") })
		}, change.ErrPlaneChanged},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.Export = exported(t, ranOf(t, "r1"), refusedOf(t, "r2"))
			c.spoil(t, r)
			got, err := verify.Build(r.Request)
			if !errors.Is(err, c.want) || !reflect.DeepEqual(got, verify.Report{}) {
				t.Fatalf("%+v with %v, want %v", got, err, c.want)
			}
			if strings.Contains(err.Error(), marker) {
				t.Errorf("the refusal holds the marker: %v", err)
			}
		})
	}
}

// TestTheReportLinksItsRecords: every id stands in the export as it is.
func TestTheReportLinksItsRecords(t *testing.T) {
	r := newRig(t)
	export := exported(t, ranOf(t, "r1"), refusedOf(t, "r2"),
		called("r3", writes).records(t, decided(askApproval), held),
		called("r4", writes).records(t, decided(allow), started, failed(unknown)))
	got := r.report(t, export)
	if len(got.Chains) != 4 {
		t.Fatalf("%d chains", len(got.Chains))
	}
	for _, c := range got.Chains {
		e := c.Events
		for _, id := range append([]string{c.RequestID, e.Proposed, e.Decided, e.Held, e.Started, e.Ended, c.Decision.ID, c.Policy.Digest},
			c.Decision.RuleIDs...) {
			if id != "" && !strings.Contains(string(export), `"`+id+`"`) {
				t.Errorf("%s names %q, which the export does not hold", c.RequestID, id)
			}
		}
	}
}

// TestTheChainsPastTheBoundAreCounted: 64 are listed and the 65th is counted,
// and a chain that shows something is listed wherever it stands.
func TestTheChainsPastTheBoundAreCounted(t *testing.T) {
	r := newRig(t)
	open := func(n int) (all [][]*controlv1.Event) {
		for i := range n {
			all = append(all, called(fmt.Sprintf("open-%d", i), read).records(t))
		}
		return all
	}
	got := r.report(t, exported(t, open(64)...))
	if len(got.Chains) != 64 || got.NotListed != 0 {
		t.Errorf("of 64, %d listed and %d counted", len(got.Chains), got.NotListed)
	}
	got = r.report(t, exported(t, open(65)...))
	if len(got.Chains) != 64 || got.NotListed != 1 || got.Chains[63].RequestID != "open-63" {
		t.Errorf("of 65, %d listed and %d counted", len(got.Chains), got.NotListed)
	}
	got = r.report(t, exported(t, append(open(70), ranOf(t, "r1"), refusedOf(t, "r2"))...))
	is(t, got)
	if len(got.Chains) != 64 || got.NotListed != 8 || got.Chains[61].RequestID != "open-61" ||
		got.Chains[62].RequestID != "r1" || got.Chains[63].RequestID != "r2" {
		t.Errorf("of 72, %d listed and %d counted, the last ones %+v", len(got.Chains), got.NotListed, got.Chains[61:])
	}
}

// TestAChainPastItsBoundIsCounted: a chain of 14 KiB as it is written is
// listed, and one of a byte more is counted and shows nothing.
func TestAChainPastItsBoundIsCounted(t *testing.T) {
	r := newRig(t)
	made := func(pad int) verify.Report {
		c := called("r1", read)
		return r.report(t, exported(t, refusedOf(t, "r2"), c.records(t, func(b *evidence.Builder, c call) *controlv1.Event {
			d := decision(c, "-d", allow)
			d.PolicyRuleIds = []string{strings.Repeat("x", pad)}
			return b.Decided(d)
		}, started, completed(success))))
	}
	small := made(1)
	n, err := small.Chains[1].Size()
	must(t, err)
	got := made(14<<10 - n + 1)
	is(t, got)
	if n, err := got.Chains[1].Size(); err != nil || n != 14<<10 {
		t.Fatalf("the chain takes %d bytes with %v", n, err)
	}
	got = made(14<<10 - n + 2)
	is(t, got, "no-allowed-call")
	if len(got.Chains) != 1 || got.NotListed != 1 {
		t.Errorf("%d listed and %d counted", len(got.Chains), got.NotListed)
	}
}
