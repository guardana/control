package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/guardana/control/internal/core"
)

const missingIDOn = "  allow_missing_request_id: true\n"

// missingIDRisk is how every command that names the key's risk begins.
const missingIDRisk = "warning: pdp.allow_missing_request_id is true: "

// silentPDP is a decision point that answers as given and returns no request
// identifier.
func silentPDP(t *testing.T, answer string) *pdpDouble {
	t.Helper()
	dp := newPDPDouble(t, answer)
	dp.noEcho = true
	return dp
}

// readWithoutID is what /healthz and /metrics each say of the answers read
// without a request identifier.
func readWithoutID(t *testing.T, p *plane) (health any, metric string) {
	t.Helper()
	_, body := ask(t, p, "/healthz")
	pipeline, _ := body["pipeline"].(map[string]any)
	asks, _ := pipeline["asks"].(map[string]any)
	return asks["without_request_id"], value(t, scraped(t, p), "pdp_answers_without_request_id_total", map[string]string{})
}

// TestAnAnswerWithNoRequestIDIsReadOnlyUnderTheKey: pdp.allow_missing_request_id
// reaches the client. Without it a decision point that returns no identifier
// blocks the call it would allow; with it its allow runs and its denial
// vetoes, and health and metrics count both.
func TestAnAnswerWithNoRequestIDIsReadOnlyUnderTheKey(t *testing.T) {
	dp := silentPDP(t, `{"decision":true}`)
	off := vetoTree(t, dp.url, "  timeout: 5s\n").plane(t)
	expectPDP(t, admitRead(off, "req-1"), core.Block, "PDP_ANSWER_REFUSED", dp.url)
	if health, metric := readWithoutID(t, off); health != float64(0) || metric != "0" {
		t.Errorf("with the key off health counts %v and metrics %s, want 0", health, metric)
	}

	on := vetoTree(t, dp.url, "  timeout: 5s\n"+missingIDOn).plane(t)
	expectPDP(t, admitRead(on, "req-2"), core.Execute, "PDP_ALLOW", dp.url)
	dp.mu.Lock()
	dp.answer = `{"decision":false}`
	dp.mu.Unlock()
	expectPDP(t, admitRead(on, "req-3"), core.Block, "PDP_DENY", dp.url)
	if health, metric := readWithoutID(t, on); health != float64(2) || metric != "2" {
		t.Errorf("after two answers health counts %v and metrics %s, want 2", health, metric)
	}
}

// TestAReturnedRequestIDIsNotCounted: under the key, an answer that returns
// the identifier is read as before and leaves the counter at 0.
func TestAReturnedRequestIDIsNotCounted(t *testing.T) {
	dp := newPDPDouble(t, `{"decision":true}`)
	p := vetoTree(t, dp.url, "  timeout: 5s\n"+missingIDOn).plane(t)
	expectPDP(t, admitRead(p, "req-1"), core.Execute, "PDP_ALLOW", dp.url)
	if health, metric := readWithoutID(t, p); health != float64(0) || metric != "0" {
		t.Errorf("health counts %v and metrics %s, want 0", health, metric)
	}
}

// TestRunAndDoctorNameAMissingRequestIDAsARisk: with the key on, run says so
// before it starts and doctor before its first check; with it off neither
// does.
func TestRunAndDoctorNameAMissingRequestIDAsARisk(t *testing.T) {
	dp := silentPDP(t, `{"decision":true}`)
	dp.metadata = `{"policy_decision_point":"` + dp.url + `","access_evaluation_endpoint":"` + dp.url + evaluationPath + `"}`
	for _, c := range []struct {
		name, extra string
		want        int
	}{{"on", missingIDOn, 1}, {"off", "", 0}} {
		t.Run(c.name, func(t *testing.T) {
			tr := vetoTree(t, dp.url, "  timeout: 5s\n"+c.extra)
			setEnv(t, "mode", "OBSERVE")
			setEnv(t, "listener.address", "127.0.0.1:0")
			setEnv(t, "health.address", "")
			var stdout, stderr bytes.Buffer
			if status := serve(context.Background(), tr.config, "", &stdout, &stderr); status != exitFail {
				t.Fatalf("run answered %d over an upstream nothing answers; it must refuse to start", status)
			}
			if n := strings.Count(stderr.String(), ": run: "+missingIDRisk); n != c.want {
				t.Errorf("run names the risk %d time(s), want %d:\n%s", n, c.want, stderr.String())
			}

			setEnv(t, "upstreams.0.endpoint", upstream(t))
			expectDoctorRisk(t, tr, exitOK, "\nok      pdp ", c.want)
		})
	}
}

// TestDoctorNamesTheRiskWhenAnEarlyCheckFails: with the key on, a doctor that
// stops at the policy, long before it builds the decision point's client, has
// named the risk.
func TestDoctorNamesTheRiskWhenAnEarlyCheckFails(t *testing.T) {
	for _, c := range []struct {
		name, extra string
		want        int
	}{{"on", missingIDOn, 1}, {"off", "", 0}} {
		t.Run(c.name, func(t *testing.T) {
			tr := vetoTree(t, "http://127.0.0.1:1", c.extra)
			setEnv(t, "policy.bundle_file", "absent.bundle")
			expectDoctorRisk(t, tr, exitFail, "\nfail    policy ", c.want)
		})
	}
}

// expectDoctorRisk runs doctor over tr, requires its status and its last
// check's line, and the risk named want times, each before the first check.
func expectDoctorRisk(t *testing.T, tr tree, status int, last string, want int) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if got := doctor(context.Background(), tr.config, &stdout, &stderr); got != status {
		t.Fatalf("doctor answered %d, want %d:\n%s", got, status, stdout.String())
	}
	out := stdout.String()
	if at := strings.LastIndex(strings.TrimSuffix(out, "\n"), "\n"); !strings.HasPrefix(out[at:], last) {
		t.Fatalf("doctor's last line is %q, want %q", out[at:], last)
	}
	settings, _, found := strings.Cut(out, "\nok      mode ")
	if !found {
		t.Fatalf("doctor has no mode line:\n%s", out)
	}
	for part, text := range map[string]string{"before the first check": settings, "in all": out} {
		if n := strings.Count(text, "\n       "+missingIDRisk); n != want {
			t.Errorf("doctor names the risk %d time(s) %s, want %d:\n%s", n, part, want, out)
		}
	}
}

// TestRunRefusesAProxyBesideAMissingRequestID: the two keys together never
// start a plane, and the refusal names both.
func TestRunRefusesAProxyBesideAMissingRequestID(t *testing.T) {
	tr := vetoTree(t, "http://127.0.0.1:1", missingIDOn+"  proxy: http://127.0.0.1:2\n")
	var stdout, stderr bytes.Buffer
	if status := serve(context.Background(), tr.config, "", &stdout, &stderr); status != exitFail {
		t.Fatalf("run answered %d", status)
	}
	if text := stderr.String(); !strings.Contains(text, "pdp.proxy") || !strings.Contains(text, "pdp.allow_missing_request_id") {
		t.Errorf("the refusal does not name both keys: %s", text)
	}
}
