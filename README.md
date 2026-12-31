<div align="center">

# <img src="site/assets/control/mark.svg" height="30" alt=""> Guardana Control

**Decide what your AI agents run. Check what they did.**

Guardana Control puts your rules between an AI agent and its tools.
In an enforcing mode, each routed call is allowed, blocked or held for a
person before it runs.

It is an open-source AI agent supervision framework written in Go.
Its MCP gateway enforces signed policy on tool calls and records an evidence trail (`implemented`).
You can also audit recorded runs against procedures and act on confirmed findings (`experimental`).

**Alpha:** Guardana Control is not a security boundary yet.

[![CI](https://github.com/guardana/control/actions/workflows/ci.yml/badge.svg)](https://github.com/guardana/control/actions/workflows/ci.yml)
[![Security](https://github.com/guardana/control/actions/workflows/security.yml/badge.svg)](https://github.com/guardana/control/actions/workflows/security.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/guardana/control/badge)](https://scorecard.dev/viewer/?uri=github.com/guardana/control)
[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/15118/badge)](https://www.bestpractices.dev/projects/15118)
[![Release](https://img.shields.io/github/v/release/guardana/control?sort=semver)](https://github.com/guardana/control/releases)
[![Go 1.27](https://img.shields.io/badge/go-1.27-00ADD8.svg)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/license-Apache_2.0-blue.svg)](LICENSE)
[![Status: alpha](https://img.shields.io/badge/status-alpha-orange.svg)](docs/status.md)

[Website](https://control.guardana.dev) · [Try the demo](docs/get-started/try-the-demo.md) · [Docs](docs/index.md) · [Status](docs/status.md) · [Roadmap](ROADMAP.md) · [Contributing](CONTRIBUTING.md) · [Security](SECURITY.md)

</div>

## What you can do today

**Control tool calls**

- [Allow, block or hold MCP tool calls](docs/concepts/mcp-gateway.md) before they reach the server. `implemented`
- [Require human approval for one exact call](docs/concepts/approvals-and-the-held-call.md) once, before expiry. `implemented`
- [Let an AuthZEN authorization service block calls](docs/guides/let-a-decision-point-veto.md) without granting extra access. `implemented`

**Check what happened**

- [Export evidence logs to OpenTelemetry](docs/status.md#otel-export). `implemented`
- [Find coverage gaps](docs/reference/coverage.md) where declared paths lack evidence or observations. `experimental`
- [Check a recorded run against a procedure](docs/guides/supervise-and-stop-a-run.md) and stop later calls where authorized. `experimental`

## Try it in minutes

### Run the local demo

The [demo](docs/get-started/try-the-demo.md) needs Linux or macOS, curl and a browser for the approvals page. No Go or model key. `experimental`

[Download](https://github.com/guardana/control/releases/latest) the demo archive, [verify it](RELEASING.md), extract it and enter its directory. `experimental`
Use `curl -LO` on macOS, which blocks unnotarized binaries quarantined by browsers.

```bash
bin/guardana-gateway dev --decision-point=silent \
  --config examples/vulnerable-mcp-agent/demo.yaml \
  --policy examples/vulnerable-mcp-agent/policy.json
```

In another terminal, set `MCP` to the printed `mcp` address.

```bash
examples/vulnerable-mcp-agent/call.sh "$MCP" read_order '{"id":"ord-1"}'
examples/vulnerable-mcp-agent/call.sh "$MCP" refund '{"id":"ord-1","amount":"500.00"}'
examples/vulnerable-mcp-agent/call.sh "$MCP" update_order '{"id":"ord-1","status":"cancelled"}'
```

The read runs, the refund returns `RULE_DENY` and the update returns `APPROVAL_PENDING`. `experimental`

Open `page` in your browser. Run the printed `approve_command` as `bin/guardana-control approvals approve ...` with the `approval_id`. Check the digest against the page and repeat the same update. `experimental`

<details><summary>Connect an existing project .mcp.json (experimental — requires Go and Node.js)</summary>

### Connect an existing MCP configuration

Follow [steps 1–6](docs/guides/connect-an-existing-mcp-setup.md) to prepare and start the filesystem example gateway (needs a repository checkout, Go and Node.js with npm). `experimental`

Run these in `~/files-plane` (with `plane.yaml` and `trail`); `~/my-project/.mcp.json` must already have a `files` server. `experimental`

Only [the project's `.mcp.json`](docs/reference/mcp-clients.md) supports `plan` and `apply`. `discover` lists other files, but `plan` refuses them and leaves them unchanged. `experimental`

```bash
mkdir -m 700 ~/setup-backups
guardana-control setup discover --home ~ --project ~/my-project
(umask 077 && guardana-control setup plan --client project-mcp-json \
  --project ~/my-project --server files --plane plane.yaml --home ~ \
  --same-server --format json >setup.plan)
```

Read the plan first. The backup retains existing credentials. `experimental`

```bash
guardana-control setup apply --plan setup.plan --state ~/setup-backups
```

Read and write through your client, then [check the export](docs/reference/mcp-setup.md#verify). `experimental`

```bash
(umask 077 && guardana-gateway trail export trail >setup.export)
guardana-control setup verify --plan setup.plan \
  --state ~/setup-backups --evidence setup.export
```

To restore the unchanged client file (`experimental`), run:

```bash
guardana-control setup undo --plan setup.plan --state ~/setup-backups
```

</details>

## How it works

### Enforce policy on an MCP tool call

In `ENFORCE`, the [gateway](docs/concepts/mcp-gateway.md) applies policy and records decisions before execution; `evidence.on_unwritable: allow_reads` permits unrecorded reads when the trail is unwritable. `implemented`

The gateway checks an identical retry against policy again before using the [approval](docs/concepts/approvals-and-the-held-call.md) once. `implemented`

```mermaid
flowchart TD
    accTitle: One MCP tool call
    accDescr: The gateway applies policy. A denial or an indeterminate material call ends in a recorded block. A hold can expire, be rejected or return for a new policy decision on an approved retry. The gateway records the start before calling the tool and the result afterwards.
    A[Agent] --> G[MCP gateway]
    G --> P[Policy decision]
    P -->|Allow| Y[Write ACTION_STARTED to the trail]
    P -->|Deny| N[Record block in the trail]
    P -->|INDETERMINATE| F[Fail-closed table]
    F -->|Material call| N
    P -->|Require approval| Q[Check for a matching hold]
    Q -->|New request| H[Record hold in the trail]
    H --> R[Person reviews]
    R -->|Approved identical retry| P
    R -->|Rejected| N
    H -->|Expired| N
    Q -->|Valid approval on retry| U[Spend approval once]
    U --> Y
    Y --> T[Run tool]
    T --> E[Record result in the trail]
```

Sources: `internal/gateway/admit.go`, `internal/gateway/approve.go`, `internal/gateway/resume.go`, `internal/gateway/close.go`.

### Many channels, one core

The [MCP gateway adapter](docs/concepts/architecture.md) (`implemented`) and the enforcement API receiver (`experimental`) translate proposed actions for the same decision engine (`implemented`).

[Sensor reports](docs/reference/observations.md) grant no permission. `supervise` reads imported traces, observation records and authenticated egress logs. It refuses host process starts, which feed only `coverage`. `experimental`

```mermaid
flowchart LR
    accTitle: Channels and their outputs
    accDescr: MCP calls, custom tools and runtime hooks reach the gateway pipeline. The core returns a decision. The pipeline handles holds and evidence. Supervision reads evidence and supported observations. Host process starts reach only the coverage map.
    M[MCP adapter] --> G[Gateway pipeline]
    T[Custom tool via Python or TypeScript] --> A[Enforcement API]
    H[Runtime hooks] --> A
    A --> G
    G -->|Proposed action| C[Decision core]
    C -->|Decision| G
    G --> P[Approval requests]
    G --> E[Evidence]
    E --> S[Supervisor]
    O[Traces, observation records and authenticated egress logs] --> S
    X[Host process starts] --> V[Coverage map]
    S --> F[Findings]
    F --> N[Notices]
    P --> N
```

Sources: `internal/core/decide.go`, `internal/gateway/pipeline.go`, `internal/gateway/approve.go`, `adapters/enforce`, `internal/hookbridge`, `cmd/guardana-control/supervise.go`, `cmd/guardana-control/notify.go`.

### Supervise and stop a recorded run

Run [supervise](docs/reference/supervision.md) to compare recorded steps with the procedure. `experimental`
Run [react](docs/reference/reaction.md) to apply an eligible confirmed finding under a signed route. `experimental`

```mermaid
flowchart TD
    accTitle: From a recorded run to a stop
    accDescr: An operator checks a run against its procedure. Only an eligible confirmed finding and a matching signed route can stop later calls.
    E[Recorded run] --> S[Supervise]
    P[Procedure] --> S
    S --> F[Finding]
    F --> N[Notify or review]
    F -->|Eligible and confirmed| R[React]
    A[Signed route] --> R
    R -->|Authorized| L[Stop list]
    L --> G[Gateway]
    G --> B[Refuse later calls]
```

Sources: `cmd/guardana-control/supervise.go`, `cmd/guardana-control/react.go`, `internal/gateway/pause.go`, `internal/reaction/stoplist/poller.go`.

## Levels of control and assurance

**Guardana Control is in alpha. It is not a security boundary yet.** After an outside review and a disclosure rehearsal ([B34](docs/backlog.md), `planned`), the [1.0 security claim](ROADMAP.md) will cover MCP gateway calls only. The enforcement API and hooks (`experimental`) and framework integrations (`planned`, B11) are cooperative. The client must enforce the answer.

### Reading the labels

- `implemented` means a repository command exercises it; its [promotion checklist](docs/adr/0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md) names seven evidence items the gate resolves.
- `experimental` means it exists and can still change without a major version.
- `planned` means it is not built, as with [continuous supervision, B28](docs/backlog.md).

The [`0.x` series](CHANGELOG.md) makes no compatibility promise between minor versions.

### Enforcement modes

| [Mode](docs/concepts/enforcement-modes.md) | What happens to a call | Status |
|---|---|---|
| `OBSERVE` | Record the verdict and proceed regardless of policy | `implemented` |
| `APPROVE` | Apply the verdict as in `ENFORCE`. Run allowed reads and hold allowed material (consequential) calls for a person | `implemented` |
| `ENFORCE` | Apply the verdict and its obligations | `implemented` |
| `LOCKDOWN` | Block material calls and disable fail-open reads | `implemented` |
| `SHADOW` | Reserved name. The gateway refuses to start in this mode | `implemented` |
| `WARN` | Reserved name. The gateway refuses to start in this mode | `implemented` |

In `APPROVE` and `ENFORCE`, `DENY` blocks calls and `INDETERMINATE` blocks material calls via the fail-closed table; `policy.fail_open_read` lets reads run while policy is unavailable. `implemented`

In every mode, including `OBSERVE`, an operator's pause or a stop on the run, agent or principal blocks covered calls. An unreadable pause file or stop list also blocks calls, as does a trail that refuses a required record. Only `OBSERVE` lets unclassified calls through. `implemented`

### Channel coverage

| [Channel](docs/reference/channels.md) | Control | Status |
|---|---|---|
| MCP gateway | Inline for routed calls outside `OBSERVE` | `implemented` |
| Enforcement API | Cooperative client | `experimental` |
| Runtime hooks | Cooperative runtime, with bypasses | `experimental` |
| Egress access log | Observed connections only | `experimental` |
| Host process events | Observed starts only | `experimental` |
| Observation records | Reported spans only | `experimental` |
| Imported traces | Runtime reports only | `experimental` |

## What it is not

Guardana Control is not a [sandbox or prompt-injection detector](docs/concepts/threat-model.md). The gateway checks only routed calls; direct calls to a server bypass it (`implemented`). Stops cannot undo completed work (`experimental`). Checkpoints verify sealed events only (`implemented`).

## Design assumptions

- Structured policy decides. No model grants permission. `implemented`
- The core never treats `INDETERMINATE` as `ALLOW`. `implemented`
- Material calls fail closed without required policy or evidence in enforcing modes. `implemented`
- Approvals expire and cover one exact action once. `implemented`
- The core owns decisions (`implemented`). The MCP adapter (`implemented`) and enforcement API receiver (`experimental`) translate.
- Guardana Control does not capture prompt or tool content, though resource identifiers can contain argument values. No setting turns capture on, and hidden model reasoning is never stored. `implemented`
- The enforcement API records a tool's side-effect confirmation verbatim. `experimental`
- Immutable identifiers connect actions, decisions, approvals and results. `implemented`
- Non-idempotent effects are never retried automatically. `implemented`

## Capabilities

[Implementation status](docs/status.md) lists every component, its tests and its limits.

### MCP gateway and policy as code

| Capability | What it does | Status | Link |
|---|---|---|---|
| MCP gateway | Checks tools, resource reads and prompts | `implemented` | [Coverage](docs/reference/mcp-coverage.md) |
| Decision engine | Checks delegation and applies structured policy | `implemented` | [Rules](docs/concepts/how-a-call-is-decided.md) |
| Effects | Sets the impact class (read or consequential change) and minimum data sensitivity for each tool class you assign | `implemented` | [Classes](docs/contracts.md#effect-sensitivity-and-flow) |
| Reason codes | Explains verdicts | `implemented` | [Codes](docs/reference/reason-codes.md) |
| Policy CLI | Lints, tests, explains, signs and renews policies | `implemented` | [Guide](docs/guides/write-and-test-a-policy.md) |
| Starter policies | Restrict writes or require approval | `implemented` | [Packs](docs/reference/starter-packs.md) |
| Policy keys | Creates signing keys and bundles | `implemented` | [Files](docs/status.md#policy-keys) |
| Rule matching | Evaluates true, false and unknown conditions | `implemented` | [Format](docs/reference/policy-format.md) |
| Policy floor | Refuses older policy serials | `implemented` | [Details](docs/status.md#policy-floor) |
| Policy refresh | Checks signed freshness statements | `implemented` | [Details](docs/status.md#policy-refresh) |
| AuthZEN | Vetoes calls without granting access | `implemented` | [Guide](docs/guides/let-a-decision-point-veto.md) |
| Policy comparison | Simulates changes without activating them | `experimental` | [Guide](docs/guides/compare-a-candidate-policy.md) |
| Credential echoes | Withholds upstream replies that quote a credential the plane sends, raw, escaped or in base64 | `implemented` | [Limits](docs/status.md#credential-echo) |
| Definition review | Report changed tool definitions (B25, after 1.0) | `planned` | [Scope](docs/status.md#tool-definition-review) |

### Human approval for tool calls

| Capability | What it does | Status | Link |
|---|---|---|---|
| Action digest | Identifies the exact action | `implemented` | [Contract](docs/contracts.md#the-action-digest) |
| Approval binding | Binds approval to action, policy and expiry | `implemented` | [Guide](docs/concepts/approvals-and-the-held-call.md) |
| Approval authority | Accepts directory answers or operator signatures | `experimental` | [Console](docs/reference/console.md) |
| Operator roster | Scopes grants by tenant and project | `implemented` | [Guide](docs/guides/set-up-signed-operators.md) |
| Argument preview | Show consequential arguments with redaction (B38) | `planned` | [Scope](docs/backlog.md) |

### AI agent observability and coverage

| Capability | What it does | Status | Link |
|---|---|---|---|
| Sensors | Import OpenTelemetry GenAI traces, proxy logs and sensor records | `experimental` | [Sources](docs/reference/observations.md) |
| Process starts | Identifies executables without run attribution | `experimental` | [Guide](docs/reference/host-process-events.md) |
| Coverage | Maps declared paths and gaps from files | `experimental` | [Guide](docs/reference/coverage.md) |

### Run auditing and procedure checks

| Capability | What it does | Status | Link |
|---|---|---|---|
| Runs | Separates tasks using run tokens | `experimental` | [Guide](docs/reference/runs.md) |
| Procedures | Checks steps, order, exceptions, resources and child runs | `experimental` | [Rules](docs/reference/supervision.md) |
| Run view | Shows expected and recorded steps together | `experimental` | [View](docs/reference/run-view.md) |
| Findings | Exports findings from a cursor | `experimental` | [Format](docs/reference/findings.md) |
| Notices | Announces findings and holds through programs or signed webhooks | `experimental` | [Guide](docs/reference/notices.md) |
| Detectors | Imports signed findings without stop authority | `experimental` | [Contract](docs/reference/detectors.md) |
| Reviews | Records reviews without changing verdicts | `experimental` | [History](docs/reference/reviews.md) |
| Incident packages | Identifies complete, incomplete and missing inputs | `experimental` | [Export](docs/reference/incident.md) |
| Stops | Refuses later calls within a signed route’s scope | `experimental` | [Rules](docs/reference/reaction.md) |
| Web interface | Explore runs and edit rules (B39, after 1.0) | `planned` | [Scope](docs/status.md#web-ui) |

### Evidence trail and OpenTelemetry

| Capability | What it does | Status | Link |
|---|---|---|---|
| Event chains | Links events per request | `implemented` | [Contract](docs/contracts.md#the-event-chain) |
| Evidence spool | Buffers records on disk with crash recovery | `implemented` | [Guide](docs/concepts/evidence-and-the-spool.md) |
| OpenTelemetry export | Sends logs over HTTPS or Unix sockets | `implemented` | [Details](docs/status.md#otel-export) |
| Trail collector | Stores bounded segments per tenant and project | `implemented` | [Guide](docs/guides/watch-a-plane-without-a-collector.md) |
| Queries | Filters resumable JSON Lines exports and reports gaps | `implemented` | [Guide](docs/guides/read-the-evidence-from-a-program.md) |
| Checkpoints | Verifies sealed events against signatures and anchors | `implemented` | [Verification](docs/spec/trail-verification.md) |

<details><summary>Examples, MCP setup, identity, pauses, diagnostics, backups, dev mode, demos, scenarios, notifications and releases</summary>

### Operate

| Capability | What it does | Status | Link |
|---|---|---|---|
| Filesystem example | Holds writes for approval | `experimental` | [Guide](docs/guides/connect-an-existing-mcp-setup.md) |
| MCP setup | Discovers, plans, applies, verifies and undoes changes | `experimental` | [Commands](docs/reference/mcp-setup.md) |
| Caller identity | Matches MCP HTTP tokens to principals | `experimental` | [Guide](docs/guides/authenticate-mcp-callers.md) |
| Pauses | Suspends selected calls across modes | `implemented` | [Scopes](docs/concepts/enforcement-modes.md#pausing-calls) |
| Diagnostics | Reports health and metrics | `implemented` | [Metrics](docs/reference/metrics.md) |
| Backup and restore | Restores authority state without accepting older policy serials or reopening closed runs | `implemented` | [Guide](docs/guides/back-up-and-restore-a-plane.md) |
| Log backups | Copies and restores stopped logs separately | `experimental` | [Guide](docs/guides/back-up-and-restore-a-log.md) |
| Dev mode | Starts a local plane, collector and approvals page | `experimental` | [Guide](docs/reference/dev.md) |
| Demo servers | Demonstrate decisions on local tools | `experimental` | [Demo](docs/get-started/try-the-demo.md) |
| Scenarios | Tests answers, decisions and trails | `experimental` | [Format](docs/reference/scenario-format.md) |
| Scripted attempts | Counts effects at demo servers | `experimental` | [Guide](docs/guides/count-controlled-attempts.md) |
| Notifications | Sends to Slack, Microsoft Teams workflows or mail, tested against local substitutes only | `experimental` | [Limits](docs/reference/notifiers.md) |
| Releases | Publishes signed archives and attested gateway images | `experimental` | [Verify](RELEASING.md) |

</details>

<details><summary>Contracts, decoding, enforcement API, clients, hooks, planned channels (B16), gate, CI, benchmarks and design records</summary>

### Extend

| Capability | What it does | Status | Link |
|---|---|---|---|
| Wire contracts | Versions messages and checks compatibility | `implemented` | [Spec](docs/contracts.md) |
| Strict decoding | Rejects oversized messages and unknown fields | `implemented` | [Rules](docs/contracts.md#decoding-and-validation) |
| Enforcement API | Decides calls over a Unix socket | `experimental` | [Guide](docs/guides/decide-a-tool-of-your-own.md) |
| Internal Go client | Exercises admission, completion and abort | `implemented` | [Cases](docs/status.md#enforce-client) |
| Python client | Runs authorized calls and verifies trails | `implemented` | [Package](clients/python/README.md) |
| TypeScript client | Calls tools, computes digests and checks webhooks | `implemented` | [Package](clients/typescript/README.md) |
| Runtime hooks | Checks calls the runtime reports | `experimental` | [Profiles](docs/status.md#hook-bridge) |
| Framework clients | Add a cooperative integration (B11) and more languages | `planned` | [Scope](docs/status.md#framework-clients) |
| A2A adapter | Carry authority across agent handoffs (B16, after 1.0) | `planned` | [Scope](docs/status.md#a2a-adapter) |
| More channels | Connect additional protocols (B16, after 1.0) | `planned` | [Architecture](docs/status.md#more-channels) |
| Go module | Pins build tools | `implemented` | [Module](go.mod) |
| Quality gate | Checks code, dependencies and documentation | `implemented` | [Checks](docs/status.md#quality-gate) |
| CI | Runs checks on pull requests | `implemented` | [Workflows](docs/status.md#continuous-integration) |
| Benchmarks | Compares direct and routed calls | `implemented` | [Results](docs/reference/benchmarks.md) |
| Design records | Documents lasting decisions | `implemented` | [Records](docs/adr/README.md) |
| Product name | Centralizes renaming | `implemented` | [Details](docs/status.md#brand-rename) |
| Website | Publishes documentation from this repository | `experimental` | [Details](docs/status.md#website) |

</details>

## Road to 1.0

- `planned` B11 — Qualify a framework integration and document bypasses.
- `planned` B38 — Show approvers the action, target, bounds and redactions.
- `planned` B28 — Continuously check connected runs, report gaps and react within authority.
- `planned` B36 — Put remaining authority decisions behind ports.
- `planned` B33, B34, B43, B46 — Measure performance, get an outside review, rehearse disclosure and verify documented workflows and controls.

[Roadmap](ROADMAP.md) · [Backlog](docs/backlog.md)

## Documentation by reader

- **MCP operators** · [Setup](docs/guides/connect-an-existing-mcp-setup.md) · [Policies](docs/reference/starter-packs.md) · [Failures](docs/reference/failure-modes.md)
- **Security reviewers** · [Threat model](docs/concepts/threat-model.md) · [Privacy](docs/concepts/privacy.md) · [Coverage](docs/reference/channels.md)
- **Integration developers** · [Contracts](docs/contracts.md) · [Adapters](docs/extending/adapters.md) · [Hooks](docs/extending/runtime-profiles.md)

## Community and contributing

[Discussions](https://github.com/guardana/control/discussions) · [Issues](https://github.com/guardana/control/issues) · [Contributing](CONTRIBUTING.md) · [Report a vulnerability privately](SECURITY.md)

[Star Guardana Control on GitHub](https://github.com/guardana/control) to help others find it.

## Licence

[Apache-2.0](LICENSE)

## Related project: Guardana

[Guardana](https://github.com/guardana/guardana) verifies AI systems before and after deployment. Control decides and checks what agents do while they run (`implemented` gateway, `experimental` supervision). The projects are independent.

[Governance](GOVERNANCE.md) · [Decision records](docs/adr/README.md) · [Code of conduct](CODE_OF_CONDUCT.md) · [Trademarks](TRADEMARKS.md)
