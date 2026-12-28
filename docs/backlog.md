---
title: Delivery backlog
summary: Planned work ordered by user value, with dependencies and observable acceptance checks.
type: project
covers: [pkg/**, cmd/**, adapters/**, internal/**, examples/**]
---

# Delivery backlog

All tasks below are `planned`, including verification tasks. They name work to
do, not capabilities to claim. [status.md](status.md) is the implementation
inventory; [ROADMAP.md](../ROADMAP.md) owns milestone order. Architectural changes
need accepted records before implementation. An owner and an issue can be added
when a task is picked up; no task is assigned by this document. A delivered
task leaves this page, and status.md records what it built.

This backlog covers roadmap work, not every session note. Keep stable task identifiers when work moves to an
issue. Completion requires code, documentation and the applicable checks.

A task that publishes a measured result publishes its scope beside it: what
was declared and how much of it was exercised (tools, paths, planes, sources),
the channels nobody observed, the time window, and the inputs that were missing
or cut short. An unobserved channel earns no claim, and a result with a missing
input is incomplete, never complete.

## Entry gate and trust work

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B00 | Publish each release's baseline | none | The cold gate of the release commit and CI on it pass, and the release notes name the platform, the tool versions, the expected skips and any failure. A partial target run cannot satisfy this task |

## Milestone 1: one useful local project

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B06 | Trial the connect guide with three new users | none | At least three new users attempt [connect an existing MCP setup](guides/connect-an-existing-mcp-setup.md) on a server of their own; their time, errors and the help they needed are recorded and published, with each blocker they hit fixed or listed. 1.0 bar: `not met` while no new user takes part; an automated reader's attempt is B43's, labelled simulated with "human participants: 0", and never counts here |
| B23 | Measure setup with an agent client's existing MCP configuration | none | The setup commands and their limits are recorded in [status](status.md#mcp-config-preview). Setup is measured with three new users. 1.0 bar: `not met` for that measure while no new user takes part |
| B54 | Open an upstream's MCP session again after it ends | none | The gateway opens an ended MCP session to an upstream again without a restart, reads the tool list again and judges every definition before taking a call to that upstream. A call whose outcome is unknown is never sent again. Attempts to open the session are bounded and visible. Tests cover an upstream that ends its session and one that comes back with a changed definition. |
| B59 | Keep the result of `setup verify` across changes to the plane's configuration the plan does not depend on | none | The plan holds a digest of the listener, authenticator, mode and upstream it depends on. The plan format's specification lists what the digest covers. A change to any of these gives `plane-config-changed` and ends a `shown` result; a change to none of them does not. Each has a test |
| B47 | Read an MCP upstream's tool list again when its change stream ends, and keep one reading of it | none | The gateway reads an upstream's tool list again when the stream that announces changes ends, and on a period where the upstream offers no stream, so a definition changed while nobody listened does not stay in force until the plane restarts. A call made while a list is being read again is classified and sent by one reading of the list, never the held definition with headers from the one being read. A list's cursors count toward its byte budget and are not kept once the read ends. Each has an adversarial test at an upstream that changes its list between pages. `mcp-gateway` is not promoted to `stable` before this. 1.0 bar: `own evidence` |

## Milestone 2: integrations without a fork

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B12 | Add chat and mail notifiers | none | Each chat or mail notifier adopters ask for is a program over `notifier/v1alpha1` that passes the notifier suite. Its credential grants no approval authority. Queue bounds, lag and delivery failures are visible and cannot affect authorization. A held call's notice links to its existing review on the `console` page or points to the `approvals list` command. Following the link approves nothing. |
| B36 | Put the remaining decisions about authority behind ports | none | Each decision in [ADR-0066](adr/0066-each-decision-about-authority-is-a-port.md) without a port gets one, its current behaviour as the default, with a closed kind selector, an unavailable state that blocks, bounds, and conformance cases with negative controls: the end user's identity, the policy language, the policy source, the signer, the signature algorithm (its own record first: the v1 bundle names Ed25519), the detector descriptor and the evidence export. A second kind of operator authenticator behind the `operators` ports and the identity of the enforcement API's caller belong here too. `scripts/ports.txt` lists each. The policy language port evaluates a bounded, deterministic condition language with resource limits and explain output, in which a missing fact stays unknown and deny overrides allow; the language and its version are signed with the policy, and a dependency it needs has its record first |
| B11 | Ship one framework integration | none | One framework integration, chosen by the maintainer with the reasons published, is maintained here against the framework's independently maintained release, passes the client conformance cases of [ADR-0051](adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md) at a pinned version, and has its covered and bypassing tool paths published. 1.0 bar: `own evidence` for the integration qualified against that release. An adopter choosing the framework stays a target after 1.0, as adoption by outside teams does: 1.0 bar: `not met` for that choice while no adopter makes it |
| B55 | Let a rule on `WRITE` see a patch from the second coding runtime | none | The profile's mapping reads the paths from the patch text and classes the patch as a `WRITE` on each file it names. A patch whose paths cannot all be read is refused, never admitted under a lesser class. Hostile patch text has adversarial cases |
| B56 | Qualify the second coding runtime's profile on the runtime | none | The profile's cases run on a named release and platform of the runtime and the result is recorded. One case has the plane deny a patch and checks that the file is unchanged. A case that did not run is unknown, never passed. [Codex CLI hooks](reference/codex-cli-hooks.md) states the result and cites the issue-tracker report of an unenforced patch denial as an open report |
| B57 | Close the execution of a shell command that carries a patch | B56 | The decisions and completions the second coding runtime sends for a shell command that applies a patch are measured. Once the command ends, no execution stays open or [Codex CLI hooks](reference/codex-cli-hooks.md) gives the measured count left open. No completion is made up for a call whose end the runtime did not report |
| B61 | Keep an interrupt from losing the Python client's closing request | none | An interrupt at any point after the tool is entered leaves one closing request sent and is raised again after the send. Tests deliver the interrupt while the tool runs, after the tool exits before the closing request and during the send. What cannot be closed is stated ([ADR-0051](adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md)) |
| B65 | Let a slow connection to the decision point serve a later question | none | A connection that opens after its question ends is kept for the next question. A stalled attempt gives back its place under `pdp.max_in_flight` at `pdp.timeout`. The connection bound holds over HTTP/2 as well as HTTP/1.1. The negotiated protocol decides whether the client drains a refused answer. Each has a test |
| B49 | Make the Topaz qualification a record of what ran | none | The harness under `adapters/authzen/qualification/` copies `topazd` and `topaz` into its work directory, then hashes and runs the copies, so a binary replaced after its digest was read does not run under the pinned digest. It builds in an environment that holds a named list of variables only, checks the module cache against `go.sum`, and writes the Go version into the result. The export is made with no user or system git configuration and no `CDPATH`, and its tree is compared with the commit's. The result file is created exclusively, so a file or link that appears at `--out` during a run is not written over, and the refusal of a link there has a test. Each has a test that fails on the script as it stands ([ADR-0110](adr/0110-an-answer-with-no-request-identifier-is-read-only-on-a-setting.md)). `external-pdp` is not promoted to `stable` before this. 1.0 bar: `own evidence` |
| B50 | Bound and guard what an enforcement client reads | none | The Go client ends its wait on a peer that answers `101` and holds the connection within its `Timeout`, as the TypeScript and Python clients do. TypeScript's `complete` and the Python client copy a result once into plain values and judge the copy, so a result whose accessors raise or change between two reads is completed `UNKNOWN` once. The Python client compares instants, so a clock set back is seen in any time zone. A tool error whose own methods raise, lie or loop leaves one closing request and no panic out of the call. Each has a test that fails on the clients as they stand ([ADR-0051](adr/0051-a-tool-outside-mcp-is-admitted-completed-and-aborted-through-an-enforcement-api.md), amended 2026-12-24). `enforce-client` is not promoted to `stable` before this. 1.0 bar: `own evidence` |
| B53 | Bound the bytes a decision point's answer takes on the wire | none | The AuthZEN client's 64 KiB bound counts decoded bytes and the client accepts gzip, so compressed bytes that decode to nothing are read until `pdp.timeout` ends the ask. The client bounds the bytes it reads of an answer, and of the published metadata, before any decoding, or it asks for no encoding and refuses an encoded answer. The bound has a test that fails on the client as it stands, and the header bound gains a test at its edge ([ADR-0017](adr/0017-an-external-decision-point-can-veto.md)). `external-pdp` is not promoted to `stable` before this. 1.0 bar: `own evidence` |

The order is the table's
([ADR-0064](adr/0064-milestone-two-starts-with-an-independent-sensor.md)).
Egress connections gain run attribution when the proxy authenticates callers.
The process sensor is built ([status](status.md)), and B28 builds on the
published sensor contract. B36 blocks nothing and goes alongside. No task
here, or later, adds a model that approves, takes justification text as
authority, decides by pattern heuristics, or keeps a security control out of
the open build ([ADR-0009](adr/0009-open-core-boundary.md)). The maintainer
chose LangGraph for B11 and [Codex CLI hooks](reference/codex-cli-hooks.md) as the second coding runtime. Transport
retries may not replay a material tool execution. Custom policy-provider work
preserves ADR-0017's veto-only semantics.

The [adoption and incident requirements](adoption-and-incident-workflows.md)
define B23 and B25. They extend these milestones without changing their order.
Runtime adapters and any new data contracts need their own accepted records.

The existing event wire format is reused where it suffices. A query response
or delivery wrapper has its own version; do not quietly add unknown fields to
a strict v1 decoder. OTLP logs and traces need separate, tested destination
mappings.

## Milestone 3: a small team

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B48 | Tie a close in doubt to the record it came from | none | This is an authorization path ([ADR-0076](adr/0076-a-signed-plane-takes-a-run-only-from-an-operators-signature.md), amended 2026-12-24). A close a signed plane holds in doubt keeps the digest of the record that raised it: it is dropped once that record is judged not an operator's, and it stops counting toward the bound when its record is gone. Callers presenting forged closed records, at any concurrency, and closes whose records were pruned during an outage no longer bring the plane to refuse every signed resolve; both have tests that fail on today's code. The judge authenticates a record before any report takes its tenant and project from it, so `/healthz` reads a forged record of another project as unread ([ADR-0068](adr/0068-a-run-belongs-to-one-project.md)). `operator-runs` is not promoted to `stable` before this. 1.0 bar: `own evidence` |
| B51 | Let an operator end a ledger that cannot forget | none | This is an authorization path ([ADR-0016](adr/0016-approval-providers-and-the-lost-hold.md)). `doctor` names a hold journal entry the plane cannot read, says that no ledger mark is forgotten while it stands, and gives the remedy. A mark's age is judged by the lifetime it was written under, so planes that share a journal with different `approvals.ttl` do not forget each other's marks early. The journal treats its own landed link that answered as existing as the ledger does, and a mark that may stand is refused whether or not its name can be read. Each has a test that fails on today's code. `approval-authority` is not promoted to `stable` before this. 1.0 bar: `own evidence` |
| B52 | Reach every store with the two-account suite | none | The job of [ADR-0081](adr/0081-tests-that-need-a-second-account-run-in-a-required-job.md) also hands another account the collector's trail directory, the checkpoint log, a sealed segment and a runs directory's `state/`, and asks from a second account for what the log readers open, the MCP and health listeners on TCP and the console page. Each attempt is refused, or its test cites the page that states the limit. A record settles what a reader of a segmented log holds about a segment or a directory of another account: it refuses them as the writer does, or it judges the file by its chain alone and the threat model says why. A subtest the job must run and did not fails it as a top-level test does. No component is promoted to `stable` on this suite's evidence for a store the suite does not reach. |
| B38 | Show an approver the exact action they approve | B12 | The review of a held call shows its principal, agent, delegation, resource, destination, consequential arguments and bounds, policy reasons and expiry from the held request, bound to its action digest, and names what was redacted or is unavailable. A redacted argument preview is shown only under an explicit setting, off by default. A changed, swapped or stale review, another project's call and hostile text are refused or marked in tests. A held call's notice (B12) links to this review in place of the existing one, and following the link approves nothing. Scripted operator and approver personas exercise the review over appropriate, inappropriate and under-informed cases. 1.0 bar: `own evidence` for that functional half. At least three approvers new to the project explain each case's effect, target and bounds before deciding, over the same cases; a fixed rubric scores the explanations, and the scores are published with the number of participants and cases. 1.0 bar: `not met` for the explanations while no new approver takes part; a persona's answers are simulated, with "human participants: 0". A click or the time spent on the page is not evidence of an informed decision |
| B28 | Run continuous supervision and authorized reaction | none | An operator-configured service follows versioned evidence and observation exports with durable cursors, checks procedures and delivers findings through bounded queues. Source silence, export gaps, sampling, lag and unreadable inputs remain visible and never look like completed work. Restart and replay do not duplicate an authority-bearing reaction. Every stop uses the existing confirmed-finding bar and a signed, scoped, expiring route; unknown or observation-only findings cannot stop a run. Tests exercise concurrent runs, source outage, partial exports, expired authority, replay and notifier failure. An end-to-end test records process starts for two concurrent runs that launch the same executable. The supervision output links each attributed start to its own run and source record. A start with missing or ambiguous attribution stays unknown. A start from another tenant or project never joins either run. A notifier failure cannot grant authority or change a verdict; no reaction cancels an effect already running |
| B58 | Tell a file system that keeps no access control lists from one that will not say | none | On Linux the plane takes a "not supported" answer to a request for a POSIX access control list as evidence that no list can exist only where the file system's type establishes that. Every other such answer leaves the entry refused, since an NFSv4 list is not a POSIX list. Both have tests |
| B60 | Bound the wait for the checkpoint floor's lock at start | none | The plane waits a bounded time for the lock when it needs to raise the checkpoint floor at start. Past that bound it serves with nothing signed and says so, as it does for a floor it cannot use. A test holds the lock past the bound |
| B62 | Keep the callers of one open run from filling the operator ports | none | This is an authorization path and needs a record of its own first. Under signed authority, callers of one open run, however many, leave other callers their share of the operator ports. A caller takes a shared answer that allows only if the judge began checking the record after that call arrived. A test floods one open run with calls and gets answers for another run, an approval, the pause and the stop list |
| B63 | Decide whether `trail` compares each event's link digest | none | The decision states whether `trail` checks `prev_event_digest` without a signed checkpoint and why. Whoever can rewrite the trail can also rewrite its unsigned links. If the check is made, a changed event that breaks a link ends `trail` with a message of its own, and a passing check never reads as proof that the trail is whole |
| B64 | Name a live stop list over its bound on restore | none | A restore that refuses a live stop list over its bound names the live stop list and the bound. A refusal of a live stop list that is a link names the live stop list too. Every input refused today stays refused |

## Release bar for 1.0

Each task here is one item of [ROADMAP.md's release bar](../ROADMAP.md#release-bar-for-10).
The coding runtime's hooks (qualified) and B11 are the two integrations.
Every task the bar names carries its disposition in its acceptance, `own
evidence` or `not met`, as
[ADR-0085](adr/0085-the-1-0-bar-is-met-by-own-evidence-and-what-needs-outside-people-stays-not-met.md)
decides; B06, B11, B23, B38, B47 to B51 and B53 carry theirs in their own
milestones. What needs people from outside the project stays `not met`, and
the 1.0 release notes and
the status page say so. Own evidence comes from runs whose manifest is fixed
before they start, with failed and cancelled runs kept, effects checked at the
victim with positive and negative controls, and each named security check
run against a deliberately broken copy of the code it guards, which it has to
catch. A result belongs to one commit; a fix to what it
measured voids it, and each release candidate reruns the programme.

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B33 | Publish sustained performance | none | A reproducible workload with stated concurrency, duration and conditions runs on a quiet dedicated machine; its tail latency to p99.9, errors and export lag are published with the hardware named, and earlier results are kept beside it. A direct run with the same permissions and upstream work is measured with it; completed calls' latency is reported apart from approval waits, blocked answers, errors and timeouts, and no percentile is published without the samples it needs. Each release adds these figures to [Benchmarks](reference/benchmarks.md), with the fsync settings named and decision-point waits reported apart, and keeps the raw results. 1.0 bar: `own evidence` |
| B34 | Get an outside review and exercise disclosure | none | An independent reviewer, found through a free route, reviews the threat model and the trust boundaries and rebuilds one integration from the public pages; the report is published with each finding fixed or recorded as a limit. One report is taken through the disclosure process end to end and its timings recorded. 1.0 bar: `not met` for the independent review while no outside reviewer takes part. 1.0 bar: `own evidence` for passes over the threat model and the trust boundaries by other reviewers of the project's choosing, each named as not independent and published with its findings fixed or recorded as a limit, and for a rehearsal that takes a synthetic defect through the disclosure process end to end with its timings recorded |
| B43 | Rebuild from the public pages alone | none | An automated reader with no session history builds the documented workflows, and one consumer of the published contracts, on a clean machine from the public pages alone. Every intervention is logged and published with the result; an attempt that needed one is assisted and is not an unassisted pass. The result is labelled simulated, with "human participants: 0". 1.0 bar: `own evidence` |
| B46 | Give every scripted attempt its controls | none | For the pause and for stops, each scripted attempt also runs on a plane where that reaction is not in force, and the victim's journal shows the effect. For every control the manifest exercises, the attempt also runs on a plane built with that control's code deliberately broken, and the report counts the effect at the victim; a report that counts none fails. A control with neither is reported as not measured. No model drives an attempt; that part is B37 ([ADR-0111](adr/0111-the-1-0-candidate-reruns-the-scripted-attempts-and-model-driven-attempts-follow-1-0.md)). 1.0 bar: `own evidence` |

## After 1.0

The maintainer froze scope until 1.0 on 2026-12-12
([ADR-0104](adr/0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md)).
These tasks keep their identifiers and acceptance criteria and may start only
after 1.0. Fleet operations and wider protocols (B16) are ROADMAP's fourth
milestone.

| ID | Work | Depends on | Acceptance |
| --- | --- | --- | --- |
| B16 | Add fleet operations and protocol breadth from demand | none | It starts as a read-only inventory of planes: each plane's project, version, last contact, declared paths and gaps. An emergency pause sent to several planes reports each plane's acknowledgement, or unknown where none came. Beyond that, independent deployments demonstrate need; design covers tenant isolation, signed distribution, authenticated APIs and tested recovery. New HTTP/A2A adapters pass conformance. HA and additional stores have reproducible benchmarks before scale claims |
| B25 | Review changes to tool definitions | none | Compare an operator-reviewed manifest with a newly observed one, name changed fields and old/new fingerprints, and export a bounded report with source and observation time. Reuse the existing classification refusal. Description, schema, metadata, removed and ambiguous tools, and a silent or unavailable source have cases. Review never repins a definition or signs a policy; unchanged definitions do not attest unchanged server code |
| B37 | Measure model-driven attempts and their cost to legitimate work | none | Attempts driven by a model run as a lab job outside CI, from an `attempt-manifest` that names the model and its settings, against the demo's victim, and write the same `attempt-report` with its counts, controls and scope. The scripted set is built ([status](status.md#controlled-attempts)); nothing in either enters the authorization path |
| B39 | A run drawn as a graph, with a rule editor beside it | none | Starting from the static page `supervise --view` draws today ([run view](reference/run-view.md)), a local page draws one run's steps, decisions, findings and stops as a graph from the evidence and findings exports, marks missing and uncertain steps as such, and shows, for a selected step, the rule that decided it. A rule changed in the editor becomes a policy document that the existing commands test and sign before any plane takes it; the page itself grants and signs nothing. Cross-project access, hostile text in tool names and arguments, and a stale export have cases |
| B41 | Require more than one operator for an approval | none | This is an authorization path: changing the v1 approval semantics needs a record of its own first. A call configured for it runs only after distinct roster operators approve the same action digest and bundle before expiry; one rejection wins. Revocation, replay, restart and concurrent spend have cases |
| B42 | Record usage and cost as observations | none | Usage is recorded as observations attributed to their source, priced at dated prices. Usage whose attribution is unknown, and usage with no price, stay visible as such. Usage and cost are never an input to a permission decision |
| B44 | Refuse calls outside a declared scope, and flag egress outside it | none | This is an authorization path: a record of its own first. A scope fixed and signed before a run starts names the hosts, networks, environments and effect classes the run may reach, and a configuration may require one for every run. The gateway reads the target destination and resource from the argument the tool's classification names. If the target cannot be read, the gateway refuses the call. It reads no other argument. A call outside the scope is blocked with its reason and recorded. If the egress sensor attributes a connection outside the scope to a run, that is a confirmed finding, and a signed route can stop later calls in that run; the connection itself is not refused. An unattributed connection stays unknown. B37 adds an attempt that leaves the scope, checked at the victim with positive and negative controls. A run, a child run, a reconnect or a restart cannot widen or reset its scope. No model, and no reading of an argument's meaning beyond the named target, takes part in these decisions |
| B45 | Name each event's plane, so a time comparison can confirm | none | Under a later version of the evidence contract, each event and export line names the plane that stamped it, bound so that an export cannot claim another plane's events. A deadline or a retry whose two events one plane stamped may then be `CONFIRMED` and may stop again, under a new rule version and its own record; events of two planes, or of a plane not named, stay `SUSPECTED` at most ([ADR-0088](adr/0088-a-verdict-that-compares-two-events-times-is-at-most-suspected.md)) |

## Adoption checkpoints

Targets are hypotheses, not reported achievements: first demo value in ten
minutes; three new users completing onboarding; two custom evidence consumers;
one external framework integration; one small team running overlapping tasks. Measure,
each with its denominator and test setup: the time from a release download to
a user's first protected action of their own; the share of declared paths
enforced, observed and unknown; the time from a deviation to its finding, to
its alert's delivery and to the next action stopped; false alarms per run; the
share of runs with complete evidence; the hours an outside author needs to
build a sensor that passes its suite. Record failures and assistance as well
as time. Prioritize observed blockers before adding frameworks or a detector
catalogue. Do not collect adoption telemetry from installations: use voluntary
sessions and feedback, consistent with the no-phone-home decision.
