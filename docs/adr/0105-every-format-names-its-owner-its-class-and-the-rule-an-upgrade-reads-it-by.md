# ADR-0105: Every format names its owner, its class and the rule an upgrade reads it by

Status: accepted
Date: 2026-12-12

This record builds on the wire contracts in
[ADR-0002](0002-wire-contracts-and-versioning.md) and the promotion checklist
of
[ADR-0104](0104-a-component-is-promoted-by-a-checklist-whose-evidence-the-gate-resolves.md).
[ADR-0008](0008-branching-and-release-policy.md) makes no compatibility
promise between minors in the 0.x series. This record closes the rule half of
B31; later records apply it to the observation, finding and enforcement
contracts and to the checkpoint anchor.

Amended on 2026-12-24, at the end: a file whose header names one version for
all its lines is read as a single document.

Amended on 2026-12-26, at the end: a version written as one whole number is a
major with no minors. On 2026-12-28 the amendment gained the rule that the
setup commands pass over unknown members of an agent client's own file and
the paragraph on the health answer's row.

## Context

[versions.md](../reference/versions.md) lists about 50 formats. It records the
version this tree writes, the versions it reads and each format's stability.
Only the frozen v1 wire contract is `stable`. Some formats use a number such
as `1.1` or `0.5`. Others use a `kind` such as `trust-roster/v1alpha1`. The
gateway configuration file, `policy test` cases, signed envelopes, key files
and spool frames carry no version.

Invariant 3 requires a reader to refuse an unsupported major visibly. Readers
already refuse unknown members. B31 asks for a compatibility and migration
rule for every format, with fixtures that show a successful upgrade read and
refusal of an unsupported major. ADR-0104 makes a component's promotion depend
on the formats it owns.

Observation and finding records currently use "the latest minor whose members
it carries". An older reader that encounters a newer minor treats the log as
damaged. That fits the 0.x compatibility policy. In a stable major, an older
reader of the same major must skip a line from a newer minor and report the
gap.

## Decision

1. Give each format exactly one owner, the component whose code defines it.
   Add an Owner column to [versions.md](../reference/versions.md) and identify
   each owner by its [status id](../status.md). Give every unversioned format
   its own row, enter `unversioned` in the version columns and cite the code
   that reads or writes it.

2. Assign each format one of three classes.

   - **Numbered** (`major.minor`). Within a major, a record or file carries
     the lowest minor that defines all its members. A new minor adds only
     optional members and states what each member's absence means. A reader
     refuses a single document carrying members of a newer minor and names the
     version or member in the error. In a log or export, the reader counts a
     line from a newer minor as an unsupported version, reports the gap and
     continues. It reserves damage reports for damaged data. It refuses any
     other major with an error naming the version.
   - **Kind-named** (`name/vN` or `name/vNalphaM`). A kind fixes its members
     and their meaning. A change gets a new kind, read alongside the old one.
     When a kind is retired, the reader refuses it with an error naming the
     command that carries it forward. For example, `stops init --carry`
     carries `reaction-route/v1alpha2` forward.
   - **Unversioned**. A key keeps its meaning for the life of the major. The
     reader refuses unknown keys. It refuses a removed key with an error
     naming its replacement.

3. Set each format's stability to `stable` or `experimental`.

   - A `stable` format follows its class rule and states how older readers
     handle newer data. Each change ships with a command that carries the old
     form forward or with readers that accept both forms for at least one
     minor release.
   - An `experimental` format may change in any release. Each change gets a
     changelog line and an upgrade guide entry. Readers still refuse forms
     outside the ones they list.
   - A format nothing in the tree reads (one it only writes) has no fixtures,
     so it is never `stable`. Every other format keeps an upgrade-read fixture
     per version its reader still reads and a fixture its reader must refuse:
     unsupported major, retired kind or, for an unversioned format, unknown
     key. A refusal fixture is an upgrade-read fixture with only that version,
     kind or key changed, so nothing else can be refused. Fixtures run in Go
     and each other language whose client reads the format. A `stable`
     format never goes without them. An `experimental` format may do so only
     under a reason the harness names and ties to its current Read cell, so
     changing its version fails until fixtures exist.

4. Promote a component under ADR-0104 only when every format it owns is
   `stable`. If it reads an `experimental` format owned by another component,
   list that format among its limits while it remains `experimental`.

5. Freeze the meaning of `agent-policy/v1alpha1` under the kind-named rule.
   ADR-0066 already names the language in `apiVersion`. Keep that name because
   it is part of each document's canonical JSON. Renaming it would change
   every bundle digest and every approval binding. Pin the matcher's outcome
   for each rule across the starter packs and `policy test` cases in golden
   fixtures. The outcomes are match, no match and unknown. A successor
   language gets a new `apiVersion`, read alongside this one.

6. For each release, list every format whose written version changes in the
   upgrade guide. Say whether the previous release refuses the new form,
   reports it as a gap or treats it as damage. State whether rollback is
   possible after the first write.

## Security / compatibility impact

This record preserves existing wire fields, digests and decisions. Readers
continue to refuse unknown members and other majors. That preserves the
meaning under which data carrying authority was written.

A `stable` declaration is a promise for every later release of that major.
Make the declaration per format in [versions.md](../reference/versions.md).

## Alternatives considered

- Apply one rule to every format. Kind-named and unversioned formats have no
  minor to increment.
- Treat a newer minor as damage in stable formats. Older readers of the same
  major would stop on ordinary new records, making each minor a compatibility
  break.
- Rename `agent-policy/v1alpha1` to `v1`. The rename would change every bundle
  digest and approval binding while preserving the language's meaning.

## Consequences

The versions reference gains an Owner column and rows for unversioned formats.
Each later format change states the rule for its class. Fixtures for every
format live under `testdata` and run in the gate.

Some formats owned by components already labelled `implemented` become
`stable` in this release. A format whose owner cannot make that promise puts
the owner's label in question under ADR-0104.

## Validation

The versions test in `internal/docscheck` requires one pinned status id in
each Owner cell, an owner labelled `implemented` for each `stable` row, one row per format and a cited reader or writer in each
unversioned row. For each check, a test page with a deliberate violation must
fail validation.

The harness runs each format's upgrade-read and refusal fixtures through its
reader. The refusal fixtures cover unsupported majors and retired kinds where
applicable. The same fixtures run in TypeScript and Python where those clients
read the format.

The matcher goldens fail if any covered rule, or the verdict a document's
rules combine to, changes outcome under `agent-policy/v1alpha1`.

## Amendment: a file whose header names its version is one document

Dated 2026-12-24, in 0.24. Decision 2 has the reader of a log or export count
a line of a newer minor as an unsupported version and go on. That needs a
line that names its own version, as an observation or a finding record does.
The evidence export and the checkpoint export name one version, in the
header, for every line. Their readers take the file as a single document: any
minor of the major is read, a member a later minor adds is refused by name
wherever in the file it stands, and another major is refused by its version.
The header's version is two plain decimals of at most 9 digits with no
leading zero; anything else is no version, is refused in its place and is
never named as another major, so a refusal prints no more of the input than
a version can hold.

Nothing is passed over. A verifier that skipped a line it could not read
could not vouch for the chain the line belongs to, and coverage judged from
part of an export would read as coverage of the whole. So an older reader
takes a newer minor's file only when no line carries a member that minor
added. [ADR-0035](0035-a-versioned-evidence-export-and-a-bounded-query.md)
gave the evidence export this rule when it named the version rules of the
wire contracts; this amendment states it for the checkpoint export as well.
The checkpoint export is at major `0`, and the rule for minors binds it as it
binds any major: a later `0.x` adds only optional members.

`internal/formatcompat` runs both exports' fixtures through each reader in
the tree and refuses a later minor's added member and another major by name.

## Amendment: a version written as one whole number is a major with no minors

Dated 2026-12-26, in 0.25, with the rule that the setup commands pass over
unknown members and the paragraph on the health answer's row added on
2026-12-28. Decision 2 writes a numbered version as
`major.minor`. Three formats in [versions.md](../reference/versions.md) write
one whole number instead: the pause file, the health answer and the `notify`
state directory. Each such number is a major that has no minors. Once the
format's row is `stable`, a member added, removed or changed in meaning takes
the next number, and nothing is added inside a number. A reader names the
numbers it reads, reads each by that number's own members, and refuses any
other with an error naming it, as decision 2 has it refuse another major.

Under decision 3, while the format's row is `experimental`, a release may
add a member inside a number.

The rule is decision 2's, read for a format that never had a second part; no
exception is added. Writing these versions as `N.0` instead would change
three live formats for their spelling alone, and a build of an earlier release
would then refuse a file it can read today.

For the pause file and the `notify` state directory the tree keeps, under
`testdata/formats/`, a file of every number a reader takes and one of the
next number, and `internal/formatcompat` fails when a reader refuses the
first kind or reads the second.

The health answer's row is `experimental` while its owner, the gateway, is
labelled `experimental`, and turns `stable` in the change that labels the
gateway `implemented`. Only a row whose owner is labelled
`implemented` can be `stable`. Under the `experimental` label, schema `3`
gained members in `0.20`, `0.21` and `0.24`. In `0.25.0` it gains
`runs.signed.closes_signer_unknown_now` and stays `3`. The scenario runner
in `0.24` passed over a member it did not know. The reader added in `0.25`
refuses by name any member its schema `3` does not have, including one a
later release adds. A newer reader reads a member missing from an older
answer as absent, never as zero. Once the row is `stable`, a member added,
removed or changed in meaning takes `4`.

The scenario runner read the health answer without checking `schema`. It now
reads through `internal/healthanswer`, which judges `schema` before any other
member. The tree keeps a file of `3` and one of `4` under
`testdata/formats/health-answer/`.

Decision 2's rule that a reader refuses unknown keys in an unversioned format
is a rule for files this project owns. The readers of the four kind-named files
the setup commands write refuse unknown members. In an agent client's own
unversioned MCP configuration file the setup commands pass over unknown members
in the file and in a server's entry, where they count them and print none, but
`setup plan` refuses an unknown member in the one entry it would replace since
the new entry would lose it.
