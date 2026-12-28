---
title: Chat and mail notifiers
summary: The programs guardana-notifier holds for Slack, Microsoft Teams and mail, their settings, what each sends, their exit statuses and their limits.
type: reference
covers: [cmd/guardana-notifier/**, adapters/notifier/**]
---

# Chat and mail notifiers

`guardana-notifier` holds three programs, `slack`, `teams` and `mail`. Each
reads one [notice](notices.md) on standard input and sends it once. `notify
--format notice` starts the program for each notice
([findings.md](findings.md#notify)). They are `experimental`.

> These programs were tested against local stand-ins built from the services'
> public documentation, and never against Slack, Microsoft Teams or a mail
> provider. A Teams success means the workflow's trigger accepted the request;
> Microsoft's pages do not state the trigger's success status, and a workflow
> can still fail to post. Send a test notice to your own channel before you rely
> on one.

[Send notices to chat or mail](../guides/send-notices-to-chat-or-mail.md) sets
one up.

For another service, you can write a program that reads the same notice line
and check it against the port's cases with `scripts/check-notifier.go`
([notices.md](notices.md#checking-a-notifier-program)).

## Help

<!-- generated: go test ./cmd/guardana-notifier -run TestCLIPage -->

```text
usage:
  guardana-notifier slack --url-file <file> [--ca-file <pem>] [--timeout <duration>]
  guardana-notifier teams --url-file <file> [--ca-file <pem>] [--timeout <duration>]
  guardana-notifier mail --server <host:port> --from <address> --to <address>...
      --tls starttls|implicit|none [--username <name> --password-file <file>] [--ca-file <pem>] [--timeout <duration>]

Each reads one notifier/v1alpha1 notice, at most 32768 bytes, on standard input and sends it once.
Exit status: 0 the service took the message; 1 it was tried and is not known to be taken; 2 nothing was sent.

slack
  -ca-file pem
    	trust the certificates in this pem file in place of the system's roots
  -timeout duration
    	the duration the whole program may take, above 0 and at most 5m0s; keep it below notify's own (default 20s)
  -url-file file
    	read the incoming webhook's URL from this owner-only file

teams
  -ca-file pem
    	trust the certificates in this pem file in place of the system's roots
  -timeout duration
    	the duration the whole program may take, above 0 and at most 5m0s; keep it below notify's own (default 20s)
  -url-file file
    	read the workflow's URL from this owner-only file

mail
  -ca-file pem
    	trust the certificates in this pem file in place of the system's roots
  -from address
    	the sender's bare address
  -password-file file
    	read the password from this owner-only file; goes with --username
  -server host:port
    	the mail server, as host:port
  -timeout duration
    	the duration the whole program may take, above 0 and at most 5m0s; keep it below notify's own (default 20s)
  -tls mode
    	the mode: starttls, implicit, or none, which sends in clear and takes no --username
  -to address
    	a recipient's bare address; given 1 to 10 times
  -username name
    	log in as this name; goes with --password-file
```

<!-- /generated -->

Without arguments, and with a terminal or the null device as standard input, the
binary prints its version and exits `0`. With anything else there it exits `2`,
and `--version` prints the help and exits `2`: `notify` reads `0` as a delivery,
so a version must never answer a notice.

## Settings

| Setting | Rule |
| --- | --- |
| `--url-file`, `--password-file` | A regular file of the account that runs the program, not a link, that the group and others cannot reach, of 1 to 4096 bytes. One line ending at its end is dropped. Read at every start. |
| The URL for `slack` | `https` to `hooks.slack.com`, or `http` or `https` to a loopback IP address. |
| The URL for `teams` | `https` to any host, or `http` to a loopback IP address. |
| Either URL | No user, fragment, white space or non-ASCII byte. |
| `--server` | A DNS name or an IP address, and a port. The certificate is checked against it. |
| `--from`, `--to` | Bare ASCII addresses of at most 254 bytes, without a display name. |
| `--tls` | `starttls` fails when the server does not offer it, `implicit` starts with TLS, and `none` sends in clear and takes no login, on loopback too. There is no default. |
| `--username` | Logs in with `AUTH PLAIN`, inside TLS only. |
| `--ca-file` | PEM certificates that replace the system's roots, at most 1 MiB, in a regular file the group and others cannot write. |
| `--timeout` | Covers the whole run, the wait for standard input included. |

A URL or password given as an argument is refused and not repeated. No proxy is
taken from the environment, no redirect is followed and TLS is 1.2 or later.

## What each sends

Every message has a fixed title, the notice's values with a label each, and its
`notice_id`. For a finding these are the verdict, rule, rule version, run,
procedure, procedure version, tenant, project and finding. For a held call they
are the tool, principal, expiry, tenant, project, approval and action digest. A
value over 256 bytes is cut and says so; ids, digest, verdict and expiry are
never cut.

A held call's message ends with: "Nothing in this message approves or denies the
call. To review it, run `guardana-control approvals list <approvals directory>`
where the plane runs, or open the console page there." No message carries a
link. The credential gives no authority over an approval, and the binary links
no code that answers one.

| Program | Form | Taken when |
| --- | --- | --- |
| `slack` | An incoming webhook's JSON, at most 16 KiB. Names and other free values stand in `plain_text`, so none is read as markup. | Status `200` and the body `ok`. |
| `teams` | An Adaptive Card 1.2, at most 24 KiB, without actions. Free values stand in text runs, which are not Markdown. | Any `2xx`. |
| `mail` | One `text/plain` mail, at most 16 KiB. Its subject holds the tool or the rule, cut to 64 bytes. Its `Message-ID` is the same each time a notice is sent. | `250` to the whole message. |

A chat or mail client may still turn a value that looks like an address into a
link.

## Exit status and output

| Status | Means | Printed |
| --- | --- | --- |
| `0` | The service took the message. | One line on standard output with the `notice_id`. |
| `1` | It was tried and is not known to be taken. | One line on standard error with the `notice_id` and the cause. |
| `2` | Nothing was sent: an argument, a file or the notice was refused. | One line on standard error, or the help. |

`notify` counts a program that exits `0` as delivered and marks the notice. That
says neither that a workflow posted it nor that a mail reached a mailbox. After
`1` or `2` the next run of `notify` sends it again. `the message may have been
taken` in a failure means that a repeat can follow a message that did arrive;
its `notice_id` is the same.

A program sends a notice once and does not retry a failure. The one exception is
a `429` with a `Retry-After` of 1 to 5 seconds that fits the time left: the
service said it did not take the message, so the program waits and posts once
more.

Output holds the server's IP address and port when a connection fails, an HTTP
status or SMTP code, and an error Slack documents. It never holds the URL, the
password, the user name, a sender or recipient, a path, any other text of the
service, or a value of the notice other than its `notice_id`.

## Limits

- Keep `--timeout` below the timeout of `notify`, which kills a program that
  runs longer and sends the notice again. A workflow whose answer never ends
  holds `teams` until its `--timeout`.
- When standard output is closed or full after a message was taken, the program
  gives its line up after about a second, or 100 ms after `--timeout` if that
  comes first, and exits `0`.
- `SIGHUP` or `SIGQUIT` after a message was taken ends the program without `0`,
  so `notify` sends it again.
- `notify`'s own output is not covered. With its reader gone, `notify` ends by
  `SIGPIPE`: its summary is lost and its marks are kept. With its output full it
  hangs until it is killed, and scheduled runs pile up.
- A credential file is judged by the last element of its path; a link in a
  directory above it is followed.
- `--ca-file` is refused when the group or others may write it, as a bundle
  written under umask `002` is. On a system without permission bits it is always
  refused. An access control list, the directory and the file's owner are not
  judged.
- `mail` greets as `localhost`, which some servers refuse, and knows no OAuth.
  One refused recipient stops the whole mail.
- In a mail, a value padded with spaces may wrap onto a line of its own.
