---
title: Agent clients and their MCP configuration
summary: Which agent clients' MCP configuration files the setup commands read, the one file they change, and the paths in each client that bypass the gateway.
type: reference
covers: [internal/mcpsetup/clients/**, internal/mcpsetup/change/managed.go]
---

# Agent clients and their MCP configuration

`guardana-control setup` ([MCP setup commands](mcp-setup.md)) reads the MCP
servers in the files below and changes an entry in one of them. The commands
are `experimental` ([status.md](../status.md)).

This page is maintained in this repository. It is not affiliated with or
endorsed by the publishers of the clients it names. Everything it says of a
client was read in the publisher's documentation, or the protocol project's, on
the date given. **No client was run**: how each behaves with a changed file is
not measured.

## Files

`discover` reads every file here that is under a `--home` or a `--project` it is
given. `plan` takes the id as `--client`.

| Client | File | Id | Discover | Apply |
| --- | --- | --- | --- | --- |
| Claude Code | `<project>/.mcp.json` | `project-mcp-json` | yes | yes |
| Claude Code | `~/.claude.json`: servers for every project, and for each project given | `home-state-json` | yes | no: the client keeps its own state there and writes it |
| Cursor | `<project>/.cursor/mcp.json` | `project-dir-mcp-json` | yes | no |
| Cursor | `~/.cursor/mcp.json` | `home-dir-mcp-json` | yes | no |
| Claude Desktop | macOS `~/Library/Application Support/Claude/claude_desktop_config.json`, Linux `~/.config/Claude/claude_desktop_config.json` | `desktop-app-json` | yes | no: no entry with a URL is documented for this file |

VS Code, Codex CLI, Gemini CLI, Zed and Devin Desktop are not looked for: each
documents another member, comments, TOML, or a path that was not confirmed.
Another client may read a file in the table too. VS Code documents
`<project>/.mcp.json` as a workspace file of its Copilot harness, so a change to
it reaches VS Code as well.

| Client | Source | Read on |
| --- | --- | --- |
| Claude Code | [MCP](https://code.claude.com/docs/en/mcp), [managed MCP](https://code.claude.com/docs/en/managed-mcp), [settings](https://code.claude.com/docs/en/settings), [subagents](https://code.claude.com/docs/en/sub-agents) | 2026-12-28 |
| Cursor | [MCP](https://docs.grok.com/build/agents-window/mcp), where cursor.com now leads | 2026-12-28 |
| Claude Desktop | [local servers](https://modelcontextprotocol.io/docs/develop/connect-local-servers), [custom connectors](https://claude.com/docs/connectors/custom/add-unlisted), [policy](https://support.claude.com/en/articles/12622667) | 2026-12-28 |
| VS Code | [MCP configuration](https://code.visualstudio.com/docs/agents/reference/mcp-configuration) | 2026-12-28 |

## What Claude Code does with the changed file

By its documentation:

- A server kept for one project in `~/.claude.json` comes before one of the same
  name in `.mcp.json`. `plan` looks for it and is not applicable where it finds
  one.
- `CLAUDE_CONFIG_DIR` moves the client's files. Where it is set, `plan` cannot
  tell what the client reads first and is not applicable. `setup` reads its own
  environment, so run it where the client would run.
- An administrator's `managed-mcp.json` takes the servers over. Its paths are
  `/Library/Application Support/ClaudeCode/managed-mcp.json` on macOS and
  `/etc/claude-code/managed-mcp.json` on Linux. `plan` and `apply` look whether
  one is there and never open it. An administrator's settings can also name
  servers (`managedMcpServers`), and those are not seen.
- An interactive session asks before it uses a server of `.mcp.json`. A session
  started with `-p` or through the SDK does not ask.
- `${NAME}` in a header is replaced from the client's environment. The
  client's own and cloud providers' credential variables are read as empty
  there, so give `--token-env` a variable of its own.

## Paths that bypass the gateway

The plane decides a call only when the client sends it there. None of these
goes through it because of `setup apply`:

| Client | Paths |
| --- | --- |
| Claude Code | Built-in tools and built-in servers; servers of plugins; claude.ai connectors; servers given by `--mcp-config` or by an SDK application; servers written in an agent file; an administrator's servers; every other entry in `~/.claude.json` and `.mcp.json`; in the desktop app, its extensions and the servers of `claude_desktop_config.json` |
| Cursor | Built-in tools; servers of plugins; servers an extension registers; team servers; cloud agents, which do not read `~/.cursor/mcp.json`; every entry in its files |
| Claude Desktop | Desktop extensions; custom connectors, which the publisher's own infrastructure calls; plugins; servers an administrator's policy adds; every entry in its file |
| Any client | A server started or called by hand; a session opened before the change, until the client reads the file again; an entry changed back; a client that is not in this list |

Built-in tools are not MCP. For the runtimes whose tool calls a hook can send to
a plane, see [adding a coding runtime's
hooks](../extending/runtime-profiles.md).
