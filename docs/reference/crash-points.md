---
title: Crash points
summary: What a kill or a power loss leaves in the stores named here, what the next start does with it, and each row's test.
type: reference
covers: [internal/holdjournal/**, internal/approvals/inbox/**, cmd/guardana-gateway/kill_*_test.go, internal/runs/crash_*_test.go, internal/spool/crash_*_test.go, internal/segmentlog/crash_test.go, internal/policystate/*crash_test.go, internal/hookbridge/crash_claim_test.go, internal/recovery/kill_test.go, internal/notify/*_unix_test.go]
---

# Crash points

A kill stops a process and keeps every write it made. A power loss also drops
what was not forced to disk. Each row names where a write was cut, what stays,
and what the next start, or the command run again, does. A row's test cuts the
write there or places its leftover. `approvals.dir`, the pause file, the stop
list and the roster have no row. The tests' disk keeps or drops whole
operations; a sync that answers success and forces nothing is not modelled,
and can lose records the spool reported durable, undetected by it.
[Failure modes](failure-modes.md) covers a plane that keeps running. Nothing
here is a security boundary ([status](../status.md)).

## An approved call

With `approvals.hold_journal_dir`, a plane killed while it resumes an approved
call runs that call at most once. `TestAPlaneKilledInsideAResumeRunsItsCallAtMostOnce`
kills the built plane at each point and starts another over the same
directories.

| Killed | Upstream ran | The next `run`'s `lost holds:` line counts | The identical call |
| --- | --- | --- | --- |
| before the approval is spent | no | `1 closed` | held under a new approval |
| after the spend | no | `1 closed` | blocked, `APPROVAL_ALREADY_USED` |
| after the resuming mark, `APPROVAL_DECIDED` or `ACTION_STARTED` | no | `1 interrupted` | blocked, `APPROVAL_ALREADY_USED` |
| with the upstream mid-call, before the closing record, or before the entry is forgotten | once | `1 interrupted` | blocked, `APPROVAL_ALREADY_USED` |

The trail of an interrupted entry stays open: the start cannot tell what
landed on it. `APPROVAL_ALREADY_USED` answers while the approval lives; after
that its record is forgotten and the call is held under a new approval.

A spent mark decides the close at any age. Past `forget_after` (approval
expiry or later give-up), it is forgotten once no journal entry of any tenant
or project names its approval.

| Cut | What stays | Afterwards | Test |
| --- | --- | --- | --- |
| a journal or ledger write killed at any step | the state before the write or after it | a write that returned stands, over a power loss too | `TestAWriteCutAtAnyStepLeavesTheStateBeforeItOrAfterIt` |
| a kill with a mark linked and its directory not synced | the mark | the retry is refused as spent and files no second mark | `TestASpendCutBeforeItIsDurableAndRetriedIsRefused` |
| a sync fails after the mark is linked, or the link is made and its call reports an error | a mark that may stand | that plane blocks the call and every retry with `EVIDENCE_UNAVAILABLE` and runs nothing; a ledger opened again answers from the file | `TestAMarkThatMayStandAnswersOnlyFromALedgerOpenedAgain`, `TestASpendThatMayStandRunsNothing` |
| a spent approval's plane killed with its entry still held | the entry and the mark | the start closes the hold `APPROVAL_NOT_RESUMED`, inside the lifetime or after it, also when the records cannot be read | `TestAStartClosesALostHoldFromItsSpentMark`, `TestAStartOverUnreadableRecordsClosesByTheMark` |
| a start over a ledger at `approvals.max_records` | live approvals' marks | unreferenced marks of expired approvals go first; with no room the hold closes unmarked, which is counted | `TestAStartOverAFullLedger` |
| a mark that cannot be removed, or an entry that cannot be read | every mark | the start counts and logs one failed pass and serves | `TestAStartThatCannotForgetMarksServesAndSaysSo` |
| the ledger's directory cannot be forced to disk at a start | no ledger | no plane is built; the next start syncs again | `TestALedgerThatIsNotDurableIsNotOpened` |
| a disk kept a mark and lost `ledger.meta` | a directory that is no ledger | no plane starts over it, and nothing writes the marker back | `TestAPlaneDoesNotStartOverMarksWithNoLedgerMarker` |
| `approvals approve` killed before it links its answer | a temporary file | no answer is read; file it again; the sweep removes it one `approvals.ttl` after last write | `TestAnAnswerKilledBeforeItsLinkIsNoAnswer` |
| killed after the link | one answer under two names | one answer is read; a sweep one `approvals.ttl` later removes the leftover name | `TestAnAnswerKilledAfterItsLinkIsOneAnswer` |

An entry this plane cannot read may name any approval. While the journal holds
one, no start forgets a mark. Such an entry is torn, of a wrong owner or mode,
of a schema this build does not read or past `approvals.max_record_bytes`, and
another project's
counts as well. The plane logs `the sweep of ledger marks stopped early` with
the cause and counts `marks_failed` in `/healthz`. Once the ledger reaches
`approvals.max_records` every spend is refused and an approved call blocks
`EVIDENCE_UNAVAILABLE`; a hold lost meanwhile closes without its mark, and its
record stays offered until expiry. Stop the plane and move that entry
out of `approvals.hold_journal_dir` only where `doctor` calls it `damaged`;
for any other cause follow
[the remedy](../guides/troubleshoot-a-plane.md#doctor-answers-unknown-for-approvals).

Planes share a journal one at a time; only marks written before 0.25 use the
sweeping plane's `approvals.ttl`, so a shorter one can forget them early.
A lifetime shortened
in place leaves the records minted under the longer one unreadable: calls that
need approval block `EVIDENCE_UNAVAILABLE` until the old value returns. When a
directory sync fails after a mark is linked, a plane that keeps running closes
the answered hold `APPROVAL_EXPIRED` and counts it in `give_ups_unconfirmed`.
The journal and its ledger are tested on a local file system only.

## A run

| Cut | What stays | Afterwards | Test |
| --- | --- | --- | --- |
| `runs open` killed before its record stands | a temporary record and, for an unsigned root, its state and lock | no plane and no `runs list` sees a run; the next open works beside it ([cleanup](runs-prune.md#a-temporary-file-with-no-record)) | `TestAnOpenKilledBeforeItsRecordStandsOpensNoRun`, `TestASignedOpenKilledBeforeItsRecordStandsOpensNoRun` |
| a plane killed over a child's `.seen` at its first call | the `.seen` | once the parent is closed, the child runs on as one admitted before the close; a sibling never called is refused | `TestASeenAKilledPlaneLeftStands` |
| power lost before the `.seen` was forced to disk | nothing | the child is one the plane never admitted | `TestASeenLostWithThePowerLetsNoChildIn` |
| a plane killed as it writes a closed run's `<id>.closed` | the file, or nothing after a power loss | the open record put back is refused; if the file was lost, the restart carries the close again | `TestACarryKilledPartWayKeepsTheRunClosed` |
| `runs prune` killed inside a tree's removals | [part of the tree](runs-prune.md#a-prune-that-stops-part-way) | the next prune removes the rest while the root's record stands | `TestAPruneKilledInsideARemovalIsFinishedByTheNext` |

## The spool

[Evidence and the spool](../concepts/evidence-and-the-spool.md) describes the
start and what still refuses it.

| Cut | Afterwards | Test |
| --- | --- | --- |
| a kill at any step of an open, an append or a roll, up to twice, then a power loss at any step of what runs next | the start forces the directory, every segment and the quarantine to disk before it writes, and opens; no durable record is lost | `TestNoKillAndPowerLossRefusesTheOpen`, `TestARollCutAnywhereLosesNoDurableRecord` |
| a kill after an acknowledgement | every record of the segment the acknowledged position is in is sent again: the position is kept in memory | `TestARestartSendsAgainFromTheFirstSegmentLeft` |
| a release of segments cut midway | the log opens on the segments left and sends them again | `TestAReleaseCutMidwayKeepsAWholeSuffix` |
| a removal whose directory sync fails | the caller gets the error, an open is refused and an open spool takes nothing more; a later start syncs first | `TestARemovalThatCannotBeForcedToDiskIsReported` |
| an unsynced earlier segment, a start, then a power loss | the start forced it; no record is lost | `TestAnEarlierSegmentLeftUnsyncedIsForcedAtOpen` |
| a sync of a segment or the quarantine fails at a start | the start is refused, and the next keeps every record | `TestAStartThatCannotForceAFileToDiskIsRefused`, `TestAStartThatCannotForceAnEarlierSegmentIsRefused` |

## A segmented log

The trail file, the checkpoint log and the observation log are segmented logs.

| Cut | Afterwards | Test |
| --- | --- | --- |
| a seal stopped before any of its steps, and the open after it stopped the same way | the log opens still live or sealed, each line once, and takes the next append | `TestACrashAtEverySealStepIsCompletedOrNeverBegun` |
| a prune stopped before any step | both sealed segments stand whole or both are gone; the live one is whole | `TestACrashAtEveryPruneStepIsCompletedOrNeverBegun` |
| a manifest write cut | the next open removes the temporary file and reads the manifest it did not replace | `TestACrashLeavingAManifestPartWrittenIsRemovedAtOpen` |
| a manifest replace that fails after its rename | the log refuses appends until it is opened again | `TestAManifestReplaceThatFailedAfterItsRenameFailsTheLog` |

## A floor

| Cut | What stays | Afterwards | Test |
| --- | --- | --- | --- |
| an init killed before its marker | no marker | no floor directory; the init run again makes one | `TestACrashBeforeAnInitsMarkerLeavesNoFloor` |
| between the marker and the floor file | a marker alone | no read and no raise, and no init makes the file: a floor whose file was removed looks the same. `policy state reset` exists for the plane, signer and detector kinds only | `TestACrashBetweenAnInitsMarkerAndItsFloorFileRefuses` |
| a raise killed before its rename | the old floor | it reads as it was and takes the raise again | `TestACrashBeforeARaisesRenameLeavesTheOldFloor` |
| after its rename | the new floor | the raise answered an error, and what the floor held before is refused from then on | `TestACrashAfterARaisesRenameLeavesTheNewFloor` |

## A hook's call, a restore and the notifier

| Cut | Afterwards | Test |
| --- | --- | --- |
| a hook crashes between its claim and its complete | nothing is sent or started again; the receiver abandons the execution once, at its expiry, outcome unknown | `TestACrashBetweenClaimAndCompleteIsAbandonedAtExpiry` |
| a power loss brings back an entry whose call was completed | the second completion is answered that the handle is spent; the trail keeps its one closing record | `TestAnEntryBackAfterItsCompletionIsRefusedAsSpent` |
| it brings back an entry whose handle was abandoned | the receiver no longer knows the handle; the closing record stays the abandoned one | `TestAnEntryBackAfterItsHandleWasAbandonedReopensNothing` |
| `state restore` stopped before any of its writes | run again, it leaves the same tree as a restore nobody stopped | `TestRestoreKilledAtEveryStepConverges` |
| `notify` killed between a program's exit and its mark | the next run delivers that alert again and none it marked | `TestACrashBetweenExitAndMarkRedeliversExactlyThatRecord` |
| `notify --init` killed before its marker | a run without `--init` refuses the directory and delivers nothing | `TestAStartKilledBeforeItsMarkerStartsNothing` |
