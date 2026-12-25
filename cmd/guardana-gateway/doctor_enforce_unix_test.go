//go:build unix

package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// standInPlaces is how doctor's line starts on the enforcement API plane.
const standInPlaces = "ok      listener.principal agent-runner stands in for the caller, whom the enforcement API does not authenticate, in " +
	"a policy's when.principal, the subject a decision point is asked about, the principal an approver is shown and the envelope a call's trail records; "

// standInLine is the one listener.principal line doctor prints of tr under a
// policy of rules, the tree's own where there are none; doctor has to pass.
func standInLine(t *testing.T, tr enforceTree, rules ...string) string {
	t.Helper()
	if len(rules) > 0 {
		bundle := filepath.Join(tr.dir, "policy.bundle")
		writeBundle(t, bundle, `{"apiVersion":"agent-policy/v1alpha1","bundle":{"id":"enforce-fixture","version":"2026-10-11.2","serial":2,"maxStaleSeconds":600},"rules":[`+
			strings.Join(rules, ",")+`]}`)
		writeStatement(t, filepath.Join(tr.dir, "policy.statement"), bundle, time.Now().Truncate(time.Second))
	}
	var stdout, stderr bytes.Buffer
	if status := doctor(context.Background(), tr.config, &stdout, &stderr); status != exitOK {
		t.Fatalf("doctor exited %d:\n%s\n%s", status, stdout.String(), stderr.String())
	}
	var found []string
	for _, line := range strings.Split(stdout.String(), "\n") {
		if len(line) > 8 && strings.HasPrefix(line[8:], "listener.principal ") {
			found = append(found, line)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d listener.principal lines in:\n%s", len(found), stdout.String())
	}
	return found[0]
}

// ruleWhen is an ALLOW rule named id under when.
func ruleWhen(id, when string) string {
	return `{"id":"` + id + `","effect":"ALLOW","when":` + when + `}`
}

// TestDoctorSaysWhereTheConfiguredPrincipalStandsInForTheCaller: on an
// enforcement API plane one line names where it does, and the rules that
// read any field of when.principal, whether the configured principal meets
// them or not; a rule on the agent, or on an id spelled principal, is not
// one. The MCP plane of doctor.golden prints no such line.
func TestDoctorSaysWhereTheConfiguredPrincipalStandsInForTheCaller(t *testing.T) {
	tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	if got, want := standInLine(t, tr), standInPlaces+"no rule of the loaded policy uses when.principal"; got != want {
		t.Errorf("under a policy that reads no principal, doctor says\n%q, want\n%q", got, want)
	}
	got := standInLine(t, tr,
		ruleWhen("by-agent", `{"agent":{"id":["principal"]}}`),
		ruleWhen("by-id", `{"principal":{"id":["agent-runner"]}}`),
		ruleWhen("by-other-id", `{"action":{"effect":["READ"]},"principal":{"id":["alice"]}}`),
		ruleWhen("by-type", `{"principal":{"type":["service"]}}`),
		ruleWhen("by-strength", `{"principal":{"authnStrength":["mfa"]}}`),
		ruleWhen("by-tenant", `{"principal":{"tenantId":["acme"]}}`),
		ruleWhen("by-attribute", `{"principal":{"attributes":{"team":["ops"]}}}`),
		ruleWhen("when.principal.id", `{"resource":{"type":["order"]}}`))
	want := standInPlaces + "6 rule(s) of the loaded policy use when.principal, each judged on agent-runner whoever calls: " +
		"by-id, by-other-id, by-type, by-strength, by-tenant, by-attribute"
	if got != want {
		t.Errorf("under a policy that reads the principal, doctor says\n%q, want\n%q", got, want)
	}
}

// TestDoctorNamesAtMostEightPrincipalRules: eight rules are each named; of
// nine the last is counted.
func TestDoctorNamesAtMostEightPrincipalRules(t *testing.T) {
	for n, end := range map[int]string{
		8: "8 rule(s) of the loaded policy use when.principal, each judged on agent-runner whoever calls: r1, r2, r3, r4, r5, r6, r7, r8",
		9: "9 rule(s) of the loaded policy use when.principal, each judged on agent-runner whoever calls: r1, r2, r3, r4, r5, r6, r7, r8 and 1 more",
	} {
		tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
		var rules []string
		for i := range n {
			rules = append(rules, ruleWhen(fmt.Sprintf("r%d", i+1), `{"principal":{"id":["alice"]}}`))
		}
		if got := standInLine(t, tr, rules...); got != standInPlaces+end {
			t.Errorf("%d rules: doctor says\n%q, want it to end\n%q", n, got, end)
		}
	}
}

// TestDoctorDoesNotPassAPolicyItCouldNotReadForThePrincipal: whether a rule
// uses when.principal is unknown, never "no rule", where no plane was built,
// where the bundle file holds another policy than the plane loaded, however
// well signed, where it holds no bundle and where it is gone. The file the
// plane loaded is the control.
func TestDoctorDoesNotPassAPolicyItCouldNotReadForThePrincipal(t *testing.T) {
	tr := newEnforceTree(t, "30s", "unix://"+exportSocket(t))
	cfg := loadEnforce(t, tr)
	p, err := build(cfg, slog.New(slog.DiscardHandler), time.Now(), roleInspect, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.close() })
	file := filepath.Join(tr.dir, "policy.bundle")
	check := func(name string, d *examination, want, end string) {
		t.Helper()
		if verdict, _, found := d.standIn(context.Background()); verdict != want || !strings.HasSuffix(found, end) {
			t.Errorf("%s: standIn = %q, %q; want %s ending %q", name, verdict, found, want, end)
		}
	}
	const other = "unknown: policy.bundle_file: the bundle file no longer holds the policy that was loaded"
	loaded := &examination{cfg: cfg, plane: p}
	check("the loaded file", loaded, verdictOK, "no rule of the loaded policy uses when.principal")
	check("no plane", &examination{cfg: cfg}, verdictUnknown, "unknown: no policy was loaded")
	writeBundle(t, file, strings.Replace(enforceDocument, `"serial":1`, `"serial":2`, 1))
	check("another signed policy", loaded, verdictUnknown, other)
	if err := os.WriteFile(file, []byte("not a bundle"), 0o600); err != nil {
		t.Fatal(err)
	}
	check("no bundle", loaded, verdictUnknown, other)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if verdict, _, found := loaded.standIn(context.Background()); verdict != verdictUnknown || !strings.Contains(found, "is unknown: policy.bundle_file: ") {
		t.Errorf("no file: standIn = %q, %q; want unknown naming policy.bundle_file", verdict, found)
	}
}
