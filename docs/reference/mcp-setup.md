---
title: MCP setup commands
summary: What `setup discover`, `plan`, `apply`, `undo` and `verify` read, write, refuse and print, their exit statuses and formats, and what they cannot see.
type: reference
covers: [cmd/guardana-control/setup*.go, internal/mcpsetup/**]
---

# MCP setup commands

`guardana-control setup` sends one MCP server that an agent client already uses
through a plane, by changing that server's entry in the client's file. The flags
are in [cli.md](cli.md), the steps in
[the guide](../guides/connect-an-existing-mcp-setup.md#7-point-the-client-at-the-plane),
and the files, clients and bypasses in [mcp-clients.md](mcp-clients.md). The
commands are `experimental` ([status.md](../status.md)).

| Command | Does | Writes |
| --- | --- | --- |
| `discover` | Lists the MCP servers in the files it knows under `--home` and each `--project`. | nothing |
| `plan` | Prints the change of one entry, what it relies on and what stays outside the plane. | nothing |
| `apply` | Backs the file up, then exchanges it for the one with the new entry. | the backup, the file |
| `undo` | Puts the old file back from the backup. | the file |
| `verify` | Reads an evidence export and reports whether it shows an allowed call and a refused or held one. | nothing |

None starts a server, sends a call or changes the plane's configuration.
`--dry-run` has `apply` and `undo` make their checks and write nothing.

## Exit statuses

| Status | Means |
| --- | --- |
| 0 | Done: no file that is there was left unread; the plan is applicable; the file is as the plan leaves it, or as it was before; or both calls are shown. |
| 1 | Refused, not applicable or not shown. An inventory, a plan or a report that could be made is still printed. |
| 2 | Usage. |

## The plan

The new entry is `{"type":"http","url":"http://<listener.address>/mcp"}`. For a
plane that takes tokens (`token_file`) it also holds the header
`Authorization: Bearer ${NAME}`, where `--token-env` gives the name. The token
itself is never read or written.

A plan prints the plane's mode, principal, agent, listener, upstream and number
of classified tools, and the variables the old entry sets that the plane does
not pass on. It changes none of them: in `OBSERVE` it says that calls are
recorded and not blocked for the policy's verdict.

No plan is made when:

- the plane does not listen for MCP over HTTP on a loopback IP address and a
  fixed port, or has other than one upstream;
- the plane's configuration sets `runs.dir`: it takes a call only with a run's
  token, which the new entry does not hold. If `runs.dir` is set after the plan
  is made, `apply` refuses a file it has not changed yet, and `verify` refuses
  and prints no report;
- the file holds no such server, or the entry has a member other than `type`,
  `command`, `args`, `env`, `url` and `headers`, which would be lost;
- the entry and the upstream are not spelled as the same server. A command that
  is no absolute path is never taken for the same one. `--same-server` says that
  the two are one;
- this entry or another in the file reaches the plane already, or may. A
  loopback address is recognised in its other spellings, and so are `localhost`
  and every name ending in `.localhost`. A URL that cannot be read, such as one
  that begins with a variable, may. The refusal names that entry, or says "one
  whose name is withheld" where `setup` does not print the name;
- the plane asks for a token and no variable is named, or one is named and the
  plane asks for none.

A plan is printed but not applicable when the client reads the server from
somewhere else first (`shadowed`), or when that is not known (`unknown`): no
`--home`, a home file that was not read or may have been moved, a project
spelled another way, or an administrator's file.

## Apply and undo

`apply` takes the JSON plan. The plan's file has to be yours and writable by
nobody else. The plan is made again first, and refused when the client's file,
the plane's configuration or what the client reads first is no longer the same.

The client's file has to be a regular file of yours with one name. A link is
refused, and so is a mode that lets group or others write, or that treats the
two differently. Every byte outside the entry stays, and the mode is kept. A
second `apply` writes nothing.

The backup goes to `--state`, a directory that is there already, no link, yours
alone (`0700`) and outside the project. It holds the old file
**with any credential in it**, and `undo` keeps it: delete it by hand.

`undo` acts only while the file is byte for byte as `apply` left it, and
refuses any later edit.

## Verify

You make the calls from the client. `verify` then reads an export
(`guardana-gateway trail export`) and is `shown` when it holds both of these, in
`ENFORCE`, `APPROVE` or `LOCKDOWN`:

- a call the policy allowed that started and completed;
- a call to a tool classified as changing something, refused or held.

A refused read, a call to an unclassified tool and a call whose end is not known
are listed and do not count. The file must still be as applied, nothing may
shadow it, and the plane's configuration must be the one the plan was made from.

Calls count from the latest of three times, which the report names
(`counted_from_time_of`): the backup's (`backup`), the client's file's
(`client-file`) and the plane's configuration file's (`plane-config`). A fourth
value, `backup-alone`, is the backup's time where the client's file has none that
is known and the configuration's is no later; nothing is shown then. So after any
of them changes, make new calls and export again.

When the client's file or the plane's configuration changed after `apply`, the
plan no longer describes them. If `undo` refuses, put the server's entry back by
hand as the backup holds it, then plan, apply, make the calls and verify.

## What is printed

For entries in a client's file, output and refusals hold server names,
transports, the last element of a command's path, argument counts, a URL's
scheme, host and port, and variable and header names. They never hold an
argument, a value, or a URL's path, query or user information. A name that is
not plainly one is withheld and counted. The plan prints the new entry whole
(only the server's name comes from that file), with its `/mcp` URL and any
`Authorization: Bearer ${NAME}` header (never the token). A flag refused during
parsing is named without its value; when `--project` cannot be opened, the
system's error holds the path.

## Formats and bounds

`discover`, `plan` and `verify` print JSON with `--format json`. Each document
names its kind, and its reader refuses an unknown or repeated member without
naming it. The versions are in [versions.md](versions.md); a client's file has
none.

| What | Bound |
| --- | --- |
| Inventory, plan, report | 1 MiB each |
| Backup | 2 MiB |
| A project's file; a file in a home directory | 1 MiB; 16 MiB |
| Nesting; servers in a file; a server's name | 64; 256; 128 bytes |
| Projects in one `discover` | 16 |
| Calls a report lists | 64; the rest are counted |
| Leftover files named in a directory | 16; the text output counts the rest |

A client's file is read as strict JSON: a comment, a byte-order mark, a member
named twice or text after the document refuses it.

## Limits

- No agent client was run. The check on every pull request uses the MCP
  project's Python SDK, which reads the changed file through the check's script.
- Evidence does not show which program called, only the principal.
- `verify` does not check the export's digests, links or signatures. An export
  that was cut short is named as a gap and can still be `shown`.
- No name is resolved: a host name other than `localhost` names that leads to
  this machine is not seen.
- A command that bridges to the plane's address is not seen as reaching it.
- URLs are read as Node's parser reads them. Another parser may read a form such
  as `http://0x7f000001:8080` as this machine.
- `https` is never taken for the plane's listener, which speaks plain HTTP on a
  loopback IP address.
- A time of the client's file or of the configuration that was set back, or into
  the future, changes which calls count.
- A configuration put back with its old time, by moving a kept copy or by a copy
  that keeps times, is not seen, nor is a link to it pointed elsewhere and back.
- A plane still running an older configuration than its file cannot be told, nor
  can one whose environment overrides the file.
- Access control lists, extended attributes and the file's group are not kept.
- A client that holds the file open can still write to the old one.
- An exchange cut short can leave a temporary file beside the client's, with the
  old file's content. `discover`, `apply` and `undo` name it.
- The JSON inventory does not say that its list of leftover files is cut. Only
  the text output does.
- A `stat` on a dead network mount has no deadline.
