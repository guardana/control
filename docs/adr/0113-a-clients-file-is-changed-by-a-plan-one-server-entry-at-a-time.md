# ADR-0113: A client's file is changed by a plan, one server entry at a time

Status: accepted
Date: 2026-12-28

Builds on [ADR-0050](0050-adoption-workflows-preserve-authority-and-evidence.md),
[ADR-0057](0057-an-external-mcp-client-runs-the-guide-on-every-pull-request.md)
and [ADR-0056](0056-a-coding-runtimes-hooks-reach-the-plane-through-one-bridge.md)
as amended on 2026-12-28 on where a client's name may stand.

## Context

An operator who had [an agent client](../reference/mcp-clients.md) with MCP
servers had to edit the client's file by hand to put the plane in front of
one. Section B23 of
[the adoption and incident workflows](../adoption-and-incident-workflows.md)
asks for a preview, a backup and a check that a call came through.

The file belongs to the client. It has no version, holds other servers and
often holds credentials.

## Decision

- `setup` has five commands. `discover`, `plan` and `verify` change nothing.
  `apply` takes the plan's file and `undo` takes the change back. Exit status
  `0` means done, `1` refused, not applicable or not shown, `2` usage.
- `discover` lists the servers in five files of three clients. Every
  inventory names as a gap that a client may be outside the table. `apply`
  changes one of the five, a project's file of servers. The client keeps
  state in its home file and rewrites it as it runs. Files with no documented
  place for a URL, files with comments or in TOML and clients whose path
  could not be confirmed are left out of the change.
- The standard library replaces the named entry's bytes where they stand.
  The result is read again and refused unless every other server is spelled
  as it was. A document two readers could read differently is refused at the
  outset. That includes a byte-order mark, bytes outside UTF-8, a comment,
  an unpaired surrogate, a member named twice, text after the document and
  nesting beyond the bound.
- The plane has to speak MCP over HTTP on a loopback IP and a fixed port, with
  one upstream. One that sets `runs.dir` is refused: it takes a call only with
  a run's token, which the new entry does not hold. The plane's configuration
  is read without the environment, since the command's environment is not the
  plane's. A configuration that does not load is never quoted.
- The new entry has type `http` and URL `http://<listener.address>/mcp`.
  Where the plane asks for a token, `--token-env` names the variable in
  `Authorization: Bearer ${NAME}`. No token is written. A name outside
  upper-case letters, digits and underscores, or a variable unset where the
  plan is made, is refused without repeating the name. An operator may have
  given the token in its place.
- An entry with a member the change would lose is refused. Unless the
  operator says `--same-server`, the entry has to name the upstream as the
  plane does. A command without an absolute path never counts as the same.
  A file in which any entry reaches the plane already, or may reach it, is
  refused. What cannot be told counts as `may`.
- The plan names the plane's mode, principal and agent and the variables of
  the old entry that do not pass on. It changes no setting of the plane.
- A client may read the same server from another file first. The plan says
  `none`, `shadowed` or `unknown` and is printed in all three cases. Only
  `none` lets it apply. `apply` and `verify` ask again. An administrator's
  file is looked for and never opened. The plan notes a project directory
  others may write and does not refuse it on that account.
- The plan and the client's file have to be regular files of the operator's own
  account, whose mode lets no other account write them, neither a symbolic
  link. The client's file has to have one name. `apply` refuses where names
  cannot be counted, which is every system outside Unix, and where a file
  cannot be exchanged in one step, which is every system but macOS and Linux.
- `apply` makes the plan again from the file as it stands and refuses when the
  client's file, the plane's configuration or what the client reads first is no
  longer the same. It writes the backup at mode `0600` in a directory of mode
  `0700` outside the project, then exchanges the file in one step. A kill
  leaves the old file or the new. A temporary file left by an interrupted
  exchange is named, never read or moved.
- Nothing records `applied`. The file's digest and the entry in it have to
  agree each time that the plan is in force. A second `apply` writes nothing.
- `undo` writes only while the file is byte for byte as `apply` left it.
  It keeps the backup and gives nobody more access than before. After a
  later edit it names the way back by hand.
- The operator makes the calls from the client. `verify` sends none and reads
  the evidence export. `shown` takes a call allowed that ran and one to a tool
  classified as changing something, refused or held, under `ENFORCE`, `APPROVE`
  or `LOCKDOWN`. A call that timed out counts for neither.
- Calls count from the latest of the backup's time, the client file's and
  the plane configuration's. Nothing is `shown` if the client's file has
  changed, if the check for another file answers anything but `none` or if
  any part of the plane's configuration differs from the plan's.
- An export that is not whole is a named gap and can still give `shown`.
  Every report says that `verify` did not check the export's digests, links
  or signatures.
- `mcp-setup-inventory`, `mcp-setup-plan`, `mcp-setup-backup` and
  `mcp-setup-report` are `v1alpha1` and `experimental`. A reader refuses
  another kind, an unknown, repeated or missing member and a plan or report
  whose derived parts do not follow from the rest. The
  [formats and bounds](../reference/mcp-setup.md#formats-and-bounds) stand
  together.
- Of an entry it finds in a client's file `setup` prints its name, transport,
  the last element of its command, the argument count, a URL's scheme, host and
  port and the names of variables and headers. It prints no argument, value,
  URL path, query or user information. A name that is not plainly one is
  withheld and counted.
- A flag refused as it is parsed is named without its value. An argument that
  starts with a dash and is no flag is repeated as the unknown flag's name,
  even if the operator gave a credential there.

## Security / compatibility impact

`setup` grants no authority. The plane's policy decides. The client's
built-in tools, its other servers and other clients still
[bypass the plane](../reference/mcp-clients.md#paths-that-bypass-the-gateway).
Whoever can write the file can change it back.

The five commands and four experimental formats add no dependency and
change no wire contract.

## Alternatives considered

- Decoding the file and encoding it again loses order, spacing and the
  spelling of numbers. A library that keeps comments or edits TOML adds a
  dependency for files `apply` leaves alone.
- With the plane as a stdio command the export credential would stand in
  the client's file and held calls would end with the client's session.
- A script can answer a question at `apply`. A crash can leave an `applied`
  mark disagreeing with the file.
- A probe call by `verify` shows the command's path to the plane. The path
  in question is the client's.

## Consequences

The [limits](../reference/mcp-setup.md#limits) include these.

- Evidence identifies the principal. It cannot say which program called.
- `verify` cannot tell that a file's time was set back, a configuration put
  back with its old time or a plane left running an older configuration.
- A command that bridges to the plane goes unseen.
- The exchange does not keep access control lists, extended attributes or
  the file's group. A client that holds the file open can write to the old
  one.

## Validation

`internal/mcpsetup` tests the edit, the refusals, a crash during the change
and the report. `cmd/guardana-control` runs the five commands end to end and
searches their output for planted credentials.

On every pull request `make check-mcp-client` sends the MCP project's Python
SDK through an applied plan to a running plane, runs `verify` on its trail,
undoes the plan and compares the file with the original byte for byte.

No agent client was run and no new user has tried the workflow.
