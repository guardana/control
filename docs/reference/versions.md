---
title: Format versions
summary: Every versioned file and message a user writes or reads, the version this tree writes, the versions it reads, and how stable each is.
type: reference
covers: [internal/evidence/*.go, internal/core/codes.go, adapters/mcp/translate.go, adapters/enforce/**, internal/gateway/decisions.go, internal/gateway/journal.go, internal/*/export.go, internal/coverage/*.go, internal/policy/**, internal/scenario/scenario.go, internal/supervise/*.go, cmd/guardana-control/*case*.go, internal/findinglog/**, internal/observe/version.go, internal/ingest/*/descriptor.go, internal/runs/s*.go, internal/reaction/**, internal/pause/*.go, internal/approvals/record.go, internal/holdjournal/**, internal/policystate/format.go, internal/hookbridge/**, internal/enforceclient/client.go, internal/spool/frame.go, internal/gatewayconfig/**, internal/*key/**, internal/notify/state.go, internal/checkpointfile/**, internal/healthanswer/**, adapters/otel/**, internal/*/manifest.go, internal/mcpsetup/**]
generated: go test ./internal/docscheck -run TestVersionsPageIsTheCode
---

# Format versions

The `0.x` product makes no compatibility promise between minor releases
([CHANGELOG.md](../../CHANGELOG.md), [ADR-0008](../adr/0008-branching-and-release-policy.md)).
Each format has its own version. Readers reject unsupported versions
without fallback
(invariant 3 in [AGENTS.md](../../AGENTS.md)).

## The formats

Owner is the [status.md](../status.md) component that defines the
format. Written is what this tree writes, `—` where only an operator or a
detector writes it. Read is what this tree accepts: `1.x` is any minor of major 1,
`—` that nothing here reads it. Both read unversioned where a
format carries no version. A `stable` format keeps its
[class rule](reading-older-files.md);
an `experimental` one may change in any release.

| Format | Owner | Written | Read | Stability | Defined in |
| --- | --- | --- | --- | --- | --- |
| Wire messages (`guardana.control.v1`, `schema_version`) | `wire-contracts` | `1.0` | `1.x` | `stable` | [contracts.md](../contracts.md#schema-versioning) |
| Evidence export (`guardana.control.evidence-export`) | `evidence-export` | `1.1` | `1.x` | `stable` | [contracts.md](../contracts.md#the-evidence-export) |
| Checkpoint export (`guardana.control.checkpoint-export`) | `trail-checkpoints` | `0.1` | `0.x` | `stable` | [trail verification](../spec/trail-verification.md#the-checkpoint-export) |
| Checkpoint anchor (`guardana.control.checkpoint-anchor`) | `trail-checkpoints` | `1.0` | `1.0` | `stable` | [trail verification](../spec/trail-verification.md#the-checkpoint-anchor) |
| Segment manifest (`guardana.control.segments`) | `trail-collector` | `0.1`, `0.2` | `0.1`, `0.2` | `experimental` | [ADR-0092](../adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md) |
| Policy document (`apiVersion`) | `policy-matcher` | — | `agent-policy/v1alpha1` | `stable` | [policy-format.md](policy-format.md#the-document) |
| Freshness statement (`kind`) | `policy-matcher` | `agent-policy-freshness/v1alpha1` | `agent-policy-freshness/v1alpha1` | `stable` | [ADR-0038](../adr/0038-a-signed-freshness-statement-and-a-serial-floor.md) |
| Trust roster (`kind`) | `trust-roster` | `trust-roster/v1alpha1` | `trust-roster/v1alpha1` | `stable` | [ADR-0071](../adr/0071-operators-are-named-by-a-signed-roster.md) |
| Approval answer (`kind`) | `approval-authority` | `approval-answer/v1alpha1` | `approval-answer/v1alpha1` | `experimental` | [ADR-0073](../adr/0073-an-approval-counts-only-as-the-plane-judges-it.md) |
| Floor directories (`schema_version`) | `policy-floor` | `1.0` | `1.x` | `stable` | [cli.md](cli.md#guardana-control) |
| State backup manifest (`schema_version`) | `backup-restore` | `0.1`, `0.2` | `0.x` | `experimental` | [back up and restore a plane](../guides/back-up-and-restore-a-plane.md#what-a-backup-holds) |
| Scenario (`kind`) | `scenario-runs` | — | `agent-scenario/v1alpha1` | `experimental` | [scenario-format.md](scenario-format.md#the-document) |
| Attempt manifest (`kind`) | `controlled-attempts` | — | `attempt-manifest/v1alpha1` | `experimental` | [attempt-format.md](attempt-format.md#the-manifest) |
| Attempt report (`kind`) | `controlled-attempts` | `attempt-report/v1alpha1` | — | `experimental` | [attempt-format.md](attempt-format.md#the-report) |
| Pause file (`schema_version`) | `mcp-gateway` | `4`, `5` | `1`, `2`, `3`, `4`, `5` | `experimental` | [pausing calls](../concepts/enforcement-modes.md#pausing-calls) |
| Approvals directory (`schema_version`) | `approval-authority` | `2.1` | `2.x` | `experimental` | [approvals](../concepts/approvals-and-the-held-call.md#what-is-held-and-by-whom) |
| Hold journal (`schema_version`) | `approval-authority` | `1.0`, `1.1` | `1.x` | `experimental` | [approvals](../concepts/approvals-and-the-held-call.md#a-hold-the-plane-loses) |
| Spent ledger (`schema_version`) | `approval-authority` | `1.0`, `1.1` | `1.x` | `experimental` | [approvals](../concepts/approvals-and-the-held-call.md#an-approval-is-spent-once) |
| Hook profile (`kind`) | `hook-bridge` | — | `hook-profile/v1alpha1`, `hook-profile/v1alpha2` | `experimental` | [runtime-profiles](../extending/runtime-profiles.md#the-profile) |
| Hook bridge handles (`version`) | `hook-bridge` | `1.0` | `1.x` | `experimental` | [runtime-profiles](../extending/runtime-profiles.md#what-the-bridge-does) |
| Runs directory marker and root state (`schema_version`) | `operator-runs` | `1.0` | `1.x` | `experimental` | [contracts.md](../contracts.md#the-runs-directory) |
| Run record (`schema_version`) | `operator-runs` | `2.0` | `2.x` | `experimental` | [contracts.md](../contracts.md#the-runs-directory) |
| Signed run record (`schema_version`) | `operator-runs` | `3.0` | `3.x` | `experimental` | [runs.md](runs.md#a-signed-runs-directory) |
| Observation records and log (`guardana.control.observe.v1`) | `observations` | `1.0` | `0.1`, `0.2`, `0.3`, `0.4`, `0.5`, `1.0` | `experimental` | [observations.md](observations.md#the-log) |
| Source descriptor (`schema_version`) | `observations` | — | `0.1`, `0.2`, `0.3` | `experimental` | [observations.md](observations.md#the-source-descriptor) |
| OpenTelemetry GenAI spans, imported | `observations` | — | conventions `1.41.0`, OTLP `1.11.1` | `experimental` | [observations.md](observations.md#what-an-import-keeps) |
| Egress access log, imported | `observations` | — | `json-lines` under the descriptor's mapping, no version of its own | `experimental` | [egress-access-log.md](egress-access-log.md#the-descriptor) |
| Observation export (`guardana.control.observation-export`) | `observations` | `0.2` | — | `experimental` | [observations.md](observations.md#commands) |
| Coverage inventory (`schema_version`) | `coverage-map` | — | `0.1` | `experimental` | [coverage.md](coverage.md#the-inventory) |
| Procedure (`schema_version`) | `run-supervision` | — | `0.1`, `0.2` | `experimental` | [supervision.md](supervision.md#the-procedure) |
| Procedure test cases (`schema_version`) | `run-supervision` | — | `0.1` | `experimental` | [test a procedure](../guides/test-a-procedure.md#2-write-a-case) |
| Finding records and log (`guardana.control.finding.v1`) | `run-supervision` | `1.0` | `0.1`, `0.2`, `0.3`, `0.4`, `1.0` | `experimental` | [findings.md](findings.md#the-finding-record-and-its-log) |
| Rule pack (`kind`) | `run-supervision` | `rule-pack/v1alpha1` | — | `experimental` | [findings.md](findings.md#the-finding-record-and-its-log) |
| Detector descriptor (`kind`) | `outside-detectors` | — | `detector-descriptor/v1alpha1` | `experimental` | [detectors.md](detectors.md#the-descriptor) |
| Detector batch (`kind`) | `outside-detectors` | — | `detector-batch/v1alpha1` | `experimental` | [detectors.md](detectors.md#a-batch) |
| Finding review (`kind`) | `finding-review` | `finding-review/v1alpha1` | `finding-review/v1alpha1` | `experimental` | [reviews.md](reviews.md#the-review-record) |
| Coverage lines (`kind`) | `coverage-map` | `coverage-lines/v1alpha1` | `coverage-lines/v1alpha1` | `experimental` | [incident.md](incident.md#coverage-lines) |
| Incident package (`kind`) | `finding-review` | `incident-package/v1alpha1` | `incident-package/v1alpha1` | `experimental` | [incident.md](incident.md#the-package-format) |
| Incident preset (`kind`) | `finding-review` | — | `incident-preset/v1alpha1` | `experimental` | [incident.md](incident.md#presets) |
| Findings export (`guardana.control.findings-export`) | `run-supervision` | `0.3` | — | `experimental` | [findings.md](findings.md#findings-export) |
| Notifier (`notifier/v1alpha1`) | `run-supervision` | `notifier/v1alpha1` | `notifier/v1alpha1` | `experimental` | [notices.md](notices.md) |
| Enforcement API (`guardana.control.enforce.v1`) | `enforce-receiver` | `v1` | `v1` | `experimental` | [contracts.md](../contracts.md#the-enforcement-api) |
| Reaction route (`kind`) | `run-stop` | — | `reaction-route/v1alpha2`, `reaction-route/v1alpha3`, `reaction-route/v1alpha4` | `experimental` | [contracts.md](../contracts.md#the-route) |
| Stop list (`version`) | `run-stop` | `3.0`, `4.0` | `2.0`, `3.0`, `4.0` | `experimental` | [contracts.md](../contracts.md#the-stop-list) |
| Lift (`kind`) | `run-stop` | `reaction-lift/v1alpha3`, `reaction-lift/v1alpha4` | `reaction-lift/v1alpha2`, `reaction-lift/v1alpha3`, `reaction-lift/v1alpha4` | `experimental` | [contracts.md](../contracts.md#the-lift) |
| Health answer (`schema`) | `mcp-gateway` | `3` | `3` | `experimental` | [run the gateway](../guides/run-the-gateway.md#6-read-the-health) |
| Policy comparison report (`kind`) | `candidate-policy` | `policy-comparison/v1alpha1` | — | `experimental` | [policy-compare.md](policy-compare.md#the-report) |
| Policy case labels (`kind`) | `candidate-policy` | — | `policy-case-labels/v1alpha1` | `experimental` | [policy-compare.md](policy-compare.md#the-labels-file) |
| Listener token file | `listener-authenticator` | — | `listener-tokens/v1alpha1` | `experimental` | [contracts.md](../contracts.md#the-listener-token-file) |
| Configuration file | `mcp-gateway` | unversioned | unversioned | `experimental` | [configuration.md](configuration.md) |
| Policy test case | `policy-cli` | unversioned | unversioned | `stable` | [write and test a policy](../guides/write-and-test-a-policy.md) |
| Private key file | `policy-keys` | unversioned | unversioned | `stable` | [ADR-0018](../adr/0018-keys-and-bundles-on-disk.md) |
| Signed envelope (DSSE JSON around the freshness statement, roster, approval answer, route, stop list header, lift and detector kinds) | `policy-keys` | unversioned | unversioned | `stable` | [contracts.md](../contracts.md#signed-files-and-their-project-checks) |
| Signed pause envelope | `mcp-gateway` | unversioned | unversioned | `experimental` | [pausing calls](../concepts/enforcement-modes.md#pausing-calls) |
| Signed run record envelope | `operator-runs` | unversioned | unversioned | `experimental` | [runs.md](runs.md#a-signed-runs-directory) |
| Checkpoint envelope | `trail-checkpoints` | unversioned | unversioned | `stable` | [trail verification](../spec/trail-verification.md#the-checkpoint-export) |
| Public key line | `policy-keys` | unversioned | unversioned | `stable` | [ADR-0018](../adr/0018-keys-and-bundles-on-disk.md) |
| Checkpoint key file | `trail-checkpoints` | unversioned | unversioned | `stable` | [sign a plane's trail](../guides/sign-a-planes-trail.md) |
| Evidence spool frames | `evidence-spool` | unversioned | unversioned | `experimental` | [ADR-0014](../adr/0014-evidence-spool-and-sinks.md) |
| OTLP logs request | `otel-export` | unversioned | unversioned | `experimental` | [the evidence spool](../concepts/evidence-and-the-spool.md#the-spool) |
| `notify` state directory | `run-supervision` | `1` | `1` | `experimental` | [findings.md](findings.md#notify) |
| MCP setup inventory (`kind`) | `mcp-config-preview` | `mcp-setup-inventory/v1alpha1` | `mcp-setup-inventory/v1alpha1` | `experimental` | [mcp-setup.md](mcp-setup.md#formats-and-bounds) |
| MCP setup plan (`kind`) | `mcp-config-preview` | `mcp-setup-plan/v1alpha1` | `mcp-setup-plan/v1alpha1` | `experimental` | [mcp-setup.md](mcp-setup.md#formats-and-bounds) |
| MCP setup backup (`kind`) | `mcp-config-preview` | `mcp-setup-backup/v1alpha1` | `mcp-setup-backup/v1alpha1` | `experimental` | [mcp-setup.md](mcp-setup.md#formats-and-bounds) |
| MCP setup report (`kind`) | `mcp-config-preview` | `mcp-setup-report/v1alpha1` | `mcp-setup-report/v1alpha1` | `experimental` | [mcp-setup.md](mcp-setup.md#formats-and-bounds) |
| Agent client MCP configuration, imported | `mcp-config-preview` | unversioned | unversioned | `experimental` | [mcp-setup.md](mcp-setup.md#formats-and-bounds) |

The configuration file and a `policy test` case are refused whole for an
unknown key, including one a later release added. Each signed envelope names
its payload type. Spool frames have no cross-release readability guarantee.
A policy bundle file is the wire message `PolicyBundle`.

A format is `stable` only when [status.md](../status.md) labels its owner
`implemented`, and `mcp-gateway`, `evidence-spool`, `otel-export`,
`trail-collector` and `backup-restore` are `experimental`. The health answer,
pause file, signed pause envelope, configuration file, segment manifest and
state backup manifest lack only that `implemented` label. Evidence spool frames
also need an amendment to [ADR-0014](../adr/0014-evidence-spool-and-sinks.md)
promising cross-release readability and the removal of the sentence above that
denies that guarantee. The OTLP logs request also lacks a note of its own and
qualification against a collector; no result is tracked.

`trail-collector`'s reader takes only the members its own exporter writes and
refuses a request holding any other, reporting only the member's length, so
upgrade the collector before the exporter.

Which version a plane reads depends on its authority. 0.17 refuses each
format 0.18 writes under `signed`
([upgrade a plane](../guides/upgrade-a-plane-from-0-17.md)).

- Pause file: `4`, naming `plane_id`, under `signed`; `5`, naming tenant and
  project, elsewhere. A plane does not start on `1`, `2` or `3`; `pause init`
  and `state restore` carry `1` and `2` to `5`, and `pause sign` alone signs
  `3` again as `4`. 0.17 does not start on `4` (`3` alone under `signed`);
  0.19 does not start on `5` (`1` and `2` alone elsewhere).
- State backup manifest: `0.2` is written under `signed`, naming `plane_id`, and `0.1` elsewhere;
  any `0.x` is read, and a signed restore of a `0.1` manifest, which names no
  plane, says `plane not checked`. 0.17 restores `0.2` only where it names no
  plane, outside `signed`.
- Route: `reaction-route/v1alpha3`, naming `plane_id`, under `signed`;
  `v1alpha4` elsewhere. A `v1alpha2` route names no `plane_id`: every reader
  but `stops init --carry`, which judges the old list by it, refuses it, and
  the plane, `react`, `stops lift` and `stops list` suggest `route sign`.
- Stop list: `3.0` under `signed`, whose header `reaction-list-header/3.0`
  names `plane_id`; `4.0` elsewhere. A `2.0` list is refused, naming `stops
  init --carry`, which alone reads it and carries it into `3.0`.
- Lift: `reaction-lift/v1alpha3`, naming `plane_id`, scope and subject, under
  `signed`; `reaction-lift/v1alpha4` elsewhere. Only `stops init --carry` reads
  a `v1alpha2` lift.
- Health answer: schema `3` under every authority. Under `stops`,
  `health.socket` names `unheld_entries` and `unread_entries`, 0.17's
  `unheld_runs` and `unread_runs`.

A `1.0` list is not carried into `3.0`: start a new list, and `react` stops
again the findings that still may stop a run.

## What 0.23 changed

Observation and finding records, the enforcement API and the checkpoint
payload moved to `1.0` or `v1`: see
[upgrade a plane from 0.22](../guides/upgrade-a-plane-from-0-22.md).

## Reading files an older release wrote

What a reader does with a file of another minor or major is on
[reading files an older release wrote](reading-older-files.md).

`internal/docscheck` holds the table to the code; `internal/formatcompat`
runs each fixture in `testdata/formats` through its format's reader.
