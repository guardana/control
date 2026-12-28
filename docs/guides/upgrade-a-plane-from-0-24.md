---
title: Upgrade a plane from 0.24
summary: Upgrade a plane, its operator commands and its enforcement clients from 0.24 to 0.25, and roll back.
type: how-to
covers: [internal/holdjournal/**, adapters/authzen/**, internal/supervise/**, internal/findinglog/**, internal/hookbridge/**, internal/recovery/**, clients/**, cmd/guardana-gateway/doctor_store.go]
---

# Upgrade a plane from 0.24

## When to use this

Follow these steps to upgrade a plane, its operator commands and its
enforcement clients from 0.24 to 0.25. For a plane on 0.23, first follow
[Upgrade a plane from 0.23](upgrade-a-plane-from-0-23.md) with the 0.24
binaries. Two stored formats change. A ledger mark in a hold journal is now
written as version `1.1`, which 0.24 refuses (step 4 and Roll back). A
backup's manifest under `directory` now says schema `0.1` (step 7). No other
format that 0.24 reads or writes changes its version, and the wire contract is
unchanged. See [format versions](../reference/versions.md) and the
[CHANGELOG](../../CHANGELOG.md).

## Prerequisites

- Know which planes share an `approvals.hold_journal_dir`: they are upgraded
  together (step 4).
- If a plane asks an external decision point (`pdp.identifier` is set), read step 5
  before you start: it can block calls.
- Know each plane's `approvals.ttl`: rolling back needs it.

## Every plane

### 1. Upgrade the binaries

Stop the 0.24 plane. Upgrade each `guardana-gateway` and `guardana-control`
binary. Both release archives now also hold a third binary,
`guardana-notifier`; a plane does not need it. With the plane still stopped,
run `guardana-gateway doctor --config <file>` with the 0.25 binary and check
for exit `0`, then start the plane.

### 2. New warnings at a start

All four commands take warnings from one list: `run`, `dev` and `attempts run`
print on standard error, while `doctor` prints on standard output between the
settings and its first check. `run` and `doctor` warn of: a listener (no TLS)
or `http` upstream off loopback (under `runs.dir`, the listener warning says
each call's run token crosses in the clear); `pdp.allow_plaintext: true`;
credentials in files others may read, now also under `pdp.headers.`,
`pdp.proxy`, `export.endpoint` and an upstream's `endpoint`; and an `http`
`pdp.proxy` off `localhost` and loopback carrying a user or password (`https`
clears it). `run` joins `doctor` in warning of an export with no credential.
On macOS both warn of a configuration file with an access control list,
whatever it holds. `dev` and `attempts run` warn of `pdp.allow_plaintext`,
`policy.fail_open_read` and demo file credentials, `attempts run` by plane. A
warning does not stop the start. Update scripts checking standard error or
`doctor`'s output.

### 3. The upstream's tool list is read again

On planes with an MCP listener (`enforce_api` has no upstream and refuses the
key), a plane now reads each upstream's tool list again on a period,
`upstream.list_refresh` (default `5m`, from `10s` to `24h`; zero is refused),
and, on protocol `2026-07-28`, each time the upstream's change stream opens
and when that stream cannot be opened again. An upstream that logs or meters
`tools/list` sees more of them ([MCP gateway](../concepts/mcp-gateway.md),
[configuration](../reference/configuration.md)).

## Planes with a hold journal (`approvals.hold_journal_dir` is set)

### 4. Upgrade together the planes that share a hold journal

0.25 reads the marks 0.24 left in the spent ledger. 0.24 refuses a `1.1` mark:
it reports that the mark `carries an unknown field`, does not start over that
journal, and its `doctor` fails. No 0.24 plane may start over a journal once a
0.25 plane has run over it, until the ledger is empty again (Roll back). That
0.24 does not start is read from 0.24's code; it was not run.

A mark is now kept until its own approval expires, or until the time the
approval was given up when that came later, whatever `approvals.ttl` the
sweeping plane has. Marks 0.24 left are `1.0` marks and keep the old rule
until they age out: for one approval lifetime after the upgrade, give the
planes the same `approvals.ttl`, as in step 3 of [Upgrade a plane from
0.23](upgrade-a-plane-from-0-23.md) ([crash
points](../reference/crash-points.md), [approvals and the held
call](../concepts/approvals-and-the-held-call.md)).

## Planes with a decision point (`pdp.identifier` is set)

### 5. A decision point that encodes its answers now blocks

Before you upgrade, look at the headers of an answer your decision point, and
any relay in front of it, gives to a request carrying
`Accept-Encoding: identity`. If the answer has a `Content-Encoding` header,
turn compression off there for the decision point's paths first ([let a
decision point veto](let-a-decision-point-veto.md)).

0.24 let its transport ask for gzip and inflate the answer. The plane's client
now sends `Accept-Encoding: identity` with every question and with the
metadata request, decodes nothing, and refuses a `200` answer that carries a
`Content-Encoding` header, whatever its value, `identity` and an empty value
included. A question so answered gets `PDP_ANSWER_REFUSED`, which is
indeterminate and blocks the call, and `doctor` reports the metadata of a
decision point that answers so as unknown. `Content-Encoding` is not judged in
a trailer or in an interim answer.

## Planes that supervise runs

### 6. Supervising an earlier run again

Every `supervise` record written by 0.25 names rule pack version `2` and its
digest. Findings of `REQUIRED_STEP_SKIPPED`, `STEP_OUT_OF_ORDER`,
`CONTINUED_AFTER_FAILURE` and `EXCEPTION_TAKEN` have new ids, so supervising
an earlier run again writes them anew, and `notify` delivers their alerts once
more. A call of unknown outcome is no longer counted as a failed step: a
finding that `step_failed` used to waive on an unknown result now stands as
`INDETERMINATE` and may alert.

Older records are read as they are. For a finding of a rule that did not
change, supervising again a run that 0.24 logged prints
`held with other content under its verdict, not written` where it printed that
the finding was already held; nothing is written twice and no alert is sent
again for it.

## Planes with backups, clients, a hook bridge or scenario runs

### 7. Backups

A backup taken with `state backup` under `directory` now says schema `0.1` in
`backup.json`, not `0.2`; its members are the same. Every release since 0.16,
the first with `state backup`, reads that version, and 0.25 still restores a
`0.2` backup. That older releases read `0.1` is taken from their version check
in source; no old binary was run.

### 8. Enforcement clients

Upgrade the Python `guardana-control` package, the TypeScript client and
`guardana-control hook` in any order with the plane. In Python, a tool that
returns a subclass of `Result` now gets back a plain `Result` with UTC times
and without the subclass's own fields (carry them outside `Result`); a
subclass with its own constructor is reported where it ended as a bad result;
and a tool exception whose metaclass defines `__subclasscheck__` (such as
`abc.ABCMeta`) now arrives as the cause of `ToolRaised` rather than itself.

### 9. The hook bridge

0.25 reads a second profile kind, `hook-profile/v1alpha2`, beside
`hook-profile/v1alpha1`. A 0.24 bridge refuses a `hook-profile/v1alpha2`
profile and exits `2`; nothing on disk changes, so you can go back by
returning to a v1alpha1 profile ([runtime
profiles](../extending/runtime-profiles.md)).

### 10. `scenario run`

Point `scenario run` at a plane whose `/healthz` answer is at most 1 MiB,
carries `schema` `3` and has no unknown members. 0.24 did not check the
schema.

## Verify

In step 1, `guardana-gateway doctor --config <file>` exited `0` (`doctor`
fails while a running plane holds the spool). On a plane with a hold journal,
its approvals line said `the spent ledger holds N mark(s)`.

On the running plane, run one permitted tool call through each upgraded
client, and on a plane with a decision point one call that the decision point
is asked about: it must not end with `PDP_ANSWER_REFUSED`. Read `/healthz`:
its `schema` is still `3`, and on a plane with a signed runs directory
`runs.signed` now also carries `closes_signer_unknown_now`.

## Roll back

Before starting 0.24 on any plane, remove `upstream.list_refresh` (step 3) and
`GUARDANA_CONTROL_UPSTREAM_LIST_REFRESH` if set; 0.24 refuses unknown keys and
variables at start (read from 0.24's code, not run). For a plane with no hold
journal, stop the plane and put the 0.24 binaries back. No other file needs
restoring.

For a plane with a hold journal, 0.24 does not start while the spent ledger
holds a `1.1` mark. Run 0.25 with no agent connected for the longest
`approvals.ttl` of the planes that share the journal, plus a quarter of the
running plane's. Stop it and run 0.25's `doctor`: start 0.24 once its
approvals line says the spent ledger holds 0 marks, or start 0.25 again and
repeat. A mark whose approval a journal entry still names stays, so an entry
left mid-close blocks this until you stop the plane and move the entry out. An
unreadable entry keeps every mark; see [troubleshoot a
plane](troubleshoot-a-plane.md) under "`doctor` answers `unknown` for
`approvals`". Another plane's held entry with a spent mark closes when that
plane starts once on 0.25. Go back with all planes of a shared journal
together.

If the decision point's compression was turned off for step 5, it can stay
off: 0.24 reads a plain answer.
