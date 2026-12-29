# ADR-0109: An operator's command acts on one project, and a shared directory keeps stated limits

Status: accepted
Date: 2026-12-24

Builds on [ADR-0068](0068-a-run-belongs-to-one-project.md),
[ADR-0071](0071-operators-are-named-by-a-signed-roster.md) and
[ADR-0089](0089-outside-signed-every-receiver-holds-its-input-to-the-planes-one-tenant-and-project.md).
Amends ADR-0071 on how a plane reads its roster, and
[ADR-0016](0016-approval-providers-and-the-lost-hold.md) on a journal entry of
another project.

Amended on 2026-12-28, at the end: how long a plane keeps a spent-approval
mark and when it takes a run record's word for its tenant and project.

## Context

A plane holds every file and answer it accepts to its one tenant and project,
under `signed` by signature and outside it by what the file names (ADR-0089).
The backlog still asked that "reads and operations of another project are
refused at every receiver". Four places did not meet it.

- `runs close` and `runs prune` on an unsigned runs directory acted on every
  run they found, and `runs list` printed them all.
- A plane's roster port compared the roster it held with the floor only
  when it took it, so a floor another plane raised afterwards changed
  nothing, and the authorizer compared no roster id.
- `runs check-token`, which the egress proxy calls, judged a signed record
  with a roster read once at its start.
- A hold journal shared by two projects let one project's entries use up the
  other's bound.

The requirement also said "reads", which no command can enforce: a file an
account can open is read by that account, whatever a command refuses.

## Decision

- Operations of another project are refused at every command. Reads stay
  bounded by file modes, one directory per project, as ADR-0089 has it; the
  roster's `read` grant stays reserved.
- On an unsigned runs directory `runs close` and `runs prune` take `--tenant`
  and `--project`, as they already do on a signed one. `runs close` refuses a
  run of another. `runs prune` removes only trees of the named project,
  leaves another's and counts them, and refuses a tree that mixes projects.
  `runs list` takes the same two flags as a filter; it says on standard error
  how many runs it left out and whether the listing was cut.
- A restore still closes every run of the directory it restores
  ([ADR-0078](0078-a-restore-only-raises.md)). With `state/` lost, a run of
  another project cannot be told from one relabelled, and skipping it would
  let its open record count again.
- A plane's roster ports keep the roster they hold and judge it against the
  roster floor at each lookup. A floor that cannot be read, or a roster the
  floor refuses, answers unavailable for that lookup alone; the next lookup
  asks again. The authorizer compares the roster id a key answers under with
  the one its signature was authenticated under, and a key that answers
  under another is revoked.
- `runs check-token` opens its read-only ports for each request, and takes a
  roster only at the floor's serial.
- A hold journal entry of another tenant or project is left where it is and
  counted on its own. It never counts toward the bound on the plane's own
  entries. A plane with no project configured owns none.
- The enforcement API's caller stays unidentified: whoever reaches the
  socket acts as the configured principal. That principal
  stands in four places: a rule's `when.principal`, the `subject` an external
  decision point is asked about, what an approver is shown, and the trail.
  `doctor` names them, and so does the guide.
- No second kind of authenticator ships with this decision. It, and a port
  that identifies the enforcement API's caller, belong to the ports of
  [ADR-0066](0066-each-decision-about-authority-is-a-port.md) not yet built.

## Security / compatibility impact

**Breaking**: `runs close` and `runs prune` without `--tenant` and
`--project` are refused on every layout, and `runs list` writes a line to
standard error on success. A plane whose roster file lags a floor shared with
another plane refuses every signed act until its file catches up.

Limits of a runs directory or a hold journal that two projects share. None
lets one project act as the other; each lets it get in the other's way.

- A restore closes every project's runs.
- One record of another project that cannot be decoded refuses a prune of
  the whole directory, and so does a child planted in another project's tree
  for that tree.
- On a signed layout `runs prune` takes the tenant and project a record
  states without checking its signature.
- A signed plane's start counts every project's records toward its bound of
  65,536.
- Entries of another project still fill the journal's `approvals.max_records`
  for new holds, which fails closed. A plane that sweeps the journal judges
  only spent-approval marks of version `1.0`, left by an earlier release, by
  its own `approvals.ttl`, another plane's included.
- On a layout that is not signed nothing authenticates a run record, so
  `/healthz` and `doctor` still take the record's word for its tenant and
  project.

One directory per project avoids all of them, and remains what the guides set
up.

## Alternatives considered

- A roster `read` grant enforced by the commands: a command cannot stop an
  account from opening a file its mode allows, so the grant would claim a
  boundary the file system does not give.
- A restore that skips runs of another project: with `state/` gone the
  project a record states is the only evidence of whose it is, and whoever
  writes `records/` chooses it.
- Refusing a shared directory outright: two projects of one operator on one
  host is a setup people run, and every limit above fails closed.

## Consequences

Scripts that close or prune runs name their project. An operator who shares a
directory reads the limits above first. The backlog's operator task is
delivered; what it left open moves to the task that puts the remaining
decisions behind ports.

## Validation

`internal/runs` and `cmd/guardana-control` test close, prune and list against
runs of another tenant and project, a mixed tree and an undecodable record;
`internal/trust` and `internal/operators` test the roster held and judged per
lookup, the roster id, and each unavailable answer;
`internal/runs/signedruns` and `cmd/guardana-control` test `check-token`
across a roster change; `internal/holdjournal` and `internal/gateway` test the
foreign entry and its counter; `adapters/enforce` and `cmd/guardana-gateway`
test the four places the configured principal stands in. Two operators of one
roster attack each other's holds, pauses, runs and stops in
`cmd/guardana-gateway` and `cmd/guardana-control`, in process and, in the
required job of
[ADR-0081](0081-tests-that-need-a-second-account-run-in-a-required-job.md),
under two real accounts.

## Amendment: a mark keeps its own lifetime and a signed record is judged before its scope

Dated 2026-12-28, in 0.25. Whichever plane sweeps the spent ledger keeps a
mark until its own approval expires or until the approval was given up,
whichever comes later. Only a mark of version `1.0`, left by an earlier
release, is judged by the sweeping plane's `approvals.ttl`. ADR-0016's
amendment of `0.25.0` gives the rule in full.

On a signed layout the judge authenticates a run record before it compares
the tenant and project. Only then do `/healthz` and `doctor` take them from
the record. A forged record that names another project is listed as unread.
Only a record an operator signed for another project is listed as a stop no
plane here holds. While the operator ports give no answer, a record that
names another project is unread too.

A stop list and a pause file each have at most three seconds to look up
their runs. Every run after the first the operator ports did not answer for
is reported as unread.
