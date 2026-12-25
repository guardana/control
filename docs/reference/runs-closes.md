---
title: Closes a signed plane holds
summary: Where a signed plane keeps a run's close, what it holds when it cannot write or judge one, the bound on that, the counters and the way out.
type: reference
covers: [internal/runs/plane_signed.go, internal/runs/plane_doubt.go, internal/runs/plane_ancestry.go, cmd/guardana-gateway/health.go]
---

# Closes a signed plane holds

Under `approvals.authority: signed` a plane keeps the close of a run itself,
so the run's open record, put back into
[a signed runs directory](runs.md#a-signed-runs-directory), is not taken
again. This page says where a close is kept and what the plane does when it
cannot keep one. It is `experimental`; [status.md](../status.md) is the
inventory, and
[ADR-0076](../adr/0076-a-signed-plane-takes-a-run-only-from-an-operators-signature.md)
is the decision.

## Where a close is

| Where | When | What it does |
| --- | --- | --- |
| `state/<id>.closed`, carried | the plane took a closed record, at a call or at its start | the run's open record is refused as `closed`, for good |
| the plane's memory, unwritten | `state/` refused the write | the same, and the close is written at the next signed resolve of any run, at a start or at a stop, whichever finds `state/` writable |
| the plane's memory, in doubt | a closed record was read while the operator ports gave no answer | the run's open record, and a child the plane never admitted below it, are refused as `closed` until the plane takes a closed record of that run |

A close in doubt is never written. `state/` keeps only a close an operator's
signature made; writing an unjudged one would let whoever may write
`records/` close a run for good while the roster cannot be read. An open
record never ends a doubt, since it may be the one put back.

At a start, a closed record the ports cannot answer for refuses the start and
names the run, unless `state/` already holds that run's close.

A record that says closed is judged even when its caller hangs up, and one
that names another tenant or project is refused before the ports are asked.

## The bound

A plane holds at most 64 closes in memory, unwritten and in doubt together,
and counts each resolve in flight as one more, since it may come to hold
one. At the bound it first asks the operator ports again for each close in
doubt, and then refuses every signed resolve as `unreadable` until it holds
fewer.

## What /healthz counts

Under `runs.signed`, since the plane started:

| Key | Counts |
| --- | --- |
| `judged` | records the operator ports took |
| `closes_carried` | times a close was carried into `state/`, a close already there included |
| `carry_failed` | writes of a close that `state/` refused |
| `closes_in_doubt` | closes the plane came to hold in doubt |
| `closes_in_doubt_now` | closes in doubt at this moment, which count toward the bound |
| `refused_replayed` | open records refused for a close carried or held unwritten |
| `refused_close_in_doubt` | open records refused for a close in doubt |
| `refused_parent_closed` | children refused below a closed ancestor |
| `refused_authority` | records the operator ports could not answer for |

The other `refused_` keys name why a record did not count: `unsigned`,
`malformed`, `other_directory`, `unauthenticated`, `other_scope`,
`unauthorized`, `unjudged`, `plane_owned` and `unreadable`.

## When the counts rise

- `carry_failed` rising: `state/` is not writable. Free the disk or put the
  permissions right; the next signed resolve writes what is held.
- `closes_in_doubt_now` rising while `refused_authority` rises: the roster
  or its floor cannot be read. Put that right; the plane asks again for
  each doubt when it reaches the bound, and a call on the run's closed
  record settles its own.
- `closes_in_doubt_now` standing at 64 with the roster readable: restart the
  plane. Two cases keep a doubt the plane cannot settle. Seventeen or more
  callers at once presenting forged closed records keep the ports busy, and
  each leaves a doubt. A close met in doubt whose record
  [`runs prune`](runs-prune.md) then removed is never read again.

## Limits

- A restart loses every close held in memory. A close that never reached
  `state/` then protects nothing: the open record put back is taken.
- While the ports give no answer, whoever may write `records/` can put a
  forged closed record over a run, and its calls are refused until a closed
  record of it is judged or the plane restarts. That account can end a run
  anyway, by removing its record.
- A close signed by a roster key that was never granted `operate` in the
  project is carried, as one whose signer lost the grant is.
- [`runs check-token`](../guides/watch-an-egress-proxy.md) keeps no memory:
  it does not see a close this plane holds only in memory.
