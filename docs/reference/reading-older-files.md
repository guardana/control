---
title: Reading files an older release wrote
summary: How each class of format is read across versions, and what the reader of each format does with a file of another minor or major.
type: reference
covers: [internal/evidence/*.go, internal/core/codes.go, adapters/mcp/translate.go, adapters/enforce/**, internal/trailfile/export.go, internal/coverage/*.go, internal/scenario/scenario.go, internal/supervise/*.go, cmd/guardana-control/*case*.go, internal/findinglog/**, internal/ingest/*/descriptor.go, internal/runs/s*.go, internal/reaction/**, internal/pause/*.go, internal/approvals/record.go, internal/holdjournal/**, internal/policystate/format.go, internal/hookbridge/**, internal/enforceclient/client.go, internal/spool/frame.go, internal/gatewayconfig/**, internal/*key/**, internal/notify/state.go, internal/checkpointfile/**, internal/policy/**, internal/mcpsetup/**, internal/healthanswer/**, internal/gateway/*.go, internal/observe*/**, internal/recovery/manifest.go, internal/segmentlog/manifest*.go, adapters/otel/receive*.go]
---

# Reading files an older release wrote

The versions each format is written and read at are on
[format versions](versions.md). This page says what a reader does with a
file of another version.

The classes ([ADR-0105](../adr/0105-every-format-names-its-owner-its-class-and-the-rule-an-upgrade-reads-it-by.md)):

1. **Numbered** (`major.minor`). A record uses the lowest minor in its
   major that defines its members. Readers refuse unsupported majors and
   unknown members in single documents. `observe export` and `findings export`
   count valid records of later `1.x` minors as `unsupported_version` gaps.
   [`guardana.control.v1` wire messages](../contracts.md#schema-versioning)
   accept higher minors when the fields are known.
2. **Kind-named** (`name/vN`). A change is a new kind, read beside the old;
   an unknown kind is refused, a retired one naming the command that
   carries it on.
3. **Unversioned.** A key keeps its meaning for the major; an unknown key is
   refused, a removed one naming its replacement.

- **Evidence export, checkpoint export and floor directories.** Any minor of
  the listed major is read; another major is refused by its version. A member
  a later minor adds is refused by name, so an older reader takes only a file
  without one.
- **Checkpoint anchor.** A later minor is refused, naming the version.
- **Agent client MCP configuration, imported.** The reader passes over unknown
  members in the client's unversioned file, and the inventory shows only how
  many there are in each server entry. `setup plan` refuses to replace an
  entry that has an unknown member, since the replacement would lose it.
- **Health answer.** Its version is one whole number, a major with no minors.
  With its row `stable`, adding or removing a member or changing its meaning
  takes `4`; `3` gains none.
  From 0.25, `guardana-gateway scenario run` reads `3`, refuses any other
  number by name and refuses by name and place any member its `3` does not
  have, including one a later release adds. In 0.17 to 0.24 it does not
  check `schema` and passes over unknown members. A newer reader reads a
  member missing from an older answer as absent, never as zero.
- **Pause file.** Its version is one whole number. The parser reads `1` to
  `5` and refuses a later number by name. Under `signed` a plane takes
  nothing from an unsigned pause file, so it refuses an unsigned file of a
  later number as not signed, without naming the number.
  [Format versions](versions.md) lists which versions a plane starts on
  under each authority and how `pause init`, `pause sign` and `state restore`
  carry older files on.
- **Signed pause envelope and configuration file.** Both are unversioned.
  The reader refuses the whole file for an unknown key, including one a
  later release added. Before going back, remove the keys the newer release
  added.
- **Segment manifest.** A trail's log has no `log_id` and uses `0.1`, while
  an observation or findings log has a `log_id` and uses `0.2`. The reader
  takes only those two exact strings. It refuses the whole manifest by its
  version for any other minor or major. A trail's reader refuses a `0.2`
  manifest. A manifest names its format in `format`. If `format` or
  `version` is not a string, or `version` stands a second time in another
  case, the reader refuses the manifest as malformed without naming its
  version. A writer opening the
  directory lists its names before it reads the manifest. If a file no
  writer of this build leaves sits beside a manifest of another major, the
  refusal names the file instead of the version. The writer removes a
  leftover temporary file before it reads the manifest
  ([backlog](../backlog.md) B68).
- **State backup manifest.** Any `0.x` is read. A backup is written at the
  lowest minor that holds its members, `0.1` under `directory` and `0.2`
  under `signed`. The reader refuses an unknown member by name and another
  major by its version. Whatever else the manifest holds, the refusal for
  another major names its version and says which major this build reads.
  Before 0.25 a manifest of another major that also added or lacked a
  member was refused as malformed. A `directory` backup that 0.24 wrote as
  `0.2` still restores.
- **Evidence spool frames.** A frame carries no version. The segment's
  `.seg` suffix names the layout. The reader refuses a segment of another
  form by name and leaves the directory unchanged. Lines inside a frame
  follow the wire message rule. After rollback, an older plane's export
  stops at a line with an unknown member. Let the exporter deliver what
  the spool holds before rolling back.
- **OTLP logs request.** This project's collector accepts and ignores unknown
  string attributes. It refuses requests with a non-string attribute, an
  unknown log record member or an unknown record type. A collector keeping
  no checkpoints refuses checkpoint records. A refusal returns `400`. The
  plane tries a record three times, then moves it to the spool's quarantine
  and goes on. Upgrade the collector before the exporter. Other projects'
  collectors follow OTLP's own rules. Only OpenTelemetry Collector Contrib
  `0.167.0` was run.
- **Runs directory marker and root states, hold journal and spent ledger.**
  Any minor of major `1` is read. A spent ledger mark is written as `1.1`,
  the ledger directory's marker as `1.0`. A `1.1` mark says in `forget_after`
  when its approval expires, or when it was given up if that came later; a
  mark without it is a `1.0` mark, kept for the sweeping plane's
  `approvals.ttl` after it was written. A release before 0.25 refuses a `1.1`
  mark by its member.
- **Approvals directory.** Any minor of major 2 is read. A 2.1 record names
  the authority holding it and the call's tenant and project; a 2.0 record
  names none of them and is read as held under `directory`. A 1.0 directory
  kept the plane's spent mark beside the answers, so it is refused: empty
  it; its holds expire within `approvals.ttl`.
- **Run record.** Any minor of major 2 is read, except in a signed runs directory's
  `records/`, which reads major 3 alone. A major 1 record names no
  project and is refused: open the run again
  ([runs.md](runs.md#runs-an-earlier-release-opened)).
- **Procedure.** A `0.1` document reads as before, with the same digest,
  rules and findings. Its records keep schema `0.1` unless the report names
  a source in doubt.
- **Finding log.** Segmented logs have a manifest `log_id` and no header.
  Readers still accept single files, including headerless files. Log readers
  and writers refuse a valid later `1.x` minor and name the version. An
  unknown member in a supported version is damage.
- **Findings export.** Cursors work only in their log. Segmented logs key
  cursors by `log_id` and segment. Cursors for pruned segments are refused as
  expired. Single-file cursors use the header's `log_id` or, without a header,
  the first line. The trailer's `identity` names the key type.
- **Observation records and the source descriptor.** Readers refuse `0.x`
  minors outside their tables. In `0.x` records, `0.5` names an
  `observation-records` source. Otherwise, `0.4` marks a process or a
  `host-process-events` import report. Version `0.3` adds connections,
  refusals by reason, callers dropped and source kind. Version `0.2` adds
  runs in doubt and `every_run_doubted` to import reports. Descriptors use
  `0.2` for egress access log mappings and `0.3` for host process mappings.
  Each `0.1` descriptor keeps its digest. 0.20 refuses logs with
  `0.4` lines as damaged and `0.3` descriptors as unknown versions.
  `observe export` preserves log lines, of every version read. The 0.22 export
  counts `1.0` lines as `unsupported_version` gaps.
- **Finding and observation log lines.** From 0.25, lines outside the writer's
  form are damage. 64-bit numbers are quoted decimals, 32-bit numbers bare.
  Enums use names or, if unnamed by the writing release, bare numbers. UTC
  timestamps end in `Z` with 0, 3, 6 or 9 fractional digits. Members follow
  declaration order, map entries key order. Earlier logs conform and read as
  before. `observe import` still accepts other spellings from external sensors
  and writes conforming records.
