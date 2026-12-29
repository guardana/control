//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// anyoneCalls and tokensInTheClear are the risk of a listener off loopback
// under each kind of authenticator, and runTokenInTheClear and
// bothTokensInTheClear the same where runs.dir asks each call for a run token,
// in the words of every command that names it.
const (
	anyoneCalls = "listener.address is not a loopback address: the listener speaks plain HTTP, so whoever sits on the path to it can read and change every call and answer, " +
		"and under listener.authenticator.kind none every caller is served as the configured principal; " +
		"the plane decides and records each call and secures nothing else on that path, so put a proxy that terminates TLS and authenticates callers in front of it, " +
		"and bind listener.address to loopback or let the proxy alone reach it"
	tokensInTheClear = "listener.address is not a loopback address: the listener speaks plain HTTP, so whoever sits on the path to it can read and change every call and answer, " +
		"a caller's token with them, so a token does not prove who called; " +
		"the plane decides and records each call and secures nothing else on that path, so put a proxy that terminates TLS in front of it, " +
		"and bind listener.address to loopback or let the proxy alone reach it"
	runTokenInTheClear = "listener.address is not a loopback address: the listener speaks plain HTTP, so whoever sits on the path to it can read and change every call and answer, " +
		"the run token of each call with them, and call as that run while it stands; " +
		"the plane decides and records each call and secures nothing else on that path, so put a proxy that terminates TLS in front of it, " +
		"and bind listener.address to loopback or let the proxy alone reach it"
	bothTokensInTheClear = "listener.address is not a loopback address: the listener speaks plain HTTP, so whoever sits on the path to it can read and change every call and answer, " +
		"a caller's token and the run token of each call with them, so neither proves who called, and whoever reads both can call as that caller in that run while it stands; " +
		"the plane decides and records each call and secures nothing else on that path, so put a proxy that terminates TLS in front of it, " +
		"and bind listener.address to loopback or let the proxy alone reach it"
)

// proxyCredentialInTheClear is the risk of a decision point's proxy asked with
// a credential over http off loopback.
const proxyCredentialInTheClear = "pdp.proxy is an http URL whose host is not a loopback address: the credential in the URL crosses to the proxy in the clear, " +
	"and whoever sits on the path can read it and use the proxy with it, so use an https URL; " +
	"a question to the decision point is inside TLS only where pdp.identifier is an https URL"

// clearUpstream is the risk of an http upstream off loopback whose endpoint is
// at key.
func clearUpstream(key string) string {
	return key + " is an http URL whose host is not a loopback address: calls, answers and any credential in the URL cross in the clear, " +
		"so whoever sits on the path can read and change them or answer as the upstream; " +
		"the plane decides and records each call and secures nothing else on that path, so use an https URL"
}

// listedKeys is a key of each kind whose credential an access control list may
// open, in the order the commands name them.
var listedKeys = []string{"export.headers.X-Scope", "pdp.headers.Authorization", "pdp.proxy", "export.endpoint", "upstreams.0.endpoint"}

// listedKey is the risk of key in the file at path that carries an access
// control list.
func listedKey(key, path string) string {
	return key + " is set in " + path + ", which carries an access control list, " +
		"so an account the list names may read or change the file, and any credential it holds, whatever the file's mode says; remove the list"
}

// listedFile is the risk of the file itself, %s, that carries one.
const listedFile = "the configuration file %s carries an access control list, " +
	"so an account the list names may read or change the file whatever its mode says, " +
	"and with it the plane's mode, policy.public_key and upstreams; remove the list"

// credentialTree is a tree whose configuration, of mode 0600, holds a
// credential under each of listedKeys.
func credentialTree(t *testing.T) tree {
	t.Helper()
	tr := newTree(t)
	setEnv(t, "mode", "ENFORCE")
	setEnv(t, "export.headers.Authorization", "Bearer "+fileCredential)
	exportLines(t, tr, "  headers:\n    X-Scope: "+fileCredential+"\n")
	rewrite(t, tr.config, "https://127.0.0.1:4318", "https://plane:"+fileCredential+"@127.0.0.1:4318")
	rewrite(t, tr.config, "http://127.0.0.1:1/mcp", "http://127.0.0.1:1/mcp?key="+fileCredential)
	withConfig(t, tr, "\npdp:\n  identifier: https://127.0.0.1:1\n  proxy: http://plane:"+fileCredential+"@127.0.0.1:2\n"+
		"  headers:\n    Authorization: Bearer "+fileCredential+"\n")
	return tr
}

// loopbackListener is the fixture's listener address and the loopback origin
// only a listener on loopback admits.
const loopbackListener = "  address: 127.0.0.1:8080\n  origins:\n    - http://localhost:5173\n"

// refusedAsConfigured is runRefused at the addresses the tree's file names. The
// start ends at the upstream nothing answers, before an address is bound.
func refusedAsConfigured(t *testing.T, tr tree) string {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if status := serve(context.Background(), tr.config, "", &stdout, &stderr); status != exitFail || stdout.Len() > 0 {
		t.Fatalf("run answered %d and printed %q for a plane that cannot start", status, stdout.String())
	}
	return "\n" + stderr.String()
}

// saidOf is what each command that shares the list of warnings says, prefix
// taken off, of the tree's configuration, without the one of an export that
// carries no credential.
func saidOf(t *testing.T, tr tree) (run, doctored, demo []string) {
	t.Helper()
	setEnv(t, "export.headers.Authorization", "Bearer "+fileCredential)
	run = warnedOf(refusedAsConfigured(t, tr), runWarns)
	var stdout, stderr bytes.Buffer
	doctor(context.Background(), tr.config, &stdout, &stderr)
	doctored = warnedOf(stdout.String(), doctorWarns)
	demo = warnedOf(strings.Join(demoWarningsOf(tr.load(t), devInputs{}), "\n"), "")
	return run, doctored, demo
}

// expectSaid requires want, and nothing else, of run, doctor and the commands
// that start a demo's plane.
func expectSaid(t *testing.T, tr tree, want ...string) {
	t.Helper()
	run, doctored, demo := saidOf(t, tr)
	for command, got := range map[string][]string{"run": run, "doctor": doctored, "a demo": demo} {
		if !slices.Equal(got, want) {
			t.Errorf("%s warns %q, want %q", command, got, want)
		}
	}
}

// TestTheListRefreshReachesTheAdapter: the configured period between two reads
// of an upstream's list is the adapter's, and a silent key's is five minutes.
func TestTheListRefreshReachesTheAdapter(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 5 * time.Minute, "7m": 7 * time.Minute} {
		tr := newTree(t)
		if value != "" {
			setEnv(t, "upstream.list_refresh", value)
		}
		cfg, err := adapterConfig(tr.load(t), slog.New(slog.DiscardHandler))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.ListRefresh != want {
			t.Errorf("%q reaches the adapter as %v, want %v", value, cfg.ListRefresh, want)
		}
	}
}

// TestAListenerOffLoopbackIsWarnedOf: a listener that binds more than loopback,
// or a name, draws one warning of what it leaves open, in the words of its
// authenticator and of runs.dir, and one on loopback draws none. Under runs.dir
// a call without a run token is refused, so no warning there says every caller
// is served.
func TestAListenerOffLoopbackIsWarnedOf(t *testing.T) {
	for _, c := range []struct {
		address, kind, runs string
		want                []string
	}{
		{"127.0.0.1:8080", "none", "", nil},
		{"[::1]:8080", "none", "", nil},
		{"[::ffff:127.0.0.1]:8080", "none", "", nil},
		{"localhost:8080", "none", "", nil},
		{"127.0.0.1:8080", "token_file", "", nil},
		{"0.0.0.0:8080", "none", "", []string{anyoneCalls}},
		{":8080", "none", "", []string{anyoneCalls}},
		{"[::]:8080", "none", "", []string{anyoneCalls}},
		{"gateway.example:8080", "none", "", []string{anyoneCalls}},
		{"0.0.0.0:8080", "token_file", "", []string{tokensInTheClear}},
		{"127.0.0.1:8080", "none", "runs", nil},
		{"0.0.0.0:8080", "none", "runs", []string{runTokenInTheClear}},
		{"gateway.example:8080", "none", "runs", []string{runTokenInTheClear}},
		{"0.0.0.0:8080", "token_file", "runs", []string{bothTokensInTheClear}},
	} {
		t.Run(c.address+"/"+c.kind+"/"+c.runs, func(t *testing.T) {
			tr := newTree(t)
			setEnv(t, "listener.origins.0", "https://app.example")
			setEnv(t, "listener.address", c.address)
			setEnv(t, "listener.authenticator.kind", c.kind)
			if c.kind == "token_file" {
				setEnv(t, "listener.authenticator.token_file", "absent.tokens")
			}
			if c.runs != "" {
				setEnv(t, "runs.dir", c.runs)
				setEnv(t, "listener.principal.type", "service")
				if all := strings.Join(configWarningsOf(tr.load(t)), "\n"); strings.Contains(all, "every caller is served") {
					t.Errorf("under runs.dir the plane is said to serve every caller:\n%s", all)
				}
			}
			expectSaid(t, tr, c.want...)
		})
	}
}

// TestAProxyCredentialInTheClearIsWarnedOf: a decision point's proxy asked over
// http off loopback draws a warning where its URL carries a credential, and no
// command prints the credential. A start that ends at the upstream asks the
// proxy nothing.
func TestAProxyCredentialInTheClearIsWarnedOf(t *testing.T) {
	warned := []string{proxyCredentialInTheClear}
	for _, c := range []struct {
		name, proxy string
		want        []string
	}{
		{"http off loopback", "http://plane:" + fileCredential + "@proxy.example:3128", warned},
		{"an address off loopback", "HTTP://plane:" + fileCredential + "@192.0.2.1:3128", warned},
		{"a user alone", "http://" + fileCredential + "@proxy.example:3128", warned},
		{"a password alone", "http://:" + fileCredential + "@proxy.example:3128", warned},
		{"https", "https://plane:" + fileCredential + "@proxy.example:3128", nil},
		{"loopback", "http://plane:" + fileCredential + "@127.0.0.1:3128", nil},
		{"loopback over IPv6", "http://plane:" + fileCredential + "@[::1]:3128", nil},
		{"localhost", "http://plane:" + fileCredential + "@localhost:3128", nil},
		{"no userinfo", "http://proxy.example:3128", nil},
		{"an empty userinfo", "http://:@proxy.example:3128", nil},
		{"no URL", "http://plane:" + fileCredential + "@proxy.example:port", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := pdpTree(t, "https://pdp.example", "  proxy: \""+c.proxy+"\"\n")
			expectSaid(t, tr, c.want...)
			var stdout, stderr bytes.Buffer
			doctor(context.Background(), tr.config, &stdout, &stderr)
			if all := refusedAsConfigured(t, tr) + stdout.String() + stderr.String(); strings.Contains(all, fileCredential) {
				t.Errorf("a command printed the proxy's credential:\n%s", all)
			}
		})
	}
}

// TestAListenerOffLoopbackIsNotRefused: the warning is all that a listener off
// loopback changes. run goes on to the upstream nothing answers and is refused
// by it as a listener on loopback is, and doctor passes every check where an
// upstream does answer.
func TestAListenerOffLoopbackIsNotRefused(t *testing.T) {
	tr := newTree(t)
	setEnv(t, "listener.origins.0", "https://app.example")
	const refusal = runWarns + "mcp: connect orders: Post: dial tcp 127.0.0.1:1: "
	for warnings, address := range []string{"127.0.0.1:8080", "0.0.0.0:8080"} {
		setEnv(t, "listener.address", address)
		if out := refusedAsConfigured(t, tr); strings.Count(out, runWarns+"warning: "+anyoneCalls+"\n") != warnings || strings.Count(out, "\n"+refusal) != 1 {
			t.Errorf("run at %s says:\n%s\nwant the warning %d time(s) and the upstream's refusal", address, out, warnings)
		}
	}
	setEnv(t, "upstreams.0.endpoint", upstream(t))
	var stdout, stderr bytes.Buffer
	if status := doctor(context.Background(), tr.config, &stdout, &stderr); status != exitOK || !strings.Contains(stdout.String(), anyoneCalls) {
		t.Errorf("doctor answered %d, want %d and the warning:\n%s%s", status, exitOK, stdout.String(), stderr.String())
	}
}

// TestAPlaintextUpstreamIsWarnedOf: each upstream asked over http off loopback
// draws a warning under its own key, and the warning names neither its host nor
// what its URL carries. No upstream is dialled: the start ends at a bundle that
// is not there.
func TestAPlaintextUpstreamIsWarnedOf(t *testing.T) {
	for _, c := range []struct {
		name, first, second string
		want                []string
	}{
		{"loopback and https", "http://127.0.0.1:1/mcp", "https://orders.example/mcp", nil},
		{"localhost", "http://localhost:1/mcp", "http://[::1]:1/mcp", nil},
		{"a name", "http://orders.example/mcp", "http://127.0.0.1:1/mcp", []string{clearUpstream("upstreams.0.endpoint")}},
		{"both", "http://192.0.2.1/mcp", "HTTP://key:" + fileCredential + "@orders.example/mcp",
			[]string{clearUpstream("upstreams.0.endpoint"), clearUpstream("upstreams.1.endpoint")}},
	} {
		t.Run(c.name, func(t *testing.T) {
			tr := newTree(t)
			rewriteUpstreams(t, tr, c.first, c.second)
			setEnv(t, "policy.bundle_file", "absent.bundle")
			expectSaid(t, tr, c.want...)
		})
	}
}

// rewriteUpstreams gives the tree two upstreams, at first and at second.
func rewriteUpstreams(t *testing.T, tr tree, first, second string) {
	t.Helper()
	raw, err := os.ReadFile(tr.config)
	if err != nil {
		t.Fatal(err)
	}
	const fixture = "    endpoint: http://127.0.0.1:1/mcp\n"
	entry := func(endpoint string) string { return "    endpoint: \"" + endpoint + "\"\n" }
	doc := strings.Replace(string(raw), fixture, entry(first)+"  - name: second\n"+entry(second), 1)
	if doc == string(raw) {
		t.Fatal("the fixture has no upstream to replace")
	}
	if err := os.WriteFile(tr.config, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestACredentialAnAccessListOpensIsWarnedOf: a configuration of mode 0600 that
// carries an access control list is named with each key of a credential it holds
// and the list as what to remove, never the value, and once more for itself,
// and once the list is gone it draws no warning. A demo's plane is told neither
// of an export.endpoint, which it does not use, nor of the file itself.
func TestACredentialAnAccessListOpensIsWarnedOf(t *testing.T) {
	tr := credentialTree(t)
	if out, err := exec.Command("chmod", "+a", "everyone allow read", tr.config).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own file
		t.Skipf("chmod +a cannot make an access control list here: %v: %s", err, strings.Join(strings.Fields(string(out)), " "))
	}
	run, doctored, demo := saidOf(t, tr)
	for _, key := range listedKeys {
		t.Run(key, func(t *testing.T) {
			for command, said := range map[string][]string{"run": run, "doctor": doctored, "a demo": demo} {
				want := 1
				if command == "a demo" && key == "export.endpoint" {
					want = 0
				}
				if n := count(said, listedKey(key, tr.config)); n != want {
					t.Errorf("%s names the key %d time(s), want %d:\n%s", command, n, want, strings.Join(said, "\n"))
				}
			}
		})
	}
	file := strings.Replace(listedFile, "%s", tr.config, 1)
	for command, said := range map[string][]string{"run": run, "doctor": doctored} {
		if len(said) != len(listedKeys)+1 || said[len(said)-1] != file {
			t.Errorf("%s warns %q; want a warning a key and then %q", command, said, file)
		}
	}
	if len(demo) != len(listedKeys)-1 {
		t.Errorf("a demo warns %q; want a warning a key but export.endpoint's", demo)
	}
	if out, err := exec.Command("chmod", "-N", tr.config).CombinedOutput(); err != nil { //nolint:gosec // G204: the test's own file
		t.Fatalf("chmod -N: %v: %s", err, out)
	}
	expectSaid(t, tr)
}

// count is how many of lines are line.
func count(lines []string, line string) int {
	n := 0
	for _, l := range lines {
		if l == line {
			n++
		}
	}
	return n
}

// TestAnAccessListNotKnownIsSaid: where whether the file carries a list is not
// known the warning says so and why, and not that it carries one.
func TestAnAccessListNotKnownIsSaid(t *testing.T) {
	const want = "pdp.proxy is set in /etc/plane.yaml, and whether the file carries an access control list is not known (no answer), " +
		"so an account such a list names may read or change the file, and any credential it holds, whatever the file's mode says"
	if got := listedRisk("pdp.proxy", "/etc/plane.yaml", errors.New("no answer")); got != want {
		t.Errorf("the risk reads %q, want %q", got, want)
	}
}

// queryPartTree is a tree whose export and upstream each carry a credential as
// a query part with no "=".
func queryPartTree(t *testing.T) tree {
	t.Helper()
	tr := newTree(t)
	rewrite(t, tr.config, "https://127.0.0.1:4318/v1/logs", "\"https://127.0.0.1:4318/v1/logs?"+fileCredential+"\"")
	rewrite(t, tr.config, "http://127.0.0.1:1/mcp", "\"http://127.0.0.1:1/mcp?a=&"+fileCredential+"\"")
	return tr
}

// expectQueryPartsNamed requires that run and doctor warn of both keys of
// queryPartTree, each in the words risk gives it, and print neither part.
func expectQueryPartsNamed(t *testing.T, tr tree, risk func(key string) string) {
	t.Helper()
	setEnv(t, "export.headers.Authorization", "Bearer of-the-environment")
	run := refusedAsConfigured(t, tr)
	var stdout, stderr bytes.Buffer
	doctor(context.Background(), tr.config, &stdout, &stderr)
	doctored := stdout.String() + stderr.String()
	if !strings.Contains(run, "\n"+runWarns+"the transport's error is not printed, because it quotes upstreams.0.endpoint") || !strings.Contains(doctored, "\nok      export ") {
		t.Fatalf("the configuration is refused before its upstream or its export is looked at:\n%s%s", run, doctored)
	}
	for command, said := range map[string][]string{"run": warnedOf(run, runWarns), "doctor": warnedOf(doctored, doctorWarns)} {
		for _, key := range []string{"export.endpoint", "upstreams.0.endpoint"} {
			if n := count(said, risk(key)); n != 1 {
				t.Errorf("%s names %s %d time(s), want 1:\n%s", command, key, n, strings.Join(said, "\n"))
			}
		}
	}
	if strings.Contains(run+doctored, fileCredential) {
		t.Errorf("a command printed the query part:\n%s%s", run, doctored)
	}
}

// TestAQueryPartOthersMayReadIsWarnedOf: a query part with no "=" may be a
// token, so a file others may read is named for it by its key.
func TestAQueryPartOthersMayReadIsWarnedOf(t *testing.T) {
	tr := queryPartTree(t)
	if err := os.Chmod(tr.config, 0o644); err != nil { //nolint:gosec // G302: the mode a plane must warn of
		t.Fatal(err)
	}
	expectQueryPartsNamed(t, tr, func(key string) string { return strings.Replace(readableFile(key), "%s", tr.config, 1) })
}
