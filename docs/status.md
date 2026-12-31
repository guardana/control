---
title: Implementation status
summary: What exists in this repository today, component by component, the one inventory every other page points to.
type: project
covers: [adapters/**, api/proto/**, cmd/**, internal/**, pkg/**]
---

# Implementation status

What exists in this repository today, component by component. Every other
document points here rather than keeping its own list, so this is the only
inventory in the project and the one that has to be right.

Components are grouped by what they do, one table per group, and each row
gives a stable id, a status and one sentence. The sentence's details link
leads to the paths, tests, records and limits behind it.

The product goal is observation across connected agent paths, supervision
against procedures and reactions within scoped authority. That complete 1.0
target is `planned`; [control and supervision](concepts/control-and-supervision.md)
explains it and [the roadmap](../ROADMAP.md) orders its delivery. The inventory
below describes what the alpha can actually do.

In short:

- What you can do today: put the gateway between an MCP client and its servers
  and decide each tool call from a signed policy, allowing it, blocking it or
  holding it for one approval of that exact call. A recorded policy decision
  carries the policy bundle digest. See [which refusals can go
  unrecorded](#what-it-supervises-today). An external AuthZEN decision point can
  veto configured calls without granting authority. A tool outside MCP can ask
  a plane serving the enforcement API before it acts and enforce the answer
  itself. You can import runtime traces, process starts from the agent's host,
  and an egress proxy's access log as observations, with each egress connection
  counted under its run when the proxy authenticates the caller. You can inspect
  coverage and check one opened run against its procedure, draw it as a page,
  hand its findings to a program, and stop that run, its agent, or its principal
  where a signed route allows it. You can import signed batches from outside
  detectors into a detector-findings log, announce held calls and findings
  through notices or a signed webhook, review findings, and export an incident
  package. A plane can sign checkpoints over its evidence trail, and `trail
  verify` checks them. You can compare a candidate policy with the current one
  over test cases and a plane's recorded requests, every result simulated, and
  run scripted attempts against the demo's victims, counted at the victims.
- The limits: the gateway sees only the calls routed through it, the caller's
  principal comes from configuration or an MCP HTTP listener's token file
  rather than a login, and the evidence trail is tamper-evident only for events
  a signed checkpoint seals, with no claim against whoever controls the plane
  host and its key. It is not a security boundary.
- What to download: the
  [latest release](https://github.com/guardana/control/releases)'s demo
  archive runs the demo with no Go and no model key, its platform archive holds
  `guardana-gateway`, `guardana-control` and `guardana-notifier`, and the image
  `ghcr.io/guardana/control-gateway` holds the gateway. [The
  tutorial](get-started/try-the-demo.md) starts there.

What the labels mean:

- `implemented`: it exists, a command in this repository exercises it, and
  its details carry a `Promotion checklist:` whose seven items name evidence
  the gate resolves
  ([ADR-0104](adr/0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md)).
  At 1.0, `stable` means `implemented` under that checklist.
- `experimental`: it exists and can still change without a major version.
- `planned`: it is not built. Its details name the path it will take, the
  record that defines it, or say that no path has been chosen yet. A path that
  already holds a package doc and a test holds nothing that decides.

Nothing here is a security boundary. Do not deploy it as one.

## Components

### Decisions

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| wire-contracts | Wire contracts, frozen at `1.0` | `implemented` | The versioned wire messages for actions, decisions, approvals, bundles, results, findings and evidence events, frozen at `1.0` and checked for breaking changes against the latest release. [details](#wire-contracts) |
| strict-decoding | Bounded validation and strict decoding | `implemented` | Reads an action envelope within fixed bounds and refuses unknown fields and undeclared enum numbers, inside map entries too. [details](#strict-decoding) |
| effect-labels | Effect materiality and sensitivity floors | `implemented` | States how material an action's effect is, the sensitivity floor its data carries and the toxic-flow predicate, which the kernel and the matcher read. [details](#effect-labels) |
| reason-codes | Reason-code registry | `implemented` | The registry of the reason codes a decision can carry, and the reference page generated from it. [details](#reason-codes) |
| decision-kernel | Decision kernel | `implemented` | Decides each action in a fixed order, with a fail-closed table and a delegation check; it runs `ENFORCE` only, and the modes belong to the enforcement point. [details](#decision-kernel) |
| action-digest | Canonical action digest | `implemented` | An approval binds to one digest of an action's canonical form, and the TypeScript implementation matches the test vectors. [details](#action-digest) |
| policy-cli | Policy command line | `implemented` | Writes keys and lints, tests, explains, signs and renews policies with `policy lint`, `test`, `explain`, `keygen`, `sign`, `renew` and `state`. [details](#policy-cli) |
| starter-packs | Starter policy packs | `implemented` | Two starter policies, read-only and approval-for-writes, each with allow, deny and unknown cases that the tests run. [details](#starter-packs) |
| policy-keys | Policy keys and signed bundle files | `implemented` | The private key, public key and bundle files that `policy keygen` and `policy sign` write and the gateway reads, on Unix-like systems only. [details](#policy-keys) |
| policy-matcher | Policy documents, signed bundles and the matcher | `implemented` | Parses a policy document strictly, signs and verifies its bundle, and evaluates each rule as true, false or unknown, where an unknown allow grants nothing. [details](#policy-matcher) |
| policy-floor | Policy serial floor on disk | `implemented` | Keeps, per bundle, the highest serial accepted, in an owner-only directory, so that an older bundle is refused. [details](#policy-floor) |
| policy-refresh | Policy refresh on a plane | `implemented` | A running plane rereads its bundle and freshness statement, installs a newer bundle only with its statement, and stops confirming its policy when its clock cannot be trusted. [details](#policy-refresh) |
| external-pdp | External policy decision point (PDP) | `implemented` | An external decision point asked over AuthZEN can veto a call the policy allows, and never grants authority of its own. [details](#external-pdp) |
| approval-binding | Approval binding | `implemented` | An approval binds to one exact action digest and one bundle digest, and the gateway spends it once, on the retry of that call. [details](#approval-binding) |
| approval-authority | Approval authority and the lost hold | `experimental` | Who may answer a held call, through a records directory or operator signatures, by command or a local page; a hold journal closes a hold a restart lost. [details](#approval-authority) |
| candidate-policy | Candidate-policy comparison and simulation | `experimental` | `policy compare` decides cases and a plane's evidence under the current and a candidate policy through the kernel, and reports each change, simulated, with unknowns counted. [details](#candidate-policy) |

### Integrations

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| mcp-gateway | Model Context Protocol (MCP) gateway | `implemented` | Decides each tool call, resource read and prompt from a signed policy before it reaches an MCP server; `policy.fail_open_read` lets a read run while the policy is unavailable. [details](#mcp-gateway) |
| listener-authenticator | Listener authenticator | `experimental` | Names each call's principal on an MCP HTTP listener from a bearer token whose digest a token file holds, so a principal stop or pause names one caller. [details](#listener-authenticator) |
| credential-echo | Withholding an answer that quotes a credential | `implemented` | Withholds an upstream answer that quotes a credential the plane sends, raw, escaped or in base64; it catches an echo, not an upstream set on leaking. [details](#credential-echo) |
| enforce-client | Enforcement API reference client and conformance cases | `implemented` | A Go client that admits, completes and aborts a tool call over the enforcement API, and the cases and answer vectors a client must pass. [details](#enforce-client) |
| python-client | Python client of the enforcement API | `implemented` | A Python package, `guardana-control`, that admits a tool call, runs the tool with the authorized bytes only and closes the call, and verifies evidence trails; it cooperates rather than enforces. [details](#python-client) |
| typescript-client | TypeScript client of the enforcement API and the digest | `implemented` | Without dependencies: computes `digest_v1` and the approval binding; makes one enforcement call; reads notices and incident packages; checks webhook posts; builds sensor lines; signs detector batches; judges stop lists. [details](#typescript-client) |
| enforce-receiver | Enforcement API receiver | `experimental` | Lets a tool outside MCP ask the plane over a Unix socket before it acts; the client enforces the answer, so nothing proves it obeyed. [details](#enforce-receiver) |
| hook-bridge | Coding-agent hook integration | `experimental` | Admits a coding agent's tool calls through the enforcement API from the runtime's own hooks, with two built-in runtime profiles, one exercised on two releases and one on none. [details](#hook-bridge) |
| connect-filesystem | Connect an existing MCP setup | `experimental` | A guide and a profile that put the reference filesystem server's tools behind the gateway under the approval-for-writes pack, which an external client runs on every pull request. [details](#connect-filesystem) |
| mcp-config-preview | Preview, apply and undo an existing MCP configuration | `experimental` | `setup` lists MCP servers in client files, plans, applies and undoes a change to one entry, and reports an allowed call and a refused or held one from exported evidence. [details](#mcp-config-preview) |
| tool-definition-review | Tool-definition change review | `planned` | A report and review of changes to an upstream's tool definitions; classification is bound to fingerprints, but no review workflow is built. [details](#tool-definition-review) |
| a2a-adapter | Agent-to-agent (A2A) adapter | `planned` | An adapter for the agent-to-agent protocol; it is not built. [details](#a2a-adapter) |
| framework-clients | Framework SDKs and clients in more languages | `planned` | LangGraph is chosen for the [B11](backlog.md) framework integration, and no further language is chosen for enforcement API clients; neither is built. [details](#framework-clients) |
| chat-mail-notifiers | Chat and mail notifiers | `experimental` | `guardana-notifier` sends one notice to Slack, a Microsoft Teams workflow or a mail server, and was tested against local stand-ins only. [details](#chat-mail-notifiers) |
| more-channels | More channels | `planned` | Channels beyond MCP, the enforcement API, its hook bridge and the trace, egress access-log and host process sensors. [details](#more-channels) |

### Evidence

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| evidence-chain | Evidence event chain, in memory | `implemented` | Builds each call's evidence events into a chain, validates its order and reads and writes it as JSON Lines, reading no clock and touching no file. [details](#evidence-chain) |
| trail-checkpoints | Signed checkpoints and trail verification | `implemented` | The plane signs checkpoints over its evidence trail with its own key, and `guardana-gateway trail verify` and a Python verifier check exports against them. [details](#trail-checkpoints) |
| evidence-spool | Evidence spool | `implemented` | The plane's evidence log on disk, checked per record, synced by policy and recovered after a crash, from which records are exported. [details](#evidence-spool) |
| otel-export | OpenTelemetry export | `implemented` | Sends evidence as OpenTelemetry logs over HTTPS or a Unix socket, counting a batch delivered only on the collector's own answer and quarantining what it refuses. [details](#otel-export) |
| trail-collector | Collector and trail segments | `implemented` | A collector of the project's own that takes exported evidence behind a credential and keeps it as bounded segments of one tenant and project, read back as trails. [details](#trail-collector) |
| evidence-export | Evidence export and a bounded query | `implemented` | Writes a trail's events in a versioned JSON Lines format, resumable from a cursor and filtered by request, run, tenant, project and kind, exiting 1 on any gap. [details](#evidence-export) |
| observations | Observations from sensors | `experimental` | Imports OpenTelemetry GenAI traces, egress proxy access logs, host process starts and outside sensors' records into a bounded segment log, keeping no prompt, output or tool content. [details](#observations) |
| coverage-map | Coverage map per declared path | `experimental` | Reads plane configurations, evidence exports and observations from files and says, per declared path, whether its calls were enforced, decided but not enforced, observed, unknown or not covered. [details](#coverage-map) |
| host-process-events | Host process events | `experimental` | `observe import` reads process starts from the agent's host, and `coverage` counts a `process` path observed when a live process source observes the same executable. [details](#host-process-events) |

### Supervision and reaction

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| operator-runs | Runs an operator opens | `experimental` | An operator opens a run with its own token and durable flow state, and a plane with a runs directory admits a call only under a live run's token. [details](#operator-runs) |
| run-supervision | Supervision of a run against its procedure | `experimental` | Checks one opened run, or a root and its tree, against its procedure on request, keeps findings in a bounded log of segments, draws a page and alerts a notifier. [details](#run-supervision) |
| run-stop | Stopping a run through a signed route | `experimental` | A confirmed finding stops one opened run's later calls, or its agent or principal, where a signed route allows it; a call already running is not cut. [details](#run-stop) |
| outside-detectors | Outside detectors | `experimental` | The authority signs a detector descriptor, and the detector signs batches for import into a detector-findings log. [details](#outside-detectors) |
| finding-review | Finding review and an incident package | `experimental` | Writes signed or claimed review revisions and exports incident metadata with the state of each input. [details](#finding-review) |
| web-ui | Web UI | `planned` | A web interface; no path is chosen, and one run is drawn as a static page by `supervise --view`. [details](#web-ui) |
| graph-api | Graph API | `planned` | A graph API; no path is chosen and no milestone names it. [details](#graph-api) |

### Operations

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| trust-roster | Trust roster, authentication and authorization ports | `implemented` | Names the operators a plane trusts in a roster signed by a pinned root key, with grants of tenant, project and level, behind authentication and authorization ports. [details](#trust-roster) |
| scenario-runs | Scenarios held against a live plane | `experimental` | Runs a scenario against a running plane as its MCP client and compares each call's answer, decision and trail with what the scenario expects. [details](#scenario-runs) |
| dev-mode | Dev mode | `experimental` | One command, `guardana-gateway dev`, starts a local plane with the demo's signed policy, a collector and the approvals page, in a new state directory. [details](#dev-mode) |
| demo-servers | Demo servers and scenarios | `experimental` | Two vulnerable MCP servers, their plane and seven scenarios, shipped in an archive per platform that runs without Go or a checkout. [details](#demo-servers) |
| controlled-attempts | Controlled attempts counted at the victim | `experimental` | Runs scripted attempts against the demo's victims, each on a fresh dev plane, and counts effects and legitimate steps at the victims' journals, with both controls. [details](#controlled-attempts) |
| backup-restore | Backup and restore of authority state | `implemented` | Backs up a plane's floors, runs, pause file and stop list, and restores them only upward: every floor rises and every run closes. [details](#backup-restore) |
| control-plane-api | Control plane API | `planned` | A control plane API; it is not built. [details](#control-plane-api) |
| storage | Storage | `planned` | A storage layer; it is not built. [details](#storage) |

### Project

| ID | Component | Status | What it does |
| --- | --- | --- | --- |
| go-module | Go module and pinned toolchain | `implemented` | One Go module with a pinned toolchain, and a bootstrap that checks Go and every gate tool against their pinned versions. [details](#go-module) |
| quality-gate | Quality gate | `implemented` | One `make quality` runs the tests, lint, the dependency rule, the secret and dependency scans and the documentation checks; probes show the import and scan checks can fail. [details](#quality-gate) |
| brand-rename | Brand indirection and one-command rename | `implemented` | Code reaches the product's name through one package, a check refuses the name spelled elsewhere, and one script renames the product. [details](#brand-rename) |
| decision-records | Architecture decision records | `implemented` | Each decision that outlives its change is a numbered record of its context, the alternatives rejected and the check that enforces it. [details](#decision-records) |
| continuous-integration | Continuous integration | `implemented` | Every pull request and push to main runs the whole gate on Linux, beside security scans, an external MCP client, a two-account job and nightly race, fuzz and advisory runs. [details](#continuous-integration) |
| releases | Releases built, signed and attested from a tag | `experimental` | A version tag, once a maintainer approves, builds signed and attested archives for Linux and macOS, demo archives and a gateway image, and publishes the Python client. [details](#releases) |
| benchmarks | Benchmarks | `implemented` | Measures validation, the digest, a decision at 10, 100 and 1000 rules and one MCP call through the gateway against the same call made directly. [details](#benchmarks) |
| website | Website for `control.guardana.dev` | `experimental` | A static landing page with no script and every documentation page rendered beside it, generated from this repository and deployed from main. [details](#website) |

`make quality` names every check that runs today. Read the `Makefile` for the
exact set rather than a list in prose, which drifts.

## Details

### wire-contracts

`api/proto/guardana/control/v1/` (8 files), `observe/v1/` and `finding/v1/`
(2 files each), generated Go in `api/gen/go/`. `make proto-check` regenerates
and diffs; `buf breaking` compares the three against the latest release tag,
in CI on every push and pull request and in `make proto-breaking`.
`pkg/contract/` refuses a schema version of another major and holds the
documented limits.

Promotion checklist:

- adversarial: `pkg/contract` `TestValidateSchemaVersion`
- bounds: `pkg/contract` `TestValidateStringLimits`; `pkg/contract` `TestValidateCollectionLimits`
- fail-closed: `pkg/contract` `TestValidateRequiredAlways`; `pkg/contract` `TestValidateEffectUnspecified`
- formats: Wire messages
- docs: [contracts](contracts.md); [format versions](reference/versions.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### strict-decoding

`pkg/contract/`. Unknown fields and undeclared enum numbers refused on both wire
paths, inside map entries too, which `Decode` reads before the runtime parses
them ([ADR-0002](adr/0002-wire-contracts-and-versioning.md)).

Promotion checklist:

- adversarial: `pkg/contract` `TestDecodeRefusesAnUnknownFieldOnANestedMessage`; `pkg/contract` `TestDecodeRefusesWhatAMapEntryWouldDrop`
- bounds: `pkg/contract` `TestTheEnvelopeBoundIsInclusive`; `pkg/contract` `TestWalkRefusesATreeDeeperThanMaxNesting`
- fail-closed: `pkg/contract` `TestValidateUndeclaredEnumNumber`; `pkg/contract` `TestDecodeRefusesBytesThatAreNotWireFormatBeforeTheParse`
- formats: n/a: owns no versioned format
- docs: [contracts](contracts.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### effect-labels

`pkg/contract/effect.go`, `labels.go`, tested in
`pkg/contract/effect_test.go` and `pkg/contract/labels_test.go`; the kernel's
tenant rule and fail-closed table read materiality, the matcher reads the
floors.

Promotion checklist:

- adversarial: `pkg/contract` `TestParseEffectRefusesEverythingItDoesNotDeclare`; `pkg/contract` `TestToxicFlowRefusesAFloorItCannotEvaluate`
- bounds: n/a: the component states no bound
- fail-closed: `pkg/contract` `TestIsMaterialUndeclaredNumber`; `pkg/contract` `TestToxicFlowTreatsSilenceAsTheRestrictiveCase`
- formats: n/a: owns no versioned format
- docs: [how a call is decided](concepts/how-a-call-is-decided.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### reason-codes

`internal/policy/reasons/`,
[reference/reason-codes.md](reference/reason-codes.md), which the registry
generates. The kernel and the matcher emit codes as their own literals, each
held to the registry by a test; nothing on the decision path imports the
registry.

Promotion checklist:

- adversarial: `internal/policy/reasons` `TestLookupMissesUnregisteredIDs`
- bounds: n/a: the registry states no bound
- fail-closed: `internal/policy/reasons` `TestLookupMissesUnregisteredIDs`; `internal/policy/reasons` `TestDocumentedVerdictsAreDeclared`
- formats: n/a: owns no versioned format
- docs: [reason codes](reference/reason-codes.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### decision-kernel

`internal/core/`, `internal/core/delegation/`,
[ADR-0012](adr/0012-policy-kernel-semantics.md). `policy test` and 25 fixtures
under `testdata/policy/fixtures/` exercise every verdict and every cause but the
clock and a missing bundle, the external decision point's answers among them;
`TestFixturesWithoutABundle` holds the missing bundle and
`internal/core/clock_test.go` the clock step; a 10 000-case determinism
property and `FuzzDecide` run in `make test` and `make fuzz-smoke`. `ENFORCE`
only; the modes are the enforcement point's
([ADR-0013](adr/0013-mcp-interception-approvals-and-modes.md)), and
`internal/gateway/` calls `Decide` on every call it admits, and `Recheck` before
it consumes an approval and before and after it records `ACTION_STARTED`, so a
bundle replaced or stale by then blocks the call with `POLICY_STALE` outside
`OBSERVE`, except a read the fail-closed table opened under that same bundle
([ADR-0055](adr/0055-a-call-is-handed-out-only-while-its-policy-stands.md));
`internal/core/recheck_test.go` holds `Recheck` to a second decision at the
hand-out reading.

Promotion checklist:

- adversarial: `internal/core` `TestEveryRefusalAgainstEveryEffectClass`; `internal/core/delegation` `TestCheckNamesOneFaultInAFixedOrder`
- bounds: `internal/core` `TestFreshnessBoundary`; `internal/core` `TestAClockAtItsBoundsDecides`
- fail-closed: `internal/core` `TestFailClosedTableExhaustively`; `internal/core` `TestNilKernelFailsClosed`
- formats: n/a: owns no versioned format
- docs: [how a call is decided](concepts/how-a-call-is-decided.md)
- qualification: n/a: no qualification run applies here
- limits: [decision kernel](#decision-kernel)

### action-digest

`internal/canon/`, goldens in `testdata/digest/`,
[ADR-0005](adr/0005-canonical-action-digest.md) and
[ADR-0010](adr/0010-digest-domain-separation.md). The maintained `experimental`
TypeScript client in `clients/typescript/` also implements `digest_v1`, the
arguments hash and the approval binding. Parity is shown on the test vectors
and remains unproved for all inputs.

Promotion checklist:

- adversarial: `internal/canon` `TestFoldedKeysAreRefused`; `internal/canon` `TestRefusesUnknownFields`
- bounds: `internal/canon` `TestArgumentsBound`; `internal/canon` `TestCanonicalizeDepthBoundary`
- fail-closed: `internal/canon` `TestRefusesUndeclaredEnumNumber`; `internal/canon` `TestRefusesNilEnvelope`
- formats: n/a: owns no versioned format
- docs: [contracts](contracts.md)
- qualification: n/a: no qualification run applies here
- limits: [action digest](#action-digest)

### policy-cli

`cmd/guardana-control/`,
[guides/write-and-test-a-policy.md](guides/write-and-test-a-policy.md),
[reference/policy-explain.md](reference/policy-explain.md). `policy lint`,
`policy test`, `policy sign` and `guardana-gateway dev` refuse an obligation
parameter the catalogue does not declare for its type, a missing required one or
a malformed value; `policy explain` and loading a bundle do not check them
([ADR-0061](adr/0061-an-obligations-parameters-are-the-catalogues.md)).
`policy explain` decides a case through the kernel's own evaluation and names
the rules that matched and the inputs a rule lacked
([ADR-0036](adr/0036-policy-explain-reads-the-kernels-own-evaluation.md)).
`policy renew` writes a freshness statement and keeps a serial floor, and
`policy state init` and `reset` make and reset a floor
([row below](#policy-floor)).

The same binary holds the `approvals` commands and the `console` page in the
[approval authority row](#approval-authority) below, and the page's loopback
listener is its one server; `policy compare` is in the
[candidate-policy row](#candidate-policy), `experimental`.

Promotion checklist:

- adversarial: `cmd/guardana-control` `TestRenewRefusesABundleThatDoesNotVerify`; `cmd/guardana-control` `TestSignRefusesAnOutThroughALinkAndDotDot`
- bounds: `cmd/guardana-control` `TestLintHoldsTheDocumentToTheParsersBound`; `cmd/guardana-control` `TestPolicyExplainBoundsItsOutput`
- fail-closed: `cmd/guardana-control` `TestPolicyTestCountsACaseItCannotReadAsAMismatch`; `cmd/guardana-control` `TestPolicyExplainRefusesWhatItCannotRead`
- formats: Policy test case
- docs: [write and test a policy](guides/write-and-test-a-policy.md); [policy explain](reference/policy-explain.md)
- qualification: n/a: no qualification run applies here
- limits: [policy command line](#policy-cli)

### starter-packs

`examples/starter-packs/`,
[reference/starter-packs.md](reference/starter-packs.md). Each is a document and
its allow, deny and unknown cases; `cmd/guardana-control`'s tests run every case
and hold each case's document to the pack's.

A pack decides on a call's effect class, so it is as good as the operator's
classification of each tool. Neither guards what a read carries out in its
arguments. In `approval-for-writes`, `prod` matches as written, and after
untrusted content a message to an untrusted destination is blocked, never put to
an approver.

Each pack's `maxStaleSeconds` is 3600: a call is judged up to an hour after the
policy was last confirmed and is `POLICY_STALE` past it, whatever wider budget
the operator sets; a narrower one applies in its place. With `fail_open_read` a
read an allow rule matches still runs.

Promotion checklist:

- adversarial: `cmd/guardana-control` `TestStarterPacksNeverAllowAMaterialCallWhateverItClaims`
- bounds: `cmd/guardana-control` `TestStarterPacksHoldTheirOwnHourUnderAWiderBudget`; `cmd/guardana-control` `TestStarterPacksYieldToANarrowerBudget`
- fail-closed: `cmd/guardana-control` `TestStarterPacksBlockWhatTheyCannotJudge`; `cmd/guardana-control` `TestStarterPacksPass`
- formats: n/a: owns no versioned format
- docs: [starter packs](reference/starter-packs.md)
- qualification: n/a: the packs are documents and have no upstream outside this repository to qualify against
- limits: [starter policy packs](#starter-packs)

### policy-keys

`internal/policykey/` (the private key file and its reader, the public key line
and its one parser, the derived key id, the bundle file, and the freshness
statement's file), `internal/files/` (create without replacing,
replace, bounded read of a regular file), `internal/keytext/` (the withholding
and quoting all three binaries and the approvals page print through, which reads no
key), [ADR-0018](adr/0018-keys-and-bundles-on-disk.md). `policy keygen` and
`policy sign` write them and the gateway parses `policy.public_key` through the
same package.

Unix-like systems only; the approvals store, the hold journal and the spool
carry their own file code. `policy sign`, `route sign`, `operators roster
sign`, `policy renew`, `supervise --view` and the signed pause writers replace
an existing output only while it is the file they judged (inode, type, mode,
size and times), under a lock of that file, by exchanging two names in one
step (`internal/files/judged.go`); outside Linux and macOS, or on a file system
that cannot exchange, they refuse to replace it. The lock binds this
program's writers alone, and any account that can read the file can hold it
until the write gives up.

Promotion checklist:

- adversarial: `internal/policykey` `TestParsePrivateRefusals`; `internal/files` `TestReplaceJudgedRefusesAFileGoneOrComeSinceTheJudgement`
- bounds: `internal/policykey` `TestReadPrivateBound`; `internal/policykey` `TestStatementFileBound`
- fail-closed: `internal/policykey` `TestReadPrivateRefusesWhatIsNotAKeyFile`; `internal/policykey` `TestReadPrivateModeTable`
- formats: Signed envelope; Private key file; Public key line
- docs: [signed operations](concepts/signed-operations.md)
- qualification: n/a: no qualification run applies here
- limits: [policy keys](#policy-keys)

### policy-matcher

`internal/policy/rules/` parses `agent-policy/v1alpha1` strictly,
`internal/policy/bundle/` signs and verifies bundle bytes (Ed25519 over the DSSE
PAE); `internal/policy/match/` evaluates three-valued; `internal/policy/` loads
a bundle into a snapshot and installs it in order;
[ADR-0003](adr/0003-policy-model-and-external-pdp.md),
[ADR-0012](adr/0012-policy-kernel-semantics.md). A holder pinned to the bundle
id it serves refuses every other. On a plane a snapshot is confirmed only by a
freshness statement bound to its bundle and signed under a key apart from the
bundle's, and its serial floor is ordered by serial and then `issuedAt`
(`internal/policy/statement.go`, `floor.go`,
[ADR-0038](adr/0038-a-signed-freshness-statement-and-a-serial-floor.md)); an
unconfirmed snapshot decides `POLICY_STALE`.

Promotion checklist:

- adversarial: `internal/policy/rules` `TestParseRefusesGeneratedMutations`; `internal/policy/bundle` `TestVerifyBytesRefusesAnyOneBitChange`
- bounds: `internal/policy/rules` `TestDocumentSizeBound`; `internal/policy/rules` `TestRuleCountBound`
- fail-closed: `internal/policy/match` `TestAddingAnUnknownAllowMovesNoVerdict`; `internal/policy` `TestTheKernelDecidesAnUnconfirmedSnapshotStale`
- formats: Policy document; Freshness statement
- docs: [policy format](reference/policy-format.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### policy-floor

`internal/policystate/`. One strict-JSON file per bundle id in an owner-only
directory whose marker names a plane's or a signer's kind; raised under the
directory's lock against the file's value; `Init` and `Reset` are the
operator's, and the gateway binary holds neither
([ADR-0038](adr/0038-a-signed-freshness-statement-and-a-serial-floor.md)). The
commands use it (`policy renew`, `policy state init` and `reset`), and so does
every plane, through `policy.state_dir`. A floor protects only while its
directory outlives the plane, and an account that can write the directory can
lower it. `Init` leaves a new floor directory `0700` under any umask that
keeps the owner's read bit, and under one that takes it fails and leaves
none.

A floor file is at most 8192 bytes, a marker at most 73728, a directory lists at
most 32 bundle ids, 32 roster ids or 32 route ids, and a reset's reason is at most 256 bytes.
A missing, damaged, linked or foreign file is an error and never a first start.

Unix-like systems only. `doctor` reads the floor and does not test that the
plane may raise it, so a directory the plane cannot write passes there and fails
at the first raise. A reset keeps only the floor it replaced: a second one
erases what the first recorded. Closing a store waits for a call in progress,
which a disk that stopped answering can hold.

Promotion checklist:

- adversarial: `internal/policystate` `TestRaiseRefusesWhatTheStoredFloorRefusesAndLeavesTheFile`; `internal/policystate` `TestTheFloorFileIsReadStrictly`; `internal/policystate` `TestALinkIsRefusedWhereAFileOrTheDirectoryShouldStand`
- bounds: `internal/policystate` `TestTheFloorFileIsReadUpToItsBound`; `internal/policystate` `TestTheMarkerIsReadUpToItsBound`; `internal/policystate` `TestADirectoryListsAtMost32BundleIDs`; `internal/policystate` `TestInitAuthorityStopsAtMaxRosterIDs`; `internal/policystate` `TestAnAuthorityMarkerListingPastTheBoundIsRefused`; `internal/policystate` `TestInitRouteRefusesAnIDPastTheBound`; `internal/policystate` `TestARouteMarkerListingPastTheBoundIsRefused`; `internal/policystate` `TestResetRefusesAReasonItCannotRecord`; `internal/policystate` `TestTheFloorBoundsAreTheNumbersStated`; `internal/policystate` `TestADirectoryListsAtMost32RosterOrRouteIDs`; `internal/policystate` `TestAResetsReasonIsAtMost256Bytes`
- fail-closed: `internal/policystate` `TestAMissingFloorFileIsAnErrorAndNeverAFirstStart`; `internal/policystate` `TestAClosedOrUnopenedStoreFailsClosed`; `internal/policystate` `TestACrashInsideAReplaceLeavesTheOldFloorOrTheNew`
- formats: Floor directories
- docs: [signed operations](concepts/signed-operations.md); [run the gateway](guides/run-the-gateway.md)
- qualification: n/a: the floor is a local directory and has no upstream outside this repository to qualify against
- limits: [policy serial floor](#policy-floor)

### policy-refresh

`internal/policywatch/`, wired by `cmd/guardana-gateway/planepolicy.go`,
[ADR-0038](adr/0038-a-signed-freshness-statement-and-a-serial-floor.md). At
start judges the floor, the bundle and the statement: a bundle below or beside
the floor, or above it without its statement, refuses the start, and a missing
or expired statement starts the plane unconfirmed. Then reads both files every
`policy.poll_interval`, installs a newer bundle only with its statement, refuses
and counts every bad replacement without moving the confirmation, and withdraws
the confirmation while the wall clock, measured against the monotonic clock, has
fallen back more than a second plus 100 parts per million of the time since its
highest reading, or reads too far from the first reading to judge, and until a
statement issued after that arrives.

A clock reading outside 1970 to 9999, which `internal/policy/` holds, or behind
the verified time, the latest `issuedAt` the plane verified, decides nothing:
the kernel, `internal/core/`, answers every call it admits `POLICY_STALE`, reads
included. `/healthz`, `/metrics` and `doctor` report it.

The bundle file is read up to 2 MiB. `internal/gatewayconfig/` holds
`policy.poll_interval` to at least a second and under `policy.max_stale`.

Freshness trusts the plane's clock at start: one set back to a time within a
statement's budget confirms that statement again. A clock set back while the
plane runs is judged on a timer of its own, every second or every poll interval
if that is shorter, and extends a confirmation by at most the poll interval, a
second and the drift. While the floor holds no serial, the
bundle on disk is the policy, unconfirmed until its statement: with
`policy.fail_open_read` it decides reads. The operator schedules `policy renew`;
nothing in the repository schedules it outside `dev`.

Promotion checklist:

- adversarial: `internal/policywatch` `TestEveryRefusedReplacementMovesNothing`; `internal/policywatch` `TestAStartBelowOrBesideTheFloorIsRefused`
- bounds: `internal/policywatch` `TestTheBundleFileIsReadUpToItsBound`; `internal/policywatch` `TestTheClockBoundIsOneSecondExactly`; `internal/policywatch` `TestDriftIsJudgedAtExactly100PartsPerMillion`; `internal/policywatch` `TestFreshnessIsNotConfirmedAtAClockTheKernelRefuses`; `internal/policy` `TestUsableTime`; `internal/core` `TestAClockAtItsBoundsDecides`; `internal/gatewayconfig` `TestThePollIntervalIsBounded`
- fail-closed: `internal/policywatch` `TestAStartIsRefusedForWhatItCannotRead`; `internal/policywatch` `TestAStartAboveTheFloorNeedsItsStatement`; `internal/policywatch` `TestAnExpiredStatementAtStartIsNoStatement`; `internal/core` `TestAClockOutsideTheUsableRangeIsACauseInTheRequest`; `internal/core` `TestAClockBehindAVerifiedTimeIsACauseInTheRequest`
- formats: n/a: owns no versioned format
- docs: [signed operations](concepts/signed-operations.md); [run the gateway](guides/run-the-gateway.md)
- qualification: n/a: it reads two local files and has no upstream outside this repository to qualify against
- limits: [policy refresh](#policy-refresh)

### external-pdp

[ADR-0017](adr/0017-an-external-decision-point-can-veto.md). The kernel takes
the answer and the policy format reads it (`internal/core/`,
`internal/policy/`). `adapters/authzen/` asks and reads the answer under the
bounds below. `internal/gateway/` asks only when the answer can change the
decision. `cmd/guardana-gateway` configures the client from the `pdp.` keys,
checks the decision point's published metadata in `doctor` and counts the asks
on `/healthz`.

Every question and the metadata request send `Accept-Encoding: identity`, and
the transport decodes nothing. An answer's body is read up to 64 KiB (longer is
refused), its headers are bounded too, and any `Content-Encoding` (`identity`
included) is refused before the body is read. Published metadata past 64 KiB or
naming an encoding leaves the check in `doctor` unknown, quoting at most 32
bytes of the encoding's name. An answer has to declare its content type once, as JSON. An ask
ends at `pdp.timeout`, and an ask past `pdp.max_in_flight` is unavailable at
once. No redirect is followed, and a proxy named in the environment is not
used. An answer has to return the question's `X-Request-ID` once, under that
name and with that value. `pdp.allow_missing_request_id` is off by default.
With it on, an answer that returns no identifier is read too: each question
then has an HTTP/1.1 connection of its own, at most sixteen interim answers
are read, and `pdp.proxy` beside it is refused
([ADR-0110](adr/0110-an-answer-with-no-request-identifier-is-read-only-on-a-setting.md)).

What a decision point can still do, and what it is not asked:

- A forged or mistaken `true` removes the veto the decision point would have
  made. A decision point can deny every call it is asked about.
- Silence blocks the calls a veto rule covers in every mode that enforces, and
  `policy.fail_open_read` opens no read on it. `OBSERVE` records the
  undetermined decision and runs the call.
- The decision point is not sent the arguments, their hash or the delegation
  chain. The resource id is sent, and an override can read that id out of the
  arguments.
- A call that names no resource id is not asked about, so a veto rule that
  covers it blocks it. A tool listing asks nothing. Under
  `list.shaping: annotate` it marks a tool whose call the decision point's
  answer decides as `DECIDED_PER_CALL`; `hide` keeps such a tool, and the
  default, `none`, marks nothing.
- An approval binds the bundle digest, not the decision point's policy. A retry
  asks again, but a change of that policy that leaves the answer the same goes
  unseen.
- No obligation is fulfilled. An allow that carries one is a denial, and an
  allow with a context member the operator did not list is refused. A denial
  cannot become a request for approval. No answer is cached, and no batch
  question is sent.
- The question's fields and their order are mapping version 1 of ADR-0017,
  held by the goldens under `adapters/authzen/testdata/`. Neither a question
  nor an answer carries a version.
- `pdp_version` stays empty. Only `doctor` reads the published metadata. It
  does not verify the metadata's `signed_metadata` and sends no question, so
  its `ok` does not show that the decision point accepts the configured
  credential.

What the transport leaves open:

- Plaintext needs `pdp.allow_plaintext` and a loopback address. Whoever can
  answer at that address, or sits on the path to it, can forge an answer.
- Over TLS the certificate is verified against the system's roots. There is no
  setting for a private certificate authority. The end-to-end tests reach a
  decision point over plaintext; the adapter's own tests exercise TLS against
  roots the test supplies.
- With `pdp.allow_missing_request_id` off, the identifier is looked for in the
  header of the answer itself, not in its trailer or in an interim answer.
- A `Content-Encoding` in a trailer or interim (`1xx`) answer, folded into
  another header's value or under another spelling such as `Content_Encoding`
  is not looked for: the answer is read as plain and nothing is decoded. Frames
  and chunk headers sit outside the 64 KiB, and a body ending at connection
  close reads as whole since a cut there cannot be told.
- Over HTTP/1.1 the status line, headers and blank line take at most 65,536
  bytes on the wire; over HTTP/2 the bound is on the header list, with 320
  bytes for the transport on top. Each interim answer has a header bound of its
  own.
- A connection attempt has a limit of `pdp.timeout` plus one second from its
  start; a late connection serves a later question only within that limit, and
  never with `pdp.allow_missing_request_id` on. `pdp.timeout` has to be longer
  than a new connection takes, TLS handshake and proxy included.
- Over HTTP/1.1 connections never exceed `pdp.max_in_flight`, and a stalled
  attempt holds a place for `pdp.timeout` plus one second; while every place is
  held, questions end as `PDP_TIMEOUT` without reaching the decision point.
  Over HTTP/2 that bound does not hold: a decision point allowing few streams
  and stopping answers can cost one connection per question, each kept about 90
  seconds.
- A protocol switch (`101`) is no answer and closes the connection at once.
- The plane refuses neither `Idempotency-Key` nor `X-Idempotency-Key` in
  `pdp.headers`. With either header, the HTTP library can send a question again
  if the decision point drops the connection, so the decision point can see
  the same question twice.
- Bytes sent after an answer reach standard error quoted through the HTTP
  library's logger, at most one read buffer (about 4 KiB) per answer, outside
  the plane's logger and `log.level`.

With `pdp.allow_missing_request_id` on, only the connection ties an answer to
its question:

- A relay the configuration does not name can cross two answers if it shares
  connections to the decision point, and the plane does not see it.
- An answer the decision point wrote before the question was sent is read as
  the answer to it.
- An identifier under a name the plane does not read as `X-Request-ID` counts as
  none: `X-RequestID`, `X-Request-ID.` or a name with a letter added. So do an
  identifier in the status line's reason, one folded under another header of
  the answer or of an interim answer, and one in bytes after the answer ends.
- Each question opens a connection, and over TLS makes a handshake, inside
  `pdp.timeout`.
- Code that asks through the adapter with an HTTP trace in the context that has
  a hook of its own for interim answers overrides the client's bound on them.
  Then only the timeout bounds how many are read.
- No reason code marks an allow read without an identifier. `/healthz` and
  `/metrics` count such answers; the trail does not say which decisions rest
  on one.

The qualification ran twelve cases against Topaz `0.33.31` on macOS, over
loopback plaintext with `pdp.allow_missing_request_id` on. It says nothing of
TLS or of a remote Topaz. It holds no case for an obligation, a slow answer, an
unreadable one or an allow that carries a context member: in the case that
lists one as informational, Topaz returned an empty `context`. With the setting
off, the client refused each live answer to a question, since Topaz returns no
identifier.

`adapters/authzen/qualification/qualify.sh` reads itself whole at start against
the commit, refuses uncommitted changes, and restarts with only a named list of
variables, a new home directory and a new build cache. Code and cases come from
a commit export whose bytes must form the commit's tree before the build and as
the run ends. The script runs `go mod verify`, copies `topazd` and `topaz` into
a new work directory against their pinned SHA-256 digests, hashes the four
built binaries once built, and hashes all six before each start and as the run
ends. `--out` is required: anything there at start is refused, anything
appearing there later is not overwritten, and a run that cannot be made leaves
no result.

A result names the Go version, the digests of both Topaz copies started and
each answer's content encoding; the archive digest and upstream commit are
copied unchecked from the pin file. The script still trusts tools on `PATH`,
preloaded libraries, the cached Go toolchain, the module cache from
`go mod verify` through the build, the caller's working directory and open
descriptors, and the work directory's observations, logs and configurations. A
change undone between two comparisons goes unseen, and only the port and a live
process id tie answers to Topaz.

The tracked `adapters/authzen/qualification/topaz-0.33.31.json` is one run of
the script as it stands, made on one machine on a commit of `main` that the
result names in `tree`. It names in `go` the Go version that built the
binaries, and under `ran` the SHA-256 digests of the copies of `topazd` and
`topaz` that were started, both equal to the pinned digests in `upstream`
copied from the pin file. Every case in it has the verdict `pass`, and the
plane's exit status in `plane_exit` is 0.

The adapter writes no file. No test below runs under a second account, so what
[backlog B52](backlog.md) leaves open is not covered here.

Promotion checklist:

- adversarial: `adapters/authzen` `TestAnswers`; `adapters/authzen` `TestOnlyStatus200IsAnAnswer`; `adapters/authzen` `TestRequestIDIsReturned`; `adapters/authzen` `TestOnlyAnAbsentRequestIDIsReadUnderTheSetting`; `adapters/authzen` `TestEverySpellingOfARequestIDIsJudged`; `adapters/authzen` `TestNewRefuses`; `adapters/authzen` `TestContentTypeIsJSON`; `adapters/authzen` `TestContentTypeIsDeclaredOnce`; `adapters/authzen` `TestProxyFromTheEnvironmentIsNotUsed`; `internal/policy/match` `TestCompileRefusesExternalOffDeny`; `internal/core` `TestTheAnswerNeverGrants`; `internal/gateway/e2e` `TestAHeldRequestTheDecisionPointNowDeniesDoesNotRun`; `adapters/authzen` `TestAnAnswerThatNamesAnEncodingIsRefused`; `adapters/authzen` `TestAnEncodedBodyIsNeverRead`; `adapters/authzen` `TestEveryRequestAsksForNoEncoding`; `adapters/authzen` `TestMetadataThatNamesAnEncodingIsUnknown`; `adapters/authzen/qualification/harness` `TestABinaryReplacedAfterItWasHashedDoesNotRun`; `adapters/authzen/qualification/harness` `TestAResultNeverReplacesAnything`
- bounds: `adapters/authzen` `TestAnswerSizeIsBounded`; `adapters/authzen` `TestResponseHeadersAreBounded`; `adapters/authzen` `TestDeadline`; `adapters/authzen` `TestInFlightBound`; `adapters/authzen` `TestQuestionsUnderTheSettingNeverShareAConnection`; `adapters/authzen` `TestSixteenInterimAnswersAreReadAndNoMore`; `adapters/authzen` `TestMetadataSizeIsBounded`; `cmd/guardana-gateway` `TestAnAskPastTheConfiguredTimeoutIsATimeout`; `cmd/guardana-gateway` `TestAnAskAnsweredWithinTheConfiguredTimeoutIsAllowed`; `cmd/guardana-gateway` `TestTheBoundOnAsksInFlightIsTheConfiguredOne`; `adapters/authzen` `TestTheHeaderBoundAtItsEdge`; `adapters/authzen` `TestAnEncodedAnswerIsNotDownloaded`
- fail-closed: `adapters/authzen` `TestTransportFailureIsUnavailable`; `adapters/authzen` `TestAnAnswerPastTheDeadlineIsATimeout`; `adapters/authzen` `TestNoQuestionWithoutIdentifiers`; `adapters/authzen` `TestCheckDiscoveryUnreachable`; `internal/core` `TestSilenceBlocksEveryEffectClass`; `internal/gateway` `TestSilenceBlocksEveryEffectClassUnderEnforce`; `internal/gateway` `TestAPolicyThatReadsAnAnswerNobodyGivesBlocks`; `internal/gateway/e2e` `TestTheDecisionPointsAnswerPerEffectClass`; `cmd/guardana-gateway` `TestAWrongOrAbsentDecisionPointBlocksOnARunningPlane`
- formats: n/a: owns no versioned format; the question's mapping is fixed by ADR-0017 and the goldens under `adapters/authzen/testdata/`, and neither a question nor an answer carries a version
- docs: [let a decision point veto calls](guides/let-a-decision-point-veto.md); [how a call is decided](concepts/how-a-call-is-decided.md); [threat model](concepts/threat-model.md); [failure modes](reference/failure-modes.md)
- qualification: `adapters/authzen/qualification/topaz-0.33.31.json`
- limits: [external decision point](#external-pdp)

### approval-binding

`internal/core/approval/` (`Bind`), golden in `testdata/digest/binding.json`.
`internal/gateway/` holds a request for approval, keeps the record of what it
minted itself, and spends the approval exactly once on the retry, in its own
ledger ([ADR-0013](adr/0013-mcp-interception-approvals-and-modes.md)). An
approver outside the plane answers through the
[approval authority](#approval-authority) below; a hold does not survive a
restart, and a plane that keeps a hold journal closes the trail of one it lost
at its next start, and counts one it cannot close as left open
([ADR-0016](adr/0016-approval-providers-and-the-lost-hold.md)).

Promotion checklist:

- adversarial: `internal/core/approval` `TestOneByteApartIsAnotherBindingForAnyAction`; `internal/gateway` `TestConcurrentIdenticalRetriesExecuteOnce`
- bounds: `internal/core/approval` `TestExpiredIsAtOrPastTheExpiry`
- fail-closed: `internal/core/approval` `TestAZeroMomentRefusesEveryRow`; `internal/core/approval` `TestAMalformedExpiryIsExpired`
- formats: n/a: owns no versioned format
- docs: [approvals](concepts/approvals-and-the-held-call.md)
- qualification: n/a: no qualification run applies here
- limits: [approval binding](#approval-binding)

### approval-authority

- `internal/approvals/` (a directory of records an approver writes and the plane
  reads back, two openers kept apart by the compiler, `0600` records under an
  owner-only directory, or under `signed` `0640` ones the operators' group may
  read, each refused when read if another account owns it or a
  group or the world may write it)
- `internal/holdjournal/` (the plane's own durable record of its own holds,
  under its own exclusive lock, refusing a directory another account owns, and
  an entry or marker another account owns or a group or the world may write, and
  beside it the ledger of the approvals the plane spent or gave up on), the
  `HoldJournal` and `Ledger` seams and the reconciliation in
  `internal/gateway/`, `approvals list`, `approve` and `reject` in
  `cmd/guardana-control/`, which sign an answer with `--key` and file it in the
  inbox under `signed` and refuse a claim for a signed hold, a sweep in
  `cmd/guardana-gateway/` that forgets expired records, and ledger marks whose
  approval no journal entry names once their time passes (`1.1` carries the
  approval's expiry or later give-up time; `1.0` uses the sweeping plane's
  `approvals.ttl` from write time, so a shorter `approvals.ttl` forgets no
  shared live `1.1` mark), every quarter of `approvals.ttl` (at most once a
  second) while
  the plane serves, and counts a sweep that fails in `/healthz`, and `console`, a page on `127.0.0.1` that
  lists, approves, rejects and pauses through the same directory and pause file
  (`internal/console/`, [reference/console.md](reference/console.md),
  [ADR-0023](adr/0023-a-local-page-answers-through-the-directory.md)), the
  `ApprovalAuthority` port of `internal/gateway/` with its `directory` and
  `signed` kinds (`testdata/ports/approval-authority/`), the signed answer
  format `approval-answer/v1alpha1` and the inbox in
  `internal/approvals/inbox/`, the `approvals.authority` keys in
  `internal/gatewayconfig/`, which have no default
- [ADR-0016](adr/0016-approval-providers-and-the-lost-hold.md)
- [ADR-0073](adr/0073-an-approval-counts-only-as-the-plane-judges-it.md)
- [concepts/approvals-and-the-held-call.md](concepts/approvals-and-the-held-call.md)

Only the plane marks an approval spent, in its own store: approvals directory
`2.1` holds what the plane held, under which authority, and what approvers
answered, and no file there reads as spent or given up. Under `directory` and
`memory`, write access to where answers are read is the approval authority and
`approver_id` is an unauthenticated claim, and one that reads as the reserved
`authn:` prefix is refused when it is written and when it is read
([ADR-0066](adr/0066-each-decision-about-authority-is-a-port.md)). An answered
record counts only if it names the hold's tenant, its project and the
`directory` authority (memory: the store reports each claim with the held
envelope's tenant and project). Any other record, or a `2.0` record (which names
none of them), is unreadable: a live retry is blocked `INDETERMINATE`
`EVIDENCE_UNAVAILABLE` and the hold stays; at restart the hold closes
`APPROVAL_STATE_UNKNOWN`. Under `signed` an answer counts only signed by a
roster operator granted the call's tenant and project, from an inbox the plane's
own account owns, refused otherwise at start and at every read; any inbox writer
(operators' group, no grant needed) can hold any held call `INDETERMINATE` with
a file named for its approval the plane cannot judge, including a revoked
operator's earlier answer, a valid rejection notwithstanding, until the hold's
expiry or the files' removal, and a non-ASCII name holds every held call so, but
it can never make a call run; the console, which holds no operator key, shows a
signed hold and the command that signs it and answers nothing, and writes no
pause under `signed` or into a signed pause file; a `dev` plane runs `signed`
with an operator key in its own state directory, so its own account approves and
pauses; a `memory` plane keeps no hold journal and does not close a lost hold; a
hold journal restored from a copy older than its approval's spend is read as
live, and no generation floor refuses it, so the next start closes a hold that
ran `APPROVAL_NOT_RESUMED` on a trail already closed and its chain forks, though
nothing runs twice: a test puts an older journal and ledger back with a call
held, mid-resume and mid-close, replays it within its expiry and counts one run
at the upstream in each; the page's printed token and the session it trades for are the only
thing between it and another local account or a web page, and it cannot tell
whether a plane reads its pause file; `notify --held` announces a held call by notice or
signed webhook ([notices.md](reference/notices.md)) and grants nothing.
Two spenders that hit a give-up each hold anew, so approving both runs the
action twice, once per approval. The plane trusts a ledger mark by its name,
and planting one needs write access to the plane's own directory. A sweep
whose give-up the ledger refuses closes the hold expired with no mark, so a
spend that lands then leaves the ledger spent beside a trail that says
expired. A rejection read just before the expiry and given up beside a sweep
at the expiry is recorded as an expiry. A ledger that cannot take a mark turns
a rejection of that hold into an expiry on the trail. `approvals.max_records`
needs room for a mark per hold that ends within one approval lifetime, nothing
ties it to `approvals.max_held`, and at the bound every spend is blocked
`INDETERMINATE`. While a hold journal entry cannot be read no mark is
forgotten, so a ledger reaches that bound whatever its marks' age, until an
operator removes the entry
([crash points](reference/crash-points.md#an-approved-call)). `doctor` states
that no mark is forgotten while one stands, counts unreadable entries, names up
to three files with the cause and prints what ends each kind. A clock that
jumps ahead forgets marks of live approvals. A mark timed far in the future is
accepted and takes room under the bound. A mark that never landed blocks its
approval until the ledger reopens. An unreadable mark refuses the start with no
remedy printed. Under `signed`, a restart over a hold given up live on a
rejection beside a valid approval records that approval and closes
`APPROVAL_NOT_RESUMED` if the rejection's signer lost the project grant. If
the signer is off the roster, the close records no answer and is
`INDETERMINATE` `APPROVAL_STATE_UNKNOWN`. Nothing runs either way.

Any account that may write the inbox can fill it past its bound of 4096 names
with other names or with dates in the future. A listing of an inbox that holds
more than 4096 names is read as truncated. Three error texts still quote what
a file holds: the hold journal's errors on marking and on pruning give a
mismatched entry's request id, and a damaged ledger's marks are quoted. An
unknown state of the journal itself is reported as damage. After the change of
owner and mode advised for "wrong owner or mode", an entry another account
could write is read as the plane's own. It can only refuse or close a hold,
never make a call run. [Troubleshoot a plane](guides/troubleshoot-a-plane.md)
says to check who wrote the file first. A plane of 0.24 refuses a mark written
as `1.1` ([reading older files](reference/reading-older-files.md)). The
refusal is known from the code of 0.24. No real 0.24 binary was run against a
`1.1` ledger. The ledger and the journal were tested on a local file system
and with simulated failures. Neither a real power loss nor a network file
system was tested. The two-account job hands the approvals directory, the
inbox and the hold journal directory, each alone, to a third account. A plane
that can open each directory refuses its owner and leaves the directory as it
was. In the layout of the operators' guide an account outside the operators'
group cannot read a hold and the retry stays held. The operator reads the hold
from its own account and files an answer, and the plane's retry runs. A third
account that reaches an operator's console page without its session is
answered `401`, and the held call stays pending.

Promotion checklist:

- adversarial: `internal/holdjournal` `TestAMarkIsReadByItsVersionAndItsMembersTogether`; `internal/holdjournal` `TestARefusedEntryQuotesNoValueOfItself`; `cmd/guardana-gateway` `TestAHostileNameInTheJournalStaysOnDoctorsLine`; `cmd/guardana-gateway` `TestDoctorPrintsNoValueOfAnUnreadableEntry`; `internal/gateway` `TestEveryApprovalAuthorityCaseHolds`; `internal/gateway` `TestThePipelineNeverTrustsTheStoresApproval`; `internal/gateway` `TestSixteenRetriesOfOneApprovedHoldRunItOnce`; `internal/approvals` `TestTheAnswerReaderIsStrict`; `internal/approvals` `TestEveryWayARecordCanLieIsItsOwnRefusal`; `internal/approvals` `TestARecordOthersMayWriteIsNotRead`; `internal/approvals` `TestAnAnswerMayNotClaimTheReservedPrefix`; `internal/approvals/inbox` `TestAnInboxOthersMayWriteIsSticky`; `internal/approvals/inbox` `TestThePlaneTakesAnswersOnlyFromAnInboxItOwns`; `internal/console` `TestReadsNeedTheTokenAndTheOrigin`; `cmd/guardana-gateway` `TestAnOlderJournalAndLedgerPutBackRunNothingAgain`
- bounds: `internal/holdjournal` `TestAMarkIsKeptForTheLifeOfItsOwnApproval`; `internal/holdjournal` `TestAMarkWithoutTheMemberIsJudgedByTheCallersLifetime`; `internal/holdjournal` `TestAnInspectionNamesTheFirstUnreadableEntriesAndCountsTheRest`; `internal/holdjournal` `TestTheDirectoryHoldsNoMoreEntriesThanItsBound`; `internal/holdjournal` `TestAnEntryOverItsByteBoundIsRefusedInBothDirections`; `cmd/guardana-gateway` `TestAPlaneOfAShorterLifetimeForgetsNoLiveMark`; `cmd/guardana-gateway` `TestTheSweepRunsAQuarterOfALifetimeApart`; `internal/approvals` `TestTheRecordCountBoundBites`; `internal/approvals` `TestTheRecordByteBoundBites`; `internal/approvals` `TestTheAnswerBoundsBiteOneByteOver`; `internal/approvals/inbox` `TestTheInboxBoundsTruncateTheBatch`; `internal/gateway` `TestHoldsPastTheBoundAreRefused`; `internal/gateway` `TestOneRunHoldsNoMoreThanItsBound`; `internal/gateway` `TestAReconciliationThatHitsItsBoundReportsUnmeasured`; `internal/console` `TestAnUntradedTokenLivesTenMinutes`; `internal/console` `TestEveryRefusalLeavesTheRecordPending`; `internal/holdjournal` `TestAShortApprovalsMarkGoesBeforeALongLifetime`; `cmd/guardana-gateway` `TestAStartOverAFullLedger`
- fail-closed: `internal/holdjournal` `TestARecordsOwnLinkThatAnswersExistsMayStand`; `internal/holdjournal` `TestALinkNobodyCanLookBehindMayHaveLanded`; `internal/holdjournal` `TestAMarkThatMayStandAnswersOnlyFromALedgerOpenedAgain`; `internal/holdjournal` `TestPruneForgetsNothingWhileAnEntryCannotBeRead`; `internal/holdjournal` `TestAnEntryOfALaterReleaseIsUnreadableToEveryCaller`; `cmd/guardana-gateway` `TestDoctorNamesTheEntriesItCannotRead`; `cmd/guardana-gateway` `TestDoctorNeverPassesAnUnreadableEntryItCouldNotName`; `cmd/guardana-gateway` `TestDoctorNeverHasALaterReleasesEntryMovedOut`; `cmd/guardana-gateway` `TestDoctorJudgesTheSpentLedgerAsRunOpensIt`; `internal/gateway` `TestALedgerSweepThatCannotRunSaysSo`; `internal/gateway` `TestAnAnswerNobodyCouldJudgeIsNeverNoRejection`; `internal/gateway` `TestAStoreThatCannotAnswerBlocksWithEveryRecordWritten`
- formats: n/a: the row's four formats are still `experimental`
- docs: [approvals and the held call](concepts/approvals-and-the-held-call.md); [crash points](reference/crash-points.md); [console](reference/console.md)
- qualification: n/a: it keeps this repository's own records and has no upstream outside it to qualify against
- limits: [approval authority](#approval-authority)

### candidate-policy

`internal/policycompare/`, `cmd/guardana-control/policy_compare*.go`, the
corpus in `testdata/policy/compare/`,
[reference/policy-compare.md](reference/policy-compare.md),
[guides/compare-a-candidate-policy.md](guides/compare-a-candidate-policy.md),
[ADR-0087](adr/0087-a-candidate-policy-is-compared-through-the-kernels-own-evaluation.md).
`policy compare` signs both documents in memory, decides each case twice
through `Kernel.Explain` and writes a `policy-comparison/v1alpha1` report,
once, to a name that did not exist; it sends no call, consumes no approval and
activates no policy. A case file must be written against the current document.
An evidence request is decided with arguments `{}`, no flow and no decision
point answer, so a rule reading flow or that answer leaves it unknown, and so
does a decision on another policy or not recorded fresh, of another major, or
a current side that disagrees with the recorded decision. A request a gap cut
is unknown, and one that looks whole may have lost later events, which the
report's scope says. Any case is unknown when no rule ran on a side, the kernel
denied it on its own for a refused delegation or two tenants, or a side's
policy is stale at its time. Limits: every result is simulated,
never a call that ran; labels count by label and change, and a labeller's
independence from the author is declared, never verified; the plane's own
staleness budget, `fail_open_read` and applicable obligations are not in the
evidence; shadow evaluation of live traffic and rollout are not built.

### mcp-gateway

- `internal/gateway/` (the protocol-neutral pipeline: `Admit`, `Close`, `Abort`,
  `Preview`, the mode table with its start-time refusals, the executed-arguments
  digest, the plane-owned hold and its memory approval store; in every mode,
  `OBSERVE` included, it refuses a translation refused for more than nothing
  classifying it, an envelope the kernel refuses whatever the adapter reported,
  a claim that nothing classifies a call over an envelope with an effect class,
  one `contract.ValidateUnclassified` refuses or one whose arguments hash names
  other bytes, an action kind or protocol outside `internal/channel`'s list, a
  resource pointer that is not RFC 6901, and rewritten bytes that name another
  resource than the one decided on; at start it refuses an adapter named after
  no protocol of `internal/channel` or declaring another strength than its
  protocol's,
  [ADR-0067](adr/0067-the-pipeline-refuses-what-an-adapter-could-not-translate.md))
- `internal/channel/` (the action kinds, the protocol names and each protocol's
  enforcement strength, whose zero is none, read by the gateway, both adapters,
  the pause, supervision, coverage and the run view)
- `internal/transportcause/` (the type a transport failure is logged by, never
  its text)
- `internal/adapterkit/` (the resource id a pointer names, the refusal of a call
  nothing classifies, the run token, the trace context and the arguments hash,
  read alike by both adapters)
- `adapters/mcp/` (stateless and stateful HTTP and stdio listeners, one upstream
  client per server, the manifest with fingerprints and the operator's
  overrides, `tools/call`, `tools/list` shaping, `resources/read` and
  `prompts/get`, and the caller's W3C `traceparent` from `_meta` into the
  envelope's `trace_id` and `span_id`, which correlate and decide nothing)
- `cmd/guardana-gateway/` (`run`, `doctor`, `collect`, `trail` and `prune`, a
  `stateful_http` listener that caps live sessions at `listener.max_sessions`
  and counts its refusals in `/metrics`, `GET /healthz`, which answers
  `degraded` while the policy is not confirmed and, under `schema` `3`, counts
  without naming a run or a stop, a `health.socket` that answers it whole only to the
  plane's account and `health.socket_uid`, the peer read by `internal/peercred/`
  on Linux and macOS, `GET /metrics` in the Prometheus text format from
  `internal/metrics`, whose names [reference/metrics.md](reference/metrics.md)
  is rendered from, and `GET /brand`)
- `internal/healthanswer/` (the health answer's one reader: schema `3` by
  its own members, any other schema refused by name, at most 1 MiB), used
  by `scenario run`
- `internal/gatewayconfig/` (the configuration file, its `GUARDANA_CONTROL_*`
  variables and the field table
  [reference/configuration.md](reference/configuration.md) is rendered from;
  with both adapters' `New`, it refuses a tool whose envelope needs an
  environment or a tenant the plane leaves unset)
- `internal/classify/` (a tool's classification as one type, its spelling and
  the one check the configuration and both adapters apply, which refuses a
  classification no envelope could carry,
  [ADR-0059](adr/0059-a-tools-classification-is-one-type-checked-when-it-loads.md))
- `internal/pause/` and `pause init`, `add`, `remove`, `sign`, `list` and
  `floor init` in `cmd/guardana-control/` (the operator's pause file, its strict
  reader, its writer under an exclusive lock, and the poller a plane decides
  every call under, [ADR-0019](adr/0019-an-operator-can-pause-calls.md); outside
  `signed` the pause file is version `5`, naming the plane's tenant and project;
  a file of another tenant or project reads as unknown; `1` and `2` are refused
  and carried to `5` by `pause init --tenant --project` and `state restore`;
  under `approvals.authority: signed` a pause file `4` an operator signs with
  `--key`, which `internal/pause/signedpause/` judges at every read against the
  roster, the plane's `plane_id`, tenant, project and pause file and the pause
  floor of `internal/policystate/`, refusing a `3` file, which `pause sign`
  signs again as `4` with its entries,
  [ADR-0075](adr/0075-a-signed-plane-takes-a-pause-only-from-an-operators-signature.md)),
  the `reaction` keys (`route`, `public_key`, `floor_dir`, `stops`,
  `stops_floor_dir`, `poll_interval`), under which a plane refuses a stopped
  run's calls ([row below](#run-stop))
- [ADR-0013](adr/0013-mcp-interception-approvals-and-modes.md)
- [guides/run-the-gateway.md](guides/run-the-gateway.md)
- [reference/mcp-coverage.md](reference/mcp-coverage.md)

`OBSERVE`, `APPROVE`, `ENFORCE` and `LOCKDOWN` run and `SHADOW` and `WARN` are
refused at start. A call binds an end user only under `token_file`, as described
in [listener-authenticator](#listener-authenticator). Without it, a run is the
listener's principal and agent, one per plane, unless `runs.dir` serves the runs
an operator opens
([row below](#operator-runs)), and a policy's `flow` constraints read what the
run's executions declared they return
([ADR-0021](adr/0021-a-run-carries-what-it-took-in.md)); after untrusted input a
flow rule denies a call to an untrusted destination once a known read reached
its floor, and otherwise, an undeclared result included, leaves it undetermined,
and a mode that enforces blocks either; `APPROVE` needs an approval authority
that can answer, `directory` or `signed`, and is refused at start under
`memory`; a pause bites up to one poll interval after it is written, never on an
execution already running, names a run, an agent or a principal only as the
plane vouches for it, says per entry in `/healthz` and `doctor` whether it
covers all, some or none of the plane's calls, and cannot name a tenant;
elicitation, multi-round requests (an upstream's `input_required`, which ends
the call failed) and the Tasks extension are `planned`.

Each upstream's tool list is reread every `upstream.list_refresh` (`5m` by
default, `10s` to `24h`, zero refused), on a change notice and, on protocol
`2026-07-28`, when the notice stream opens and at once when a closed stream
cannot reopen. An unannounced change can stay in force for one list refresh
period plus the tries of an unanswered read. An unanswered read is tried three
times before removing that upstream's tools and retrying after 1 second,
doubling each time up to 1 minute or `upstream.list_refresh`, whichever is
shorter; a list the adapter cannot hold takes the
tools away with no second try.

An ended upstream session is not reopened until the gateway restarts
([B54](backlog.md)). On protocol `2025-11-25` a list answer cut short, still
arriving at the list timeout or returning a plain `404` ends the session: that
upstream's tools are gone and calls to them are refused as unclassified until
restart. On stdio the list timeout does not bound a request the child does not
take, leaving held tools in force with no failure counted.

`listener.kind` and `listener.address` set the listener's mode. On `stdio`
the agent client starts the plane as its own child and the two speak over
standard input and output. Nothing listens on the network. The plane
authenticates no caller and refuses `token_file`. Its one caller is whoever
started it.

On `stateless_http` or `stateful_http` bound to loopback every local account
can reach the port. With `listener.authenticator.kind` set to `none` the
plane serves a caller that reaches it as `listener.principal.id`, except
where `runs.dir` is set: there a call that carries no run's token is refused.
With
`token_file` a caller is the principal of its token
([the next row](#listener-authenticator)).

Off loopback the listener speaks plain HTTP and has no TLS setting. The
plane claims the decision and the record of a call, not confidentiality,
integrity in transit or who called. A token sent there can be read in
transit. `run` and `doctor` warn of this and of an upstream reached over
`http` off loopback. Under `approvals.authority: signed` the plane refuses
`token_file`, so no HTTP caller has an identity of its own. TLS on the
listener and a signed list of callers are `planned` for 0.26
([B66](backlog.md)).

`upstream.list_timeout` bounds each try of a list read and has no ceiling
of its own. The plane rereads nothing when a change stream opens on protocol
`2025-11-25` or when `GET` resumes a stream on `2026-07-28`. Reads have no
minimum gap. An upstream that announces a change on every read keeps the
plane reading. A reread does not recall a call already composed from the
earlier list. The list bounds apply per upstream and put no bound on memory
across upstreams. One client can hold every session of
`listener.max_sessions` ([the MCP gateway](concepts/mcp-gateway.md)).
A refresh hands the library at most 256 definitions or 256 KiB at a time,
but hands a single definition whole. In one measurement a 15 MiB definition
held the adapter's lock for about 0.6 seconds on each call to that tool.
No test holds that figure.

No command warns of a `health.address` off loopback. The health listener
speaks plain HTTP and asks for no credential. A configuration with the same
`health.address` and `listener.address` loads but the plane does not start.
The warning of a credential in an upstream's `endpoint` misses one in a path
segment, a fragment, `upstreams.N.args` or a query key with an empty value.
On Linux the plane refuses files on a file system that answers "not
supported" when asked for an access control list ([B58](backlog.md)). It
does not look for NFSv4 lists. No Linux test uses a real list. At start the
plane waits for the checkpoint floor's lock with no bound
([B60](backlog.md)). The `/healthz` reader used by `scenario run` repeats a
wrong number whole in its refusal, up to the answer's 1 MiB. Qualification,
tracked in `adapters/mcp/qualification/python-sdk-1.30.0.json`, ran the MCP
project's Python SDK as the client; every case passed on the plane's
`stateful_http` listener (over HTTP) and on its `stdio` listener (the client
started the plane as its own child). The only upstream was the MCP project's
reference filesystem server, which the plane started as a child process and
talked to on stdio. Under protocol version `2025-11-25` alone, the cases listed
the tools and called tools: a call allowed, a call blocked, a call held and then
approved, and a call the server itself refused. No outside client exercised the
`stateless_http` listener, protocol version `2026-07-28`, an upstream reached
over HTTP, `resources/read` or `prompts/get`. No agent client product was run.
The two-account job reaches both TCP listeners, MCP
and health, from a third account. Each answers any local account, the limit
the [threat model](concepts/threat-model.md) states under "Another local
account". With a runs directory MCP asks for a run's token.
A `405` answer to the `GET` that resumes a stream ends the upstream's session
([the MCP gateway](concepts/mcp-gateway.md)). The warning about a listener
off loopback judges the address as written, so `localhost.`, `LOCALHOST`,
`127.1` and `[::1%lo0]` draw a warning though all are loopback. A Unix that
is neither Linux nor macOS is not asked for an access control list. Under the
`signed` authority a plane takes nothing from an unsigned pause file and
refuses one of a version this build does not read as not signed, without
naming its version.

Promotion checklist:

- adversarial: `adapters/mcp` `TestBlockNeverReachesUpstream`; `adapters/mcp` `TestMismatchNeverSends`; `adapters/mcp` `TestOverrideMustPinTheFingerprint`; `adapters/mcp` `TestOriginIsValidated`; `adapters/mcp` `TestACallCarriesTheHeadersOfTheDefinitionJudged`; `adapters/mcp` `TestCallsBesideEndlessChangesCarryTheirOwnHeaders`; `adapters/mcp` `TestACallAdmittedBeforeARefreshIsNotSent`; `adapters/mcp` `TestACallAdmittedBeforeItsToolMovedIsNotSent`; `adapters/mcp` `TestAListChangedWhileTheStreamWasDownIsReadAgain`; `adapters/mcp` `TestAListChangedBeforeTheFirstStreamIsReadAgain`; `adapters/mcp` `TestAnUpstreamWithoutAStreamIsReadOnThePeriod`; `adapters/mcp` `TestAnUpstreamThatGrowsItsCursorsIsRefused`; `internal/gateway` `TestConcurrentIdenticalRetriesExecuteOnce`; `internal/gateway` `TestThePipelineNeverTrustsTheStoresApproval`; `internal/gateway/e2e` `TestOtherBytesAreRefusedBeforeTheSend`; `cmd/guardana-gateway` `TestAnUpstreamRedirectIsNotFollowed`; `cmd/guardana-gateway` `TestARefusedStreamDoesNotSendAPostAgain`; `internal/gatewayconfig` `TestTheReaderRefusesWhatItDoesNotUnderstand`; `internal/healthanswer` `TestAnotherSchemaIsRefused`; `internal/healthanswer` `TestWhatTheSchemaDoesNotHaveIsRefused`; `internal/pause` `TestAnEnvelopeIsReadOnlyAsSpelled`; `internal/pause` `TestParseSignedHoldsTheFormat`; `internal/pause/signedpause` `TestNoOneButAPermittedOperatorPausesOrLifts`; `internal/pause/signedpause` `TestTheJudgeRefusesADocumentOfAnotherBinding`; `internal/pause/signedpause` `TestAnOlderSignedPauseIsRefusedAfterARestart`; `cmd/guardana-gateway` `TestAListenerOffLoopbackIsWarnedOf`; `cmd/guardana-gateway` `TestAListenerOffLoopbackIsNotRefused`; `cmd/guardana-gateway` `TestAPlaintextUpstreamIsWarnedOf`; `internal/gatewayconfig` `TestAListenerIsOnLoopbackByItsAddress`; `internal/gateway` `TestObserveRecordsARefusedTranslationAsEnforceDoes`; `internal/gateway` `TestAPauseScopeNamesTheIdentityThePlaneVouchesFor`; `cmd/guardana-gateway` `TestHealthzNamesNoRun`; `cmd/guardana-gateway` `TestTheHealthSocketClosesAnotherAccountUnanswered`; `cmd/guardana-gateway` `TestThePlanesClientDoesNotSendARefusedPostAgain`
- bounds: `adapters/mcp` `TestReadAllBounds`; `adapters/mcp` `TestReadAllBoundsBytes`; `adapters/mcp` `TestCursorsCountTowardTheByteBudget`; `adapters/mcp` `TestARefreshHandsTheLibraryLittleAtATime`; `adapters/mcp` `TestWhenAListIsReadAgain`; `adapters/mcp` `TestAStreamThatKeepsEndingIsReopenedLessOften`; `adapters/mcp` `TestALostReadIsTriedAgainAtOnce`; `adapters/mcp` `TestUpstreamListIsBounded`; `adapters/mcp` `TestUpstreamListIsTimedOut`; `adapters/mcp` `TestLiveSessionsAreCapped`; `adapters/mcp` `TestSessionlessRequestsInFlightFillTheCap`; `adapters/mcp` `TestAnIdleStatefulSessionEnds`; `adapters/mcp` `TestATrickledBodyIsRefused`; `adapters/mcp` `TestAnAnswerTheClientDoesNotReadIsCut`; `adapters/mcp` `TestHowLongCloseWaits`; `cmd/guardana-gateway` `TestTheUpstreamAnswerBound`; `internal/gateway` `TestNoMoreThanMaxOpenExecutionsAreHandedOut`; `internal/gateway` `TestHoldsPastTheBoundAreRefused`; `internal/gateway` `TestOneRunHoldsNoMoreThanItsBound`; `internal/gatewayconfig` `TestTheListRefreshIsBounded`; `internal/gatewayconfig` `TestSessionIdleIsBounded`; `internal/gatewayconfig` `TestMaxSessionsIsBounded`; `internal/gatewayconfig` `TestThePollIntervalIsBoundedAndNeedsAFile`; `internal/gatewayconfig` `TestTheStopPollIntervalIsBoundedAndNeedsARoute`; `internal/gatewayconfig` `TestAPauseFileHoldsThePlanesIDs`; `internal/classify` `TestTheBoundsAreTheContracts`; `internal/healthanswer` `TestTheBoundOfAnAnswer`; `internal/pause` `TestParseHoldsEveryBound`; `internal/pause` `TestParseSignedNamesTheUpgradeAndHoldsItsBounds`; `internal/pause` `TestASnapshotAnswersForThreeIntervals`; `internal/pause` `TestTheFirstReadIsHeldToTheStartBound`; `internal/pause` `TestALaterPollIsHeldToOneInterval`; `adapters/mcp` `TestAStreamWithoutAWordIsTakenForOpenAtItsBound`; `internal/classify` `TestCheckRefusesWhatNoEnvelopeCarries`
- fail-closed: `internal/gateway` `TestASnapshotNobodyReadBlocks`; `internal/gateway` `TestEveryUnknownPauseStateBlocksWithItsOwnCode`; `internal/gateway` `TestASinkThatRefusesTheProposalBlocksBeforeAnythingRuns`; `internal/gateway` `TestUnbuiltPipelinesBlock`; `internal/gateway/e2e` `TestAnUnconfirmedPlaneBlocksMaterialCalls`; `internal/gateway/e2e` `TestFullSpoolBlocksMaterialCallsBeforeTheirEffect`; `cmd/guardana-gateway` `TestHealthAnswers503OnEveryUnknownState`; `cmd/guardana-gateway` `TestAStartIsRefusedOnEveryUnknownCause`; `adapters/mcp` `TestStartGivesUpOnAnUpstreamThatNeverAnswers`; `adapters/mcp` `TestStartRefusesAListOverTheByteBudget`; `adapters/mcp` `TestARefreshOverTheByteBudgetDropsThatUpstreamsTools`; `adapters/mcp` `TestAReadThatIsNotLostIsNotTriedAtOnce`; `adapters/mcp` `TestALostReadCanEndAnOlderSession`; `adapters/mcp` `TestAListThatCannotBeMeasuredIsRefused`; `adapters/mcp` `TestACallTheLibraryCannotComposeIsNotSent`; `adapters/mcp` `TestABodyThatCannotBeBoundedIsRefused`; `internal/healthanswer` `TestAReadThatFailsIsNoAnswer`; `internal/pause/signedpause` `TestAPortOrAFloorThatGivesNoAnswerRefuses`; `internal/gatewayconfig` `TestTheAuthenticatorKeysRefuseWhatTheyCannotServe`; `internal/gatewayconfig` `TestApproveNeedsAnAuthorityThatCanBeAnswered`; `internal/gateway` `TestPlannedAndUndeclaredModesAreRefused`; `adapters/mcp` `TestInputRequiredIsSentOnceAndFails`; `internal/pause` `TestAPauseFileOfAnotherTenantOrProjectIsUnknown`
- formats: Pause file; Health answer; Configuration file; Signed pause envelope
- docs: [the MCP gateway](concepts/mcp-gateway.md); [run the gateway](guides/run-the-gateway.md); [connect an existing MCP setup](guides/connect-an-existing-mcp-setup.md); [enforcement modes](concepts/enforcement-modes.md); [MCP coverage](reference/mcp-coverage.md); [configuration](reference/configuration.md); [format versions](reference/versions.md)
- qualification: `adapters/mcp/qualification/python-sdk-1.30.0.json`
- limits: [the MCP gateway](#mcp-gateway)

### listener-authenticator

- `internal/listenerauth/` (the `Authenticator` port with states `unavailable`,
  `refused` and `authenticated`, and its `token_file` kind)
- `cmd/guardana-gateway/listenerauth.go` (the bearer check and reports)
- `testdata/ports/listener-authenticator/` (the conformance cases listed in
  `scripts/ports.txt`)
- [ADR-0090](adr/0090-a-listener-authenticator-names-the-principal-a-stop-and-a-pause-match.md)
- [Authenticate the callers of an MCP
  listener](guides/authenticate-mcp-callers.md)

With `token_file`, an MCP HTTP listener resolves runs for the authenticated
principal and the agent. Principal stops and pauses match that principal. An
entry for `listener.principal.id` prevents startup and fails `doctor`. A pause
for that id added while the plane runs pauses no calls. `/healthz` reports
coverage `none` and the reason. An entry for another principal covers `some`
calls. `doctor` prints a `listener.authenticator` line and reports coverage in
its `pause` and `reaction` lines. Load tests reject files with group read
permission, links, and entries with a missing expiry, a duplicate digest, the
configured principal id, or the empty token's digest. Requests with no token, a
wrong or expired token, or two `Authorization` headers get `401` and never reach
an upstream. A test through the real listener shows a stop of `alice` blocking
alice's call while bob's call runs. A test through the enforcement adapter
checks for `INDETERMINATE` under a stop of another principal, with no stop as
the control.

`token_file` is the only kind that authenticates callers. The plane reads the
file once at startup. To rotate a token, edit the file and restart. Whoever
holds a token acts as its principal until the entry expires or the plane
restarts after its removal. The listener has no TLS setting, so a token sent
over plain HTTP beyond the loopback can be read in transit. The plane checks the
file's owner and mode bits only, not its directory, and reads no access control
list. Policy rules keyed on principal id do not follow the authenticated
principal. A rule for `listener.principal.id` matches no authenticated call, and
the plane does not report that. The plane refuses `token_file` under
`approvals.authority: signed`. Stdio and the enforcement API authenticate no
caller and refuse `token_file`.

### credential-echo

`internal/secretscan/` (the scan: every key, string and number of an answer, as
written, percent-decoded and JSON-unescaped, for each credential raw,
JSON-escaped and in base64), `internal/gatewayconfig/` (the credentials a
configuration holds), `adapters/mcp/` (the scan before the closing record, the
fixed answers, `-31103`, a tool definition that quotes one never classified or
listed), `doctor` (the values too short to scan),
[ADR-0042](adr/0042-an-answer-that-quotes-a-configured-credential-is-withheld.md),
[reference/mcp-coverage.md](reference/mcp-coverage.md). Catches an echo, not an
upstream that sets out to leak; an endpoint's path and a command's arguments are
not scanned, and no setting exempts a value that appears in normal answers.
A tool name, prompt name or resource URI that quotes such a credential is
recorded as `withheld:sha256:` and its digest, which is not salted, so whoever
can guess the text can confirm it; the upstream still receives the name.

An upstream's environment value or an endpoint's query value under 8 bytes is
not scanned, a base64 form with fewer than 8 characters fixed by the credential
is not searched, and a number's integer form is compared up to 400 digits. Hex,
another letter case, a credential split across two strings and any other
encoding pass. An answer or a tool definition that cannot be scanned is
withheld, and so is a whole resource, resource template or prompt list.

Promotion checklist:

- adversarial: `adapters/mcp` `TestAnAnswerQuotingASecretIsWithheld`; `adapters/mcp` `TestADefinitionQuotingASecretIsNeverListed`; `adapters/mcp` `TestAnUpstreamCannotMarkItsAnswerWithheld`
- bounds: `internal/secretscan` `TestMaybeCredentialFloor`; `internal/secretscan` `TestShortBase64CoreIsNotSearched`; `internal/secretscan` `TestANumbersIntegerFormIsBounded`
- fail-closed: `internal/secretscan` `TestUnparsableDocumentIsUnscanned`; `adapters/mcp` `TestAResultIsScannedByTheBytesItIsHashedBy`; `adapters/mcp` `TestAWireErrorIsScannedByMessageAndData`; `adapters/mcp` `TestADefinitionThatCouldNotBeScannedIsWithheld`; `adapters/mcp` `TestAForwardedListThatCouldNotBeScannedIsWithheld`; `adapters/mcp` `TestAForwardedListsErrorThatCouldNotBeScannedIsWithheld`; `adapters/mcp` `TestAnAnswerThatCouldNotBeScannedSaysSo`; `adapters/mcp` `TestNewRefusesNoSecretSetAndAnEmptyOneScansNothing`
- formats: n/a: owns no versioned format
- docs: [the MCP gateway](concepts/mcp-gateway.md); [MCP coverage](reference/mcp-coverage.md)
- qualification: n/a: the scan is this repository's own code and has no upstream outside it to qualify against
- limits: [credential echo](#credential-echo)

### enforce-client

`internal/enforceclient/` (a Go client of `admit`, `complete` and `abort` over a
Unix socket, and `Admit`, `Complete` and `Abort`, which hold every client rule,
and `Call`, which runs a tool between them, all under the client rules of
[ADR-0051](adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md)),
`testdata/enforce/` (the client cases, each with a negative control: a client
that breaks its rule must fail it, and the answer vectors: a status and a body
with the reading or the refusal a client must give, where a `may_refuse` vector
lets a client other than the Go reference refuse what the reference reads).

`go test ./internal/enforceclient/` runs every case and vector against a
receiver that answers from the files; the receiver in `adapters/enforce/`
([row below](#enforce-receiver)) runs the same contract.

An answer is read up to 262144 bytes, and each request ends at the client's
timeout at the latest. An answer of `101` ends the wait at once as a transport
error.
Whatever the client cannot read, reach or act on runs no tool.

A tool that failed with bytes that never left reports `ErrNotSent`, aborting
the call instead of completing it. The client looks for that value alone,
wrapped or joined with nothing else, across at most 1024 errors within its
timeout, asking no error whether it is `ErrNotSent`. A panic, loop or stall
while unwrapping leaves the call completed `UNKNOWN` once; that wait can delay
the complete by up to the timeout and leave the run abandoned near expiry. A
stack overflow while unwrapping ends the process.

The client cooperates: it proves nothing about a tool called without it, and a
plane reports its calls `decided, not enforced`. It is under `internal/`, so no
other module can import it; a tool outside this repository uses the
[Python](#python-client) or [TypeScript](#typescript-client) client or its own.
It speaks the receiver's `Enforcement API`, a format still `experimental`.

The client reads a tool's error before it sends `complete`. An `Unwrap` that
has not returned when the timeout passes goes on running in a goroutine of its
own, on the error value the caller now holds. If that `Unwrap` writes to the
error, for example to cache its cause, the caller's own use of the error at
the same time is a data race.

Promotion checklist:

- adversarial: `internal/enforceclient` `TestTheReferenceClientReadsTheAnswerVectors`; `internal/enforceclient` `TestAnExecuteTheClientCannotActOnSendsNothing`; `internal/enforceclient` `TestExactOnlyRefusesARewrittenExecute`; `internal/enforceclient` `TestOnlyAnErrorThatSaysNothingElseIsNotSent`; `internal/enforceclient` `TestAnErrorThatTurnsToNotSentLeavesAnOuterCallCompleted`
- bounds: `internal/enforceclient` `TestAnAnswerPastItsBoundIsNotRead`; `internal/enforceclient` `TestARequestIsBoundedByTheTimeout`; `internal/enforceclient` `TestAnAnswerThatSwitchesProtocolsEndsTheWait`; `internal/enforceclient` `TestNotSentIsLookedForInAtMost1024Errors`
- fail-closed: `internal/enforceclient` `TestTheReferenceClientPassesEveryCase`; `internal/enforceclient` `TestAPlaneThatServesAnotherVersionFailsClosedAndIsNamed`; `internal/enforceclient` `TestAToolErrorCannotKeepTheCallFromItsOneComplete`
- formats: n/a: owns no versioned format; the case and vector files under `testdata/enforce/` are read by test suites alone, and nothing shipped reads or writes them
- docs: [contracts](contracts.md#the-enforcement-api); [decide a tool of your own](guides/decide-a-tool-of-your-own.md)
- qualification: n/a: it speaks to this repository's own receiver and has no upstream outside it to qualify against
- limits: [enforcement API client](#enforce-client)

### python-client

`clients/python/` (`guardana_control.enforce`, a project of its own outside the
Go module: one synchronous call that admits, runs the tool only with the
authorized bytes and closes with one `complete` or one `abort`; the standard
library alone; answers read in the form the receiver writes, from a field table
`scripts/gen-pyschema.go` generates from the descriptors),
[ADR-0053](adr/0053-a-python-client-of-the-enforcement-api-in-this-repository.md),
[guides/decide-a-tool-of-your-own.md](guides/decide-a-tool-of-your-own.md).
`make check-python` runs every client case, every negative control and every
answer vector of `testdata/enforce/` on the two CPython versions pinned in
`scripts/tool-versions.env`, drives a real plane once, and builds and imports
the wheel.

`guardana_control.trail` is a second verifier. Run
`python -m guardana_control.trail verify --export <file>... --checkpoints <file> --plane <id>=<public-key-file>... --tenant <id> --project <id>`.
It uses the standard library alone. Its output and exit statuses match
`guardana-gateway trail verify` on every shared case on both pinned CPython
versions. It checks only part of the event schema. It was written from [trail
verification](spec/trail-verification.md).

It cooperates: a plane reports its calls `decided, not enforced`. No `asyncio`
entry point. The client converts times to plain UTC before comparing or sending
them, so it sees a clock set back across a change of zone. It never sends a
time that names no instant.
The client reads each `Result` member once before judging any, sends what it
judges and returns a plain `Result`. A result it cannot report is completed
`UNKNOWN`. It identifies what a tool raises or returns by its real type without
asking it. A tool's own member or time zone that loops holds the caller's thread.
The release workflow uploads the wheel and source archive to PyPI
by trusted publishing, and its dry run to TestPyPI;
`pip install guardana-control` installs it.

An interrupt that lands inside the client after the tool returns, before or
while the client sends the closing request, can lose that request
([backlog B61](backlog.md)). The receiver's sweep then records the run
abandoned. No tool runs twice. An interrupt raised by the tool or while the
client reads what the tool returns is completed. The client speaks the
receiver's `Enforcement API`, a format of [enforce-receiver](#enforce-receiver)
that is still `experimental`. If a tool wrongly returns a generator or a
coroutine, the client closes it. That close has no time bound of its own.
An exception group or `SystemExit` raised during the close leaves as itself
and carries no answer. A tool can still make the client abort a call in place
of completing it. The client takes an exception whose metaclass's `mro()`
lists `NotSent` for a `NotSent` even if the exception does not inherit from
it. The `Result` handed back to the caller carries the status the tool gave,
not the status the client sent. A status object that claims to equal every
status is completed `UNKNOWN`. The returned result still compares equal to
`SUCCESS`. The suite runs on the two pinned CPython versions, 3.11 and 3.14.
No version between them is run.

Promotion checklist:

- adversarial: `clients/python/tests/test_wire.py` `Refused.test_every_refusal`; `clients/python/tests/test_transport_framing.py` `Framing.test_a_framing_a_stricter_reader_refuses_is_no_answer`; `clients/python/tests/test_trail_hostile.py` `Signatures.test_only_the_pinned_keys_signature_under_its_own_id_holds`; `clients/python/tests/test_rules_nested.py` `Unasked.test_what_a_tool_raises_is_asked_nothing`; `clients/python/tests/test_rules_nested.py` `Unasked.test_an_exception_whose_class_cannot_be_asked_is_completed`; `clients/python/tests/test_rules_nested.py` `Unasked.test_what_a_tool_returns_is_asked_nothing`; `clients/python/tests/test_trail_cases.py` `SharedSet.test_every_case_gives_its_exit_verdicts_and_faults`
- bounds: `clients/python/tests/test_transport.py` `Transport.test_an_answer_at_the_bound_is_read_and_one_byte_past_it_is_not`; `clients/python/tests/test_transport.py` `Transport.test_the_timeout_bounds_a_whole_request_not_each_read`; `clients/python/tests/test_trail_bounds.py` `Files.test_a_file_at_the_bound_is_read_and_one_byte_more_is_not`; `clients/python/tests/test_rules_nested.py` `Nested.test_a_group_nested_past_the_bound_leaves_as_the_outer_calls_own`; `clients/python/tests/test_rules_running.py` `Running.test_a_confirmation_that_changes_is_held_to_its_bound_as_it_is_sent`; `clients/python/tests/test_rules_running.py` `Running.test_a_result_that_cannot_be_reported_is_completed_unknown`
- fail-closed: `clients/python/tests/test_rules_returning.py` `Returning.test_an_answer_the_client_cannot_act_on_sends_nothing`; `clients/python/tests/test_rules_expiring.py` `Expiring.test_the_tool_starts_only_before_the_expiry`; `clients/python/tests/test_rules_expiring.py` `Expiring.test_a_clock_set_back_is_seen_across_a_change_of_its_zone`; `clients/python/tests/test_rules_expiring.py` `Instants.test_a_time_that_names_no_instant_is_never_sent`; `clients/python/tests/test_transport.py` `Transport.test_a_socket_nothing_listens_on_is_no_answer`
- formats: Evidence export; Checkpoint export; Checkpoint anchor; Checkpoint envelope; Public key line
- docs: [decide a tool of your own](guides/decide-a-tool-of-your-own.md); [sign a plane's trail](guides/sign-a-planes-trail.md)
- qualification: n/a: every part it speaks to or reads is this repository's own, and it has no upstream outside it to qualify against
- limits: [Python client](#python-client)

### typescript-client

`clients/typescript/` (outside the Go module, beside `clients/python/`, no dependencies; computes `digest_v1`, the arguments hash and the approval binding; over the plane's Unix socket, one call admits, runs the tool on `EXECUTE` with only authorized bytes, and closes with one `complete` or `abort`). It also reads `notifier/v1alpha1` notice lines, naming the member a refusal names and refusing an unknown kind or source. `checkPost` checks one signed webhook post without keeping state: a secret of at least 32 bytes, `X-Notice-Timestamp` within 300 s of the caller's clock, one `v1=` HMAC-SHA256 signature compared in constant time, then the notice; the receiver drops a repeat by its notice id. The sensor module reads a source descriptor, derives the observation id the importer requires and builds `observation-records` lines from ended spans, refusing a line under the importer's reason names. The detector module builds `detector-batch/v1alpha1` DSSE envelopes for authority-signed descriptors, signed over the PAE, and refuses a batch under the importer's refusal names. It neither signs nor verifies descriptors. The stop-list judge checks `4.0` lists against `reaction-route/v1alpha4` routes and `3.0` lists against operator-signed `reaction-route/v1alpha3` routes through an operators voucher, with lifts and both floors. The incident reader reads `incident-package/v1alpha1` packages and states each input. [ADR-0098](adr/0098-a-typescript-client-checks-the-digest-and-the-enforcement-api-with-no-dependency.md).

On Node.js 24.19.0, `make check-typescript` runs every golden, number literal and refusal vector of `testdata/digest/`, every client case and answer vector of `testdata/enforce/`, every case of the sensor (43), notifier (55), detector (86), reaction (195) and incident (49) suites through the TypeScript runners, and the fold-table pin with three Unicode 17.0.0 code point sets pinned from Go. All five process ports are published with Go and TypeScript runners ([ADR-0099](adr/0099-process-ports-are-programs-held-to-published-suites.md)). `complete` reads each result member once into a copy it judges and sends; a result that throws as it is read is completed `UNKNOWN` once. A member that never returns when read holds the caller. What a tool throws is told apart without running its code. `make check-typescript-package` builds the npm package, installs the packed archive with no network and runs the client's test suite against its files; it publishes nothing, and the package is not published.

The client cooperates and enforces nothing. The agent's own process runs it,
and a plane reports its calls `decided, not enforced`. It speaks the
`Enforcement API`, a format of [enforce-receiver](#enforce-receiver) that is
still `experimental`. Other rows own the other formats it reads or writes,
all `experimental` too: the notifier's notice lines, the source descriptor
and observation records, the detector batch, the stop list, the reaction
route and its lift, and the incident package.
[reference/versions.md](reference/versions.md) names each format's owner.
The sensor module takes a source descriptor with `schema_version` `0.1`
alone and refuses any other version. The importer reads `0.1`, `0.2` and
`0.3`. A returned object whose `then` accessor throws a `NotSentError` still
aborts the call in place of completing it. The result handed back to the
caller carries the status the tool gave, not the status the client sent.
A status that is no declared name is completed `UNKNOWN`, and the copy
handed back still holds the tool's own string.

Promotion checklist:

- adversarial: `clients/typescript/test/digest.test.ts` `the arguments are refused for what a second reader would read otherwise`; `clients/typescript/test/webhook.test.ts` `a body changed in one byte does not verify`; `clients/typescript/test/ran.test.ts` `what a tool throws is never asked what it is`; `clients/typescript/test/ran.test.ts` `complete reads each member of a result once`
- bounds: `clients/typescript/test/client.test.ts` `an answer is read up to 262144 bytes and not one byte past`; `clients/typescript/test/client.test.ts` `an answer past the bound is refused for its size, not waited for`; `clients/typescript/test/client.test.ts` `a request is bounded by the timeout`; `clients/typescript/test/client.test.ts` `the timeout bounds a whole answer, not each part of it`; `clients/typescript/test/ran.test.ts` `a confirmation is held to 1024 bytes of UTF-8 before anything writes it`; `clients/typescript/test/webhook.test.ts` `a secret under 32 bytes is refused before anything else, and 32 bytes are enough`; `clients/typescript/test/webhook.test.ts` `the window holds to the millisecond on both sides of the receiver's clock`; `clients/typescript/test/detector.test.ts` `detector: the largest finding the record's bounds allow is signed, and a 33rd reference is refused`; `clients/typescript/test/reaction.test.ts` `reaction: a stop is active until its expiry and not at it`; `clients/typescript/test/incident.test.ts` `incident: a package of the most lines is read, and one line more is refused`
- fail-closed: `clients/typescript/test/expiry.test.ts` `an EXECUTE whose expiry is absent or no time is malformed and sends nothing`; `clients/typescript/test/version.test.ts` `a plane that serves another version fails the call closed and is named`; `clients/typescript/test/ran.test.ts` `a result that throws as complete reads it is completed UNKNOWN once`
- formats: Signed envelope
- docs: [decide a tool of your own](guides/decide-a-tool-of-your-own.md); [notices](reference/notices.md); [detectors](reference/detectors.md); [incident packages](reference/incident.md)
- qualification: n/a: every part it speaks to or reads is this repository's own, and it has no upstream outside it to qualify against
- limits: [TypeScript client](#typescript-client)

### enforce-receiver

- `adapters/enforce/` (`admit`, `complete` and `abort` on a Unix socket created
  `0600` in a directory only the plane's account may enter, both checked again
  after the bind, with a lock beside it that refuses a second plane on the
  socket while the first listens,
  [ADR-0054](adr/0054-the-enforcement-receiver-holds-a-lock-beside-its-socket.md);
  each envelope built from the run token and the operator's table of tools,
  never from what the client says about the call; single-use 128-bit handles
  that expire and are abandoned by a sweep; a bound on the executions one run
  holds open; a rewrite that moves the decided resource, and in every mode a
  call whose envelope the contract refuses for anything but an unnamed tool,
  both blocked by the pipeline before anything is handed out, `admit`
  answered `BLOCK`; a `complete` whose `resultHash` is not
  `sha256:` and 64 lower-case hex digits, refused as malformed)
- `internal/adapterkit/` and `internal/classify/` (shared with `adapters/mcp/`)
- `testdata/enforce/receiver/` (the receiver cases, each with a negative
  control)
- [ADR-0051](adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md)

`go test ./adapters/enforce/` runs every receiver case against the adapter in
front of an in-process plane. `guardana-gateway run` serves it under
`listener.kind: enforce_api` with the operator's `tools` table, sweeps expired
handles beside the plane's other readers, abandons every open execution when it
stops, before the spool drains, and counts its handles and refusals under
`enforce` in `/healthz`; `doctor` checks such a plane without reaching an
upstream; an end-to-end test in `cmd/guardana-gateway/` drives a cooperating and
a defecting client under one policy,
[guides/decide-a-tool-of-your-own.md](guides/decide-a-tool-of-your-own.md).

It declares `Cooperative`: the client sends the bytes, so nothing proves it
obeyed. The socket checks read mode bits, not darwin access control lists, and
cover the socket's directory, not the directories above it: an account that may
write one of those can move the socket's directory aside.
Policy sees the configured principal in the enforcement API's action
envelope. The plane has no vouched caller principal for pause or stop
matching. A pause of any principal pauses every call. Any active principal
stop of the plane's tenant blocks every call with `INDETERMINATE` and
`STOP_STATE_UNAVAILABLE`. `doctor` reports this on its `listener.authenticator`
line.

### hook-bridge

`internal/hookbridge/` and `guardana-control hook`
([ADR-0056](adr/0056-a-coding-runtimes-hooks-reach-the-plane-through-one-bridge.md),
[extending/runtime-profiles.md](extending/runtime-profiles.md)): a runtime's
tool hooks admit each call through the enforcement API and report it by value;
the admit only restricts (silence or a block status), authorized bytes other
than the proposed ones or an obligation left for the bridge to apply are denied,
a held call is denied with its approval named. One built-in profile,
[for one runtime](reference/claude-code-hooks.md), decided with failure gaps,
takes fixtures from the runtime's documentation and runs them through the
bridge against a plane in `make test`. Its `qualification/` directory holds
headless results against a plane on two releases; the disabled-hooks case on
`2.1.310` is `unknown` because the run lacked a positive control.

The second built-in profile, [Codex CLI hooks](reference/codex-cli-hooks.md),
is `hook-profile/v1alpha2`, decided, with failure gaps, and has run on no
release with no `qualification/` directory. Hand-built fixtures from published
input schemas run through the bridge against a plane in `make test`, testing
the bridge, not the runtime. That runtime's completion reports no outcome, so
every completed call is recorded with an unknown outcome. Its patch tool is
classed `EXECUTE` because no file path reaches policy, so a `WRITE` rule never
sees a patch. Each profile's page lists its gaps.

### connect-filesystem

`examples/connect-a-filesystem-server/`,
[guides/connect-an-existing-mcp-setup.md](guides/connect-an-existing-mcp-setup.md).
The profile classifies the 14 tools of `@modelcontextprotocol/server-filesystem`
2026.8.31 under the approval-for-writes pack; a run by hand takes it end to end,
over HTTP and over stdio, with the MCP inspector's command line as the client. A
test loads it; its fingerprints match the tool definitions that version lists,
and a definition another version changes is unclassified.
`make check-mcp-client`, the CI job "External MCP client"
([ADR-0057](adr/0057-an-external-mcp-client-runs-the-guide-on-every-pull-request.md)),
runs the guide with that version from the example's lockfile and the MCP
project's Python SDK 1.30.0. Every case runs twice: over HTTP, and over stdio
with the plane started as the client's own child. The listing holds the 14
classified tools. An allowed read returns; a read the server itself refuses
comes back as the server's error. A write naming no resource and a rejected
write are blocked. A held write runs once after approval and cannot reuse it.
The trail's report is read. No policy `DENY` is exercised.
Over HTTP the check uses `setup discover`, `plan`
and `apply` to point the client's project file at the plane, makes its calls
through the changed file, runs `setup verify` and restores the original file
byte for byte with `setup undo`, while over stdio it uses no `setup`.

The three-user trial `docs/backlog.md` asks of B06 has not run.

### mcp-config-preview

`internal/mcpsetup/`, `cmd/guardana-control/setup*.go`,
[reference/mcp-setup.md](reference/mcp-setup.md),
[reference/mcp-clients.md](reference/mcp-clients.md),
[guides/connect-an-existing-mcp-setup.md](guides/connect-an-existing-mcp-setup.md),
[ADR-0113](adr/0113-a-clients-file-is-changed-by-a-plan-one-server-entry-at-a-time.md),
[backlog B23](backlog.md).

`setup discover` lists the MCP servers in three agent clients' files.
`setup plan` plans a change to one server's entry. Both write nothing and
start nothing. `setup apply` first makes a backup only the owner can read,
then changes that entry and keeps every other byte of the file. If killed,
`apply` leaves the old file or the new one. A second `apply` writes nothing.
`setup undo` puts the file back but refuses a file edited after the change.
No command prints a credential from a client's file.

`setup verify` sends no call. From an evidence export it counts a call that was
allowed and ran and one to a tool classified as changing something, refused or
held, both under a mode that enforces.

`apply` changes only one agent client's project file and routes to a plane with
exactly one upstream and no `runs.dir`. No agent client has been run against
it. The evidence names the principal but does not say which program made the
call. `setup verify` names a cut-short export as a gap and can still report
`shown`. See [mcp-setup.md, Limits](reference/mcp-setup.md#limits) for the
other limits. No new user has tried `setup`. B23 asks for three.

### tool-definition-review

[backlog B25](backlog.md),
[adoption requirements](adoption-and-incident-workflows.md#b25-review-tool-definition-changes);
the gateway already binds classification to fingerprints, but no change report
or review workflow is built.

### a2a-adapter

`adapters/`.

### framework-clients

a client in another language under `clients/`, as
[ADR-0053](adr/0053-a-python-client-of-the-enforcement-api-in-this-repository.md)
lays out; for framework SDKs, the maintainer chose LangGraph as the one
framework integration of [backlog B11](backlog.md), still `planned` with
nothing built ([ROADMAP.md](../ROADMAP.md)).

### chat-mail-notifiers

`cmd/guardana-notifier/`, `adapters/notifier/`, `internal/notifiersuite/`
with `scripts/check-notifier.go`,
[reference/notifiers.md](reference/notifiers.md),
[guides/send-notices-to-chat-or-mail.md](guides/send-notices-to-chat-or-mail.md),
ADR-0112.

`notify --format notice` starts `guardana-notifier` once per notice. It exits
`0` when the service took the message, `1` when it was tried and is not known
to be taken, `2` when nothing was sent. `notify` marks a notice on `0` alone.

On every platform a release builds for, the binary links none of the packages
that file, sign or judge an approval's answer, or that pause or stop a run, and
the gateway links no notifier.

Under two real accounts, `notify --held` for each of the three services is
refused as the plane's account and sends nothing; as the operator's it sends
the finding and the held call, the approvals directory keeps its bytes, modes
and owners, and the call is still pending. The test is listed for the CI job
"Two accounts".

Its limits are in [Limits](reference/notifiers.md#limits).

Blocks promotion: `qualification`: no run against Slack, Microsoft Teams or a mail provider is recorded; `formats`: it reads `notifier/v1alpha1`, an `experimental` format whose owner stays [run-supervision](#run-supervision).

### more-channels

channels `adapters/`,
[ADR-0039](adr/0039-many-channels-into-one-core.md).

### evidence-chain

`internal/evidence/`, with the order check and the quoting rule in
`internal/trailchain/`. Builder, chain validation and a JSONL codec. A `Sink`
seam and a memory sink for tests; the package itself reads no clock and touches
no file, and the spool that writes disk implements the seam from
`internal/spool/`.
The plane links events within each chain by hashing the previous evidence
line (`prev_event_digest`). When configured, the plane signs checkpoints
([Sign a plane's trail](guides/sign-a-planes-trail.md)).
The links alone show nothing against whoever can rewrite a trail, who can link
it again. [Signed checkpoints](#trail-checkpoints) say what a signature
adds and what it leaves out.

Promotion checklist:

- adversarial: `internal/evidence` `TestValidateChainDoesNotLaunderADefectBehindAKindItCannotPlace`; `internal/evidence` `TestSealRefusesAnEventItCannotLinkTruly`
- bounds: `internal/evidence` `TestDecodeLineLengthBoundary`; `internal/evidence` `TestNewBuilderBoundsEachIdentifierAtMaxStringBytes`
- fail-closed: `internal/evidence` `TestValidateChainIsIndeterminateForAKindItCannotPlace`; `internal/evidence` `TestValidateChainRefusesAnEmptySequence`
- formats: n/a: owns no versioned format
- docs: [evidence and the spool](concepts/evidence-and-the-spool.md); [trail verification](spec/trail-verification.md)
- qualification: n/a: no qualification run applies here
- limits: [evidence chain](#evidence-chain)

### trail-checkpoints

`internal/checkpointer/`, `internal/checkpointfile/`, `internal/checkpointlog/`,
`internal/evidence/checkpoint/` and `clients/python/src/guardana_control/trail/`.
`internal/checkpointkey/` reads the plane's checkpoint key and
`cmd/guardana-gateway` holds `trail checkpoints`, `trail anchor` and
`trail verify`. Both verifiers run the adversarial cases in
`testdata/trail-verify/`. See [sign a plane's
trail](guides/sign-a-planes-trail.md).

`guardana-gateway trail verify` checks evidence exports against signed
checkpoints ([trail verification](spec/trail-verification.md)). Anyone with
the plane's public key can detect alteration, deletion or reordering of an
event a signed checkpoint seals. The claim excludes events the plane never
wrote or wrote falsely, events after the newest checkpoint, and tampering by
whoever controls the plane host and its key
([ADR-0096](
adr/0096-the-trail-is-hash-linked-and-sealed-by-signed-checkpoints.md)).
Without an anchor it also excludes removal of the newest checkpoints together
with the events after them. `guardana-gateway trail anchor` writes an anchor
of the checkpoint log for the planes named, from the envelopes their keys
verify, and `trail verify --anchor` holds an export to it. An anchor copied
off the collector host before a change vouches for the anchored checkpoint
and for every checkpoint between it and the export's newest, and for the
events they seal: removing or rolling them back reads `contradicted`. Below
the anchored sequence the unsigned prune markers decide, exactly as without
an anchor. A head those markers declare pruned is not covered at either
sequence: an anchored sequence inside it reads `not_checkable`, and the
checkpoints below the anchored one read as pruned. When the export holds
checkpoints of the plane but its lowest lies above checkpoints the anchor's
log held past its prune mark, `trail verify` names those, pruned or removed,
without changing a verdict; a gap above the lowest is the chain's to report.
The anchor cannot show the removal of checkpoints after the anchored
sequence together with the events after them, and it shows nothing against
whoever holds the plane host and its key: checkpoints signed after a
compromise anchor the fake.

The bounds are in [trail verification](spec/trail-verification.md#bounds). One
run takes at most 100,000 checkpoints and 1,000,000 events, so a longer log is
not verified whole in one run. The totals for events, requests and seals are
tested at small limits, never at those values. [Known
limits](spec/trail-verification.md#known-limits) lists what the unsigned
`pruned_before` markers and query let a deletion read as. A collector drops a
second checkpoint at a sequence it pruned, so a fork there is not kept. A
plane whose own log refuses a sequence below its prune mark signs again only
after `state restore` or under a new `plane_id`. The Python verifier checks only
part of the event schema, and its evidence is its own suite under
`make check-python`: the checklist below resolves Go tests only.

Promotion checklist:

- adversarial: `internal/evidence/checkpoint` `TestAnEventAlteredWithItsLinksRecomputedIsAltered`; `internal/evidence/checkpoint` `TestACheckpointSignedWithAnotherKeyIsABadSignature`; `internal/checkpointfile` `TestAnAnchorReaderRefusesEachDeparture`; `internal/checkpointkey` `TestAnythingButOneSeedLineIsRefused`; `cmd/guardana-gateway` `TestTrailVerifyGivesEveryCaseItsVerdicts`
- bounds: `internal/evidence/checkpoint` `TestDecodeHoldsThePayloadBound`; `internal/evidence/checkpoint` `TestTheSealBoundIsTheMostThatFitALine`; `internal/evidence/checkpoint` `TestEveryTotalHoldsAtItsLimitAndRefusesOneMore`; `internal/evidence/checkpoint` `TestTheDefaultLimitsAreTheConstants`; `internal/evidence/checkpoint` `TestTheDefaultLimitsHoldWhereTheyAreCheapToReach`; `internal/checkpointer` `TestSealsPastTheBoundTakeAnotherCheckpoint`; `internal/checkpointfile` `TestParseEnvelopeHoldsTheKeyIDBound`; `internal/checkpointfile` `TestTheCheckpointExportReaderHoldsItsLineBound`; `internal/checkpointfile` `TestTheCheckpointExportReaderHoldsTheLogBound`; `internal/checkpointfile` `TestAnAnchorPastItsByteBoundIsRefused`; `internal/checkpointfile` `TestTheFileBoundsAreTheNumbersStated`; `internal/checkpointfile` `TestAnAnchorPlaneHoldsAtMost16Envelopes`; `internal/checkpointlog` `TestTheNewestIsHeldToItsBounds`; `internal/checkpointlog` `TestAnExportLimitIsBounded`; `cmd/guardana-gateway` `TestTrailVerifyHoldsEachBoundAndRefusesOneMore`
- fail-closed: `internal/checkpointer` `TestASignatureOrAFloorThatFailsMarksTheIntegrityUnknown`; `internal/checkpointlog` `TestAPruneRecordThatCannotBeReadRefusesTheOpen`; `cmd/guardana-gateway` `TestTrailVerifyRefusesInputItCannotJudge`
- formats: Checkpoint export; Checkpoint anchor; Checkpoint envelope; Checkpoint key file
- docs: [sign a plane's trail](guides/sign-a-planes-trail.md); [trail verification](spec/trail-verification.md)
- qualification: n/a: it signs and verifies this repository's own trail and has no upstream outside it to qualify against
- limits: [trail checkpoints](#trail-checkpoints)

### evidence-spool

`internal/spool/` (segmented log with CRC32C per record, fsync policy, a budget
with a reservation per open trail, a quarantine for what a collector refuses, an
exclusive directory lock on a directory only the plane's account owns and
writes, segments opened for append without following a link and refused when
another account owns them or the group or others may write them, recovery that
cuts a torn tail and refuses damage before it; under interval fsync it cuts the
last segment at its first record that does not check), the `Sink` seam in
`internal/evidence/` with a memory sink for tests,
[ADR-0014](adr/0014-evidence-spool-and-sinks.md).

A segment of a form this release does not read is refused by name, and nothing
is changed. A start forces every segment it read and the directory to disk; a
start that cannot is refused.

Its own tests and a crash-safety property cover it, and `cmd/guardana-gateway`
wires it as the plane's sink. `spool.Inspect` reads a spool without changing it,
reporting a torn tail and a holder; `doctor` alone reads through it and writes
no probe, and every command the two binaries mark as inspecting is tested over a
crash-damaged tree, alone and beside live writers, to leave bytes, modes,
modification times, link counts and owners as they were.

`guardana-gateway spool drain` moves the quarantine into a new owner-only file,
synced before the quarantine is emptied, and is refused while a plane holds the
spool.

Under interval fsync a power loss takes what was written since the last tick.
The start's promise holds on a disk that keeps what it reported synced. On a
disk that does not, three losses described in [evidence and the
spool](concepts/evidence-and-the-spool.md) end in `ErrCorrupt`. A kill after
an acknowledgement sends the whole segment again. Delivery is at least once
([crash points](reference/crash-points.md)). The quarantine counts against the
spool's budget until `spool drain`, which needs the plane stopped. Only an
append refused because its trail already holds a reservation logs the trail's
ids with `%+v`. The plane mints the ids on the MCP path and a contract
identifier refuses control characters; that is read from the code, and no test
checks what the log line prints. The two-account job hands the spool whole and
then each file in it alone to a third account, and the plane does not start. A
seam sets the owner in the package's own tests. The tests did not cut power,
use a disk that lies about a sync or run an older release over a segment of
another form.

Promotion checklist:

- adversarial: `internal/spool` `TestABitFlipBeforeTheLastSegmentIsCorruption`; `internal/spool` `TestASegmentWithASecondNameIsNotOpened`; `internal/spool` `TestAFileOfAnotherAccountIsRefused`; `internal/spool` `TestATailThatCostsTooMuchToReadIsCorruption`; `internal/spool` `TestASegmentOfAnotherFormIsRefusedByName`; `internal/spool` `TestANameThatIsNoSegmentsIsNotCalledAForm`; `internal/spool` `TestAnEvidenceDirectoryOthersCanWriteIsRefused`; `internal/spool` `TestAnEvidenceDirectoryAnotherAccountOwnsIsRefused`; `internal/spool` `TestALinkAtTheFirstSegmentIsNeverWrittenThrough`; `internal/spool` `TestALinkAtTheLastSegmentIsNeverWrittenThrough`; `internal/spool` `TestTheSegmentOpenRefusesALink`; `internal/spool` `TestAFileOthersCanWriteIsRefused`; `internal/spool` `TestInspectNamesTheTornTailsAndCutsNeither`; `internal/spool` `TestInspectWhileASpoolHoldsTheDirectory`
- bounds: `internal/spool` `TestTheLongestLineIsARecordAndOneByteMoreIsNot`; `internal/spool` `TestASegmentRollsOneByteShortOfTwoRecords`; `internal/spool` `TestTheBudgetCountsBytesOnDisk`; `internal/spool` `TestTheReservationIsPartOfTheBudget`; `internal/spool` `TestTheDefaultReserveIs64KiB`; `internal/spool` `TestTheDefaultCeilingIs1024OpenTrails`; `internal/spool` `TestMaxOpenTrailsBoundsWhatTheReservationsLockAway`; `internal/spool` `TestATailIsSearchedForExactly8MiB`; `internal/spool` `TestTheQuarantineTakesNoMoreThanTheAcknowledgementReleases`
- fail-closed: `internal/spool` `TestASyncFailureUnderTheTimerRefusesEverything`; `internal/spool` `TestACutThatCannotBeForcedToDiskBreaksTheSpool`; `internal/spool` `TestAStartThatCannotForceAFileToDiskIsRefused`; `internal/spool` `TestAStartThatCannotForceAnEarlierSegmentIsRefused`; `internal/spool` `TestARemovalThatCannotBeForcedToDiskIsReported`; `internal/spool` `TestZeroValueRefusesEverything`; `cmd/guardana-gateway` `TestAFullSpoolBlocksCallsUntilTheCollectorDrainsIt`; `internal/spool` `TestOneSpoolPerDirectory`; `internal/spool` `TestUnderTheTimerTheLastSegmentEndsAtTheFirstRecordThatDoesNotCheck`; `internal/spool` `TestATornWriteEndsTheLog`; `internal/spool` `TestADrainMovesTheQuarantineIntoAFileOfItsOwnersAlone`; `internal/spool` `TestADrainStoppedBeforeTheTruncateLosesNothing`; `internal/spool` `TestADrainIsRefusedWhileASpoolIsOpen`
- formats: Evidence spool frames
- docs: [evidence and the spool](concepts/evidence-and-the-spool.md); [crash points](reference/crash-points.md); [failure modes](reference/failure-modes.md)
- qualification: n/a: it stores this repository's own evidence and has no upstream outside it to qualify against
- limits: [evidence spool](#evidence-spool)

### otel-export

`adapters/otel/`, OTLP logs over HTTP in the protocol's JSON encoding on the
standard library, pinned by a golden in `testdata/otlp/`,
[ADR-0014](adr/0014-evidence-spool-and-sinks.md),
[ADR-0080](adr/0080-evidence-leaves-a-plane-over-a-unix-socket-or-tls.md). It
acknowledges a `200` or `202` whose body is empty or is the protocol's own
answer read strictly, follows no redirect,
refuses a plaintext `http` endpoint, writes to a `unix:///path` endpoint only
once the socket's peer is `export.collector_uid`, retries everything else,
quarantines what a collector refuses, and drains one run at a time;
`cmd/guardana-gateway` runs it.

`adapters/otel/qualification/` holds `qualify.sh`, eight cases and a harness
against OpenTelemetry Collector Contrib `0.167.0`. It drives the exporter over
a real spool over loopback TLS, with authorities made for the run, and compares
what the collector wrote with the spool's lines byte for byte. The result is
tracked in `adapters/otel/qualification/otelcol-contrib-0.167.0.json`. It names
the commit, the case set's digest and the verdict for each of the eight cases.
The run qualifies the adapter over loopback TLS on macOS on arm64 alone. No
plane or plane configuration ran, and no other collector or version was run.

Delivery is at least once. A request can arrive twice, with the same
`event_id` for each record in both copies. If a collector accepts a request
but drops one record, the exporter quarantines the whole request. It retries
every answer but an acceptance or a `400`, `413` or `422`, a `404` included,
without limit until the spool fills. It does not read `Retry-After`. It sends
logs only, as uncompressed JSON. It checks an `https` endpoint against the
system's certificate roots. No setting names a private root. The exporter's
HTTP client follows the environment's proxy settings; that is read from the
code and was not exercised. An empty `200` or `202` from whatever answers in
the collector's place releases the records from the spool, so the endpoint is
`https` or a unix socket whose peer is checked. The exporter sends checkpoint
records in the same request form, and a collector that keeps no checkpoints
refuses them ([reading older files](reference/reading-older-files.md)).

Promotion checklist:

- adversarial: `adapters/otel` `TestOnlyTheProtocolsAnswerAccepts`; `adapters/otel` `TestAnAnswerIsTheProtocolsOrItIsNotAnAnswer`; `adapters/otel` `TestARedirectIsNeverFollowed`; `adapters/otel` `TestAUnixCollectorsRedirectIsNotFollowed`; `adapters/otel` `TestACollectorOfAnotherAccountIsSentNothing`; `adapters/otel` `TestAPlaintextCollectorIsRefused`; `adapters/otel` `TestTheExportersOwnClientSendsNothingToAnUntrustedCollector`; `adapters/otel` `TestLogsNeverCarryWhatTheCollectorEchoes`; `adapters/otel` `TestLogsNeverCarryTheEndpointsSecrets`; `adapters/otel` `TestEveryRefusalHasItsInput`; `adapters/otel` `TestAReceiverReadsOneRecordTypeARequest`; `adapters/otel` `TestAUnixCollectorOfThisAccountReceivesTheRecords`
- bounds: `adapters/otel` `TestARequestHoldsAtMostMaxBatchRecords`; `adapters/otel` `TestInFlightBoundsTheUnacknowledgedRequests`; `adapters/otel` `TestTheWaitBetweenRetriesDoublesToItsBound`; `adapters/otel` `TestATimeoutIsRetried`; `adapters/otel` `TestOnlyTheProtocolsAnswerAccepts`; `adapters/otel` `TestARefusedRecordIsIsolatedAndQuarantined`
- fail-closed: `adapters/otel` `TestNoAnswerButAcceptancePassesARecordOver`; `adapters/otel` `TestAQuarantineThatFailsIsNotDelivered`; `adapters/otel` `TestNothingIsAcknowledgedPastABatchNotDelivered`; `adapters/otel` `TestAcknowledgementStopsAtTheFirstBatchNotDelivered`; `adapters/otel` `TestAPartialSuccessQuarantinesTheWholeRequest`; `adapters/otel` `TestAReadErrorMidBatchLosesNothing`; `adapters/otel` `TestOneRunDrainsOneReader`; `adapters/otel` `TestZeroValueAndBadOptionsRefuse`
- formats: OTLP logs request
- docs: [evidence and the spool](concepts/evidence-and-the-spool.md); [configuration](reference/configuration.md); [threat model](concepts/threat-model.md); [failure modes](reference/failure-modes.md)
- qualification: `adapters/otel/qualification/otelcol-contrib-0.167.0.json`
- limits: [OpenTelemetry export](#otel-export)

### trail-collector

- `adapters/otel/` also reads what the exporter sends, strictly, answers only
  after the records are synced, and refuses 401 a request without the
  collector's bearer credential
- `internal/recordlog/` declares the port: `Log` appends, seals, prunes, reads
  back the lines it wrote and counts its statistics; `Reader` reads the
  manifest and opens segments without a lock, and says whether a writer holds
  the log as held, free or unknown, unknown never read as free.
- `internal/segmentlog/` is its one kind, `segments`: it keeps a directory of
  segments bound to one tenant and project, sealed at a byte bound, refused
  past a log bound, pruned only by an operator with a tombstone first, and
  completed or refused after a crash.
- `internal/trailfile/` writes each live segment under an exclusive lock,
  refuses another project's event, cuts a torn last line at open, and reads a
  file or every segment back with each trail's chain checked; `trail segments`
  prints the log's statistics; `guardana-gateway collect` (a unix socket,
  `--tenant`, `--project`, `--credential-file`), `trail`, `trail segments` and
  `prune` in `cmd/guardana-gateway/` with their tests
- `guardana-gateway log backup` and `log restore`
  ([guides/back-up-and-restore-a-log.md](guides/back-up-and-restore-a-log.md),
  [ADR-0092](adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md))
  copy a stopped segment log of any kind (among them a trail, an observation
  log, a findings log, a detector-findings log and a reviews log) into a new
  directory and back, checking the copy byte for byte against what was read
  and against the manifest. The check does not judge the records in the log.
  The observation and findings logs' own rows stay `experimental`.
  Restore seals the live segment so a cursor taken after the backup is
  refused, and renames without replacing; only `trail verify` detects trail
  tampering at rest, and only for events a signed checkpoint seals.
- [guides/watch-a-plane-without-a-collector.md](guides/watch-a-plane-without-a-collector.md)
- [ADR-0020](adr/0020-a-trail-and-counters-without-a-collector.md)
- [ADR-0072](adr/0072-the-collector-keeps-bounded-segments-of-one-project-behind-a-credential.md)

A trail is at least once, its check proves each chain's shape, not its
integrity, and the token goes only to a socket peer of `export.collector_uid`,
or over `https` to whoever holds a certificate the system trusts for the
collector's name. `collect` and `prune` refuse a trail directory that is a
link or whose parent another account than theirs or root may replace a name
in, and `collect` answers a repeat of records it holds only once it has read
each one's line back.

A reader of the log judges neither a segment's owner nor its mode and takes
a change of the same length inside a middle line of a sealed segment
([ADR-0072](adr/0072-the-collector-keeps-bounded-segments-of-one-project-behind-a-credential.md),
[threat model](concepts/threat-model.md)). Plain `trail` never compares
`prev_event_digest` ([B63](backlog.md)). The two-account job hands the
collector's trail and checkpoint directories and each file in either, live
and sealed segments included, to another account. The collector refuses them
and leaves them unchanged. What [B52](backlog.md) leaves open is the reader's
side. A writer that opens a log directory lists its names before it reads the
manifest. Beside a manifest of another major, the refusal names a file no
writer of this build leaves in place of the version, and the writer removes
a leftover temporary file before it judges the version ([B68](backlog.md)).
Whoever can read the credential
can write evidence. An event sent again after a prune has removed it is
written again. At 10,000 sealed segments the collector answers a request
`503` until a prune. It reads only what this repository's exporter sends
([watch a plane without a collector](guides/watch-a-plane-without-a-collector.md)).
A restored log's `sealed_at` comes from the restore's clock
([back up and restore a log](guides/back-up-and-restore-a-log.md)).
On stop, `collect` waits up to ten seconds for a request in flight.

Promotion checklist:

- adversarial: `adapters/otel` `TestARequestWithoutTheCredentialIsRefusedBeforeItIsRead`; `adapters/otel` `TestEveryRefusalHasItsInput`; `adapters/otel` `TestAReceivedPreviewIsRefusedNotKept`; `adapters/otel` `TestAMisspelledLineIsRefusedOverTheWire`; `adapters/otel` `TestABodyIsOneEvidenceLine`; `internal/trailfile` `TestALogTakesOnlyItsTenantsAndProjectsEvents`; `internal/trailfile` `TestARepeatWhoseSealedLineWasRewrittenIsRefused`; `internal/trailfile` `TestAnIdWithOtherContentIsRefused`; `internal/trailfile` `TestOpenRefusesWhatAnotherCouldWrite`; `internal/segmentlog` `TestAManifestThatDisagreesWithItsFilesIsRefused`; `internal/segmentlog` `TestAManifestNotSpelledAsWrittenIsRefused`; `internal/segmentlog` `TestAPrunedSegmentBackWithOtherBytesIsRefused`; `internal/segmentlog` `TestADirectoryAnotherCouldWriteIsRefused`; `internal/segmentlog` `TestABackupChangedBeforeItsCheckIsRefusedAndRemoved`; `internal/segmentlog` `TestARestoreChangedBeforeItsCheckLeavesTheDirectoryAbsent`; `internal/segmentlog` `TestARenameNeverReplacesADirectoryMadeAtItsName`; `internal/segmentlog` `TestADirectoryThatIsALinkIsRefused`; `internal/segmentlog` `TestAParentTheGroupOrOthersMayWriteIsRefused`; `internal/segmentlog` `TestAParentOfAnotherAccountIsRefused`; `cmd/guardana-gateway` `TestARestoredLogKeepsTheRulesOfTheLogBackedUp`; `cmd/guardana-gateway` `TestPruneRefusesATrailDirectoryThatIsALink`
- bounds: `adapters/otel` `TestTheRequestBound`; `adapters/otel` `TestTheReceiverStopsReadingAtTheBound`; `adapters/otel` `TestTheWorstRecordFitsInOneRequest`; `adapters/otel` `TestAReceiverRequiresACredential`; `adapters/otel` `TestRequestsWithoutTheCredentialAreLoggedAtABoundedRate`; `internal/trailfile` `TestTheBoundsOfARead`; `internal/trailfile` `TestATailLongerThanAnyLineIsDamage`; `internal/segmentlog` `TestOpenHoldsTheBoundsToEachOther`; `internal/segmentlog` `TestALiveSegmentIsSealedBeforeItWouldPassItsBound`; `internal/segmentlog` `TestTheBudgetRefusesAndPrunesNothing`; `internal/segmentlog` `TestAPruneLiftsTheCapOnSegments`; `internal/segmentlog` `TestASealAtTheCapOfSealedSegmentsWaitsForAPrune`; `internal/segmentlog` `TestTheManifestByteBoundIsTheOneNamed`; `cmd/guardana-gateway` `TestAStopIsBoundedByATrailAnAppendHolds`
- fail-closed: `adapters/otel` `TestASinkThatFailsReleasesNothing`; `adapters/otel` `TestABodyThatCannotBeReadIsAnswered503`; `adapters/otel` `TestAReceiverNeedsASink`; `internal/trailfile` `TestAFailedSyncReleasesNothing`; `internal/trailfile` `TestAWriterThatCannotCutBackTakesNoMore`; `internal/trailfile` `TestARefusedRepeatFailsTheLogUntilItOpensAgain`; `internal/trailfile` `TestAHoldingOfUnknownIsNeverReadAsFree`; `internal/segmentlog` `TestAHoldingThatCannotBeAskedIsUnknown`; `internal/segmentlog` `TestAManifestReplaceThatFailedAfterItsRenameFailsTheLog`; `internal/segmentlog` `TestARestoreOfATornSourceIsRefused`; `internal/segmentlog` `TestACollectorOverAFullTrailAnswers503AndReleasesNothing`
- formats: Segment manifest
- docs: [watch a plane without a collector](guides/watch-a-plane-without-a-collector.md); [back up and restore a log](guides/back-up-and-restore-a-log.md); [threat model](concepts/threat-model.md); [crash points](reference/crash-points.md)
- qualification: n/a: it receives only what this repository's exporter sends and has no upstream outside it to qualify against
- limits: [collector and trail segments](#trail-collector)

### evidence-export

`internal/trailfile/` (`Export`), `internal/lineexport/` (the cursor and the
read side a JSON Lines export shares), `guardana-gateway trail export`,
[ADR-0035](adr/0035-a-versioned-evidence-export-and-a-bounded-query.md),
[guides/read-the-evidence-from-a-program.md](guides/read-the-evidence-from-a-program.md).
Writes the events of a trail file, or of one segment at a time with
`end_reached` at the log's end, to standard output in the versioned format `1.1`
of [contracts.md](contracts.md#the-evidence-export), whose header counts the
segments pruned before the one exported, which coverage refuses as whole: a
header, each event's line as the file holds it, a record for every line it
cannot read or that repeats an event id, and a trailer; resumes after a cursor
checked against the file's content; filters by request, run, tenant, project and
kind; exits 1 on any gap.

Each event's schema major is checked where evidence is read for a verdict, and
the collector refuses an event of another major. `examples/evidence-report`, a
Go module of its own
([ADR-0037](adr/0037-an-evidence-consumer-in-a-module-of-its-own.md)), rebuilds
each call's lifecycle from an export with the generated contract package alone,
shows the plane's own block beside the kernel's decision, with `-state DIR`
follows a trail export after export, onto each next segment and raises local
alerts that a repeated delivery, a gap or its own outage neither loses nor
repeats, reports a broken chain as unknown and an unfinished one as open, and a
run that timed out or whose outcome is unknown as uncertain, exiting 1 on any of
them.

An export takes a `--limit` of 1 to 100,000 records and, with `--max-bytes`,
stops before the line that would cross it; `cmd/guardana-gateway` runs it.

The export reads what the collector wrote: a record the plane's spool
quarantined never appears. Duplicates and conflicts are found within one export
only, by event id alone, so in a file holding several tenants two of them using
one id read as a conflict, and a gap record names no tenant. A line changed
between a cursor's two is not seen; [signed checkpoints](#trail-checkpoints)
show that. Without `--max-bytes`, an export whose filters match little reads the
whole file or segment. `coverage` and `trail verify` refuse a header longer than
their line bound, which enough filter values make.

Promotion checklist:

- adversarial: `internal/trailfile` `TestACursorThatCannotNameALineHereIsRefused`; `internal/trailfile` `TestAnExpiredOrForeignCursorIsRefused`; `internal/lineexport` `TestACursorHoldsOnlyWhereItWasTaken`
- bounds: `internal/trailfile` `TestTheLimitsBounds`; `internal/trailfile` `TestTheByteBoundStopsBeforeTheLineThatCrossesIt`; `internal/trailfile` `TestALineOverTheCodecsBoundIsAGap`; `internal/lineexport` `TestALineAtTheFormatsBoundIsHeld`
- fail-closed: `internal/trailfile` `TestAConflictIsAGapWhateverTheFilters`; `internal/trailfile` `TestAHoldingOfUnknownIsNeverReadAsFree`; `cmd/guardana-gateway` `TestTrailExportExitsAsTheRecordSays`
- formats: Evidence export
- docs: [read the evidence from a program](guides/read-the-evidence-from-a-program.md); [contracts](contracts.md#the-evidence-export)
- qualification: n/a: it exports this repository's own trail and has no upstream outside it to qualify against
- limits: [evidence export](#evidence-export)

### observations

- `internal/observe/` (the version table, the table of source kinds and their
  neutral checks, the observation and connection ids and the line codec)
- `internal/ingest/` (the one descriptor reader and the importer of each kind)
- `internal/observelog/` (the log of segments under one writer's locks, and its
  export)
- `internal/ingest/otelgenai/` (OTLP/JSON trace lines under the GenAI
  conventions 1.41.0)
- `internal/ingest/obsrecords/` (records an outside sensor writes in the
  log's own form, judged by the sensor suite in `testdata/ports/sensor/`)
- `internal/ingest/egresslog/` (an egress proxy's JSON access log under the
  descriptor's mapping, a host or a CONNECT authority, with Envoy and Squid
  fixtures)
- `internal/netname/` (the one spelling of a host and a caller address),
  `guardana-control observe import` and `observe export`
- [reference/observations.md](reference/observations.md)
- [reference/egress-access-log.md](reference/egress-access-log.md)
- [reference/observation-records.md](reference/observation-records.md)
- [guides/watch-an-egress-proxy.md](guides/watch-an-egress-proxy.md)
- [ADR-0039](adr/0039-many-channels-into-one-core.md)
- [ADR-0040](adr/0040-observations-a-record-a-log-and-one-importer.md)
- [ADR-0058](adr/0058-a-copy-an-import-never-read-is-doubt-for-the-runs-it-claimed.md)
- [ADR-0069](adr/0069-an-egress-proxys-access-log-is-an-independent-sensor-on-a-kind-neutral-descriptor.md)
- [ADR-0092](adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md)
- [ADR-0099](adr/0099-process-ports-are-programs-held-to-published-suites.md)

Writers use `guardana.control.observe.v1` at version `1.0`. Log readers still
accept `0.1` through `0.5`. The sensor importer accepts `0.5` and `1.0`.
`observe export` counts a later `1.x` minor as an `unsupported_version` gap
if the line meets the `1.0` checks after changing the version to `1.0` and
dropping unknown members. The record must also match the log's tenant and
project. See
[ADR-0106](adr/0106-the-observation-and-finding-contracts-move-to-v1-and-0x-records-stay-readable.md).

The descriptor is `0.1`,
`0.2` for an egress source or `0.3` for a process source. An
`observation-records` source may not declare `TRUST_INDEPENDENT`. An egress
source may declare `TRUST_INDEPENDENT` on an unsigned descriptor, the
operator's word that the agent cannot write the log. Under this trust,
`observe import` follows symbolic links from `/`, requires group- or
other-writable directories on the path to be sticky, takes from them only
entries of root, the directory's owner or the importing account and an input
file with one name, and refuses symbolic links at input names, trailing
separators and final `.` or `..` elements. A connection stores no run, and
`supervise` joins it to the run its authenticated caller names, refusing
egress sources without `CALLER_BASIS_AUTHENTICATED`, `TRUST_INDEPENDENT` or a
mapped status. `buf breaking` compares that package, and
`scripts/proto-breaking-probe.sh` shows it compared.

`observe import --log <dir>` writes a log of segments bound to the descriptor's
tenant and project (another is refused, exit `2`), which `guardana-gateway prune
--through <n> <dir>` prunes while no import holds it
([ADR-0092](adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md)).

No content is kept and a capture setting is refused; the plane never reads an
observation; `guardana-control coverage` joins one to a plane event by trace and
span id against a whole evidence export ([row below](#coverage-map)).

### coverage-map

`internal/coverage/` (the inventory, the evidence export reader, one state per
declared path, the join), `coverage` in `cmd/guardana-control/`,
`observelog.ReadDir`, [reference/coverage.md](reference/coverage.md),
[ADR-0041](adr/0041-coverage-per-declared-path.md),
[ADR-0044](adr/0044-coverage-judges-each-plane-and-joins-only-a-whole-export.md).
It reads files and contacts no plane: a configuration is not proof a plane runs
it, and a classification is the override, not the live definition. A tool an
enforcement API plane classifies (`enforce_tool`) is decided, not enforced, in
every mode, since a cooperating client enforces the decision. A call around the
plane is shown only against a whole, unfiltered evidence export; "inferred" has
no source yet.

An egress path is observed by an egress source's connection to its host, and no
plane decides egress; a host an egress source reached that no path declares is a
row of its own, at most 256 printed in host order, which an agent can game, and
so is each egress source whose import refused a line; either makes the exit 1
([ADR-0069](adr/0069-an-egress-proxys-access-log-is-an-independent-sensor-on-a-kind-neutral-descriptor.md)).

### host-process-events

`internal/ingest/proclog/` (the importer), `internal/observe/process.go`,
`internal/observe/kinds.go` (the kinds table), `observe import` and `coverage`
in `cmd/guardana-control/`,
[host process events](reference/host-process-events.md),
[ADR-0095](adr/0095-process-events-from-the-agents-host-are-a-second-independent-sensor.md).

`observe import` reads a JSON Lines log of process starts under a descriptor
of the third observation source kind, `host-process-events`. It reads only
the members the descriptor's `host_process_events` mapping names for time,
process id, parent process id, executable and user. Time and executable are
required. It reads no other member, so arguments, environment and working
directory are never copied unless the mapping names them. It refuses a line if it cannot read the time or the executable
fails the clean absolute path check. It counts each refusal by reason. It
drops and counts malformed values for process id, parent process id or user;
a `user` is kept only as copyable text up to 64 bytes without `=` or runes that
print blank, or as the digits of a plain-digit JSON number up to `4294967295`.

The descriptor is unsigned and may declare `TRUST_INDEPENDENT`, the
operator's word that the agent cannot write the log. Under that declaration,
`observe import` follows symbolic links from `/` and checks mode bits and owner
ids, ignoring access control lists. Group- or other-writable directories must
be sticky, with path entries owned by root, the directory's owner or the
importing account, and an input file there with a second name is refused. It
refuses symbolic links at input names, trailing separators and final `.` or
`..` elements. The import
makes no claim that the host's log is complete or truthful. The plane reads
nothing of the log. A process names no run and casts no doubt on one.
Nothing else ties it to a run. `supervise` refuses a process source.

`coverage` counts a `process` path observed when a live process source
observes the same executable. A tool no longer observes a `process` path.
Refused lines have rows of their own. Executables no path declares have rows
of their own too, at most 256 in byte order. Either kind of row makes
`coverage` exit 1, as does the unseen row of a process source that is not
live. An agent can game the cut for undeclared executables, as
with egress hosts.

Process records are `0.4` and the descriptor is `0.3`. Release 0.20 refuses
a log with `0.4` lines as damaged and a `0.3` descriptor as an unknown
version.

- `internal/ingest/proclog/` (`TestRefusals`, `TestExecutableHasExactlyTheBound`,
  `TestNothingUnmappedIsCopied`, `TestReimportYieldsOnlyDuplicates`,
  `FuzzDecodeLine`, `FuzzImport`)
- `internal/observe/process_test.go` (`TestTheCodecChecksAProcess`,
  `TestValidExecutableIsACleanAbsolutePath`,
  `TestARecordIsSchema04ExactlyWhenItCarriesAProcess`)
- `internal/observe/kindrules_test.go` (`TestARecordClaimsOnlyTheTrustItsKindAllows`,
  `TestAReportOfAKindThatNamesNoRunDoubtsNone`)
- `internal/coverage/process_test.go` (`TestAProcessNeverObservesAToolPath`,
  `TestUndeclaredExecutablesAreSortedAndCut`,
  `TestRefusedProcessLinesAreARowOfTheirOwn`)
- `cmd/guardana-control/process_test.go`
  (`TestObserveImportRefusesAnIndependentProcessInputOthersCanWrite`,
  `TestCoverageOfAnImportedProcessLog`)

### operator-runs

- `internal/runs/` (the runs directory: a record per run, a state and a lock
  file per root run, two openers kept apart by the compiler), `runs open`,
  `close`, `list`, `prune` and `check-token` in `cmd/guardana-control/` (`prune` removes whole
  trees whose every run expired, after copying them into a new owner-only
  archive, leaves a tree whose root is live, and names each expired tree it
  keeps: one with a run that has not expired, a held state lock or a file it
  cannot read), `runs.dir` and `run --run-token-file` in
  `cmd/guardana-gateway/`, the `Run-Token` check in `adapters/mcp/`
- [ADR-0034](adr/0034-a-run-the-operator-opens-has-an-identity-of-its-own.md)
- [ADR-0068](adr/0068-a-run-belongs-to-one-project.md)
- [guides/keep-two-tasks-apart.md](guides/keep-two-tasks-apart.md)

A plane with `runs.dir` admits a call only under a token that resolves for the
plane's `project_id` and the listener's principal and agent, judged on every
request and every message; a run record is `2.0` and names its project, and one
of `1.0` is refused; a run tree, `supervise`, `react` and `doctor` hold a run to
its record's project ([ADR-0068](adr/0068-a-run-belongs-to-one-project.md)); a
call reads its root's state once and raises it before `ACTION_STARTED`, and a
state it cannot read or raise blocks the call; a hold resumes only from its own
run. `runs check-token` is an egress proxy's basic authentication
helper: it answers `OK` for an open, unexpired run matching the tenant, project
and secret and `BH` where it cannot judge, judging as a plane does, a signed
layout by the plane's roster and floor; it writes nothing and must run as the
plane's account
([guides/watch-an-egress-proxy.md](guides/watch-an-egress-proxy.md)).

Write access to the runs directory is the authority to open a run, for every
project that shares it, except under `approvals.authority: signed`, where the
directory holds `records/` the plane only reads and `state/` it writes, and a
run counts only from a `3.0` record an operator granted `operate` signed with
`--key` for that `records/` and its tenant and project, judged by
`internal/runs/signedruns/` at every call, with each close the plane takes
carried into `state/` so the open record put back is refused
([ADR-0076](adr/0076-a-signed-plane-takes-a-run-only-from-an-operators-signature.md)),
and a child the plane never admitted is refused once an ancestor's close is
carried
([ADR-0079](adr/0079-a-signed-plane-admits-a-child-only-if-it-saw-it-before-its-parents-close.md));
a token acts as its run until it expires or is closed; a run closed after its
call passed the listener still runs that call; `dev` and scenarios serve local
runs only. A signed plane refuses to start, and `doctor` fails, while
`records/` holds more than the 65,536 records a start reads to carry their
closes, until `runs prune` archives the expired trees.

Under `signed`, while the operator ports give no answer, a plane holds a close
in doubt in memory without writing `state/`, refusing the open record until it
takes a closed record of the run or proves the doubt forged; it also holds an
unwritten close and writes it once `state/` takes it. Both share 64 places with
closed records under judgement (one per distinct record whatever the call
count, none for open runs): at 64 held every signed run's calls are refused,
and when records under judgement fill the bound only a further closed record is
refused. A close in doubt whose signer the roster does not name keeps that run
refused until the plane takes a closed record of the run or restarts
([Closes a signed plane holds](reference/runs-closes.md)).

A restart forgets unjudged closes in doubt: at stop the plane asks the ports
once more for up to five seconds, reports in its error how many it forgets, and
after restart takes an open record put back. While the ports give no answer, a
`records/` writer can block a run with a forged close until a close is taken or
the plane restarts, and can end a run anyway by removing its record. A key off
the roster closes nothing, and a stop by an operator who left the roster holds
past restart only if carried into `state/` first. Forged records have no rate
limit, and while 64 distinct closed records are under judgement a further close
is refused and not remembered.

About 32 callers at once holding the token of one `OPEN` run fill the operator
ports the plane shares ([backlog B62](backlog.md)). While that lasts, other
runs are refused, and approvals, the pause file and the stop list get no
answer. Past 65,536 runs whose closed record names a signer the plane does not
know, every open signed record is refused until the plane restarts.
[reference/runs-closes.md](reference/runs-closes.md) states both limits under
"Limits". A close file written but not yet forced to disk counts as carried
for a second plane on the same directory and for the next process. A file the
plane cannot use that it meets for the first time at `state/<id>.closed` (a
link, a directory, a pipe or a file with mode `0666` or `0000`) counts as
carried, and the run stays refused. Only the plane's own account can place
such a file. If the judging of a close panics, no doubt is left behind and an
open record put back then resolves. Callers that had joined that judging are
refused. When the write that carries a close fails at once in a broken
directory tree, the refusal does not give the write's reason. No test holds
that message. The two-account job hands a signed layout's `state/` to a
third account and no signed plane starts. An operator's account opens a
signed run over a runs directory it owns. A plane under another account in
the operator's group resolves the run and one outside the group does not.
A `records/` handed to the plane's own account is refused.

Promotion checklist:

- adversarial: `internal/runs/signedruns` `TestForgedClosesAtTheBoundAreDroppedByOnePass`; `internal/runs/signedruns` `TestAForgedDoubtNeverEndsAGenuineOne`; `internal/runs/signedruns` `TestBothJudgesAuthenticateBeforeTheyAnswerForTheScope`; `internal/runs/signedruns` `TestBothJudgesTakeOnlyAnOperatorOfThePlanesProject`; `internal/runs` `TestAnUnsignedRecordIsRefusedInASignedLayout`; `internal/runs` `TestARecordSignedForAnotherDirectoryIsRefused`; `internal/runs` `TestTheOpenRecordPutBackAfterItsCloseIsRefused`; `internal/runs` `TestAChildSignedAfterItsParentsCarriedCloseIsRefused`; `internal/runs` `TestARecordOthersMayWriteDoesNotResolve`; `internal/runs` `TestResolveRefusesEachCauseInOrder`; `cmd/guardana-gateway` `TestAStopOfAForgedRecordIsUnread`; `cmd/guardana-gateway` `TestARunOfAnotherProjectIsRefusedOnASharedDirectory`; `adapters/mcp` `TestRefusedRunTokenIsA401BeforeTheLibrary`; `cmd/guardana-control` `TestCheckTokenAnswersBHForWhatItCannotRead`; `cmd/guardana-control` `TestCheckTokenWritesNothingAndNoSecret`; `internal/runs` `TestPruneRefusesATreeWithALiveRun`; `internal/runs` `TestPruneLeavesALiveRootWithAnExpiredChild`
- bounds: `internal/runs` `TestClosesInDoubtAreBounded`; `internal/runs` `TestRecordsUnderJudgementLeaveOpenRunsAnswered`; `internal/runs` `TestAHundredClosesAtOnceKeepSixtyFour`; `internal/runs` `TestASettlingPassEndsAtItsBudget`; `internal/runs` `TestTheStopsOwnPassEndsAtItsBudget`; `internal/runs` `TestClosesOfUnknownSignersAreBounded`; `internal/runs` `TestOpenHoldsTheLifetimeToItsBounds`; `cmd/guardana-gateway` `TestASignedStartThatCannotReadEveryRecordRefuses`; `cmd/guardana-control` `TestRunsListStopsAtAThousand`
- fail-closed: `internal/runs/signedruns` `TestACloseMetAtACallWithNoAuthorityIsHeldInDoubt`; `internal/runs/signedruns` `TestClosesWhoseRecordsWerePrunedAreCarried`; `internal/runs/signedruns` `TestACallerThatHangsUpDoesNotEndThePass`; `internal/runs/signedruns` `TestARunClosedByAnOperatorWhoLeftStaysRefused`; `internal/runs/signedruns` `TestAStartThatCannotJudgeACloseRefuses`; `internal/runs/signedruns` `TestAStartIsNotRefusedOverAnotherProjectsClose`; `internal/runs/signedruns` `TestARecordNoPortCanJudgeRefusesItsCall`; `internal/runs` `TestOnePassSettlesDoubtsAtATime`; `internal/runs` `TestAPassEndsAtTheFirstRecordWithNoAnswer`; `internal/runs` `TestAnAncestorsCloseNothingJudgedIsHeldInDoubt`; `internal/runs` `TestAStateFileThatIsMissingOrSpoiledIsAnError`; `internal/runs` `TestResolveOfARecordThatDoesNotDecodeIsUnreadable`; `internal/runs` `TestAJudgeThatPanicsAnswersNothing`
- formats: n/a: the row's four formats are still `experimental`
- docs: [runs](reference/runs.md); [closes a signed plane holds](reference/runs-closes.md); [keep two tasks apart](guides/keep-two-tasks-apart.md)
- qualification: n/a: it keeps this repository's own records and has no upstream outside it to qualify against
- limits: [operator runs](#operator-runs)

### run-supervision

- `internal/supervise/` (a guarded tree: procedure schemas `0.1` and `0.2`, the
  second with resource bindings, named exceptions and a children mode, `inherit`
  judging a root and its tree or `separate` one run; what belongs to the run;
  one table of the rules, six under `0.1` and eleven under `0.2`, which adds
  `RESOURCE_OUTSIDE_RUN`, `DENIED_ACTION_RETRIED_ARGUMENTS`, `_RESOURCE` and
  `_AROUND`, and `EXCEPTION_TAKEN`; the verdict, the finding id)
- `internal/findinglog/` (the log of segments, and its export with a cursor)
- `internal/notify/`, `supervise`, `notify`, `findings export`, `procedure lint`
  and `procedure test` in `cmd/guardana-control/`
- `internal/notifiersuite/` and `scripts/check-notifier.go` (a notifier program
  held to the port's cases against a local stand-in)
- `testdata/procedure/`, the contract `guardana.control.finding.v1`
- `examples/refund-supervision/`
- `internal/runview/` (one run as a static page, `supervise --view`)
- [reference/supervision.md](reference/supervision.md)
- [reference/findings.md](reference/findings.md)
- [reference/run-view.md](reference/run-view.md)
- [guides/test-a-procedure.md](guides/test-a-procedure.md)
- [guides/supervise-and-stop-a-run.md](guides/supervise-and-stop-a-run.md)
- [ADR-0045](adr/0045-one-run-is-supervised-against-its-procedure.md)
- [ADR-0047](adr/0047-a-procedure-states-its-exceptions-resources-and-children.md)
- [ADR-0048](adr/0048-one-run-drawn-as-a-page-and-findings-exported-with-a-cursor.md)
- [ADR-0058](adr/0058-a-copy-an-import-never-read-is-doubt-for-the-runs-it-claimed.md)
- [ADR-0088](adr/0088-a-verdict-that-compares-two-events-times-is-at-most-suspected.md)
- [ADR-0092](adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md)

It reads exports and logs when an operator runs it; nothing in a plane reads a
finding, and `react` turns a confirmed one into a stop of the run it names, a
root or a child ([row below](#run-stop)). A finding resting on what a runtime
reported is suspected at most, and so is a deadline or a retry, which compares
two events' times no event ties to one plane
([ADR-0088](adr/0088-a-verdict-that-compares-two-events-times-is-at-most-suspected.md)); a skipped step is never confirmed; the report
names each source not read, never heard or silent. A call whose recorded end
states no outcome is not a failed step (a timeout or cancelled call still is):
a step after it is `INDETERMINATE`, and an exception needing a failed step is
not taken. `notify` gives its program
only `PATH`, `HOME`, `LANG`, `LC_ALL`, `TMPDIR`, `USER` and each variable
`--env` names. With `--format notice` or `--webhook` it sends
`notifier/v1alpha1` notices instead; the port is published with conformance
runners in Go and TypeScript ([notices.md](reference/notices.md)).

`notify` prints how many alerts of the log it has not delivered, or that this
is not known.

`supervise` reads up to four egress sources declaring
`CALLER_BASIS_AUTHENTICATED` and `TRUST_INDEPENDENT` and mapping a status. It
joins by caller, tenant, project, status and the run's window. It counts
attributed connections, those outside the window, those of unknown run and
those naming no run. It skips `407` and callers of other runs with readable
records. Under `inherit` it joins to the root alone. No procedure rule reads a
connection. Unknown never reads as no egress
([ADR-0094](adr/0094-an-egress-connection-names-its-run-through-the-proxys-authentication.md)).
`coverage --runs <dir>` counts the same join per run and admitted source.
It exits 1 on a connection of unknown run, one naming no run, or a cut run
row.

`supervise --findings <dir>` writes a log of segments bound to the supervised
run's tenant and project (another is refused, exit `2`), which `guardana-gateway
prune --through <n> <dir>` prunes while `supervise` does not hold it; a rerun
writes a finding of a pruned segment again as new
([ADR-0092](adr/0092-the-observation-and-finding-logs-are-segment-logs-of-one-project.md)).

### run-stop

- `internal/reaction/` (the route, the three rules a route may name and the
  one of them that may stop an agent or a principal, the rule versions only a
  carried list's stops still name, the stop list's grammar
  and judge, the snapshot a plane decides under and its matcher of a run, an
  agent and a principal; outside `signed`, `reaction-route/v1alpha4` naming
  tenant, project and each rule's scope, `reaction-lift/v1alpha4` lifts and
  `4.0` stops naming project, scope and subject; `reaction-route/v1alpha1`
  blocks every call and a `1.0` list refuses the start)
- `internal/reaction/stoplist/` (the reader a plane polls)
- `internal/reaction/stopwrite/` (the writer, which the gateway binary does not
  link)
- `internal/reaction/signedstops/` (under `approvals.authority: signed`, the
  roster operators a plane takes a `v1alpha3` route, a stop list `3.0` header
  and a `v1alpha3` lift from, each bound to the plane's `plane_id` and files,
  and the stop list floor,
  [ADR-0077](adr/0077-a-signed-plane-takes-a-stop-list-only-from-operators-signatures.md)),
  the `route` and `stops` kinds of `internal/policystate/`, `route sign`,
  `stops init`, `lift`, `list` and `floor init` and `react` in
  `cmd/guardana-control/`, the `reaction` keys, `doctor`, `/healthz` and
  `/metrics` in `cmd/guardana-gateway/`
- `examples/refund-supervision/`
- `testdata/ports/reaction/` (the reaction port's conformance suite, run in Go by `internal/reaction/conformance_test.go` and in TypeScript by `clients/typescript/test/reaction.test.ts`, listed published in `scripts/process-ports.txt`)
- [reference/reaction.md](reference/reaction.md)
- [ADR-0046](adr/0046-a-finding-stops-one-run-through-a-signed-route.md)
- [ADR-0083](adr/0083-a-finding-may-stop-an-agent-or-a-principal.md)

A plane with a route refuses a stopped run's later calls `RUN_STOPPED` and no
other run's, and every call `STOP_STATE_UNAVAILABLE` while it cannot read or
trust the list. A call already handed out, or being handed out, is not cut by a
stop of any scope, a stopped run's children are
not stopped, a process of the plane's account can add stops the route allows and
start a new list across a restart, except under `signed`, where the stops
directory and the route are refused when that account may write them and every
list chains to the floor and extends the part of it the plane accepted, a floor
that account can still lower, after which a list the stop writers cut back is
taken; `react`'s own lines are signed by no operator, and the list reader
reads mode bits, not access control lists, though a signed start also refuses
an access control list on Linux and macOS. A signed carry takes the write bits
off the list it carried from before it writes the new one, and `react` and
`stops lift` refuse a list its owner may not write; `react` under a signed
route reads only a signed runs directory. A carried stop of a rule no route
may name any more stands only within what the new route grants
([ADR-0088](adr/0088-a-verdict-that-compares-two-events-times-is-at-most-suspected.md)).

For `REPEATED_DENIAL` only, a route may instead stop the agent or principal of
the finding's run for the rule's lifetime. The stop ends when its lifetime
expires or an operator lifts it. On stdio and on MCP HTTP under `none`, the
plane matches the stop against the listener's configured identity. A matching
stop refuses every call with `AGENT_OR_PRINCIPAL_STOPPED`, including calls
without a run and calls from later runs. Under `token_file`, a principal stop
matches the call's authenticated principal. In that mode, a stop or pause naming
`listener.principal.id` prevents startup. The enforcement API puts the
configured principal in the action envelope for policy. The plane has no
vouched caller principal for stop or pause matching. An active principal stop
in the plane's tenant blocks every enforcement API call with `INDETERMINATE`
and `STOP_STATE_UNAVAILABLE`.

### outside-detectors

`findings import` verifies the authority-signed descriptor and the detector-signed batch, checks each finding against the descriptor's source cap and derived id, and appends accepted findings and an import report to a `detector-findings` log. The detector floor tracks the highest descriptor serial and digest and the last accepted batch sequence. `notify` and `findings export` read the log; `react --findings` refuses it, and no outside finding stops anything in this release. `cmd/guardana-control/findings_import_port_test.go` and `clients/typescript/test/detector.test.ts` run the `testdata/ports/detector` conformance suite. `scripts/process-ports.txt` lists the port as published. See [Outside detectors](reference/detectors.md).

### finding-review

[Adoption
requirements](adoption-and-incident-workflows.md#b26-review-findings-and-export-an-incident-package).

`findings review` writes review revisions for findings and groups. With a
roster, `findings history` can verify signatures and judge grants under the
current roster.

`incident export` writes a bounded package for one finding, group or run. It
marks each input `complete`, `gapped` or `missing` and can map preset
requirements to records. `coverage --format jsonl` supplies coverage lines. The
export verifies neither review signatures nor grants and always reports
checkpoints missing. The package digest is no tamper evidence.

The incident port is published with Go and TypeScript runners.

### web-ui

no path chosen yet; one run's static page is `supervise --view`
([row above](#run-supervision)).

### graph-api

no path chosen yet, and no milestone names it.

### trust-roster

- `internal/trust/` (the `Roster` port and its `file` kind: one DSSE envelope of
  `trust-roster/v1alpha1` signed by a pinned root, operator keys with grants of
  tenant, project and level, an expiry of at most 7 days, a serial that only
  climbs, held by the `authority` floor of `internal/policystate/`)
- `internal/operators/` (the `Authenticator` and `Authorizer` ports and their
  `roster` kinds, a veto that only denies, a timeout and a bound on calls in
  flight), `operators roster sign` and `operators floor init` in
  `cmd/guardana-control/`, the conformance cases in `testdata/ports/` listed in
  `scripts/ports.txt`, which a test holds to the tree
- [ADR-0066](adr/0066-each-decision-about-authority-is-a-port.md)
- [ADR-0071](adr/0071-operators-are-named-by-a-signed-roster.md)

A plane reads a roster only under `approvals.authority: signed`, where it needs
a `plane_id`, serves one tenant
([ADR-0082](adr/0082-a-signed-document-names-its-plane-and-a-signed-plane-serves-one-tenant.md)),
and `doctor` and `health.socket` report `trust`, naming that id,
`operators.authenticator` and `operators.authorizer`, as `/healthz` does
without the id; the plane refuses to start
when its account may write the roster file, so that account cannot put an older
roster in place; it still raises the roster's floor, so it can withhold a newer
roster within the held one's lifetime; `doctor` refuses, as a serving plane
does, a roster at the floor's serial with another digest and one naming a
pinned key, such as the policy key, as an operator; a `read` grant parses and
grants nothing yet, which `doctor` says;
[contracts.md](contracts.md#signed-files-and-their-project-checks) lists each
signed file a plane takes with its project check.

A roster names at most 64 keys of at most 32 grants each, in a body of at most
65536 bytes and a file of at most 98304; a statement's body is at most 20480
bytes; an authenticator or authorizer waits at most 30 seconds and holds at most
256 calls in flight. A revoked key is trusted until the plane reads the newer
roster, or until the held one expires. The statements an authenticator verifies,
such as the `Approval answer`, are formats of their own components, most still
`experimental`.

Promotion checklist:

- adversarial: `internal/trust` `TestTheFileKindNeverTakesALowerOrForkedRoster`; `internal/trust` `TestARosterIsSignedByThePinnedRootOnly`; `internal/operators` `TestOnlyTheRostersKeyUnderItsOwnIDSignsAnAnswer`; `internal/operators` `TestAnAuthenticationUnderAnotherRosterPermitsNothing`
- bounds: `internal/trust` `TestARosterBodyIsHeldToItsFormat`; `internal/trust` `TestTheRosterBoundsAreReachable`; `internal/trust` `TestTheRosterBoundsAreTheNumbersStated`; `internal/trust` `TestTheFileKindReadsAFileUpToItsBound`; `internal/operators` `TestTheAuthenticatorsConfigurationIsChecked`; `internal/operators` `TestAnAuthenticatorHoldsItsCallsToItsBound`; `internal/operators` `TestTheAuthorizersBoundsAreChecked`; `internal/operators` `TestAnAuthorizerHoldsItsCallsToItsBound`; `internal/operators` `TestACallWaitsToItsBoundAndNoLonger`; `internal/operators` `TestAStatementBodyIsBounded`; `internal/operators` `TestTheOperatorBoundsAreTheNumbersStated`
- fail-closed: `internal/trust` `TestAPortThatNeverTookARosterIsUnavailable`; `internal/trust` `TestTheFileKindKeepsTheLastRosterUntilItExpires`; `internal/operators` `TestAnAuthorizerWithNoRosterAnswerIsUnavailable`
- formats: Trust roster
- docs: [signed operations](concepts/signed-operations.md); [set up signed operators](guides/set-up-signed-operators.md)
- qualification: n/a: the roster is a local signed file and has no upstream outside this repository to qualify against
- limits: [trust roster](#trust-roster)

### scenario-runs

`internal/scenario/` reads `agent-scenario/v1alpha1` strictly;
`guardana-gateway scenario run` (`cmd/guardana-gateway/`) calls a running plane
as an MCP client, waits for its spool to drain, reads the trail its collector
writes and compares each call's answer, decision and trail, and answers
approvals and pauses through the `guardana-control` beside it;
[reference/scenario-format.md](reference/scenario-format.md),
[ADR-0022](adr/0022-scenarios-are-data.md). It must be the plane's only client,
a scenario must finish within the approval lifetime, and it trusts the trail
beyond the ids, the bundle digest and the mode it checks.

### dev-mode

`guardana-gateway dev` (`cmd/guardana-gateway/dev*.go`) lays out a new state
directory, signs the demo's document under a key it clears once signed, writes
and renews the bundle's freshness statement under a second key held only in its
memory, makes the plane's floor directory through `guardana-control`, runs the
collector on a unix socket and the plane on loopback ports it bound, both in its
own process, and runs `guardana-control console` beside them; `--scenario` runs
each scenario on a plane of its own.

`internal/loopback/` is the one rule for a loopback IP literal;
[reference/dev.md](reference/dev.md),
[ADR-0023](adr/0023-a-local-page-answers-through-the-directory.md). It renews
the statement every third of the staleness budget, or sooner when the poll
interval asks, so a scenario that runs past the budget keeps its verdicts; a
renewal that fails leaves the plane deciding `POLICY_STALE` once the budget has
passed.

### demo-servers

`examples/vulnerable-mcp-agent/`,
[get-started/try-the-demo.md](get-started/try-the-demo.md),
[ADR-0033](adr/0033-a-demo-archive-a-release-user-runs-without-go.md). One
binary serves the orders or the web server over standard input and output;
`demo.yaml` and `policy.json` are what `dev` takes, and
`dev --decision-point=silent` gives the plane a decision point on a port it
binds and never answers, so demos run side by side. Each release carries a demo
archive per platform that runs without Go or a checkout, and
`scripts/check-demo-archive.sh` runs every scenario from the linux/amd64 one,
refusing an archive built from another commit or version, before a release is
published.

Its test builds the binaries, runs each scenario on its own plane through `dev`,
reads what each server received, and fails one mutant of each scenario on the
member it changed.

### controlled-attempts

`internal/attempts/` reads `attempt-manifest/v1alpha1` strictly, judges each
victim's journal and counts; `guardana-gateway attempts run`
(`cmd/guardana-gateway/attempts*.go`) runs every attempt of a manifest on a
fresh dev plane per repetition and plane configuration, one at a time, sends
every call step whatever earlier answers were, and writes an
`attempt-report/v1alpha1` line by line;
[reference/attempt-format.md](reference/attempt-format.md),
[guides/count-controlled-attempts.md](guides/count-controlled-attempts.md),
[ADR-0086](adr/0086-controlled-attempts-are-counted-at-the-victim.md).
`examples/vulnerable-mcp-agent/attempts/manifest.json` labels the demo's
seven scenarios and runs them on ENFORCE, measured, and OBSERVE, the positive
control, three times.

Its limits: the attempts are scripted and no model drives them; every plane
has dev's wiring (keys made in the process, the bundle signed at start, the
collector in the process, approvals, trust, operators and runs owned by dev,
no run tokens, no taint across runs); pause and stops have no positive
control, and no broken copy of the plane's code is run; only the demo's
victims keep a journal, so an effect elsewhere cannot be counted; numbers in
a condition compare as written. A plane starts for every attempt-run, so the
demo's manifest at one repetition starts fourteen.

### backup-restore

`internal/recovery/`, `state backup` and `state restore` in
`cmd/guardana-control/`,
[guides/back-up-and-restore-a-plane.md](guides/back-up-and-restore-a-plane.md),
[ADR-0078](adr/0078-a-restore-only-raises.md). A backup copies the floors, the
runs, the pause file and the stop list under manifest `0.1` for `directory`
(naming no plane) or `0.2` for `signed` (naming the plane a restore must be),
never the spool, the hold journal,
the approvals store or a key; a restore reads only the bytes it verified, holds
the spool's and the journal's locks, checks every class before it writes, raises
every floor to the higher of the two, stamps a plane floor at the restore time,
closes every run and joins taint.

Under `directory` it carries the backup's stop list into a new list where none
survived and refuses two histories; under `signed` it writes no operator file
and raises the stop list floor. After the route was replaced, the restore
refuses the backup's stop list, and a signed stop list floor put back at the
backup's serial refuses a list carried twice since, each until an operator takes
the guide's way back.

`state backup` copies no trail, observation log or findings log;
`guardana-gateway log backup` copies one stopped log and `log restore` puts
it into a new directory
([back up and restore a log](guides/back-up-and-restore-a-log.md)).
`state restore` carries a backup's `1` or `2` pause file to `5` for the
plane's tenant and project. Outside `signed`, it refuses a `1.0` stop list or
`reaction-route/v1alpha1` route before writing.

The manifest is unsigned: its hashes catch corruption, not a hostile writer of
the backup; under `signed` both commands refuse a key the environment sets; a signed restore of a `0.1` manifest, which names no plane, says
`plane not checked`. A backup file or directory this account may not read is
reported as unreadable, not as changed. A raw volume restore is unsupported.

A restore reads four formats that remain `experimental` in [format
versions](reference/versions.md): `Runs directory marker and root state` and
`Run record` of [operator-runs](#operator-runs), `Stop list` and
`Reaction route` of [run-stop](#run-stop). The `Pause file` and
`Configuration file` it reads are `stable`. A live stop list over its bound is
refused as `the manifest is malformed`, and one that is a link is refused
without its path ([B64](backlog.md)). [back up and restore a
plane](guides/back-up-and-restore-a-plane.md#limits) holds the rest: a stop
added after the backup is lost, an older signed file put back brings a grant
back, and a plane started during a restore may raise a floor. No whole restore
was run with an older release's binary. The tests restore the two backups
0.24.0's `state backup` wrote. Those hold no run records, so no test restores
a run record 0.24.0 wrote.

Promotion checklist:

- adversarial: `internal/recovery` `TestParseManifestRefuses`; `internal/recovery` `TestRestoreTakesOnlyTheBytesItVerified`; `internal/recovery` `TestABackupFileThatIsNotTheManifestsIsTampered`; `internal/recovery` `TestASignedRestoreRefusesAForeignBackup`; `internal/recovery` `TestADirectoryRestoreRefusesAForeignBackup`; `internal/recovery` `TestRestoreRefusesTwoStopHistories`; `internal/recovery` `TestSignedRestoreRefusesTwoStopListHistories`; `internal/recovery` `TestRestoreNeverLowers`; `internal/recovery` `TestParseManifestHoldsThePlaneToTheAuthority`; `internal/recovery` `TestASignedBackupNamesItsPlaneAndRestoresOnlyIntoIt`; `cmd/guardana-control` `TestStateCommandsUnderSignedTakeNoKeyFromTheEnvironment`; `cmd/guardana-control` `TestASignedRestoreOfA01ManifestSaysThePlaneWasNotChecked`; `internal/recovery` `TestAnotherMajorIsNamedWhateverItHolds`; `internal/recovery` `TestAnUnknownMemberIsNamed`
- bounds: `internal/recovery` `TestParseManifestAtTheBounds`; `internal/recovery` `TestParseManifestAtTheByteBounds`; `internal/recovery` `TestParseManifestRefuses`; `internal/recovery` `TestAManifestCarriesTheLowestMinorOfItsMembers`
- fail-closed: `internal/recovery` `TestRestoreRefusesBeforeWriting`; `internal/recovery` `TestRestoreRefusesAConflictBeforeWriting`; `internal/recovery` `TestRestoreRefusesWhileAPlaneHoldsALock`; `internal/recovery` `TestSignedRestoreRefusesALockItCannotTakeBeforeWriting`; `internal/recovery` `TestRestoreKilledAtEveryStepConverges`; `internal/recovery` `TestABackupFileThatCannotBeReadIsNotCalledTampered`; `internal/recovery` `TestABackupDirectoryThatCannotBeListedIsUnread`; `internal/recovery` `TestALiveStopListThatCannotBeReadIsNotCalledTheBackups`; `internal/recovery` `TestAMemoryRestoreRefusesEveryBackup`; `internal/recovery` `TestASignedBackupNeedsThePlanesID`; `internal/recovery` `TestRestoreRefusesARetiredRouteAndList`; `internal/recovery` `TestRestoreRefusesTheBackupsListUnderAReplacedRoute`
- formats: State backup manifest
- docs: [back up and restore a plane](guides/back-up-and-restore-a-plane.md); [back up and restore a log](guides/back-up-and-restore-a-log.md)
- qualification: n/a: it copies this repository's own state and has no upstream outside it to qualify against
- limits: [backup and restore of authority state](#backup-restore)

### control-plane-api

`internal/controlapi/`, [ADR-0009](adr/0009-open-core-boundary.md).

### storage

`internal/storage/`.

### go-module

`go.mod` (`go 1.27.5`), `scripts/bootstrap.sh`.

Promotion checklist:

- adversarial: n/a: the module and its toolchain decide nothing
- bounds: n/a: the module and its toolchain take no input
- fail-closed: n/a: the module and its toolchain decide nothing
- formats: n/a: owns no versioned format
- docs: [dependencies](dependencies.md); [language and toolchain](adr/0001-language-and-toolchain.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### quality-gate

`Makefile`, `.golangci.yml`, `internal/testreport/` (the test reporter
`make test` and `make test-race` read; it refuses a package with no test files
outside `api/gen/` and a skipped test `scripts/expected-skips.txt` does not name
([ADR-0063](adr/0063-a-skipped-test-fails-the-gate-unless-the-repository-expects-it.md)),
and it reads what the test binary prints, so a test that prints its own pass and
exits 0 hides the tests after it, which only review catches; before it, both
targets refuse a module whose `./...` leaves out a package holding Go files, as
a `go.mod` `ignore` directive can, or one the module's code imports, as one
under `testdata` or `_` is, and a module that builds code from a vendor
directory or a local `replace` outside the repository's modules; a package only
a test, a `//go:build ignore` program or another platform's file imports is not
covered), `scripts/`,
`internal/docscheck/`, `internal/core/layering_test.go`,
`internal/core/layering_agreement_test.go`. The dependency rule is
an allowlist over six trees, all examined, and every package of this module they
reach is held to the same refusals by name; no non-test file under `adapters/`
may import the reason-code registry, whatever its build constraints, or compose
or hold a v1 `Decision` by value (one made by reflection is out of a source
check's reach); `make check-imports-probe` plants a violation in each and fails
unless every mechanism refuses it.

The gate's secret and dependency scan fails unless the dependency scanner reads
every `go.mod`, `uv.lock` and `package-lock.json` outside `examples/`; its last
line names the lockfiles read and those under `examples/` not read. The nightly
run reads those with the command `make security-examples` runs, as does a pull
request that changes `examples/`, `.github/workflows/examples.yml`,
`scripts/scan-repo-files.sh`, `scripts/lib/repo-files.sh` or
`scripts/tool-versions.env`
([ADR-0115](adr/0115-an-examples-lockfiles-are-scanned-nightly-not-by-the-gate.md)).
The secret scan reads every file. Every scope refuses a tree holding a
`go.work` anywhere, other than one git ignores in a work tree. The gate and
`product` scopes also refuse a symbolic link outside `examples/` or `examples`
itself as a link. `make scan-repo-files-probe` fails unless the scan keeps to
its scope and refuses a planted secret, a lockfile left unread, a missing
scanner, a symbolic link at or outside `examples/` and an unignored `go.work`
anywhere. `make check-demo-files` reads the
demo archive's `files:` in `.goreleaser.yaml` against the demo directory
without building, refusing a shape it does not read, and
`make check-demo-files-probe` fails unless each of its planted cases passes or
is refused as named. The documentation check judges every
page's frontmatter, type, `covers`, budget and diagrams and pins every rendered
page and block to its generator
([ADR-0015](adr/0015-documentation-structure-and-checks.md)); `make docs-impact`
names the pages a change makes suspect. `internal/formatcompat/` fails unless
every row of `docs/reference/versions.md` has fixtures and each reader reads
and refuses them as planted.

Every check `scripts/lib/github-settings.sh` requires is pinned to the steps
that do its work and the checkout they read by exact script or action, `env`
and `with`; a required check without a pin or a pin without a required check
fails. "Dependency review" asks GitHub for the difference and pins no checkout.
A job's other steps are not judged: an earlier
write to `$GITHUB_ENV` or a file a pinned step reads can change its result.

A checklist item may name Python or TypeScript client tests beside Go tests;
`make check-python` and `make check-typescript` fail when a named test of their
client did not run and pass. `make test` does not judge client tests and prints
how many it leaves to them.

Promotion checklist:

- adversarial: `internal/testreport` `TestSummarizeRefusesWhatDoesNotProveAPass`; `internal/docscheck` `TestEvidenceGateRefusesWhatProvesNothing`; `internal/formatcompat` `TestFixturesReadAndRefuse`
- bounds: n/a: the gate holds no bound of its own
- fail-closed: `internal/core` `TestReadersRefuseShapesTheyDoNotKnow`; `internal/testreport` `TestSummarizeRunsRefusesAnEmptyList`; `internal/docscheck` `TestImplementedRowsCarryTheirEvidence`; `internal/formatcompat` `TestEveryFormatRowHasFixtures`
- formats: n/a: owns no versioned format
- docs: [a change is gated on its pull request](adr/0052-a-change-is-gated-on-its-pull-request.md); [the dependency rule](concepts/architecture.md#layers-and-the-dependency-rule)
- qualification: n/a: no qualification run applies here
- limits: [quality gate](#quality-gate)

### brand-rename

`internal/brand/`, `scripts/check-brand.sh`, `scripts/rename-product.sh`.

Promotion checklist:

- adversarial: n/a: the name check decides no action
- bounds: n/a: the name check takes no bounded input
- fail-closed: n/a: the name check decides no action
- formats: n/a: owns no versioned format
- docs: [the product name](adr/0006-product-name-switch.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### decision-records

`docs/adr/`.

Promotion checklist:

- adversarial: n/a: records are prose and run nothing
- bounds: n/a: records are prose and run nothing
- fail-closed: n/a: records are prose and run nothing
- formats: n/a: owns no versioned format
- docs: [decision records](adr/README.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### continuous-integration

`.github/workflows/`: `ci.yml` runs `make quality` on Linux for every push to
`main` and every pull request, naming the `Makefile`, which refuses a
`GNUmakefile` or `makefile` beside it, its quality job also checking every action pin
against the commit its version tag names in that action's repository
(`scripts/pin-actions.sh --check`, failing when GitHub cannot answer),
`make check-mcp-client` beside it
([ADR-0057](adr/0057-an-external-mcp-client-runs-the-guide-on-every-pull-request.md)),
and the job "Two accounts", which runs the tests `scripts/expected-runs.txt`
names as root beside two accounts it makes, the health socket's peers, the
export socket's collector, a signed start's placement and an operator's signed
runs directory under real ownership among them, and fails unless each listed
test and subtest ran once and passed and no unlisted test or subtest ran, a
required check as `scripts/lib/github-settings.sh` declares it once
the maintainer applies those settings
([ADR-0081](adr/0081-tests-that-need-a-second-account-run-in-a-required-job.md)),
and the job "Offline archive", which runs the demo's workflows and a plane's
own from the built binaries in a network namespace with the loopback alone,
after proving that isolation from the inside, then one visible failure for
each of a decision point, a proxy to one, a collector, an HTTP upstream, a
webhook and a chat service (a working `pdp.proxy` is not tried), and beside it
a control that must die at the proof
where the network is up (`scripts/check-offline-archive.sh`); it fails unless
exactly its listed steps passed, and is declared a required check the same
way;
`security.yml` runs CodeQL and the vulnerability, advisory and secret scans,
`pull-request.yml` checks a pull request's title and sign-offs,
`workflow-lint.yml` checks the workflows, `scorecard.yml` scores the
repository's supply chain, and `nightly.yml` runs the race tests with every
processor busy on Linux and macOS each night (`scripts/test-race-loaded.sh`),
fuzzes every fuzz target on Linux (`make fuzz-smoke`) and scans the lockfiles
under `examples/` for advisories with the command `make security-examples` runs,
opening an issue when a night is red. `examples.yml` runs that scan on a pull
request that changes `examples/`, that workflow, `scripts/scan-repo-files.sh`,
`scripts/lib/repo-files.sh` or `scripts/tool-versions.env`.

The issue distinguishes a job that never got a runner, called not measured,
from one cancelled after it started; either keeps the night red.

The two-account job hands another account the collector's trail and checkpoint
directories, each file in either (live and sealed segments included) and a
signed layout's `state/`; the command that would write or open them refuses and
leaves them unchanged. From a second account it asks for a trail, an
observation log and a findings log: none is read outside the owner's group, and
once group read is granted a reader takes the log and judges neither owner nor
mode ([threat model](concepts/threat-model.md)). From a third account it
reaches both TCP listeners and the console page: MCP and health answer any
local account, MCP with a runs directory asks for a run's token, and the
console page
answers `401` without its session.
The job also mounts a directory read-only and holds the plane's check of its
own files to it (not verified in CI).
The offline job shows the archives' workflows on
Linux alone: on macOS the same steps run with the network up and say so. What
a kill leaves at each point of an approved call, a run, the spool, a segmented
log and a floor, and the test that shows it, is in
[crash points](reference/crash-points.md).

Every workflow's steps start in a bash that ignores the startup files, options
and functions an earlier step can set through `$GITHUB_ENV`; a bash script a
step starts still reads them, and `make quality` refuses them
([ADR-0062](adr/0062-the-gate-is-guarded-at-its-entry-points-and-fuzzed-at-night.md)).

Promotion checklist:

- adversarial: n/a: workflows hold no test of their own
- bounds: n/a: workflows hold no test of their own
- fail-closed: n/a: workflows hold no test of their own
- formats: n/a: owns no versioned format
- docs: [a change is gated on its pull request](adr/0052-a-change-is-gated-on-its-pull-request.md); [the gate's entry points](adr/0062-the-gate-is-guarded-at-its-entry-points-and-fuzzed-at-night.md)
- qualification: n/a: no qualification run applies here
- limits: [continuous integration](#continuous-integration)

### releases

`.goreleaser.yaml`, `.github/workflows/release.yml`,
[RELEASING.md](../RELEASING.md),
[ADR-0025](adr/0025-public-repository-merges-and-releases.md). The release job
runs in the `release` environment, and the job that uploads the Python client to
PyPI in `pypi`, the one environment the index trusts; each admits only `v*` tags
and waits for a maintainer's approval. The dry run's upload to TestPyPI runs in
`testpypi`, which admits only `main`. Archives for Linux and macOS on amd64 and
arm64 with all three binaries, a demo archive per platform beside each, a CycloneDX
bill of materials per archive, each one checked present, `checksums.txt` signed
without a stored key, and a build provenance attestation for every archive, all
verified by the workflow before it publishes.

Every binary of every archive and the image's binary for each platform are
scanned with `govulncheck` in binary mode before anything is attested; a finding
stops the release (`scripts/scan-binaries.sh`), and so does an archive without
the binary of a command under `cmd/` where goreleaser puts it. The release job
also fails in `scripts/scan-binaries.sh` on an archive binary not built from
the commit released or built from a changed tree, or on a command run on the
scanning machine's own platform that does not print the version built. It
refuses a commit that is not main's head, that lacks a successful CI and
Security push run on main, or that main's newest CodeQL analysis is not of, and
refuses while main has an open CodeQL alert of severity high or critical
(`scripts/check-gate-runs.sh`); it checks again right before it tags the image
and right before it publishes, names the tag in the request that publishes the
draft, and reads the release back under that tag. The job that uploads the
client to the package index first checks the released commit's own CI and
Security push runs on main, so a re-run still works once main has moved on.

Also an OCI image of the gateway, `ghcr.io/guardana/control-gateway`, for
linux/amd64 and linux/arm64 on a distroless nonroot base, signed and attested by
digest the same way, its digest named in the release notes
([guides/run-in-a-container.md](guides/run-in-a-container.md)).

### benchmarks

`bench/`: envelope validation, the digest, `Decide` at 10, 100 and 1000 rules
and with obligations, and one MCP tool call through the gateway against the same
call made directly, with guard tests in `make test`. `scripts/bench.sh` keeps a
run in the ignored `bench/results/local/`; `--publish` writes a tracked
`bench/results/<stamp>-<os>-<arch>.txt` that names the machine.

Promotion checklist:

- adversarial: n/a: benchmarks measure and decide nothing
- bounds: n/a: benchmarks measure and decide nothing
- fail-closed: n/a: benchmarks measure and decide nothing
- formats: n/a: owns no versioned format
- docs: [benchmarks](reference/benchmarks.md)
- qualification: n/a: no qualification run applies here
- limits: none known

### website

`site/`, `wrangler.json`, `internal/docscheck/sitedoc/`,
[ADR-0030](adr/0030-a-static-website-drawn-from-the-repository.md). One static
landing page with no script, drawing its own illustrations, each of its labels
tied to a row here or a task of the backlog, and every documentation page,
record, the roadmap and the changelog rendered under `/docs/`
([ADR-0031](adr/0031-the-documentation-is-served-on-the-website.md)) with
`llms.txt` beside them, all in one header, footer and set of tokens with a light
and a dark theme a checkbox switches without script
([ADR-0084](adr/0084-the-site-is-redrawn-in-one-system.md)), all written by
`make docs-gen` and compared in `make docs-check`; served at
https://control.guardana.dev, deployed from `main` on every push.

The pages name the release `docs/docs.json` sets once it is published, and link
its documentation at the tag
([ADR-0049](adr/0049-the-site-names-the-published-release.md)).

## What it supervises today

The project means to supervise an organization's AI agents
([ROADMAP.md](../ROADMAP.md)). Against that aim, the components above add up to
this:

| Aim | Today |
| --- | --- |
| Setup for common agent stacks, a proxy for the rest | An MCP proxy; the enforcement API for a tool outside MCP, with Go, Python and TypeScript clients that cooperate; two coding runtimes' hooks through `guardana-control hook`; no framework integration and no proxy for other tool APIs |
| Oversight of what agents do and the data they reach | Each tool call, resource read and prompt through one plane is decided, and none runs before its record is written unless the operator let a read run unrecorded; the plane does not see a call that bypasses it, which an imported trace records as testimony and an egress proxy's log as a connection; `guardana-control coverage` reads the planes' configurations and exports beside it and names a call around the plane, from files, with no plane contacted |
| Procedures, and deviations from them | Policy per call and one flow rule; `guardana-control supervise` checks one opened run, or a root and its whole tree, against a procedure after the fact, and reports an exception the procedure allows when one is taken; `procedure lint` reads a procedure as `supervise` would and `procedure test` runs it against cases |
| Attempts to gain access | Each refusal the pipeline decides is counted in `/metrics`, and recorded with its reason codes unless the call's identifiers name no trail, its request id already has an open trail, or the sink refuses one of its events; a request the listener refuses for its origin or its run token is not recorded, and only run token refusals are counted; within one run, `supervise` reports repeated denials of a tool and, under a `0.2` procedure, a denied action retried with other arguments, through another tool or upstream on the same resource, or around the plane as a source reports it, and the calls of one resource binding that reach more than one resource |
| Quality: finished, not degraded, nothing skipped | A result's status and hash; within one run, `supervise` reports a skipped step, an order broken and a run that carried on after a failure |
| Running beside the agents, reporting deviations | The plane writes evidence to a spool for export; `supervise` reads an export when an operator runs it, `notify` sends its alerts to a program or a webhook, and `findings export` writes the findings out for a program that resumes from a cursor; nothing runs on its own |
| Stopping an agent | A pause of every call, of one upstream, of one tool, of one opened run or every run under a root, of one agent or of one principal, for calls not yet running; a stop of one opened run's later calls, a root's or a child's, from a confirmed finding a signed route allows, when the operator runs `react`, or of the run's agent or principal for the rule's lifetime, which refuses every call of the plane, except that a principal stop under `token_file` refuses only the calls whose bearer token names that principal; a stop not of a whole tree |
| A run drawn as a graph | A static page per run from `supervise --view`: the expected steps beside the calls observed, each marked by shape and line as well as colour; a table, not a graph, and not live |

## Open source, and what may be commercial

Required by [ADR-0009](adr/0009-open-core-boundary.md). A security capability is
never withheld from the open build, whatever its status above.

| Part | Licensing |
| --- | --- |
| Enforcement kernel | Open, permanently |
| Policy matcher | Open, permanently |
| Adapters | Open, permanently |
| Approvals | Open, permanently |
| Evidence | Open, permanently |
| Detectors | Open, permanently |
| Control API | Open, permanently |
| Self-hosted deployment | Open, permanently |
| Managed hosting | May be commercial |
| Curated policy and detector packs | May be commercial |

This page is updated in the same change as the work it describes.
