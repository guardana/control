# ADR-0081: Tests that need a second account run in a required job

Status: accepted
Date: 2026-11-10

Amends [ADR-0063](0063-a-skipped-test-fails-the-gate-unless-the-repository-expects-it.md),
whose gate runs no test as root. Builds on
[ADR-0052](0052-a-change-is-gated-on-its-pull-request.md) and
[ADR-0073](0073-an-approval-counts-only-as-the-plane-judges-it.md).

Amended on 2026-12-28, at the end: the job holds the list to the tests and
subtests that ran, and builds the notifier for the held-call test.

## Context

Several controls decide by the account on the other side: the health socket
answers its own account and `health.socket_uid`, the exporter sends the
credential only to a collector of `export.collector_uid`, a signed start
refuses a file the plane's own account could change, and a signed runs
directory's `records/` belongs to the operators while the plane only reads
it. `make quality` runs as one ordinary account. Its tests reach these checks
through an injected peer uid or a file their own account owns, so the
kernel's answer for a second account, the socket's mode and a directory that account
cannot search went untested. Five tests that give a file away skip without
root; ADR-0063 lists them as expected skips, and no gate of record ran them.

## Decision

The CI job "Two accounts" in `ci.yml` is declared a required check in
`scripts/lib/github-settings.sh`, and is required once the maintainer
applies those settings to the repository. It makes two system
accounts with `useradd`, sets their uids in `GUARDANA_TEST_OTHER_UID` and
`GUARDANA_TEST_THIRD_UID`, and runs `scripts/two-accounts.sh`. The script
builds each package `scripts/expected-runs.txt` names with the build tag
`twoaccounts` and runs only the listed tests, as root, through
`go tool test2json`. A test runs as root and hands each account its part
through a child process of its own binary started as that account, so the
same test sets the ownership up and judges it.

`scripts/check-runs.go`, over `internal/testreport.SummarizeRuns`, reads every
event and fails unless each listed test passed: a skip anywhere, a listed test
missing, a failed build, a stream with no event and a list that names nothing
each fail the job. The tagged files are not compiled by `make quality`, so the
expected skips need no entry for them; the root tests of those skips are in
the list too. Since the job runs only what the list names, the main gate's
`internal/docscheck` parses the tagged files and refuses a list that leaves
out any of their top-level tests except the helper the child processes run.
It also refuses a list that leaves out a test `expected-skips.txt` skips as
needing root, and a list line that names any other test.

## Security / compatibility impact

The same change refuses at start a `health.socket_uid` that names the plane's
own account: that setting only opened the socket `0666`. It also adds a
`doctor` check of `health.socket` that warns about a directory above the
socket the named account may not search. The job runs repository code as root on a disposable
runner, with a read-only token, no secret and no cache write. Once the job is
required, a test of this kind that stops running fails it rather than passing
unseen; until the settings are applied, the job reports and blocks nothing.

## Alternatives considered

- A nightly job only: a regression lands, and is found a day later by whoever
  reads the nightly run.
- Ordinary tests that skip without root or the variables: the main gate would
  list each one as an expected skip, and nothing would refuse a run in which
  they all skipped.
- Running each test binary as the account it needs, with `sudo -u`: the files
  each case needs belong to other accounts, which only root can arrange, and a
  test split over three invocations cannot judge its own setup.

## Consequences

Changing the repository's required checks is the maintainer's step on GitHub;
`scripts/lib/github-settings.sh` declares the new one. A test added to the
list runs only on Linux; on macOS the tagged tests build and skip without the
variables.

## Validation

`internal/testreport`'s tests refuse a planted stream with a skip, a missing
test, no event, a failed build, a failed test and a pass from another package,
and refuse an empty or malformed list. `internal/docscheck` refuses a list that
leaves out a planted tagged test or needs-root skip, and a list line naming a
test no file declares or an ordinary test. The job's own transcript names each
listed test `PASSED`.

## Amendment: the job holds the list to the tests and subtests that ran

Dated 2026-12-28, in 0.25. A line of `scripts/expected-runs.txt` may name a
subtest, `<import path> <test name>/<subtest name>`, as `go test` prints it.
The checker refuses a line given twice or a name with an empty part beside
a slash. A subtest with an empty name part cannot be listed.

`scripts/two-accounts.sh` runs each top-level test once, however many lines
name it. It hands no subtest name to `-test.run` since the name may hold a
regular expression's metacharacters. The script also builds the notifier
of [ADR-0112](0112-chat-and-mail-notifiers-are-one-program-apart-from-the-binaries-that-answer-approvals.md)
and names it in `GUARDANA_TEST_NOTIFIER` for the held-call test, since root
has no `go` on `sudo`'s path to build it with.

`TestANoticeOfAHeldCallApprovesNothing` is listed with its three subtests.
It fails if handed no notifier. It runs `notify --held` with each of the
notifier's programs as the plane's account, which is refused, and as the
operator's. It checks that the approvals directory is unchanged and the
call still pending.

`scripts/check-runs.go` requires each listed test and subtest to start once
and pass. A test or subtest the list omits also fails the job. The transcript
gives each listed name one line, `PASSED`, `NOT PASSED` or `RAN AGAIN`, and
each other name one `NOT LISTED` line.

The main gate's `internal/docscheck` refuses a listed test that calls `t.Run`
and has no subtest line, and a subtest line without its top-level test's
line. It reads `t.Run` in the test's own body, including function literals.
Only the job catches an unlisted subtest a helper starts.

`internal/testreport`'s tests refuse a planted stream with an unlisted run
or a second start. `internal/docscheck`'s tests cover both missing lines.
