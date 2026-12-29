# ADR-0112: Chat and mail notifiers are one program apart from the binaries that answer approvals

Status: accepted
Date: 2026-12-28

Builds on [ADR-0099](0099-process-ports-are-programs-held-to-published-suites.md)
and [ADR-0101](0101-a-held-call-is-announced-by-a-notice-and-a-signed-webhook.md).

## Context

`notify` hands a notice to a program the operator names or posts it to a
signed webhook. A chat service or a mail server takes neither form, so each
operator who wanted to send notices there had to write a program.

That program holds a credential that lets its holder post to a channel or
send mail. `guardana-control`, of which `notify` is a command, links the
code that answers approvals, signs policies and pauses calls.

A tool's name in a notice is an outsider's text. Chat services read markup.

## Decision

One binary, `guardana-notifier`, holds three programs, `slack`, `teams` and
`mail`. Their protocols live in `adapters/notifier/slack`,
`adapters/notifier/teams` and `adapters/notifier/mail`. What they share
lives in `adapters/notifier`.

The binary links no code that files, signs or judges an approval's answer
or acts on a plane. It links none of `internal/approvals`,
`internal/operators`, `internal/policykey`, `internal/trust`,
`internal/gateway`, `internal/pause` or `internal/reaction`. The gateway
links no notifier.

The notice's reader lives in `internal/notice`, the rule for an approval id
in `internal/approvalid`, and the credential file's reader and the judged
dial in `internal/noticepost`. `internal/notify` and `internal/approvals`
call those packages.

Each program reads only the credential its own flag names, `--url-file`
for `slack` and `teams`, `--password-file` for `mail`. The rule is that of
`notify --auth-file`. The file is regular, is not a link, belongs to the
account that runs the program and grants the group and others no access.
It holds at most 4096 bytes. The reader strips one line ending. A program
refuses a URL or password given as an argument with status `2` and never
quotes it.

A program tries to send a notice once. A timeout, a cut connection or a `5xx`
ends the attempt in failure. Posting to a channel and sending mail are not
idempotent. The next run of `notify` sends the notice again unless its held
call is no longer pending. The port's delivery is at least once.

The one exception is an HTTP `429` for `slack` or `teams`. It says the
service did not take the message. If `Retry-After` is one digit from `1`
to `5` and that many seconds fit the time left, the program waits that
long and posts once more. A missing header, any other value, too little
time left or a second `429` ends the attempt in failure.

A message the service took counts as a delivery even if the program cannot
write the line that says so. The program waits to write that line for at most
1.1 seconds, or until 100 ms past `--timeout` if that comes first, and then
exits `0`. Otherwise a caller whose output is full can kill the program and
send again a message the service already holds.

No message carries a link. The approvals page is on the plane's own host
and its printed address holds a token. A held call's message ends with
these words:

> Nothing in this message approves or denies the call. To review it, run
> `guardana-control approvals list <approvals directory>` where the plane
> runs, or open the console page there.

The directory stays a placeholder because the notice does not carry it.

A program never sends as markup a value of the notice that an outsider can
choose.

- `slack` puts such a value only in `plain_text` objects. The top-level
  `text`, read as markup, holds fixed words, the verdict and the `notice_id`.
- `teams` puts it only in the text runs of a `RichTextBlock`. The one
  `TextBlock`, read as Markdown, holds the fixed title.
- `mail` sends one `text/plain` part.

A second case file, `testdata/ports/notifier/program.json`, states what a
service does and the outcome wanted of the program. `cases.json` stays as
it was. The three programs' tests call `internal/notifiersuite` to run the
cases. `scripts/check-notifier.go` calls it for anyone else's program.

The check counts every mail and every whole HTTP request on any connection.
A program that repeats a notice the service took always fails. With
`--must-send-once` a second message also fails the check if it lacks the
notice id or follows a failure. All three programs here are held to
`--must-send-once`.

## Security / compatibility impact

The credential gives no authority over an approval. An account that can
write the approvals directory keeps that right whatever program it runs.
Whoever holds a chat URL can post messages that look like the operator's.

Whoever reads the channel or the mail sees the tool, the principal, the
rule and the ids in the notice. A chat or mail client may itself turn a
value that looks like an address into a link.

`notifier/v1alpha1` stays `experimental` and unchanged. No wire contract,
reason code or public Go package changes. No dependency is added.

## Alternatives considered

- Commands of `guardana-control`. The binary holding a chat credential
  could also approve, pause and sign. Only the account would keep the two
  apart.
- One binary per service. This would keep the services furthest apart, at
  the cost of three more binaries in each archive.
- Leave the notice's reader where it was and rule out only the gateway's
  packages. The binary would still link code that answers an approval.
  Copying the rule for an approval id would leave two rules that can drift.
- An environment variable for the credential. `notify --env` would pass
  it to every child and two sources would need a rule of precedence.
- Go tests alone for the check. Someone else's program could not use them.
  A command of `guardana-control` would be a public command to keep.

## Consequences

Both release archives carry a third binary. The image holds the gateway
alone. Whoever uses one service carries the code of all three.

`mail` knows only `AUTH PLAIN`, and only inside TLS. A provider that
requires OAuth cannot be used.

If the answer never comes, the sender cannot tell whether the message
arrived. A repeat can follow a delivery. It carries the same `notice_id`
and, for mail, the same `Message-ID`.

## Validation

Dependency tests check what the notifier and the gateway link and that
the notice's reader reaches no approval store. Tests cover credential
refusals, plain-text placement of outsider values, the review instructions,
a full output and the count of whole requests. Tests in `adapters/notifier`
cover the 1-to-5-second wait on a `429` and a second `429`; the port's one
`429` case gives `Retry-After: 3600`, so the port's suite does not exercise
the short wait.

All three programs ran against the port's cases. In a container with two
accounts, `TestANoticeOfAHeldCallApprovesNothing` ran `notify --held` with
each program. The approvals directory kept its bytes, modes and owners
and the call stayed pending. The test is listed for the `Two accounts`
job.

The programs were tested against local stand-ins. This does not show
whether a chat service or a mail provider takes a message or how it looks
there.
