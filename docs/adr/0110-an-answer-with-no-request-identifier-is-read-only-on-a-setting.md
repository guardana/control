# ADR-0110: An answer with no request identifier is read only on a setting

Status: accepted
Date: 2026-12-24

Amends [ADR-0017](0017-an-external-decision-point-can-veto.md) on a decision
point that does not return `X-Request-ID`.

## Context

A plane ties a decision point's answer to its question by the request
identifier the answer returns in `X-Request-ID`, and refuses an answer that
returns none (ADR-0017, decision 8). AuthZEN makes the header the recommended
carrier, not a required one. Topaz, the decision point this project qualifies
against, returns none, so it could not be used at all.

Without the identifier, the HTTP exchange is all that ties an answer to its
question. That is weaker in one case that matters: an intermediary or a
decision point that answers several questions on one connection can hand a
question the answer to another.

## Decision

- `pdp.allow_missing_request_id`, off by default, lets a plane read an answer
  that carries no request identifier. Nothing else about the answer is read
  more loosely.
- With it on, each question opens a connection of its own over HTTP/1.1,
  never reused, pooled or multiplexed, and `pdp.proxy` beside it is refused
  when the configuration loads: a proxy may carry several questions on one
  connection.
- An answer is judged by every header whose name is the identifier's once
  spaces, tabs and case are out of it. With the setting off there has to be
  exactly one, spelled as the name, equal to the question's. With it on, that
  or none at all. An empty, repeated, misspelled or different identifier is
  refused under both.
- With the setting on, an identifier in a trailer that differs from the
  question's refuses the answer after its body, an interim answer that names
  any request ends the exchange, and at most sixteen interim answers are
  read.
- The setting is a named risk. `run` and `dev` warn on standard error when a
  plane starts with it on, `doctor` names it before its first check, and
  `/healthz` and `/metrics` count every answer read without an identifier.
- No reason code and no wire contract changes. An answer refused for its
  identifier is `PDP_ANSWER_REFUSED`, as before, and the decision is
  `INDETERMINATE`.
- The `external-pdp` component is qualified against Topaz with the setting
  on, over loopback plaintext, by the harness under
  `adapters/authzen/qualification/`. Each live case also records what the
  client reads with the setting off; that control feeds no verdict. The
  harness builds what it runs, and reads its cases, from an export of the
  commit it names, with the caller's `GIT_*` variables and `GOENV`, `GOFLAGS`
  and `GOWORK` put aside. It writes no result for a tree that differs from
  that commit, and refuses a result file that is there when it starts.
- The harness trusts the shell it runs in, so a result is evidence only from
  a clean one. The pinned digests are read before the build and the binaries
  run afterwards by path, so a file replaced in between runs under the
  pinned digest. Another `GOROOT`, toolchain or module cache builds other
  code, and the result names no Go version. The user's git configuration,
  `PATH`, `CDPATH` and `BASH_ENV` shape the export and the tools. A file or
  link that appears at `--out` during a run is written over. Until B49 in
  [the backlog](../backlog.md) closes these, a qualification is run from an
  empty environment and home directory, by the script's absolute path, on
  binaries nothing else writes, hashed again after the run, with the Go
  version noted beside the result.

## Security / compatibility impact

No change for a configuration that does not name the setting. With it on, an
answer is bound to its question by the connection alone. What that leaves
open:

- A relay between the plane and the decision point that shares upstream
  connections can still cross answers, and the plane does not see it:
  `pdp.proxy` is refused, but a transparent relay is not a proxy the
  configuration names.
- An answer the decision point wrote before the question was sent is read as
  the answer.
- Names the judge does not read as the identifier's count as none:
  `X-RequestID`, `X-Request-ID.`, a name with a letter added. So do an
  identifier in the status line's reason, one folded under another header of
  an interim answer, and bytes after the answer ends.
- A connection per question costs a handshake each, which the decision
  point's latency carries.
- A caller whose context carries an HTTP trace of its own keeps the count of
  interim answers from the client: an answer after one that names a request
  is still refused, and only the timeout bounds how many are read.
- The harness's export follows the repository's attributes and replacement
  references, and the script that runs is the tree's own.

The qualification says what it measured: Topaz at the pinned version, the
setting on, loopback, plaintext. It says nothing of TLS to a remote Topaz.

## Alternatives considered

- Reading an absent identifier always: every deployment would lose the
  binding to gain one decision point.
- A per-vendor switch: the weakness is the absent header, whoever omits it,
  and a vendor name would hide what is given up.
- Sending the identifier in the question's body and reading it from the
  answer's: AuthZEN defines no such member, and Topaz echoes none.

## Consequences

An operator who points a plane at Topaz sets one key and reads one warning at
every start. A decision point that returns the header needs nothing. The
promotion of `external-pdp` names the setting and the transport it was
qualified with.

## Validation

`adapters/authzen` tests each spelling of the name with the setting on and
off, an identifier in a trailer, interim answers that name a request and
that pass the bound, and one connection per question over plaintext and over
TLS; `internal/gatewayconfig` tests the refusal of `pdp.proxy`;
`cmd/guardana-gateway` tests the warnings, `doctor`'s line and the counter;
`adapters/authzen/qualification/harness` runs the script with stub binaries
on a dirty tree, a tree dirtied during the run and one moved during it, on
trees whose changes git is told not to see, under a foreign `GIT_DIR` and
`GOFLAGS`, over a result that exists, and with a binary that is not the
pinned one.
