# ADR-0110: An answer with no request identifier is read only on a setting

Status: accepted
Date: 2026-12-24

Amends [ADR-0017](0017-an-external-decision-point-can-veto.md) on a decision
point that does not return `X-Request-ID`.

Amended on 2026-12-28, at the end: the qualification script checks what it
builds and runs and records what ran.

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
  harness builds from an export of the commit it names. It writes no result
  if the working tree differs from that commit or if the export's own bytes
  do not make the tree the commit names.
- The qualification script starts itself again with only the variables it
  names, checks the binaries before each start and as the run ends, and
  records what ran. The amendment below gives the checks and what the
  script still trusts.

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
- The harness refuses an export changed by an attribute or a repository
  setting, and follows no replacement reference. The script that runs has to be
  the commit's own. A change made and put back between two comparisons can
  still pass.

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
on a dirty tree, a tree dirtied during the run and one moved during it, and
on trees whose changes git is told not to see. It tests the environment at
the first start and at the build, the export against the commit, a replaced
object, and a script, cases or pin that differ from the commit's. It tests
a binary replaced after hashing, a result path taken before or during the
run, the version and digests in the result, a plane that never starts and
a binary whose SHA-256 is not the pinned one.

## Amendment: the qualification script checks what it builds and runs

Dated 2026-12-28, in 0.25. The script takes over the checks made by hand for a
qualification.

- The script starts itself again with only the variables it names. Of the
  caller's Go, git and shell settings, only `PATH`, `TMPDIR` and the place of
  the module cache reach what it runs. Its first line keeps `BASH_ENV` and
  exported functions out of the first start. Running `bash qualify.sh` skips
  that line.
- The script copies the two Topaz binaries and refuses a copy whose SHA-256
  differs from the pin. It runs the copies. It hashes the binaries it builds
  once built, and hashes both the copies and the binaries it builds again
  before each starts and as the run ends.
- Before the build and again as the run ends, the export has to make, from its
  own bytes, the tree the commit's identifier names. The script compares each
  file by path, mode and blob. An attribute or a repository setting that
  changes the export refuses the run. A replacement reference is not followed.
- The script is read whole when it starts and has to be the commit's own.
  The cases and the pin are read once, before the build, and the bytes read
  have to be the commit's.
- `--out` is required. A file or link there at the start refuses the run.
  The script links the result into place only once the report ends as a
  judged run does. It never writes over a file or link that appears there
  during the run.
- The result names the Go version in `go`, the SHA-256 of each of the two Topaz
  copies that ran in `ran` and, for each exchange, the content encoding the
  answer named.

`go mod verify` checks each cached module's archive and directory against
the hash the cache recorded at download. It does not read `go.sum`. It
passes over a module absent from the cache and leaves out the Go toolchain.
The build checks the recorded hashes against `go.sum`. Together the two
checks tie the sources to `go.sum`.

The script exits with:

- `0` if every case passed and the plane exited `0`.
- `1` if a case failed or the plane did not exit `0`.
- `3` if none failed and some are unknown.
- `2`, with no result, if the run could not be made or what ran is not
  known. A plane that cannot be started at all ends the run `2`.

### What it still trusts

The script trusts the tools on `PATH`, what a shell started without `-p`
did before the second start, and that the caller preloads no library. It
trusts the caller's working directory and open descriptors, the Go toolchain
in the module cache, and the cache from `go mod verify` to the end of the
build.

It trusts the observations, logs and configurations in its work directory
and that nothing changes and is put back between two comparisons. It trusts
that the answers are `topazd`'s. Only the port and a live process identifier
tie them to it.

### Limits

- An added empty directory or a mode change outside the owner's execute bit
  passes. A git tree records neither.
- The file system at `--out` has to make hard links. A script killed
  outright leaves its work directory in `TMPDIR` and can leave
  `<out>.unfinished.XXXXXX` beside `--out`.
- The asset's SHA-256 and the upstream commit are copied from `upstream.txt`.
  Nothing in the run checks either.
- The bare exchange recorded as `wire` is a request apart from the one
  judged.
