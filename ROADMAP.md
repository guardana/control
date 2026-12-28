# Roadmap

Guardana Control is meant to observe and supervise agents across channels and
react within operator authority. MCP is the first channel
([ADR-0039](docs/adr/0039-many-channels-into-one-core.md)).

Work is `planned`, in order, unless marked existing. Finished tasks leave the
[backlog](docs/backlog.md). [Status](docs/status.md) lists what exists.

## The 1.0 target: observation, supervision and authorized reaction

1.0 follows proposed actions to known or uncertain outcomes, showing coverage,
gaps and source trust ([Control and
supervision](docs/concepts/control-and-supervision.md)).

Until 1.0, work is limited to the release bar,
[ADR-0104](docs/adr/0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md)
promotions, existing [Claude Code hooks](docs/reference/claude-code-hooks.md),
OpenTelemetry, AuthZEN and the PyPI Python client, plus the train below. B16,
B25, B37, B39, B41, B42, B44 and B45 follow 1.0.

The 1.0 boundary claim covers only MCP gateway calls, under a published threat
model. The enforcement API, hooks and framework clients are cooperative.

| Area | Target for 1.0 | Delivery path |
| --- | --- | --- |
| Observe | Join tool and API evidence with runtime, proxy and process observations; show coverage, sampling and silence. | Existing sensors, sensor contract |
| Supervise | Check procedures, permissions, resources, exceptions and child runs; report deviations and uncertain outcomes. | Existing supervision, detector findings, reviews and incident packages, B28 |
| React | Inform, alert, request review, approve one exact action, pause calls or stop later actions within authenticated run, agent or principal scopes. | Existing controls, notices and signed webhooks, B12, B28, B38 |
| Integrate | MCP and custom tools share policy, approvals and evidence; publish each integration's enforcement and bypasses. | Existing hook bridge, port contracts and TypeScript client, B11, B12 |

- `0.25` beta covers B23, Slack and email (B12), a second coding runtime
  ([Codex CLI hooks](docs/reference/codex-cli-hooks.md)) and publishing the TypeScript client on npm.
- `0.26` covers LangGraph (B11), B38 and B28.
- `0.27` covers all of B36.
- `0.28` is `1.0.0-rc.1` with B33, B43 and the project's part of B34. `1.0.0`
  follows.

## 1. First value in one project

The demo targets an allow, a reasoned block and an exact-action approval
within ten minutes of download. `setup` (B23, existing, `experimental`) previews,
applies and undoes one MCP entry in one client's project file; three new-user
trials remain.

## 2. Integrations without a fork

Continuous supervision (B28) builds on the [port
contracts](docs/contracts.md#process-ports) and TypeScript client. Remaining
authority decisions move behind ports (B36).

## 3. A small team

Authenticated operators have scoped approve, pause and stop rights. The
roster's `read` grant is reserved: a command cannot stop an account from
opening a file its mode allows
([ADR-0109](docs/adr/0109-an-operators-command-acts-on-one-project-and-a-shared-directory-keeps-stated-limits.md)).
Finding reviews change no verdict, lift no stop and grant no approval;
incident packages state their gaps. After 1.0, approvals may need several
operators (B41) and a run is drawn as a graph beside a rule editor (B39).

## 4. A fleet and wider protocols, when adopters need them

After 1.0, multiple planes feed a self-hosted inventory with signed
distribution and tenant isolation (B16), HTTP and agent-to-agent adapters
preserve authority across handoffs, and outcome and cost analysis grants
nothing (B42). The [Guardana bridge](docs/adr/0024-control-and-guardana-are-independent.md)
stays off unless configured.

## Release bar for 1.0

Supported coverage and reactions require conformance suites, adversarial
tests, explicit bounds and visible failures. 1.0 also requires migration
policies, a second digest implementation, two integrations qualified against
independently maintained upstreams, evidence integrity, isolation, offline
use, recovery, sustained tail latency and an exercised disclosure process.
Content capture stays off by default; hidden reasoning is never stored.
Feature counts do not meet this bar.

The 1.0 release notes record an outside threat-model review, trials with new
users and new approvers' understanding as `not met`; a model reading a page is
a simulation with zero human participants. The rest is met by the project's own evidence
([ADR-0085](docs/adr/0085-the-1-0-bar-is-met-by-own-evidence-and-what-needs-outside-people-stays-not-met.md)).
The remaining tasks are B06, B11, B23, B33, B34, B38, B43, B46 to B51 and
B53. The [backlog](docs/backlog.md#release-bar-for-10) gives each its disposition.
