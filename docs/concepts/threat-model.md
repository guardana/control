---
title: Threat model
summary: What the plane protects, from whom, what it does about each attacker today with the code and the test behind it, and where it stops.
type: explanation
covers: [adapters/mcp/**, adapters/authzen/**, adapters/otel/**, cmd/guardana-gateway/**, cmd/guardana-control/**, internal/gateway/**, internal/gatewayconfig/**, internal/core/**, internal/approvals/**, internal/holdjournal/**, internal/pause/**, internal/console/**, internal/trailfile/**, internal/spool/**, internal/policykey/**, internal/policy/bundle/**, internal/policywatch/**, internal/policystate/**, .goreleaser.yaml, .github/workflows/release.yml, cmd/guardana-notifier/**, adapters/notifier/**]
---

# Threat model

Nothing in this repository is a security boundary yet
([status](../status.md), [SECURITY.md](../../SECURITY.md)). This page says
what the plane protects, from whom, what it does today and where it stops. Each defence names its code and, where one exists, its test.

## What is in scope

- The MCP gateway, `guardana-gateway run`, and `dev`, which runs one on the
  loopback ([reference/dev](../reference/dev.md)).
- The approvals commands and the local page, `guardana-control approvals` and
  `console` ([reference/console](../reference/console.md)).
- `guardana-gateway collect`, its trail, `trail` and `prune`.
- The policy key, `policy keygen`, `policy sign` and the signed bundle a plane
  loads; the freshness key, `policy renew`, the statement it writes and the
  serial floors that keep a bundle current.
- The runs directory and the `runs` commands: a record there, under `signed`
  only an operator's signed one, opens a run ([reference/runs](../reference/runs.md)).
- The trust roster and the operator keys that sign under
  `approvals.authority: signed`.
- `observe`, `coverage`, `supervise` and `notify`, which read files after the
  fact and decide nothing; `notify` posts to a webhook or runs a program
  (`guardana-notifier` ships for chat and mail); `--webhook` and
  `guardana-notifier` read owner-only secret files, and `--held` reads the
  approvals directory, refusing to start if writable.
- The release archives, the container image, and what proves where they came
  from ([RELEASING.md](../../RELEASING.md)).

The agent, its model, the MCP servers and a collector someone else runs are
outside the plane and appear below as parties it deals with.

## What is protected

| Asset | What an attacker gains by it |
| --- | --- |
| the decision on a call | a call that runs although its policy blocks it, or one blocked although it may run |
| an approval and its binding | one approved action run with other arguments, under another bundle, twice, or after it expired ([approvals](approvals-and-the-held-call.md)) |
| the signed policy and its key | any rule they like, on every plane that pins the key's public half |
| the policy's freshness and its floor | an older signed bundle served again, or a stale one taken as current |
| the evidence | a record of something that did not happen, or no record of something that did |
| the pause switch | calls that run although an operator stopped them, or every call stopped |
| credentials a plane holds | the collector's and the decision point's header values, and the variables an upstream's `env` list hands its command |

## Who it is meant to stop

The main attacker is **the agent itself**, when it is wrong or content it
read steers it.

## Trust boundaries

```mermaid
flowchart TD
    accTitle: Trust boundaries
    accDescr: The agent reaches the plane over MCP with no credential and may have paths around it; one account on the plane's machine holds the plane, its stdio upstreams, its files and the approvals page, another account is refused on the files by their mode, on the pause file, the approvals directory, the hold journal, the trail and the key by their owner too, and on the spool's directory, whose owner and mode are checked; the plane sends HTTP upstreams the authorized bytes, a decision point no arguments, and a collector its evidence.
    Agent["Agent and its model"] -->|"MCP; a run token under runs.dir"| Plane
    Agent -.->|"a path around the plane"| Http
    subgraph Host["The plane's machine"]
        subgraph Own["One account: the plane's user"]
            Plane["Gateway process"]
            Child["stdio upstream: a child given a fixed few variables and its env list"]
            Files["Approvals, runs and floor directories, pause file, hold journal, trail, key"]
            Spool["Spool"]
            Page["Approvals page and commands"]
            Collect["collect"]
        end
        Other["Another local account"]
    end
    Plane --> Child
    Plane -->|"reads answers and pauses, writes evidence"| Files
    Plane -->|"writes evidence first"| Spool
    Page -->|"writes answers and pauses"| Files
    Browser["Browser"] -->|"loopback, a token traded once"| Page
    Other -.->|"refused on mode; pause file, hold journal, trail and key on owner"| Files
    Other -.->|"files 0600, directory owner and mode checked"| Spool
    Other -.->|"refused 401 without its credential"| Collect
    Plane -->|"exactly the authorized bytes"| Http["HTTP upstream"]
    Plane -->|"identity, action, resource; never arguments"| PDP["Decision point"]
    Plane -->|"OTLP: https, or a unix socket of the collector's account"| Collector["A collector"]
```

Sources: `adapters/mcp/listener.go`, `cmd/guardana-gateway/adapter.go`,
`internal/approvals/dirid.go`, `internal/pause/snapshot.go`,
`internal/console/console.go`, `cmd/guardana-gateway/collect.go`,
`adapters/authzen/mapping.go`.

A dotted line is a path around the plane or a write the file checks refuse.
The account is this build's strongest boundary
([another local account](#another-local-account)).

## An agent that is wrong or steered

What the plane does today:

- Every `tools/call`, `resources/read` and `prompts/get` that reaches the plane
  is decided before the upstream sees it, and a blocked call never reaches it
  (`adapters/mcp/middleware.go`; `TestBlockNeverReachesUpstream` in
  `adapters/mcp/call_test.go`).
- A tool no operator classified is blocked with `ACTION_UNCLASSIFIED` in every
  mode but `OBSERVE`. Classification is the operator's override pinned to the
  tool definition's fingerprint; the tool's own annotations never classify
  (`adapters/mcp/manifest.go`; `TestOverrideMustPinTheFingerprint`).
- The upstream receives exactly the bytes that were authorized. A disposition
  whose digest does not match its bytes is aborted unsent; sent bytes that
  differ halt material calls until the plane restarts (`internal/gateway/close.go`;
  `TestMismatchNeverSends`, `TestCloseRecordsAMismatchAndHaltsMaterialCalls`).
- An approval runs one call, with the bytes and bundle it was given for, once,
  before it expires (`internal/gateway/resume.go`;
  `TestConcurrentIdenticalRetriesExecuteOnce`).
- The agent cannot name itself. The principal and the agent are the
  listener's configuration; the client's `initialize` `clientInfo` is a tag
  the digest leaves out (`adapters/mcp/translate.go`;
  `TestClientInfoNeverReachesTheDigest`). A tag under the plane's flow prefix
  is refused (`internal/gateway/flow.go`; `TestAProducersFlowTagIsRefused`).
- After a run took in untrusted content, a policy's `flow` rule blocks calls to
  untrusted destinations (`internal/gateway/flow.go`;
  `TestTheToxicFlowIsDeniedAcrossSessions` in `internal/gateway/e2e/`).
- An operator can pause every call, an upstream, a tool, or one run, agent
  or principal (`internal/gateway/pause.go`;
  `TestAPauseAtEachScopeBlocksExactlyItsCalls`).
- A policy counts as current only while a signed freshness statement bound to
  its bundle is within its budget; without one a mode that enforces blocks
  material calls. The plane's serial floor is on disk, so a restart onto an
  older bundle is refused (`internal/policywatch/`;
  `TestAnUnconfirmedPlaneBlocksMaterialCalls`,
  `TestAStartBelowOrBesideTheFloorIsRefused`).

What it does not do:

- **A plane in `OBSERVE` stops nothing its policy decides**: it records the
  decision and runs the call regardless
  ([enforcement modes](enforcement-modes.md)); only the plane's own causes, a
  pause among them, and an untranslatable call still block. `mode` has no
  default, so a plane runs in `OBSERVE` only when configured so
  ([ADR-0032](../adr/0032-the-enforcement-mode-has-no-default.md)).
- It does not read what a call means
  ([policy format](../reference/policy-format.md)). No
  constraint reads the arguments, which enter as a hash, except the one value
  an override's `resource_from` points at. A harmful call that a rule allows
  runs.
- It does not see a call that bypasses it: an agent, or a tool behind it,
  that reaches an upstream directly or runs code goes around it. Which
  network paths and credentials an agent holds is the operator's to arrange.
- It knows the end user only under `token_file`, where a call's bearer token
  names its principal; otherwise every call on a listener is the one configured
  principal ([MCP coverage](../reference/mcp-coverage.md)).
- The flow state is a lower bound: a run starts clean, and the user's prompt,
  tool descriptions, listed resources and prompts, and tools outside the
  plane are not tracked
  ([ADR-0021](../adr/0021-a-run-carries-what-it-took-in.md)).
- A pause takes effect up to one poll interval after it is written, and never
  stops a call already running ([ADR-0019](../adr/0019-an-operator-can-pause-calls.md)).
- Freshness trusts the plane's clock: a plane restarted with its clock set
  back into its last statement's budget, counted from that statement's
  `issuedAt`, takes it as current again; a clock behind the verified time,
  the latest `issuedAt` the plane verified, decides nothing: every call is
  `POLICY_STALE` and blocked outside `OBSERVE`, fail-open reads included.
  Restoring the floor's volume
  rolls the floor back with it
  ([ADR-0038](../adr/0038-a-signed-freshness-statement-and-a-serial-floor.md)).

## A hostile or compromised MCP server

What the plane does today:

- A changed tool definition changes its fingerprint; once the list refreshes,
  the tool is unclassified until the operator looks, and a call admitted
  earlier runs only under `OBSERVE` (`adapters/mcp/manifest.go`;
  `TestFingerprintCoversTheWholeDefinition`,
  `TestACallAdmittedBeforeARefreshRunsUnderObserveOnly`).
- A server cannot answer as the plane: the plane's marker is stripped from
  what a server sends, so its answer never reads as the plane's pending or
  block (`adapters/mcp/answer.go`; `TestUpstreamCannotAnswerAsTheGateway`,
  `TestUpstreamCannotForgeABlockedRead`).
- A result nobody declared trusted makes its run untrusted, so a flow rule can
  fire on the next call (`adapters/mcp/translate.go`;
  `TestWhatNoOverrideClassifiesReturnsTheRestrictiveAnswer`). Past
  `flow.max_runs` runs a new principal's calls have no run: a flow rule reads
  their flow as unknown, and what they return taints nothing.
- A server's lists are bounded and timed out, a call is bounded by
  `upstream.call_timeout`, an HTTP server's redirect is not followed, and an
  HTTP answer other than an event stream is read no further than 16 MiB
  (`TestUpstreamListIsBounded`, `TestUpstreamListIsTimedOut`,
  `TestAnUpstreamRedirectIsNotFollowed`,
  `TestAnOversizeUpstreamAnswerFailsTheCallInBoundedMemory`). A transport
  failure reaches neither the agent nor the log with the URL
  (`TestATransportFailureNeverQuotesTheEndpoint`).
- A server's sampling, roots and progress requests reach no agent
  ([MCP coverage](../reference/mcp-coverage.md)).

What it does not do:

- **It does not judge what a result says.** Whatever a server returns,
  injected instructions included, reaches the agent as it was sent, but for the
  plane's own `_meta` keys, an answer asking for input, which ends in a fixed
  error, and an answer that quotes a credential the plane
  sends, which is withheld (below). The plane records a hash of a result it can
  encode.
- Tools keep the server's descriptions: list shaping can hide denied and
  unclassified tools, never rewrite descriptions. Fingerprints miss initially
  hostile definitions, catching changes only on reread (`list_changed`, on
  `2026-07-28` stream reopen or failed reopen, or `upstream.list_refresh`, 5m
  default), until which the old definition holds (`adapters/mcp/watch.go`;
  `TestAnUpstreamWithoutAStreamIsReadOnThePeriod`).
- It cannot see what a server did with the bytes it got.
- **A `stdio` upstream is a child process of the plane**: it runs as the
  plane's account and can read and write everything that account can
  (below). The plane hands it only `PATH`, `HOME`, `LANG`, `LC_ALL`, `TMPDIR`,
  `USER` and the variables its `env` list names, and that list refuses any
  name under `GUARDANA_CONTROL_`, so the plane does not pass the header
  credentials (`cmd/guardana-gateway/adapter.go`;
  `TestAStdioUpstreamGetsOnlyTheEnvironmentItIsGiven` in
  `cmd/guardana-gateway/adapter_env_test.go`;
  [ADR-0028](../adr/0028-a-stdio-upstream-gets-only-the-environment-it-is-given.md)).
  A hostile server running as the plane's account can still read the plane's
  environment itself, on Linux from `/proc`, and its configuration file, so
  run a server you do not trust under another account or over HTTP.
- **An upstream's answer that quotes a credential the plane sends** reaches
  the agent as a fixed answer, so an upstream that echoes its request, its
  environment or its configuration does not hand the agent a way around the
  plane ([ADR-0042](../adr/0042-an-answer-that-quotes-a-configured-credential-is-withheld.md)).
  An upstream that sets out to leak a credential it was given can still spell
  it so the scan misses it, and an agent that can make an upstream echo its
  guesses learns from which echo comes back withheld whether a guess is a
  credential; each withheld answer is logged by the matched key and counted.
- An HTTP upstream may be `http`: nothing requires TLS to it, and anyone on
  that path can read and forge the arguments and results.

## A decision point that is slow, wrong or hostile

The decision point can only veto what the signed bundle allows
([ADR-0017](../adr/0017-an-external-decision-point-can-veto.md)).

What the plane does today:

- It never grants. Whatever the answer, the kernel allows no more than the
  bundle would with every veto rule deleted (`TestTheAnswerNeverGrants` in
  `internal/core/`).
- Silence blocks. A timeout, an error, an unreadable answer and a full
  in-flight bound each leave the call undecided, which blocks in every mode
  that enforces (`TestSilenceBlocksEveryEffectClass`,
  `TestSilenceBlocksEveryEffectClassUnderEnforce`, `TestDeadline`,
  `TestInFlightBound`).
- It is told the identity, the action, the resource and the destination, never
  the arguments, their hash or a digest (`TestNeverSent`).
- Plaintext needs `pdp.allow_plaintext` and a loopback IP literal, and no
  proxy from the environment is used
  (`TestPlaintextOnTheLoopback`, `TestProxyFromTheEnvironmentIsNotUsed`).

What it does not do:

- A forged or mistaken `true` removes a veto, and a hostile decision point
  can deny everything it is asked about.
- With `pdp.allow_missing_request_id` on, a relay that shares connections to
  the decision point can cross two answers unseen
  ([status](../status.md#external-pdp)).
- An approval binds the bundle digest, not the decision point's policy, which
  can change unseen.
- The resource id is sent, and where an override's `resource_from` reads it
  out of the arguments, that is argument content.

## Another local account

What the plane does today:

- The configuration file is refused when it, or any directory or link on its
  path from the root, is owned by an account other than the plane's or root,
  or another account may write it (a sticky directory, or root's on a
  read-only mount, excepted), and when it has a second name. The group's write bit is refused: on
  macOS every account shares `staff`, and under a POSIX ACL
  the group bits are the mask a named account writes through
  (`internal/gatewayconfig/pathwalk.go`;
  `TestEveryDirectoryOnThePathIsJudged`, `TestALinkIsJudgedWhereItLies`,
  `TestAFileWithASecondNameIsRefused`). A read-only mount is root's word;
  another mount may still write the directory.
- The approvals directory is refused when another account owns it or the
  group or world may write it. It is judged again at every call, and a
  change of owner or directory is refused; each record is `0600`, or
  `0640` under `signed`
  (`internal/approvals/dirid.go`; `TestADirectoryAnotherAccountOwnsIsRefused`,
  `TestADirectoryOthersMayWriteIsRefused`,
  `TestADirectoryLoosenedAfterOpenIsRefusedByBothHandles`).
- A pause file or its directory owned by another account (under `signed`, by
  the plane's), or writable by the group or world, is an unknown pause state, and the plane blocks every
  call (`internal/pause/snapshot.go`;
  `TestAPauseFileOwnedByAnotherAccountIsUnknown`).
- The hold journal's directory is refused when the group or world may
  write it or another account owns it, at the start and every call, and an
  entry another account owns is not read; the journal reaches its entries only
  through the directory it opened, so one put at the name later is refused
  (`internal/holdjournal/journal.go`;
  `TestADirectoryAnotherAccountOwnsIsRefused`,
  `TestAFileOfAnotherAccountIsNotRead`,
  `TestADirectoryChangedUnderTheJournalIsRefused`).
- A private key file another account owns or has any permission on is
  refused (`internal/policykey/private.go`; `TestReadPrivateModeTable`).
- Segments are `0600` in `0700` directories; writers refuse other owners,
  other-writable files or other-reachable directories. Readers skip those
  checks, trusting logs their owner lets them read and accepting same-length
  middle-line edits in sealed observation or finding segments
  (`internal/trailfile/writer.go`, `internal/segmentlog/dir.go`;
  `TestOpenCreatesAFileOnlyItsOwnerMayRead`,
  `TestOpenRefusesWhatAnotherCouldWrite`,
  `TestOpenRefusesADirectoryAnotherAccountOwns`,
  `TestADirectoryAnotherCouldWriteIsRefused`,
  `TestIsolationATrailIsReadByTheAccountsItsOwnerLetsIn`,
  `TestIsolationALogIsReadByTheAccountsItsOwnerLetsIn`,
  `TestIsolationAReaderTakesAnObservationItsOwnerChanged`).
- The approvals page listens on `127.0.0.1` only, answers only its exact
  `Host`, and needs a session traded once from a printed token; each refusal
  leaves the record pending (`internal/console/`;
  `TestEveryRefusalLeavesTheRecordPending`,
  `TestThePrintedTokenIsTradedOnce`).

What it does not do:

- **The health listener takes no credential, and the MCP listener none but a
  run token under `runs.dir`.** Any account reaching them calls tools as the
  listener's principal, under any run whose token it holds, and reads the
  counters; both default to `127.0.0.1`.
- **`collect` trusts whoever holds its credential**, answering others 401
  (`TestARequestWithoutTheCredentialIsRefusedBeforeItIsRead`): who reads its
  file or the plane's configuration, or runs as `export.collector_uid`, gets
  it ([ADR-0072](../adr/0072-the-collector-keeps-bounded-segments-of-one-project-behind-a-credential.md),
  [ADR-0080](../adr/0080-evidence-leaves-a-plane-over-a-unix-socket-or-tls.md)).
- Any account that can read a statement, bundle, route or roster can lock
  it, refusing every write until it lets go: renews fail, the statement ages,
  and the plane turns stale, refusing calls but granting nothing.
- A peer `health.socket` or a unix collector admits can pass its connection
  on (`SCM_RIGHTS`): trust stops at its account.
- `setup apply` routes one project-file entry of one client to the plane.
  Writers can revert it; built-in tools and other servers bypass it
  ([clients](../reference/mcp-clients.md#paths-that-bypass-the-gateway)).
- Most checks read owner and mode, not ACLs. Linux and macOS refuse ACLs under
  `signed` (configuration file, `trust.root_public_key`, `trust.roster`,
  `pause.file`, `reaction.route`, `reaction.stops`, `records/` in `runs.dir`
  and ancestor directories) and on `export.authorization_file` itself; on
  Linux, file systems that cannot report ACLs (like `tmpfs` without ACL
  support) also refuse start there. Otherwise Linux checks mode (bounding POSIX
  ACLs, not NFSv4's); on macOS, `0700` trail and hold journal directories
  accept ACLs that let others write, and `run` and `doctor` warn of
  configuration ACLs (`dev` and `attempts run` too for credentials), still
  starting (`cmd/guardana-gateway/authority.go`,
  `cmd/guardana-gateway/plaintext.go`, `cmd/guardana-gateway/serve.go`,
  `internal/gatewayconfig/notwritable.go`,
  `internal/gatewayconfig/notwritable_linux.go`,
  `internal/gatewayconfig/authorization.go`).

## The same local account

The plane's account controls everything on disk no operator signs. **Any process running as that account can sign a bundle or a statement
with a key it can read, lower a floor, read the plane's environment, its header
credentials included, and rewrite the evidence; outside
`approvals.authority: signed` it can also approve, reject, pause and unpause.** That includes a
`stdio` upstream, the page's starter, and a tool behind the plane that can
write files ([ADR-0016](../adr/0016-approval-providers-and-the-lost-hold.md),
[ADR-0019](../adr/0019-an-operator-can-pause-calls.md),
[ADR-0023](../adr/0023-a-local-page-answers-through-the-directory.md)).

What bounds it:

- A record in the approvals directory carries no trail, envelope or decision,
  so a forged record cannot graft events onto a trail. The plane checks every
  field of an answer against its own record of the hold
  (`internal/gateway/resume.go`; `TestThePipelineNeverTrustsTheStoresApproval`
  in `internal/gateway/store_test.go`).
- A writer of that directory can still deny a chosen action and bundle
  (ADR-0016); only the plane's ledger marks an approval spent.
- Under `signed`, approvals, pauses, runs and stop lists count only signed by
  roster operators ([signed operations](signed-operations.md)), and the plane refuses to start when its account may write
  the roster, the pause file, the run records or the stop list (ADR-0073,
  ADR-0075, ADR-0076, ADR-0077). That account still owns every floor: it can
  lower one, or withhold a newer roster until the held one expires, but no
  longer put an older roster in place.
- The gateway binary holds none of the approver's code, no private-key
  parser and no code that makes or lowers a floor, so the process that serves
  agents cannot answer an approval, read a signing key or reset its own floor
  (`cmd/guardana-gateway/symbols_test.go`).

Where the agent, its tools, the plane and the approver run as one account, as
under `dev`, that boundary separates none of them.

## Someone on the network

What the plane does today:

- The export endpoint has to be `https` or a unix socket, an `http` one is
  refused at load and by the exporter, and no redirect is followed
  (`internal/gatewayconfig/check.go`, `adapters/otel/options.go`;
  `TestPlaintextExportIsRefusedNamingTheRelease`,
  `TestAPlaintextCollectorIsRefused`, `TestARedirectIsNeverFollowed`).
- A browser origin the operator did not list is refused, a loopback origin
  included, and a loopback origin is admitted only while the listener is on the
  loopback (`adapters/mcp/listener.go`, `internal/gatewayconfig/check.go`;
  `TestOriginIsValidated`).
- `collect` listens on a unix socket only (`TestCollectListensOnAUnixSocketOnly`),
  and `dev` binds and reaches loopback IP literals and its collector's socket
  only (`TestDevAddressesAreLoopbackLiterals`).

What it does not do:

- **The MCP listener serves plain HTTP, with no TLS setting.** Without
  `token_file`, anyone who reaches it beyond the loopback calls tools as the
  configured principal, under `runs.dir` with a run token they hold; with it, a
  token sent beyond the loopback can be read.
- The health listener is the same: plain HTTP, no credential, wherever
  `health.address` puts it.
- An `https` export trusts the system's certificate roots: whoever holds a
  certificate they accept for the collector's name receives the headers and
  the events. A unix endpoint checks the collector's account instead
  (`TestACollectorOfAnotherAccountIsSentNothing`).

## A tampered release

What the project does today: the release workflow builds the archives from a
tag on `main`, writes a bill of materials for each, signs `checksums.txt`
without a stored key, attests the build provenance of every archive, and
verifies all three before it publishes ([RELEASING.md](../../RELEASING.md)).
Its commands under "Checking a download" let a user do the same.

What it does not do:

- A user who does not run those commands gets none of it.
- The checks prove which workflow built the archive from which commit, not
  that the commit was reviewed. The repository admin's own pull requests merge
  unreviewed ([ADR-0052](../adr/0052-a-change-is-gated-on-its-pull-request.md)).
- A binary built from source with `go install` carries no signature.

## Evidence: what a trail proves

Events enter the spool before their effect
([ADR-0004](../adr/0004-evidence-and-privacy-defaults.md)).
Failed initial writes block calls unless `evidence.on_unwritable: allow_reads`
permits unrecorded reads ([evidence](evidence-and-the-spool.md)). Closing
events are written after effects. Spool rejection leaves the trail open and
blocks material calls until an append succeeds. The agent still gets the
result. `trail verify` checks each chain's hash links against signed
checkpoints ([trail verification](../spec/trail-verification.md)). The
plane's public key and a signed checkpoint let readers detect alteration,
deletion or reordering of events it seals. Whoever controls the plane host
and its key can sign false checkpoints ([ADR-0096](
../adr/0096-the-trail-is-hash-linked-and-sealed-by-signed-checkpoints.md)).
`trail` checks ids and order, not `prev_event_digest`, so it cannot prove the
file unchanged: only `trail verify` catches same-size, shape-preserving edits
in checkpoint-sealed events. The plane's account can rewrite it. Anyone with
the collector's credential can
post events to `collect`. [Privacy](privacy.md) describes record contents.
