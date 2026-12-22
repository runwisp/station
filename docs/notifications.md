# Notifications

Station tells you when something needs attention: a run failed, a runner
went offline, a service gave up. Each organization decides where those go
under **Settings → Notifications** (or the gear in the bell's panel), in two
parts:

1. Rules decide which notifications reach which channels.
2. Channels are destinations: the in-app inbox, Slack, an email list.

A new organization starts with the in-app inbox and one rule that sends it
every failure: failed, timed-out, crashed and missed runs, runs skipped
because the queue was full, offline runners, expiring runner tokens and
service problems, failed and missed [check-ins](check-ins.md), plus the
all-clear when any of them recovers. Successful runs are left out on purpose.

## What you can be notified about

| Kind                        | Severity | When                                                                                                                  |
| --------------------------- | -------- | --------------------------------------------------------------------------------------------------------------------- |
| `run.failed`                | error    | A run exited with an error.                                                                                           |
| `run.timeout`               | warn     | A run hit its timeout and was stopped.                                                                                |
| `run.crashed`               | error    | A run was lost: its daemon died or disconnected mid-run.                                                              |
| `run.missed`                | warn     | A run never started: its runner stayed offline for about 25 days of retries.                                          |
| `run.queue_full`            | warn     | A run was skipped because the task's concurrency limit or queue was full. Once per episode, not once per skipped run. |
| `run.stopped`               | info     | Someone stopped a run.                                                                                                |
| `run.succeeded`             | info     | A run finished fine.                                                                                                  |
| `run.recovered`             | info     | A run finished fine and the task's previous run had failed, timed out, crashed or been missed.                        |
| `run.started`               | info     | A run started. Only sent to rules that pick it explicitly.                                                            |
| `service.degraded`          | warn     | Some instances of a service are down.                                                                                 |
| `service.fatal`             | error    | The daemon gave up restarting a service.                                                                              |
| `service.recovered`         | info     | A service that was reported failed or degraded is running again.                                                      |
| `runner.offline`            | error    | A runner's last daemon disconnected and didn't come back within 30 seconds. Once per outage.                          |
| `runner.online`             | info     | A runner reported offline is back.                                                                                    |
| `runner.token_expiring`     | warn     | A runner token that daemons still use expires within 14 days.                                                         |
| `checkin.failed`            | error    | A [check-in](check-ins.md) got a ping with a failing exit code.                                                       |
| `checkin.missed`            | error    | A check-in's ping didn't come in time.                                                                                |
| `checkin.recovered`         | info     | A failed or missed check-in is fine again.                                                                            |
| `checkin.machine_missed`    | error    | A machine missed several of its check-ins. Sent once, in place of one `checkin.missed` each.                          |
| `checkin.machine_recovered` | info     | A machine that stopped pinging is back.                                                                               |

When a channel keeps failing, Station also puts a "Notification delivery
failed" entry in the inbox, so a broken Slack webhook doesn't fail silently.

## Channels

Channels are the in-app inbox (every organization has one), Slack, Discord,
Telegram, ntfy (`https://ntfy.sh` unless you set your own server), Gotify,
Pushover, webhooks and email. Email goes through SMTP, or through sendmail
when the station sets `RUNWISP_NOTIFY_SENDMAIL_PATH`.

**Send test** sends a test message right away, past every rule.

Secrets (tokens, webhook URLs, passwords) are stored encrypted and never
shown again. Changing a channel's destination asks for its secrets again, so
nobody can point an existing token at their own server.

### Webhook payload

```http
POST /your/endpoint
Content-Type: application/json

{"title": "web-01/backup failed", "body": "Exit code 1 ...\n\nView run: https://station.example.com/..."}
```

Any `2xx` is success. Requests aren't signed; put a shared secret in a custom
header if the receiver needs to check the sender.

ntfy and Gotify messages get a priority from the severity (errors high,
warnings normal, the rest low).

### Private addresses

Channels can't reach `localhost`, private or link-local addresses by default,
because any organization admin can type in a URL and the station would call
it from inside your network. That covers webhooks, Slack, Discord, ntfy and
Gotify. To use a LAN ntfy or Gotify, the station operator sets
`RUNWISP_NOTIFY_ALLOW_PRIVATE=true`.

### Email through the station

An email channel without its own SMTP host sends through the station's mail
settings ([Email](sign-in.md#email)), always from `RUNWISP_SMTP_FROM`. It only
mails the verified addresses of the organization's members, plus domains the
operator allows in `RUNWISP_NOTIFY_MAIL_DOMAINS`. A channel with its own SMTP
server can mail anyone.

## Rules

A rule sends matching notifications to one or more channels. It's about
**Failures** (the same events as the default rule, all-clears included),
**Everything** (every
kind except `run.started`), or **Specific events** you pick, optionally with a
minimum severity. It can be narrowed to some runners, and to tasks by name
or glob, comma-separated (`backup-*, *-nightly, db-?`); runner events ignore
the task part.

To hear about everything that goes wrong on one machine, add a rule about
Failures with that runner picked. The switch on a rule's row pauses it.

A notification that matches several rules reaches each channel once.
Disabled rules and channels are skipped.

## Per task and per runner

Every task and runner page has a **Notifications** tab. It lists the rules
that send its events, with a button to add one just for it, and the inbox
entries about it. Its switch turns notifications for that task or runner
off: while it's off, nothing about it is sent anywhere or added to the inbox.
Switching a runner off silences its tasks too.

## Repeats

A task that fails every minute doesn't send 60 messages an hour. Within 5
minutes, the first occurrence of a notification is delivered and then every
10th repeat, and each message says how many times it happened. The inbox
folds repeats into one entry with a counter.

Delivery to a channel that's down is retried up to 5 times.

## The inbox

The bell in the top bar and the **Notifications** page show the
organization's inbox. Read and unread is per person. An all-clear
(`run.recovered`, `service.recovered`, `runner.online`) marks the failures
it clears read for everyone; they come back unread if they happen again.
Entries expire 90 days after they last happened.
