---
title: Closes a signed plane holds
summary: Where a signed plane keeps a run's close, what it holds when it cannot write or judge one, the bound on that, the counters and the way out.
type: reference
covers: [internal/runs/plane_signed.go, internal/runs/plane_doubt.go, internal/runs/plane_places.go, internal/runs/plane_ancestry.go, cmd/guardana-gateway/health.go, cmd/guardana-gateway/health_stops.go, internal/operators/bound.go]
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
| the plane's memory, in doubt | the operator ports gave no answer for a closed record | the run's open record, and a child the plane never admitted below it, are refused as `closed` (as while the record is judged) until a closed record of the run is taken or the record is proven forged |

A close in doubt is never written: writing an unjudged one would let whoever
may write `records/` close a run for good while the roster cannot be read. An
open record never ends a doubt, since it may be the one put back. A record is
proven forged when the roster names its key and the signature is not that
key's; if the roster lacks the key, the run stays refused until a closed
record of it is taken or the plane restarts.

At a start the plane authenticates foreign records too, and stops asking the
ports after the first unanswered record. An unanswered closed record of its
own project refuses the start and names the run unless `state/` holds its
close; another tenant's or project's does not. Slow ports that answer in time
have no total limit.

A closed record of another tenant or project is judged too, never held in
doubt. A genuine close of the plane's own project is carried whoever presents
it; any caller other than the run gets `identity`. Calls on one closed record
share one judging and leave at most one doubt. Callers that hang up leave at
once, except the call judging the record (up to one timeout per port, once per
record).

## The bound

A plane holds at most 64 closes in memory, unwritten and in doubt together,
and counts each closed record under judgement as one more place, however many
calls present it. Reaching 64 together with doubts present and no pass under
way, even an open run's call runs one settling pass first (up to five
seconds, stopping at the first unanswered record; settled doubts stay
settled, unaffected if the caller hangs up). Still holding 64, the plane
refuses every signed resolve as `unreadable`. At 64 together with fewer held,
open runs resolve while any further closed record is refused as `unreadable`
and not taken.

## What /healthz counts

Under `runs.signed`, `_now` keys report this moment; the others count since
the plane started:

| Key | Counts |
| --- | --- |
| `judged` | records the operator ports took |
| `closes_carried` | times a close was carried into `state/`, a close already there included |
| `carry_failed` | writes of a close that `state/` refused |
| `closes_in_doubt` | closes the plane came to hold in doubt |
| `closes_in_doubt_now` | closes in doubt at this moment, which count toward the bound |
| `closes_signer_unknown_now` | runs refused now because a close once in doubt names a signer the roster lacks; excluded from the 64 |
| `refused_replayed` | open records refused for a close carried or held unwritten |
| `refused_close_in_doubt` | open records refused for a close in doubt |
| `refused_parent_closed` | children refused below a closed ancestor |
| `refused_authority` | records the operator ports could not answer for |

The other `refused_` keys name why a record did not count: `unsigned`,
`malformed`, `other_directory`, `unauthenticated`, `other_scope`,
`unauthorized`, `unjudged`, `plane_owned` and `unreadable`.

`judged`, `closes_carried` and the cause's `refused_` key count judgings, not
calls sharing one; `refused_replayed`, `refused_close_in_doubt` and
`refused_parent_closed` count each refused call. Closes refused for want of a
place count under `refused_unreadable`. On `/healthz`, stops and pauses each
have three seconds; one busy or missing answer leaves the rest unread.

## When the counts rise

- `carry_failed` rising: `state/` is not writable. Free the disk or put the
  permissions right; the next signed resolve writes what is held.
- `closes_in_doubt_now` rising with `refused_authority`: check that the roster
  and floor are readable. Unless a pass is running, the plane asks again at
  the bound and when a call meets the run or an unadmitted child, judging its
  kept copy even after [`runs prune`](runs-prune.md); only a call or stop asks.
- `closes_in_doubt_now` still at 64 after a signed call: the ports still give
  no answer or another pass is under way; a restart forgets doubts.
- The roster file answers one lookup at a time: at the two-second default
  timeout, 64 distinct closed records at once leave doubts from about 31 ms a
  lookup, though all get answered.

## Limits

- At stop, the plane tries to write unwritten closes, ends any pass under way
  and asks again for up to five seconds. A restart forgets what stays in
  memory (an unwritten close protects nothing if the open record is put
  back). Stopping with a doubt or an unknown-signer run returns an error with
  both counts and up to 64 run ids each, failing gateway shutdown: one
  unknown signer met in an outage suffices, a false signature only if the
  ports still give no answer at stop.
- While ports give no answer, whoever may write `records/` can place a forged
  closed record over a run, refusing its calls until the ports answer: a
  false signature ends at the run's next call, while a key in no roster keeps
  it refused until a closed record of it is taken or the plane restarts. That
  account can end a run anyway, by removing its record.
- A close by a key the roster lacks ends no run; if first held in doubt, it
  cannot be told from an operator who left, so the refusal stands until
  restart. A close by an operator who since left the roster, which no plane
  carried into `state/`, does not survive restart. If that operator returns,
  the refusal stands and the close is written only when the closed record is
  read again (if the plane restarts first with the open record in place, the
  run resolves).
- At most 65,536 unknown-signer runs are kept; past that, every open signed
  record is refused until restart, and removing files does not help.
- With 64 distinct closed records under judgement (64 closed runs' tokens, or
  differing files of one run), any further close gets `unreadable` and is not
  remembered: a closed run gets `unreadable`, not `closed`, and an open
  record put back in `records/` resolves during the flood. Unthrottled forged
  closes (64 or more) can get a genuine close refused for seconds, with no
  upper bound found.
- Uncapped callers may share one judging: up to 180 with one closed run's
  token delay other runs' calls and refuse none.
- About 32 concurrent calls with one open run's token can saturate the ports,
  refusing other runs as `unreadable` and starving approvals, the pause file
  and the stop list.
- Closed records wait within the port timeout and hold at most half a port's
  slots, reserving half for open records, approvals, the pause file and the
  stop list; if half hang, closes through that port enter doubt until one
  returns.
- A call on a closed record can take one timeout per port, a five-second pass
  and, for a child, other children's calls (children below closed ancestors are
  judged serially for up to both timeouts even after callers leave). During
  another call's pass, a call may be refused once as in doubt and gets its
  answer if retried afterwards.
- A close signed by a roster key that was never granted `operate` in the
  project is carried, as one whose signer lost the grant is.
- [`runs check-token`](../guides/watch-an-egress-proxy.md) keeps no memory:
  it does not see a close this plane holds only in memory.
