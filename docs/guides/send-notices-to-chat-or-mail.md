---
title: Send notices to chat or mail
summary: Post findings and held calls to a Slack channel or a Microsoft Teams channel, or mail them, and keep the URL or password that does it.
type: how-to
covers: [cmd/guardana-notifier/**, cmd/guardana-control/notify.go]
---

# Send notices to chat or mail

Use this to hear of a finding or a held call where you already look.
`guardana-notifier` is `experimental` and was tested against local stand-ins
only, so step 3 matters. Its settings, output and limits are in
[chat and mail notifiers](../reference/notifiers.md).

A message approves nothing. Whoever reads the channel sees the tool, the
principal, the rule and the ids in each notice, so choose a channel whose
members may.

## Prerequisites

- `guardana-control` and `guardana-notifier` from the same release.
- A findings log that [`supervise`](supervise-and-stop-a-run.md) writes.
- An account to run `notify`. To announce held calls too, it must be
  [one that cannot write the approvals directory](../reference/notices.md#held-calls).

## 1. Create the credential

**Slack.** Create a Slack app, turn on incoming webhooks for it, add a webhook
to one channel and copy its URL.

**Microsoft Teams.** In the Workflows app, create a workflow from the template
that sends webhook alerts to a channel, and copy the URL of its trigger.

- Let "Anyone" start it: the program sends no other credential. The URL is then
  the only one, and whoever has it can start the workflow.
- Keep the team and channel fixed in the workflow, and never read them from the
  request.
- Add co-owners. The workflow belongs to a person and not to the team, and can
  be left without an owner when that person leaves.

**Mail.** Get a server, a port, a sender address, and a user name and password
that may do nothing but send. A provider that demands OAuth cannot be used.

## 2. Store it

As the account that runs `notify`, write the URL or the password to a file only
that account can read. This way it is in no command line and no shell history:

```sh
mkdir -p -m 700 "$HOME/notify"
(umask 077; cat >"$HOME/notify/slack.url")
```

Paste the URL, press Enter, then Ctrl-D. The program refuses a file the group or
others can reach, a link, and a file of another account.

## 3. Send a test notice

Save this line as `test-notice.json`:

```json
{"kind":"notifier/v1alpha1","notice_id":"ntc-507faa325482bf96648862d1cea1256b","source":"finding","tenant_id":"test","project_id":"test","finding_id":"fnd-00000000000000000000000000000000","verdict":"FINDING_VERDICT_CONFIRMED","rule_id":"THIS_IS_A_TEST","rule_version":"1","run_id":"test","procedure_id":"test","procedure_version":"1"}
```

Send it with the program you set up:

```sh
guardana-notifier slack --url-file "$HOME/notify/slack.url" <test-notice.json
guardana-notifier teams --url-file "$HOME/notify/teams.url" <test-notice.json
guardana-notifier mail --server mail.example.com:587 --tls starttls \
    --from guardana@example.com --to oncall@example.com \
    --username guardana --password-file "$HOME/notify/mail.password" <test-notice.json
```

Then look in the channel or the mailbox. A line that begins `accepted by` says
that the service took the request, not that anyone can see it.

## 4. Run it on a schedule

Give each destination a state directory of its own, since the state records what
was delivered. The first run needs `--init`, and sends every alert already in
the log:

```sh
mkdir -m 700 "$HOME/notify/slack-state"
guardana-control notify --findings /srv/findings --state "$HOME/notify/slack-state" \
    --init --format notice -- guardana-notifier slack --url-file "$HOME/notify/slack.url"
```

Then add the same command without `--init` to that account's crontab, with full
paths, because cron's `PATH` is short:

```text
*/5 * * * * /usr/local/bin/guardana-control notify --findings /srv/findings --state /home/notify/notify/slack-state --format notice -- /usr/local/bin/guardana-notifier slack --url-file /home/notify/notify/slack.url >>/home/notify/notify/slack.log 2>&1
```

- Send the output to a file, not to a pipe that may close or fill.
- Keep `notify --timeout` (30 s by default) above the program's `--timeout`
  (20 s by default).
- Watch the exit status. `1` means that something was not delivered: a `failed`
  line says what, and the next run tries again. While one run still works, the
  next finds the state locked and exits `2`.

To announce held calls as well, add `--held <approvals directory>`.

## Rotate a credential

The file is read each time the program starts, so nothing is restarted.

1. Create a second webhook, or a second password if your provider allows two.
2. Write it to `slack.url.new` as in step 2, and send the test notice with it.
3. Put it in place: `mv "$HOME/notify/slack.url.new" "$HOME/notify/slack.url"`.
4. Remove the old webhook or password at the service.

A Teams trigger has one key. Regenerating it ends the old URL at once, so
notices fail until the new URL is in the file. `notify` sends them on a later
run.

## When a URL leaks

Whoever has the URL can post messages that look like yours. They cannot answer
an approval with it.

1. Remove the webhook in Slack, regenerate the key of the Teams trigger, or
   change the mail password. Do this first: `notify` sends a finding that fails
   meanwhile on a later run.
2. Tell the channel to trust no message sent since the leak, and to check a held
   call with `guardana-control approvals list <approvals directory>`.
3. Create a new credential from step 1.
