---
title: Prune a runs directory
summary: What runs prune archives, removes, keeps and refuses in a runs directory, its output and exit status, and the limits of a directory two projects share.
type: reference
covers: [cmd/guardana-control/runs.go, internal/runs/prune.go, internal/runs/restore.go, internal/runs/restoresigned.go]
---

# Prune a runs directory

`runs prune` archives and removes the expired runs of one tenant's project from
a [runs directory](runs.md). It is `experimental`; [status.md](../status.md) is
the inventory.

```
guardana-control runs prune --tenant acme --project orders --expired-before <time> --archive <new-dir> <dir>
```

Every flag is required. It works on trees, a root run and every run opened
under it, and removes a tree whole or keeps it whole, unless it is
[stopped part way](#a-prune-that-stops-part-way).

## What it removes

It removes the trees whose runs are all of that tenant and project and all
expired before the cutoff, an RFC 3339 time that may not be in the future. A
closed run counts by its expiry too.

`--tenant` and `--project` stop a mistake, not an account that may write the
directory.

## The archive

Before removing trees, it creates and syncs a new owner-only archive directory.
It refuses an archive path that exists, one at or under the runs directory,
through any link or mount, and one whose place it cannot judge, and changes
nothing.

It creates the archive even when no tree goes: that prune exits `0` and leaves
an archive with no run in it. So does one that keeps every tree, with exit `1`.
Each later prune, a retry included, needs a new `--archive` path.

| Runs directory | What the archive holds | What stays |
| --- | --- | --- |
| unsigned | each removed tree's records and state | nothing of the tree |
| [signed](runs.md#a-signed-runs-directory) | `records/` alone: its marker and the removed records, which `runs list` reads and no plane opens | everything in `state/`, which is the plane's |

## What it keeps

An expired tree here is one whose root expired before the cutoff or, where the
root has no record, any of whose runs did.

- Any other tree stays, whatever its children, and is not counted.
- An expired tree with no run of that tenant and project stays, and is counted.
- An expired tree is kept and named on `stderr`, with exit `1`, when it mixes
  tenants or projects, any run in it expires at or after the cutoff, its root
  has no record, a run's parents do not lead to the root, any file read for the
  archive is unreadable or, in an unsigned directory, a plane holds the root's
  state lock. The other trees are still pruned.

A record anywhere in the directory that does not decode, one [an earlier release
opened](runs.md#runs-an-earlier-release-opened) included, aborts the entire
prune before it writes anything: it may belong to any tree.

## A prune that stops part way

Trees go one at a time. The files of a tree are in the archive, forced to disk,
before any of them is removed. Then the runs go children first and the root
last, and each run's temporary file, where a killed command left one, goes
before its record. The archive holds every record and state removed, and no
temporary file.

A prune that an error or a kill stops leaves the trees it did not reach whole.
What stays of the tree it was removing depends on where it stopped:

| Stopped | Unsigned directory | Signed directory |
| --- | --- | --- |
| before the root's record went | the root and the runs not yet removed, with any temporary file of theirs, and the root's state and lock file, with a `.state.tmp` if one was left | in `records/`, the root and the runs not yet removed, with any temporary file of theirs |
| after it | the root's `.state.json` and `.lock`, and a `.state.tmp` if a crash had left one, until each is removed | nothing in `records/` |

A signed directory's `state/` stays as it was in both cases.

A power loss is not a kill. The directory is forced to disk once, after the
tree's last removal, so the file system decides which of that tree's removals
reached the disk, in whatever order. The archive holds the tree's records and
state either way.

A prune run again with a new `--archive` path removes a tree whose root still
has its record. It finds trees by their records, so it does not remove a state
or lock file left with none. No plane serves a run from such a file.

## A temporary file with no record

Three things leave a `<run id>.run.tmp` with no record beside it:

- A `runs open` killed before its record is in place. For a root run in an
  unsigned directory it leaves the root's state and lock file too. Its token
  was never printed.
- A `state restore` killed while it wrote back a record the directory no longer
  held.
- A prune of v0.16.0 to v0.23.0 stopped between a child's record and a
  temporary file an earlier kill had left beside it.

In the last two the token was printed when the run was opened. In all three no
plane serves the run while it has no record. The temporary file can hold the
run's identity and the hash of its secret.

No prune removes these files or counts them. The temporary file may be cut
short, so it cannot always say whose run it was or when it would have expired.
To remove the temporary files more than an hour old, of every project in the
directory, run this as the account that owns the records, while no `runs open`,
`runs close` or `state restore` is running:

```
find <dir>/ -type f -name 'run-*.run.tmp' -mmin +60 -delete
```

In a signed directory give it `<dir>/records/` in place of `<dir>/`: `state/`
is the plane's, and `find` reports an error on what it may not read there.

## Output and exit status

It prints `pruned <root>` for each tree removed, then how many trees and runs
went and the archive's path, then how many expired trees of another tenant or
project it left in place, a count that a prune stopped part way omits.

| Exit | When |
| --- | --- |
| `0` | every expired tree of the tenant and project was removed, or there was none |
| `1` | a tree was kept and named, or the prune was refused or stopped |
| `2` | a flag or the directory is missing, or `--expired-before` is no RFC 3339 time |

## A directory projects share

Several projects' planes may share one directory. Five things still cross from
one project to another:

- `state restore` closes the runs of every project in the directory.
- One record that does not decode, of any project, aborts every project's prune.
- A child planted in another project's tree keeps that tree from a prune.
- Under `signed`, a prune takes the tenant and project a record states
  without checking its signature.
- A plane under `signed` counts every project's records toward the 65,536 its
  start reads. Past that it refuses to start until enough are pruned, by a
  prune for each project.
