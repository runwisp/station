# Notifications

Station tells you when something needs attention: a run failed, a runner
went offline, a service gave up. Each organization decides where those go
under **Settings → Notifications** (or the gear in the bell's panel), in two
parts:

1. Rules decide which notifications reach which channels.
2. Channels are destinations: the in-app inbox, Slack, an email list.

A new organization starts with the in-app inbox and one rule that sends it
every failure: failed, timed-out, crashed and missed runs, runs skipped
because the queue was full, runs that start late or take too long, offline
runners, expiring runner tokens and service problems, failed and missed
[check-ins](check-ins.md), plus the all-clear when any of them recovers. Successful runs are left out on purpose.

## What you can be notified about

| Kind                        | Severity | When                                                                                                                  |
| --------------------------- | -------- | --------------------------------------------------------------------------------------------------------------------- |
| `run.failed`                | error    | A run exited with an error.                                                                                           |
| `run.timeout`               | warn     | A run hit its timeout and was stopped.                                                                                |
| `run.crashed`               | error    | A run was lost: its daemon died or disconnected mid-run.                                                              |
| `run.missed`                | warn     | A run never started: its runner stayed offline for about 25 days of retries.                                          |
| `run.queue_full`            | warn     | A run was skipped because the task's concurrency limit or queue was full. Once per episode, not once per skipped run. |
| `run.late`                  | warn     | A run hasn't started 15 minutes after it was due: it's queued behind other runs, or its runner is offline.            |
| `run.long_running`          | warn     | A run is still going past its task's [Warn after](tasks.md#timeout). Once per run; the run isn't stopped.             |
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

Channels are the in-app inbox (every organization has one), Slack,
[Microsoft Teams](#microsoft-teams), [PagerDuty](#pagerduty), Discord,
Telegram, ntfy (`https://ntfy.sh` unless you set your own server), Gotify,
Pushover, [webhooks](#webhooks) and email. Email goes through SMTP, or through sendmail
when the station sets `RUNWISP_NOTIFY_SENDMAIL_PATH`.

**Send test** sends a test message right away, past every rule.

Secrets (tokens, webhook URLs, passwords) are stored encrypted and never
shown again. Changing a channel's destination asks for its secrets again, so
nobody can point an existing token at their own server.

### Microsoft Teams

Teams takes messages through its Workflows app:

1. In Teams, open the channel's **More options (…) → Workflows**.
2. Pick **Send webhook alerts to a channel**, choose the channel and save.
3. Copy the webhook link from the workflow and paste it as the **Workflow
   URL** of a new Microsoft Teams channel in Station.

The workflow's trigger has to accept requests from anyone, since the link
itself is the credential. A workflow belongs to the person who made it: add a
co-owner, or it stops when their account does.

Links from the old Incoming Webhook connector (`….webhook.office.com`) are
refused. Microsoft has shut those down.

### PagerDuty

In PagerDuty, open the service, then **Integrations → Add another integration
→ Events API V2**, and copy its **Integration Key**. Set the service region to
EU if your PagerDuty account is in the EU.

A warning or error opens an incident, and its all-clear resolves it:

| Opens an incident                                        | Resolved by                 |
| -------------------------------------------------------- | --------------------------- |
| `run.failed`, `run.timeout`, `run.crashed`, `run.missed` | `run.recovered`             |
| `service.degraded`, `service.fatal`                      | `service.recovered`         |
| `runner.offline`                                         | `runner.online`             |
| `checkin.failed`, `checkin.missed`                       | `checkin.recovered`         |
| `checkin.machine_missed`                                 | `checkin.machine_recovered` |
| `run.queue_full`, `runner.token_expiring`                | you, in PagerDuty           |
| `run.late`, `run.long_running`                           | you, in PagerDuty           |

Each task, service, runner, check-in and machine has at most one incident of a
kind open, so a task that keeps failing adds to its incident instead of
opening more. `run.late` has one per runner. Other notifications, such as `run.succeeded`, aren't sent to
PagerDuty.

A rule that sends only the failures is enough: the all-clear reaches the
PagerDuty channel anyway. Station can't resolve an incident when, while it's
open, you

- turn off the channel, or notifications for the task or runner
- change or delete the rule so it no longer covers the failure
- delete or disable the task

Resolve those in PagerDuty.

**Send test** opens a low-severity incident. Resolve it in PagerDuty too.

### Webhooks

A webhook channel sends every notification as JSON:

```http
POST /your/endpoint
Content-Type: application/json
webhook-id: 01MAJ5FD6T8SB5TMASBEEDJ350
webhook-timestamp: 1798012800
webhook-signature: v1,K5oZfzN95Z9UVu1EsfQmfVNQhnkZ2pj9o9NDN/H/pI4=

{
  "title": "web-01/backup failed",
  "body": "Exit code 1\nWed 23 Dec 2026, 08:00:00 UTC\nView run: https://station.example.com/...",
  "id": "01MAJ5FD6T8SB5TMASBEEDJ350",
  "kind": "run.failed",
  "severity": "error",
  "occurredAt": "2026-12-23T08:00:00Z",
  "count": 1,
  "orgId": "acme",
  "runnerId": "web-01",
  "taskId": "01MAJ5DCQ1DTMDBT2JDANBDREB",
  "taskName": "backup",
  "runId": "01MAJ5FD6T8SB5TMASBEEDJ350",
  "exitCode": 1,
  "link": "https://station.example.com/..."
}
```

| Field                | Meaning                                                                           |
| -------------------- | --------------------------------------------------------------------------------- |
| `title`, `body`      | The message as people read it. The wording can change, so don't parse it.         |
| `id`                 | Identifies the notification. A retry has the same one.                            |
| `kind`               | One of the kinds [above](#what-you-can-be-notified-about), or `test`.             |
| `severity`           | `info`, `warn` or `error`.                                                        |
| `occurredAt`         | When it happened.                                                                 |
| `count`              | How many times it happened within the [repeat window](#repeats).                  |
| `orgId`              | The organization.                                                                 |
| `runnerId`           | The runner.                                                                       |
| `taskId`, `taskName` | The task or service.                                                              |
| `runId`              | The run.                                                                          |
| `exitCode`           | The run's exit code, or the one a check-in reported. Left out when there is none. |
| `endReason`          | Why the run ended, when the daemon says. `closed` on a [check-in all-clear](check-ins.md#notifications) that no ping brought. |
| `checkIn`            | The check-in.                                                                     |
| `machine`            | The machine, for the `checkin.machine_*` kinds.                                   |
| `detail`             | More about it, such as an error message or the machine a check-in failed on.      |
| `link`               | The page about it in the dashboard.                                               |

Fields that don't apply are left out. New ones may be added, so ignore those
you don't know.

Any `2xx` is success. Anything else is [retried](#repeats).

#### Check the signature

With a **Signing secret** set, requests are signed the
[Standard Webhooks](https://www.standardwebhooks.com) way, and its libraries
verify them in most languages. New webhook channels come with a secret; copy
it to the receiver before you save, because it isn't shown again. To replace
it, edit the channel, generate a new one and save.

By hand, in Python:

```python
import base64, hashlib, hmac, time

def verify(secret: str, headers, body: bytes) -> bool:
    msg_id, ts = headers["webhook-id"], headers["webhook-timestamp"]
    if abs(time.time() - int(ts)) > 300:
        return False  # too old: a replay
    key = base64.b64decode(secret.removeprefix("whsec_"))
    mac = hmac.new(key, f"{msg_id}.{ts}.".encode() + body, hashlib.sha256)
    expected = "v1," + base64.b64encode(mac.digest()).decode()
    return hmac.compare_digest(expected, headers["webhook-signature"])
```

Use the raw request body, before any JSON parsing.

### Priorities

ntfy and Gotify messages get a priority from the severity (errors high,
warnings normal, the rest low).

### Private addresses

Channels can't reach `localhost`, private or link-local addresses by default,
because any organization admin can type in a URL and the station would call
it from inside your network. That covers webhooks, Slack, Microsoft Teams, Discord,
ntfy and Gotify. To use a LAN ntfy or Gotify, the station operator sets
`RUNWISP_NOTIFY_ALLOW_PRIVATE=true`.

### Email through the station

An email channel without its own SMTP host sends through the station's mail
settings ([Email](sign-in.md#email)), always from `RUNWISP_SMTP_FROM`. It only
mails the verified addresses of the organization's members, plus domains the
operator allows in `RUNWISP_NOTIFY_MAIL_DOMAINS`. Anyone else on the list,
such as a member who left, is skipped and the rest get the mail; **Send test**
fails and names them. A channel with its own SMTP
server can mail anyone.

## Rules

A rule sends matching notifications to one or more channels. It's about
**Failures** (the same events as the default rule, all-clears included),
**Everything** (every
kind except `run.started`), or **Specific events** you pick, optionally with a
minimum severity. It can be narrowed to some runners, and to tasks by name
or glob, comma-separated (`backup-*, *-nightly, db-?`). Runner events ignore
the task part, and an alert about a machine matches by any of its check-ins.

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
folds repeats into one entry with a counter. An all-clear starts the count
over: a failure right after it is delivered, and so is the next all-clear.

Late runs fold per runner instead of per task, so a stuck runner sends one
`run.late`, not one per task waiting on it. While the runner is offline that
holds for a day, since `runner.offline` has already gone out. A channel that
just got `run.queue_full` for a task doesn't get `run.late` for it too.

Delivery to a channel that's down is retried up to 5 times.

## The inbox

The bell in the top bar and the **Notifications** page show the
organization's inbox. Read and unread is per person. An all-clear
(`run.recovered`, `service.recovered`, `runner.online`) marks the failures
it clears read for everyone; they come back unread if they happen again.
Entries expire 90 days after they last happened.
