---
title: Reading files an older release wrote
summary: How each class of format is read across versions, and what the reader of each format does with a file of another minor or major.
type: reference
covers: [internal/evidence/*.go, internal/core/codes.go, adapters/mcp/translate.go, adapters/enforce/**, internal/gateway/decisions.go, internal/gateway/journal.go, internal/trailfile/export.go, internal/coverage/*.go, internal/scenario/scenario.go, internal/supervise/*.go, cmd/guardana-control/*case*.go, internal/findinglog/**, internal/observe/version.go, internal/ingest/*/descriptor.go, internal/observelog/export.go, internal/runs/s*.go, internal/reaction/**, internal/pause/*.go, internal/approvals/record.go, internal/holdjournal/**, internal/policystate/format.go, internal/hookbridge/**, internal/enforceclient/client.go, internal/spool/frame.go, internal/gatewayconfig/**, internal/*key/**, internal/notify/state.go, internal/checkpointfile/**, internal/policy/**, internal/mcpsetup/**, internal/healthanswer/**]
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
  While its row is `experimental`, a release may add a member inside `3`.
  From 0.25, `guardana-gateway scenario run` reads `3`, refuses any other
  number by name and refuses by name and place any member its `3` does not
  have, including one a later release adds. In 0.17 to 0.24 it does not
  check `schema` and passes over unknown members. A newer reader reads a
  member missing from an older answer as absent, never as zero.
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
