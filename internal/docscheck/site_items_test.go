// What ties the landing page to its sources beyond the labels: each tied
// element paired with the heading it carries, the lede README sets, the
// status llms.txt states, the one footer, and stylesheets that neither set a
// token nor write words.
package docscheck

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/guardana/control/internal/brand"
)

// siteItem pairs a tied element's heading with the row or the task it names:
// "status: <component id>" or "backlog: <task id>".
type siteItem struct{ heading, source string }

// landingItems is the reviewed list of the landing page's tied elements. A
// card that claims a row it does not describe, a row used once more, or a
// card that is gone fails until this list is reviewed with it.
var landingItems = []siteItem{
	{brand.Name + " is an open-source AI agent supervision framework whose MCP gateway allows, blocks or holds tool calls for human approval under signed policy and records a verifiable evidence trail (implemented).", "status: mcp-gateway"},
	{"Outside the call path, you can audit recorded runs against procedures and act on confirmed findings (experimental).", "status: run-supervision"},
	{"Local demo · The same agent makes three calls under one policy. experimental", "status: dev-mode"},
	{"Policy tests", "status: policy-cli"},
	{"Approvals", "status: approval-binding"},
	{"Run review", "status: run-supervision"},
	{"Downloads", "status: releases"},
	{"MCP gateway", "status: mcp-gateway"},
	{"Policy as code", "status: policy-cli"},
	{"Human approval", "status: approval-binding"},
	{"Agent authorization", "status: external-pdp"},
	{"Policy simulation", "status: candidate-policy"},
	{"AI agent observability", "status: observations"},
	{"Coverage gaps", "status: coverage-map"},
	{"Procedure checks", "status: run-supervision"},
	{"Scoped stops", "status: run-stop"},
	{"Evidence verification", "status: trail-checkpoints"},
	{"OpenTelemetry export", "status: otel-export"},
	{"Python and TypeScript", "status: python-client"},
	{"The gateway checks a routed call against your signed policy before sending it to the server. implemented", "status: mcp-gateway"},
	{"In ENFORCE, a blocked or held call never reaches the server. implemented", "status: mcp-gateway"},
	{"Example policy experimental", "status: demo-servers"},
	{"An approval binds to the action and policy, expires and works once. implemented", "status: approval-binding"},
	{"The local approval page shows the digest and the command for a signed answer. experimental", "status: approval-authority"},
	{"Showing the consequential arguments with redactions is planned (B38).", "backlog: B38"},
	{"Approval binding implemented", "status: approval-binding"},
	{"Approved, identical retry", "status: approval-binding"},
	{"Changed arguments", "status: approval-binding"},
	{"Spent approval", "status: approval-binding"},
	{"A policy decides one call at a time, reading the run's earlier declared returns, not the procedure. The supervisor compares recorded calls with your procedure. experimental", "status: run-supervision"},
	{"In the order example, a run meant for one customer order touches two orders. That confirmed finding can stop later calls under a matching signed route. experimental", "status: run-stop"},
	{"Confirmed finding", "status: run-supervision"},
	{"Operator reaction", "status: run-stop"},
	{"In APPROVE and ENFORCE, DENY blocks the call. INDETERMINATE goes to the fail-closed table, which blocks material calls. With policy.fail_open_read, a read may run while the policy is unavailable. implemented", "status: mcp-gateway"},
	{"In every mode, including OBSERVE, an operator's pause or a stop on the run, agent or principal blocks covered calls. An unreadable pause file or stop list also blocks calls, as does a trail that refuses a required record. Only OBSERVE lets unclassified calls through. implemented", "status: mcp-gateway"},
	{"OBSERVE", "status: mcp-gateway"},
	{"APPROVE", "status: mcp-gateway"},
	{"ENFORCE", "status: mcp-gateway"},
	{"LOCKDOWN", "status: mcp-gateway"},
	{"SHADOW", "status: mcp-gateway"},
	{"WARN", "status: mcp-gateway"},
	{"MCP gateway", "status: mcp-gateway"},
	{"Enforcement API", "status: enforce-receiver"},
	{"Runtime hooks", "status: hook-bridge"},
	{"Egress access log", "status: observations"},
	{"Host process events", "status: host-process-events"},
	{"Observation records", "status: observations"},
	{"Imported traces", "status: observations"},
	{"Follow a call from the request to the recorded outcome (implemented).", "status: evidence-chain"},
	{"Check call coverage per declared path from files (experimental).", "status: coverage-map"},
	{"Why was this call allowed?", "status: evidence-spool"},
	{"What did we miss?", "status: coverage-map"},
	{"Can we stop the next call?", "status: run-stop"},
	{"Can our authorization service veto a call?", "status: external-pdp"},
	{"What about tools outside MCP?", "status: enforce-receiver"},
	{"Export evidence as OpenTelemetry logs. implemented", "status: otel-export"},
	{"Import OpenTelemetry GenAI traces as observations beside the evidence. experimental", "status: observations"},
	{"Who issued the policy?", "status: policy-keys"},
	{"Is the policy current?", "status: policy-refresh"},
	{"Which operators are authorized?", "status: trust-roster"},
	{"Who approved this call?", "status: approval-authority"},
	{"What did I download?", "status: releases"},
	{"Have sealed events changed?", "status: trail-checkpoints"},
	{"Run the local demo on Linux or macOS without Go or a model key. experimental", "status: dev-mode"},
	{"Start in the extracted demo directory. experimental", "status: dev-mode"},
	{"Expected results", "status: demo-servers"},
	{"implemented gateway", "status: mcp-gateway"},
	{"experimental example", "status: connect-filesystem"},
	{"Preview a change to the files entry in your project's .mcp.json. discover lists other client files, but only this file supports plan and apply. experimental", "status: mcp-config-preview"},
	{"Test cases before signing a policy bundle. implemented", "status: policy-cli"},
	{"Check an opened run against its procedure and save the findings. experimental", "status: run-supervision"},
	{"I run an MCP server", "status: connect-filesystem"},
	{"I build an integration", "status: enforce-receiver"},
	{"MCP setup", "status: mcp-config-preview"},
	{"Chat and mail", "status: chat-mail-notifiers"},
	{"Second hook profile", "status: hook-bridge"},
	{"Gateway refresh", "status: mcp-gateway"},
	{"After an outside review and a disclosure rehearsal (B34, planned)", "backlog: B34"},
	{"The enforcement API and hooks (experimental)", "status: enforce-receiver"},
	{"framework integrations (planned, B11)", "backlog: B11"},
	{"Direct access", "status: mcp-gateway"},
	{"Caller identity", "status: listener-authenticator"},
	{"Incomplete evidence", "status: evidence-spool"},
	{"Uncertain observations", "status: observations"},
	{"A compromised host", "status: trail-checkpoints"},
	{"Work already started", "status: run-stop"},
	{"The 1.0 goal is continuous supervision across connected channels, with visible gaps and reactions within the operator’s authority (planned, B28).", "backlog: B28"},
	{"Connect", "backlog: B11"},
	{"Review", "backlog: B38"},
	{"Supervise", "backlog: B28"},
	{"Extend", "backlog: B36"},
	{"planned B33", "backlog: B33"},
	{"B34", "backlog: B34"},
	{"Select a step, inspect its decision and prepare a rule change from the same view (planned, B39).", "backlog: B39"},
	{"Today, the run view is a static page generated from recorded evidence. experimental", "status: run-supervision"},
	{"Run review", "backlog: B39"},
	{"Rule editing in this view is planned (B39).", "backlog: B39"},
	{"The bundled demo keeps its call records on your machine. experimental", "status: dev-mode"},
	{"Does a language model decide what is allowed?", "status: decision-kernel"},
	{"Does " + brand.Name + " detect prompt injection?", "status: mcp-gateway"},
	{"Can I start without blocking calls?", "status: mcp-gateway"},
	{"Today you start supervision on recorded runs yourself. experimental", "status: run-supervision"},
	{"Continuous supervision is planned (B28).", "backlog: B28"},
	{"The evidence trail includes action metadata, decisions, policy identifiers and hashes. The plane does not capture prompt or tool content. No setting turns capture on. Hidden model reasoning is never stored. implemented", "status: evidence-spool"},
	{"Resource identifiers can contain argument values. implemented", "status: evidence-spool"},
	{"The enforcement API records a tool's side-effect confirmation verbatim. experimental", "status: enforce-receiver"},
	{"The MCP gateway works at the protocol level. implemented", "status: mcp-gateway"},
	{"Two built-in hook profiles admit coding-agent tool calls from runtime hooks through the enforcement API; one was exercised on two releases of its runtime and one on none (fixtures only). experimental", "status: hook-bridge"},
	{"See agent clients and their MCP configuration for the documented setup paths. experimental", "status: connect-filesystem"},
	{"The Python client and TypeScript client can ask for a decision and report the outcome. implemented", "status: typescript-client"},
	{"The enforcement API depends on the client following that decision. experimental", "status: enforce-receiver"},
	{"Can I send approval requests to chat?", "status: chat-mail-notifiers"},
	{"Read an order. Try a refund. Approve an update and inspect the record. experimental", "status: dev-mode"},
}

// The landing page ties B11, B28, B33, B34, B36, B38 and B39.
const minLandingTasks = 7

var itemHeadings = map[string]bool{"h1": true, "h2": true, "h3": true, "h4": true, "b": true, "summary": true}

// itemHeading is the text of the first heading, bold or summary element in
// n, n itself included, or n's whole text when it holds none.
func itemHeading(n *xnode) string {
	heading := ""
	n.walk(func(e *xnode) {
		if heading == "" && itemHeadings[e.name] {
			heading = e.text()
		}
	})
	if heading == "" {
		return n.text()
	}
	return heading
}

// pageItems lists every tied element of a page as a siteItem.
func pageItems(doc *xnode) []siteItem {
	var items []siteItem
	doc.walk(func(n *xnode) {
		if row, ok := n.attrs["data-status"]; ok {
			items = append(items, siteItem{itemHeading(n), "status: " + row})
		}
		if id, ok := n.attrs["data-backlog"]; ok {
			items = append(items, siteItem{itemHeading(n), "backlog: " + id})
		}
	})
	return items
}

// itemListProblems compares the page's items with the reviewed list as two
// multisets: an item on the page more often than listed, or listed and not
// on the page, is refused.
func itemListProblems(got, want []siteItem) []string {
	count := map[siteItem]int{}
	for _, it := range want {
		count[it]++
	}
	for _, it := range got {
		count[it]--
	}
	var problems []string
	for _, it := range slices.Concat(want, got) {
		switch n := count[it]; {
		case n < 0:
			problems = append(problems, fmt.Sprintf("the page ties %q to %q %d more time(s) than the reviewed list", it.heading, it.source, -n))
		case n > 0:
			problems = append(problems, fmt.Sprintf("the reviewed list ties %q to %q, and the page does not, %d time(s)", it.heading, it.source, n))
		default:
			continue
		}
		count[it] = 0
	}
	return problems
}

// readmeLede is the first paragraph after README's bold tagline line,
// joined onto one line.
func readmeLede(lines []string) (string, error) {
	start := slices.IndexFunc(lines, func(l string) bool { return boldLine.MatchString(strings.TrimSpace(l)) })
	if start < 0 {
		return "", fmt.Errorf("the README holds no bold tagline line")
	}
	var lede []string
	for _, line := range lines[start+1:] {
		line = strings.TrimSpace(line)
		if line == "" && len(lede) > 0 {
			break
		}
		if line != "" {
			lede = append(lede, line)
		}
	}
	if len(lede) == 0 {
		return "", fmt.Errorf("no paragraph follows the README's tagline")
	}
	return strings.Join(lede, " "), nil
}

// oneTextProblem holds the one element of a page that carries class to want.
func oneTextProblem(doc *xnode, class, want string) string {
	found := doc.texts(class)
	switch {
	case len(found) != 1:
		return fmt.Sprintf("%d %s elements, want 1", len(found), class)
	case found[0] != want:
		return fmt.Sprintf("the %s reads %q, want the README's %q", class, found[0], want)
	}
	return ""
}

// llmsProblems holds llms.txt to the description README sets and to the
// two facts its status must state.
func llmsProblems(llms, lede string) []string {
	var problems []string
	if !strings.Contains(llms, "\n> "+lede+"\n") {
		problems = append(problems, fmt.Sprintf("the description is not README's lede %q", lede))
	}
	for _, fact := range []string{"alpha", "not a security boundary"} {
		if !strings.Contains(llms, fact) {
			problems = append(problems, fmt.Sprintf("it does not say %q", fact))
		}
	}
	return append(problems, readinessProblems(llms)...)
}

var readinessPhrase = regexp.MustCompile(`(?i)\bproduction[\s-]+ready\b`)

// readinessProblems refuses each claim in text that the project is ready
// for production: the status page says it is alpha, and no sentence that
// says otherwise is true, however it is hedged.
func readinessProblems(text string) []string {
	var problems []string
	for _, m := range readinessPhrase.FindAllString(text, -1) {
		problems = append(problems, fmt.Sprintf("it says %q; the project is alpha", m))
	}
	return problems
}

// footerCountProblem holds a page to one footer element.
func footerCountProblem(doc *xnode) string {
	footers := 0
	doc.walk(func(n *xnode) { footers += count(n.name == "footer") })
	if footers != 1 {
		return fmt.Sprintf("%d footer elements, want 1", footers)
	}
	return ""
}

var (
	cssComment     = regexp.MustCompile(`(?s)/\*.*?\*/`)
	customProperty = regexp.MustCompile(`(?:^|[{;\s])(--[A-Za-z0-9_-]+)\s*:`)
	contentValue   = regexp.MustCompile(`(?i)(?:^|[{;\s])content\s*:\s*([^;}]*)`)
	quotedLetter   = regexp.MustCompile(`["'][^"']*\pL[^"']*["']`)
)

// tokenNames lists the custom properties a stylesheet sets.
func tokenNames(css string) map[string]bool {
	names := map[string]bool{}
	for _, m := range customProperty.FindAllStringSubmatch(cssComment.ReplaceAllString(css, ""), -1) {
		names[m[1]] = true
	}
	return names
}

// styleProblems refuses, in a stylesheet other than the tokens, a custom
// property the tokens set, and a `content` that writes letters or reads an
// attribute: the page's words and colours come from the page and the tokens.
func styleProblems(css string, tokens map[string]bool) []string {
	css = cssComment.ReplaceAllString(css, "")
	var problems []string
	for _, m := range customProperty.FindAllStringSubmatch(css, -1) {
		if tokens[m[1]] {
			problems = append(problems, fmt.Sprintf("it sets %s, a token only tokens.css sets", m[1]))
		}
	}
	for _, m := range contentValue.FindAllStringSubmatch(css, -1) {
		if quotedLetter.MatchString(m[1]) || strings.Contains(strings.ToLower(m[1]), "attr(") {
			problems = append(problems, fmt.Sprintf("content: %s writes words", strings.TrimSpace(m[1])))
		}
	}
	return problems
}
