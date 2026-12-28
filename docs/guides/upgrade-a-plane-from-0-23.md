---
title: Upgrade a plane from 0.23
summary: Upgrade a plane, its operator commands and its enforcement clients from 0.23 to 0.24, and roll back.
type: how-to
covers: [cmd/guardana-control/runs.go, cmd/guardana-control/runs_list.go, internal/runs/**, internal/trust/file.go, internal/holdjournal/**, internal/enforceclient/**, clients/**, adapters/mcp/**, adapters/authzen/**]
---

# Upgrade a plane from 0.23

## When to use this

Follow these steps to upgrade a plane, its operator commands and its
enforcement clients from 0.23 to 0.24. For a plane on 0.22, first follow
[Upgrade a plane from 0.22](upgrade-a-plane-from-0-22.md) with the 0.23
binaries. No stored format changes: 0.24 reads every file 0.23 wrote, and 0.23
reads every file 0.24 writes. See [format versions](../reference/versions.md)
and the [CHANGELOG](../../CHANGELOG.md).

## Prerequisites

- Know each plane's `tenant_id` and `project_id`. Two commands now need them.
- If two planes share a hold journal directory, a runs directory or a roster
  floor directory, read steps 3 to 5 before you start.

## Every plane

### 1. Upgrade the binaries

Upgrade each `guardana-gateway` and `guardana-control` binary. Run
`guardana-gateway doctor --config <file>` with the 0.24 binary and check for
exit `0`, then start the plane.

### 2. Name the project in scripts that close or prune runs

`runs close` and `runs prune` refuse to run without `--tenant` and
`--project`, on an unsigned runs directory as on a signed one.

```sh
guardana-control runs close --tenant '<t>' --project '<p>' '<dir>' '<run-id>'
guardana-control runs prune --tenant '<t>' --project '<p>' \
  --expired-before '<time>' --archive '<new-dir>' '<dir>'
```

Close refuses a run of another tenant or project. Prune leaves another's
trees and counts them. `runs list` takes the two flags as a filter, and now
writes a line to standard error on success: a script that treats any output
there as a failure needs changing
([ADR-0109](../adr/0109-an-operators-command-acts-on-one-project-and-a-shared-directory-keeps-stated-limits.md)).

## Signed planes and planes that share a directory

### 3. A shared hold journal

A plane now closes only the holds its own tenant and project left in
`approvals.hold_journal_dir`. Another's entries stay, and the start and
`doctor` name their count. Planes share a journal one at a time, since a
running plane holds its lock. Give them the same `approvals.ttl`: a 0.24 plane
that sweeps judges the age of every ledger mark there ([crash
points](../reference/crash-points.md#an-approved-call)). Another's entries
count toward `approvals.max_records` for new holds until their own plane starts
and closes them.

A plane whose `tenant_id` or `project_id` you change sees its earlier holds
as another's. Before such a change, start the plane once under the old names
with no agent connected, then stop it
([approvals and the held call](../concepts/approvals-and-the-held-call.md)).

### 4. A shared roster floor

A plane judges the roster it holds against `trust.floor_dir` at every lookup.
When two planes share a floor, the first to take a new roster raises it, and
the other refuses every signed act until its own `trust.roster` file holds that
roster or a later one. A plane rereads its roster file for each signature, so
there is no moment to wait for: put the new roster in place for every plane
together, and expect refusals on a plane still on the old file.

### 5. A signed runs directory

A signed plane holds a run's close in doubt when it reads the closed record
while the roster cannot be read, and refuses that run until it can judge the
record. At a start such a record refuses the start and names the run, unless
`state/` already holds that run's close: start a signed plane with its roster
readable. This holds for every signed plane, shared directory or not. Watch
`closes_in_doubt_now` under `runs.signed` on `/healthz`; at 64 the plane
refuses every signed run ([closes a signed plane
holds](../reference/runs-closes.md)).

## Planes with clients or a decision point

### 6. Enforcement clients

Upgrade the Python `guardana-control` package, the TypeScript client and
`guardana-control hook` in any order with the plane; the wire contract is
unchanged. A 0.24 Python or TypeScript client starts no tool at or past the
`expires_at` of its execution and sends one abort. The hook holds the expiry
when it reads the answer; the runtime starts the tool after the hook returns.
If `listener.execution_lifetime` is shorter than the time between a tool's
admission and its start, calls that ran late before are now not run: raise the
lifetime. A TypeScript caller of `admit` reads `abortOwed` before it returns on
`error`: an owed abort now also sets an `error` of kind `abort_owed`.

### 7. An MCP listener and its upstreams

On a stateful MCP listener every `POST` without a session id now takes a place
under `listener.max_sessions` while it is served, and at the cap gets 503.
Raise the cap if your clients send many such requests at once. An upstream's
tool list is now held to 16 MiB of JSON across its pages; a plane whose
upstream lists more refuses to start and names the upstream, so shorten that
list first ([MCP gateway](../concepts/mcp-gateway.md)).

### 8. A decision point that returns no request identifier (optional)

A decision point that does not return `X-Request-ID`, as Topaz does not, can
now be used: set `pdp.allow_missing_request_id: true` and remove `pdp.proxy`.
The plane warns at every start, since the connection is then all that ties
an answer to its question
([let a decision point veto](let-a-decision-point-veto.md)).

## Verify

Run `guardana-gateway doctor --config <file>` and read its lines on foreign
holds and, on an enforcement API plane, on `listener.principal`. Close one run
with the new flags. Run one permitted tool call through each upgraded client.
Read `/healthz`: `runs.signed` carries `closes_in_doubt`, `closes_in_doubt_now`
and `refused_close_in_doubt`, and the approvals counts carry `holds_foreign`
and `give_ups_unconfirmed`.

## Roll back

Stop the plane and put the 0.23 binaries back. No file needs restoring. The
0.23 `runs prune` takes no `--tenant` or `--project` on any directory, and the
0.23 `runs close` takes them on a signed one alone; without them each acts on
every project's runs there. A 0.23 plane closes every hold in a shared journal
at its start, whoever left it.