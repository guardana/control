---
title: Upgrade a plane from 0.20
summary: Upgrade a plane, its collector and its operator commands from 0.20 to 0.21.
type: how-to
covers: [cmd/guardana-gateway/collect.go, internal/gatewayconfig/authorization.go, internal/gateway/admit.go, internal/holdjournal/entry.go, internal/ingest/proclog/descriptor.go, cmd/guardana-control/observe.go, internal/coverage/inventory.go, internal/supervise/evaluate.go, internal/findinglog/**, internal/observe/version.go, cmd/guardana-gateway/scenario.go]
---

# Upgrade a plane from 0.20

## When to use this

Follow these steps in order to upgrade a plane from 0.20 to 0.21. For a plane
on 0.19, first follow [Upgrade a plane from 0.19](upgrade-a-plane-from-0-19.md)
with the 0.20 binaries. See [format versions](../reference/versions.md) and
the [CHANGELOG](../../CHANGELOG.md).

## Prerequisites

- Stop the plane. Copy `gateway.yaml` and keep the 0.20 observation and
  findings log directories for rollback.
- Upgrade every `guardana-gateway` and `guardana-control` binary together,
  including the collector. A 0.20 `react`, `notify` or `findings export`
  refuses a findings log with a 0.21 egress report as damaged. The 0.20
  `observe import` and `coverage` commands refuse an observation log with
  a process record as damaged. They refuse a process source's descriptor
  as an unknown version.

## Every plane

### 1. Upgrade the collector first

A 0.20 collector refuses checkpoint records. Use a 0.21 collector to sign
the plane's trail.

The 0.21 collector returns `400` if an evidence record contains an argument
or result preview, a redaction profile, a JSON null, a carriage return or
a raw character the encoder escapes. It also returns `400` if the bytes
differ from the plane's encoding of the decoded event. Refusals quote no
content. The plane clears previews and redaction profiles before writing
evidence. Only another program sending evidence to `collect` can trigger
the preview rejection.

The plane retries a refused record, then quarantines and counts it. The
next event links to the missing line.

### 2. Give each call its own request id

If a request id already has an open trail, the plane refuses the new call
before writing anything. It returns `INDETERMINATE` with reason
`INVALID_FIELD_VALUE`. A trail stays open from its first event to its
closing record. A held trail left unclosed reserves its id until the plane
stops and counts in `held_trails_left_open`.

Check that agents and clients never reuse a request id while its trail is
still open.

### 3. Check paths read under `TRUST_INDEPENDENT`

Under `TRUST_INDEPENDENT`, `observe import` walks egress and process input
paths from `/`. It follows symbolic links and checks each directory. A
directory writable by the group or others, such as a group-writable
`/var/log`, must have the sticky bit set. Each entry in it must belong to
root, the directory's owner or the importing account.

The importer refuses an input file with a second name. It also refuses
an input name that is a symbolic link, ends in a separator or has a final
`.` or `..` element. Mode-bit and owner checks ignore access control lists.
On failure, standard error names the resolved directory and its mode, or
both owner ids.

Run each affected import once by hand after the upgrade.

```sh
guardana-control observe import --source source.json --log observations input.jsonl
```

### 4. Rewrite `process` paths in coverage inventories

Set each `process` path's `name` to an absolute, clean path to an executable.
Repeat that name in each source and leave `server_address` unset. `coverage`
refuses inventories that fail these rules.

Only a process observation of that executable from a live source counts
toward the path. Pass the descriptor for each process source whose records
are in the log. Otherwise, `coverage` refuses the log. See
[`host-process-events`](../reference/host-process-events.md).

`coverage` exits `1` on any of these new rows.

- A process source whose import refused a line.
- An executable that a process source observed and no `process` path declares.
  `coverage` prints up to 256 such executables and counts the rest.
- `unseen process by` for a process source never heard, past its heartbeat
  or heard in the future.

### 5. Split large run trees

Under `inherit`, `supervise` reads at most 190 runs per tree, down from 400.
Under `separate`, it reads at most 190 children. It refuses larger input
with `the run tree holds N runs, bound 190`.

### 6. Move the collector credential into a file (optional)

Set `export.authorization_file` or `GUARDANA_CONTROL_EXPORT_AUTHORIZATION_FILE`
to the path of a file containing the `Authorization` header value the plane
sends to the collector. `run` and `doctor` read the file at startup.

```yaml
export:
  authorization_file: /srv/plane/collector.authorization
```

Use a regular file with one name, owned by root or the plane's account.
The file must have no group or other permission bits and no access control
list. `run` and `doctor` refuse symbolic links. Write one nonblank printable
ASCII line of at most 8 KiB. The reader removes one trailing newline.

`run` and `doctor` refuse a path starting with an authentication scheme
such as `Bearer `. They also refuse `export.authorization_file` alongside
an `Authorization` header from `export.headers` or its environment variable.

The file works under every `approvals.authority`. On a signed plane with a
root-owned configuration file of mode `0644` and no key set in the
environment, move the credential from `export.headers` to this file and
replace it with a new one.

`doctor` warns if the file is unset and the header is absent or blank. The
verdict and exit status stay the same. At startup, `run` warns on standard
error for each `export.headers` key set in a configuration file readable by
the group or others. The warning names the key, file and mode. Refusals
and warnings omit the value.

### 7. Update scripts

- `guardana-gateway scenario` and the approval page served by `dev` drop
  environment variables with names starting with `GUARDANA_CONTROL_`,
  regardless of case, when they run `guardana-control`.
- The health answer stays at schema `3` and gains `seal_failures`,
  `seal_failures_after_effect`, `seal_failures_abandoned` and `checkpoints`.
  `/metrics` gains `guardana_control_pipeline_seal_failures_total`,
  `guardana_control_pipeline_seal_failures_after_effect_total` and
  `guardana_control_pipeline_seal_failures_abandoned_total`. If the plane
  cannot seal an event, it handles the failure as a refused append and
  halts material calls.
- A `SuperviseReport` carrying `egress` is finding schema `0.3`.

### 8. Sign the plane's trail (optional)

With `plane_id`, a checkpoint key and floor, and a 0.21 collector, the
plane signs checkpoints over its trail. Use `guardana-gateway trail verify`
to check exports against the checkpoints. See
[Sign a plane's trail](sign-a-planes-trail.md).

### 9. Start the plane

```sh
guardana-gateway doctor --config gateway.yaml
guardana-gateway run --config gateway.yaml
```

## Verify

Check that `doctor` exits `0` and every check line reads `ok`. The health
answer should show schema `3` and seal failure counts of `0`. With signing
on, `checkpoints` should read `known`.

## Roll back

Before stopping the plane, close every held request or let it expire.
0.21 writes hold journal `1.1`, which 0.20 refuses. If a request is still
held in a `1.1` entry, the lost-hold close leaves it open at
`APPROVAL_REQUESTED`. The request never runs.

0.20 refuses a configuration with an unknown key. Remove
`export.authorization_file` and every `evidence.checkpoint_*` key. Put the
credential back in `export.headers` or its environment variable.

Rolling back the collector stops checkpoint delivery. A 0.20 collector
refuses checkpoints, and the plane quarantines them and reports
`collector_refused`. Rolling back the plane stops the links between events.

Point 0.20 commands at the old observation and findings directories. A
0.20 reader refuses an observation log with a process record and a
findings log with an egress report as damaged.
