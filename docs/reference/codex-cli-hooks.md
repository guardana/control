---
title: Codex CLI hooks
summary: What the codex-cli hook profile covers, the settings it needs, what the bridge reads and answers per event, and the gaps it leaves. Not run on the runtime yet.
type: reference
covers: [internal/hookbridge/profiles/codex-cli/**, internal/hookbridge/**, cmd/guardana-control/hook.go]
---

# Codex CLI hooks

The `codex-cli` profile lets Codex CLI's tool hooks send each tool call to a
plane's enforcement API through `guardana-control hook`. See
[how a profile works](../extending/runtime-profiles.md) and
[how far each is qualified](../status.md).

This page is maintained in this repository. It is not affiliated with or
endorsed by the publisher of Codex CLI.

## What the profile covers

| | |
| --- | --- |
| Label | decided, with failure gaps |
| Qualified on the real runtime | no |
| Fail-closed setting | `onFailure: "block"`, from Codex CLI 0.173.0 *(source)* |
| Hook timeout | 30 seconds |

**Nothing this page says of Codex CLI was measured.** Each statement says where
it was read:

- *(doc)*: the runtime's published hook documentation;
- *(source)*: its source at tag `rust-v0.180.0`; for a first version, 0.172.0
  compared with 0.173.0;
- *(report)*: an open report in its issue tracker, not reproduced here;
- *(inferred)*: concluded from those, stated by none;
- *(unknown)*: not found in any of them.

*(plane)* marks a run on this project's plane, not on the runtime.

The fixtures are hand-built from the published input schemas, so CI tests the
bridge, not the runtime. Codex CLI, not the plane, runs the call: no
decision here is "enforced".

## Settings

Install the hooks yourself:

1. Create the state directory with mode 0700. Put the binary where the agent's
   account cannot replace it; use its absolute path.
2. Name every tool in the plane's `tools` table, below.
3. Write this into `~/.codex/hooks.json`, or `$CODEX_HOME/hooks.json` *(doc)*:

```json
{
  "hooks": {
    "PreToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/path/to/guardana-control hook --profile codex-cli --socket /path/to/enforce.sock --state-dir /path/to/hook-state",
            "timeout": 30,
            "onFailure": "block"
          }
        ]
      }
    ],
    "PostToolUse": [
      {
        "hooks": [
          {
            "type": "command",
            "command": "/path/to/guardana-control hook --profile codex-cli --socket /path/to/enforce.sock --state-dir /path/to/hook-state",
            "timeout": 30
          }
        ]
      }
    ]
  }
}
```

4. Use Codex CLI 0.173.0 or later. No event carries the version *(source)*, so
   the bridge cannot check it.
5. Trust both hooks through `/hooks`, and again after every edit; until then
   they are skipped *(doc)*.
6. Start Codex CLI with `GUARDANA_CONTROL_RUN_TOKEN` set. Whether a hook
   inherits it is *(unknown)*; if not, every call is denied.
7. Ask for a call the policy denies, and find its `ACTION_BLOCKED` in the
   trail. Do the same under `codex exec`, which silently skips an untrusted
   hook *(report)*.

Hooks in a managed `requirements.toml` are trusted, and the user cannot turn
them off *(inferred)*.

- With no matcher, an MCP tool behind the gateway is decided twice.
- To leave MCP tools to the gateway, set the same `matcher` on both events:
  `^([^m]|m([^c]|$)|mc([^p]|$)|mcp([^_]|$)|mcp_([^_]|$))` (tested here, not in
  the runtime). An MCP server not behind the gateway is seen by neither.
  Only names that start `mcp__` are left out: `read_mcp_resource` and
  `list_mcp_resources` still reach the bridge and are denied unless declared.
- If a matcher does not compile, the runtime drops its hooks with a warning and
  they never run *(source)*. A lookahead very likely does not *(inferred)*.
- `listener.execution_lifetime`, at most one hour, must exceed the longest
  command.

```yaml
tools:
  - name: Bash
    effect: EXECUTE
    provider: runtime
    resource_type: command
  - name: apply_patch
    effect: EXECUTE
    provider: runtime
    resource_type: file
  - name: mcp__files__read
    effect: READ
    provider: runtime
    resource_type: file
    resource_from: /path
```

A tool this table does not name is denied, except on a plane in `OBSERVE`.
`apply_patch` is `EXECUTE` because a `WRITE` tool needs an input that names its
resource, and a patch's paths are inside its text. A resource path or URI over
1024 bytes is denied (`LIMIT_EXCEEDED`) *(plane)*. Do not point `resource_from`
at `/command`: that writes the patch into the trail.

By default any function tool starts the hook under its own name *(source)*.
Among them, covered by no case:

| Tool | Class |
| --- | --- |
| `view_image` | `READ`, `resource_from: /path` |
| `read_mcp_resource` | `READ`, `resource_from: /uri`; a rule on the URI cannot tell MCP servers apart *(plane)* |
| `list_mcp_resources`, `list_mcp_resource_templates`, `update_plan` | `READ` |
| `request_permissions`, which asks for a wider sandbox | none fits; leave it undeclared |
| `spawn_agent` | none fits: the plane refuses `SPAWN_OR_DELEGATE` here, and a rule that allows `EXECUTE` would allow it. Leave it undeclared, or write a rule on its name |

## Per event

| Event | Phase | What the bridge reads | Reply |
| --- | --- | --- | --- |
| `PreToolUse` | admit | `hook_event_name`, `tool_name`, `session_id`, `tool_use_id`, `review_only`, and `tool_input` as the exact text the event wrote | exit 0 and nothing on standard output when the plane answers `EXECUTE` of exactly that text; otherwise exit 2 and one line on standard error, which denies the call *(doc)* (for a patch, [in doubt](#gaps-and-bypasses)) |
| `PostToolUse` | complete-unknown | the same without `review_only`, and `tool_input` as the input that ran; `tool_response` is kept nowhere | exit 0 once the plane recorded the completion, otherwise 1, which keeps the result *(source)*; a refused event exits 2, which replaces the result the model sees *(doc)* |

No event says how a call ended, so every completion is recorded
`ACTION_FAILED` with status `UNKNOWN`. In a supervised run, a different step
after such a call is `INDETERMINATE` under `CONTINUED_AFTER_FAILURE`.

A `PreToolUse` whose `review_only` is anything but `false` is refused before
the plane is asked; what that does to the review is *(unknown)*. In another
spelling or case it is not the flag, and the call is judged. An event is also
refused if it is over 16 MiB, is not one JSON object of valid UTF-8, names a
member twice, or lacks the tool, call id, session id or an admit's `tool_input`
object.

A completion whose `tool_input` is not the authorized one by `digest_v1` is
recorded as `EXECUTED_ARGS_MISMATCH` and halts the run's material calls. A
decision that changes the input is denied.

A call held for approval is denied with a line naming the approval; once
approved, an identical retry runs once. Where a command and the patch inside it
both need approval, the retried command is denied: its approval is spent
(`APPROVAL_ALREADY_USED`). Only a direct `apply_patch` of the same text, once
approved, runs *(plane)*.

## Coverage

| Tool call | Reaches the bridge | What the plane shows |
| --- | --- | --- |
| Shell (`Bash`) | before, and after once it ends *(doc)*; if left running, only when a later poll sees that; never after a handler error or a cancelled call *(source)* | decided; outcome unknown, exit status not reported |
| `apply_patch` | before, and after on success *(doc)* | decided, with no file path *(source)*. A rule that allows `EXECUTE` allows every patch unless a `DENY` or `REQUIRE_APPROVAL` on its name matches; a rule on `WRITE` never sees a patch |
| A patch the runtime finds in a shell command | before, as `Bash` and again as `apply_patch` with its own id; after, for the patch alone *(source)* | two decisions; the shell call is never completed |
| MCP tool the model calls | before, and after on success *(doc)* | decided |
| A sub-agent's calls | under the parent's session id *(doc)* | decided as the same run's |
| Text typed into a running shell (`write_stdin`), hosted tools such as web search, `tools/call` from an MCP app's widget, and specialized paths that opt out, of which no list is published | no admit *(doc)* | nothing |

A call never completed stays open until `listener.execution_lifetime` ends, then
is recorded as abandoned; an approval it used is spent. At
`listener.max_open_per_run`, 16 by default, the run's later calls are denied
until open ones expire.

## When a hook fails

| When | With `onFailure: "block"` on `PreToolUse` | Without it |
| --- | --- | --- |
| Plane down, or slower than the bridge's deadline | denied by the bridge, exit 2 *(doc)* | the same |
| Bridge missing, crashed, killed or over its 30 seconds; another exit status; unreadable JSON on standard output | blocked *(source)* | **runs** *(source)* |
| Hook not trusted, or changed since it was | **runs** *(doc)* | **runs** |
| `hooks.json` does not parse, or `hooks = false` | **runs** *(report)*, *(source)* | **runs** |
| Codex CLI older than 0.173.0 | whether the setting is ignored or refused is *(unknown)* | **runs** *(inferred)* |
| Working directory deleted | **runs** *(report)* | **runs** |

A skipped hook leaves no record: an empty trail is not a quiet agent.

## Gaps and bypasses

- **An approval of a command is an approval of it with or without the runtime's
  sandbox, in any directory.** Only the command's text reaches the plane.
  `sandbox_permissions`, which can ask to run outside the sandbox,
  `additional_permissions`, `shell`, `login`, `tty`, the work directory and the
  remote target do not *(source)*, so no rule or approver can tell such calls
  apart. Whether the runtime then asks its own user is *(unknown)*.
- **A rule that allows `EXECUTE` allows every patch** unless a `DENY` or
  `REQUIRE_APPROVAL` on `action.name` `[apply_patch]` matches. A rule on
  `WRITE` never sees a patch.
- A deny of `apply_patch` was reported as not enforced, and not reproduced on
  macOS with 0.147.0 *(report)*. If the report is right, a patch the plane
  blocked still runs.
- Trusted project hooks were reported as skipped under `codex exec`, and not
  reproduced on macOS *(report)*. This page installs user-level hooks.
- Another hook can replace the input after the bridge let the call run *(doc)*.
  A patch's completion then shows the new input *(source)*; whether a shell
  command's does is *(unknown)*.
- `tool_use_id` is the same in both events of a patch or an MCP call
  *(source)*. Whether it is for a shell call, or whether sub-agents share one,
  is *(unknown)*. An id repeated while its first call is open is denied; one that
  differs between the events leaves the call abandoned.
- The processes a shell command starts and the files it writes are not seen.
- The hook runs as the agent's account. An agent that can write the runtime's
  `hooks.json` or `config.toml` can have it skipped *(inferred)*. One that can
  reach the plane's directories, the socket, the run token and the bridge's
  state can approve its own held calls. Assume the runtime's default sandbox
  prevents neither *(unknown)*.
- Windows is not covered: exit 2 is reported to arrive as 1 there *(report)*,
  which would not deny.
