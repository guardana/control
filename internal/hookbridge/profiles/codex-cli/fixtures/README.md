# Fixtures of the codex-cli profile

These events are built by hand from the runtime's published input schemas for
its hooks, at the tag `rust-v0.180.0`. None was recorded, and nothing here has
been run on the runtime: they show what the schemas say an event looks like,
not what a release sends. Ids, paths and the `model` member are invented.
`unknown-event` changes only the event's name; its other members are those of
`PreToolUse`, not of that event's own schema.

The file name is a case id in `../cases.json`, which holds what each one must
come to; a claim in `../profile.json` names some of them in `backed_by`.

Qualification replaces these with recorded, scrubbed events: `pre-shell`,
`pre-patch`, `pre-mcp`, `pre-subagent`, `pre-intercepted-patch`, `post-shell`,
`post-shell-nonzero`, `post-patch` and `post-mcp`. The others stay hand-built.

- `pre-*` that read: a shell call, a patch, an MCP call, a sub-agent's call, a
  patch taken out of a shell command, a review flag written `false`, no
  transcript, and the integer and depth bounds of a tool input on both sides.
- `post-*`: completions, each recorded as unknown. `post-shell-nonzero` differs
  from `post-shell` in the response's text alone, which is all a completion
  shows of a failed command. `post-foreign-interrupt` carries a flag the
  profile does not read. `post-differs-command` reports another input, recorded
  as `EXECUTED_ARGS_MISMATCH`.
- The rest are refused before anything is sent. `pre-invalid-utf8.json` holds
  one byte that is not UTF-8, on purpose.

An event over the profile's 16 MiB bound is built by the test from
`post-shell.json` rather than kept here.
