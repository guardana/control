//go:build twoaccounts && unix

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	adaptermcp "github.com/guardana/control/adapters/mcp"
	"github.com/guardana/control/internal/runs"
)

// isoHTTP is one request to a TCP listener: a GET, or a POST of Body.
type isoHTTP struct {
	URL, Body string
	Header    map[string]string
}

// isoHTTPAs makes the request as this account and prints accepted for a 200
// and refused for a 401, with the status, the challenge and the body.
func isoHTTPAs(t *testing.T, raw string) int {
	var q isoHTTP
	if err := json.Unmarshal([]byte(raw), &q); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	method := http.MethodGet
	if q.Body != "" {
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, q.URL, strings.NewReader(q.Body))
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range q.Header {
		req.Header.Set(name, value)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	o := isoOutcome{Detail: fmt.Sprintf("%d %q %s", resp.StatusCode, resp.Header.Get("WWW-Authenticate"), body)}
	switch resp.StatusCode {
	case http.StatusOK:
		o.State = isoAccepted
	case http.StatusUnauthorized:
		o.State = isoRefused
	}
	return isoTell(o)
}

// isoCall is one tools/call of the fixture upstream's tool on the MCP
// listener at address, under token when it is given.
func isoCall(t *testing.T, address, token string) string {
	t.Helper()
	const revision = "2026-07-28"
	header := map[string]string{"Content-Type": "application/json", "Accept": "application/json, text/event-stream",
		"Mcp-Protocol-Version": revision, "Mcp-Method": "tools/call", "Mcp-Name": "read_order"}
	if token != "" {
		header[adaptermcp.RunTokenHeader] = token
	}
	return isoJSON(t, isoHTTP{URL: "http://" + address, Header: header,
		Body: `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"read_order","arguments":{"id":"ord-1"},` +
			`"_meta":{"io.modelcontextprotocol/protocolVersion":"` + revision + `","io.modelcontextprotocol/clientCapabilities":{}}}}`})
}

// isoListening is the address a served plane says it is at after prefix.
func isoListening(t *testing.T, out *lockedBuffer, prefix string) string {
	t.Helper()
	waitForLine(t, out, prefix)
	_, rest, _ := strings.Cut(out.String(), prefix)
	address, _, whole := strings.Cut(rest, "\n")
	if !whole {
		t.Fatalf("the plane wrote %q; want the address and its line end in one write", out.String())
	}
	return address
}

// isoServeMCP serves an MCP plane as a, whose two TCP listeners take any
// port, in front of an upstream that counts the calls it ran, and returns
// both addresses. With a runs directory it returns the token of an open run.
func isoServeMCP(t *testing.T, a account, withRuns bool) (agents, health, token string, ran *atomic.Int64) {
	t.Helper()
	ran = &atomic.Int64{}
	server := httptest.NewServer(upstreamOver(true, func(context.Context, *sdk.CallToolRequest) { ran.Add(1) }))
	t.Cleanup(server.Close)
	tr := newTree(t)
	raw, err := os.ReadFile(tr.config)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(raw)
	for _, c := range [][2]string{
		{"address: 127.0.0.1:8080", "address: 127.0.0.1:0"},
		{"http://127.0.0.1:1/mcp", server.URL},
		{"\npolicy:\n", "\nhealth:\n  address: 127.0.0.1:0\n\npolicy:\n"},
	} {
		if strings.Count(doc, c[0]) != 1 {
			t.Fatalf("the fixture configuration holds %q %d times, want once", c[0], strings.Count(doc, c[0]))
		}
		doc = strings.Replace(doc, c[0], c[1], 1)
	}
	if withRuns {
		doc += "\nruns:\n  dir: runs\n"
		token = isoRunOf(t, filepath.Join(tr.dir, "runs"))
	}
	writeTestFile(t, tr.config, []byte(doc))
	openToEveryAccount(t, tr.dir)
	giveFloor(t, tr.dir, a)
	const agentsAt, healthAt = "listening for agents on ", "answering /healthz, /metrics and /brand on "
	out := a.startAs(t, "iso-serve", tr.config, agentsAt)
	return isoListening(t, out, agentsAt), isoListening(t, out, healthAt), token, ran
}

// isoRunOf makes dir a runs directory holding one open run of the fixture's
// listener, and returns the run's token.
func isoRunOf(t *testing.T, dir string) string {
	t.Helper()
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	admin, err := runs.InitAdmin(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := admin.Open(t.Context(), runs.OpenRequest{
		Who: runs.Identity{ProjectID: "orders", TenantID: "acme", PrincipalType: "service", PrincipalID: "agent-runner", AgentID: "orders-assistant"},
		TTL: time.Hour, Now: time.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := admin.Close(); err != nil {
		t.Fatal(err)
	}
	return token
}

// TestIsolationATCPListenerAnswersAnyAccount: a plane under its own account
// answers a third account on both its TCP listeners, running its tool call as
// the listener's principal and showing it the plane's health: neither asks who
// connects, the limit docs/concepts/threat-model.md states under "Another
// local account".
func TestIsolationATCPListenerAnswersAnyAccount(t *testing.T) {
	owner, third := twoAccounts(t)
	agents, health, _, ran := isoServeMCP(t, owner, false)
	isoWant(t, "a third account's call", isoAs(t, third, "iso-http", isoCall(t, agents, "")), isoAccepted, upstreamAnswer)
	if n := ran.Load(); n != 1 {
		t.Errorf("the upstream ran %d calls; want the third account's one", n)
	}
	for _, path := range []string{"/healthz", "/metrics"} {
		isoWant(t, "a third account's GET "+path, isoAs(t, third, "iso-http", isoJSON(t, isoHTTP{URL: "http://" + health + path})), isoAccepted)
	}
}

// TestIsolationATCPListenerUnderRunsAsksForAToken: with a runs directory the
// MCP listener answers a third account 401 with the challenge and runs
// nothing for it without a token or under a forged one. Under the run's own
// token it answers: a token, not an account, is what it asks for, the limit
// docs/concepts/threat-model.md states under "Another local account".
func TestIsolationATCPListenerUnderRunsAsksForAToken(t *testing.T) {
	owner, third := twoAccounts(t)
	agents, health, token, ran := isoServeMCP(t, owner, true)
	challenge := fmt.Sprintf("401 %q", adaptermcp.RunTokenHeader)
	for what, sent := range map[string]string{"without a token": "", "under a forged token": forge(token)} {
		isoWant(t, "a third account's call "+what, isoAs(t, third, "iso-http", isoCall(t, agents, sent)), isoRefused, challenge)
	}
	if n := ran.Load(); n != 0 {
		t.Errorf("the upstream ran %d refused calls; want none", n)
	}
	isoWant(t, "a third account's call under the run's token", isoAs(t, third, "iso-http", isoCall(t, agents, token)), isoAccepted, upstreamAnswer)
	if n := ran.Load(); n != 1 {
		t.Errorf("the upstream ran %d calls; want the one under the token", n)
	}
	isoWant(t, "a third account's GET /healthz", isoAs(t, third, "iso-http", isoJSON(t, isoHTTP{URL: "http://" + health + "/healthz"})), isoAccepted)
}
