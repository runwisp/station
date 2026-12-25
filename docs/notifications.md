# Notifications

Your task `send-invoices` runs every weekday at 8:00. One morning the mail
server refuses the connection and the task fails. Station can tell you in Slack,
by email, on your phone or in [several other places](channels.md), so you know
before your customers do.

## What you get without setting anything up

Every failure already appears in the dashboard. The bell at the top shows how
many you haven't read. Click it to see them, and click one to open the run with
its log.

![The Tasks page with the bell open. It shows one unread notification: web-01/send-invoices failed, exit code 1.](images/bell.webp)

This is the in-app inbox. It covers failed runs, servers that went offline and
[check-ins](check-ins.md) that didn't come, and also tells you when they're fine
again. **View all notifications** opens the full list, which goes back 90 days.

You only see it when you have the dashboard open, so the next step is to send
the same thing somewhere you look anyway.

## Send failures to Slack

You need two things: a channel, which is a place Station can send to, and a
rule, which says what goes there. The steps are the same for every kind of
channel. Only step 1 differs, and [Notification channels](channels.md) has it
for each one.

You have to be an [Owner](access.md#roles) of the organization to do this.

1. Get a webhook URL from Slack. It's a secret address that posts into one
   Slack channel. [Slack](channels.md#slack) shows where to click.
2. In Station, open **Settings → Notifications**, go to the **Channels** tab
   and click **New channel**.
3. Pick **Slack** as the **Channel type**, give it a name you'll recognize, such
   as `Slack #ops`, and paste the URL into **Incoming webhook URL**. Leave
   **Channel override** empty. Click **Create channel**.

   ![The New channel form with the type Slack, the name Slack #ops and the webhook URL filled in.](images/slack-channel.webp)

4. A message at the bottom says the channel was created. Click **Send test** in
   it. If it's gone already, use **Send test** in the channel's **⋮** menu.

   ![The Channels tab with the new channel Slack #ops and the message Channel created with a Send test button.](images/channel-created.webp)

   Slack should now show "RunWisp Station test notification". If it doesn't,
   the dashboard says why. See [When nothing arrives](#when-nothing-arrives).

5. The channel works, but nothing uses it yet. Go to the **Rules** tab. There is
   one rule, **When anything fails or recovers → In-app inbox**. Open its **⋮**
   menu, choose **Edit**, tick your Slack channel under **Send to** and click
   **Save changes**.

   ![The Edit rule form. Failures is selected, and both In-app inbox and Slack #ops are ticked under Send to.](images/rule-to-slack.webp)

From now on, every failure goes to both places. To see it for real, make a task
fail: change its script to `exit 1` and click **Run now**.

## What a message looks like

When `send-invoices` fails, Slack shows this:

```text
web-01/send-invoices failed
Exit code 1
Thu 24 Dec 2026, 07:00:00 UTC
View run: https://station.example.com/tasks/...
```

The first line names the server and the task. The link opens the run, where the
log tells you what happened. Times are in UTC, so 8:00 in Berlin is 07:00 here.

When the next run succeeds, you get `web-01/send-invoices recovered`. That way
you can tell from Slack alone whether someone still has to look at it.

## Rules

One rule for all failures is enough for many teams. Add more when different
things should reach different people. Click **New rule** and fill in four things.

Under **Notify about**, choose which events. **Failures** is everything that goes
wrong, plus the message when it's fine again. **Everything** adds successful and
stopped runs; for a task that runs every minute, that's a message every minute.
**Specific events** lets you tick them one by one, and the [table below](#events)
explains each. A **Severity** field then narrows them further, for example to
**Error only**.

Under **Runners**, leave **All runners** or pick some. A [runner](runners.md) is
usually one server.

Under **Tasks**, leave it empty for all tasks, or pick some. You can also type a
pattern: `backup-*` covers every task whose name starts with `backup-`, including
ones you add later.

Under **Send to**, tick one or more channels.

A saved rule reads as a sentence, and its switch turns it off without deleting
it:

![Three rules: when anything fails or recovers, to In-app inbox and Slack #ops; when nightly-backup fails, times out, crashes or recovers, to On-call; when a deploy task succeeds, to Slack #ops.](images/rules.webp)

These three do the following:

1. All failures go to the inbox and Slack.
2. A failed `nightly-backup` also wakes the person on call through PagerDuty.
   The event **Run recovered** is ticked too, so PagerDuty closes the incident
   when the next backup works.
3. A finished deploy is announced in Slack. The first rule already covers a
   failed one.

If an event matches several rules that send to the same channel, the channel
still gets it once.

A rule with something in **Tasks** never matches events about a server, such as
**Runner offline**, because those have no task. Keep one rule without tasks for
them.

Check-ins don't belong to a runner, so a rule limited to some runners never sends their alerts. To
pick check-ins, type their names or a pattern under **Tasks**. An alert about a machine
matches by any of its check-ins.

## Turn it off for one task or server

While you're working on a task that keeps failing, you can silence only that
one. Open the task, go to its **Notifications** tab and turn the switch off.

![The Notifications tab of send-invoices, with the switch, the rule that covers the task and the button New rule for this task.](images/task-notifications.webp)

Nothing about the task is sent or added to the inbox until you turn it back on.
The tab also lists the rules that cover this task, and **New rule for this task**
adds one only for it.

A runner has the same tab. Turning a runner off also silences all its tasks,
which is handy before you reboot the server.

## Repeats

A task that runs every minute and fails every time would flood Slack. So when the
same task fails the same way again within 5 minutes, Station sends the first
message, then only every 10th. The inbox shows one entry with a count, such as
×12.

Failures further apart are sent each time. If `send-invoices` fails on Monday
and again on Tuesday, you get two messages.

A recovery starts the count over: a failure right after it is delivered, and so is the
next recovery.

A task with [retries](tasks.md#retries) notifies on the first failed attempt. If
a retry works, the "recovered" message follows.

When a whole server is stuck, tasks that can't start on it are reported in one
message instead of one per task.

## The inbox

Everyone has their own read and unread marks. One thing is shared: when a task
recovers, its earlier failures are marked as read for everyone, because nobody
has to look at them anymore.

## When nothing arrives

- The **Channels** tab shows each channel's **Last delivery**. If the last one
  failed, the error is there too. "HTTP 404" from Slack, for example, means the
  webhook was deleted there. Create a new one and paste its URL into the
  channel.
- "points at a private address" means the channel's server is on your own
  network, which is [blocked by default](channels.md#on-your-own-network).
- If **Send test** works but failures don't arrive, no rule sends them. Open the
  task's **Notifications** tab: it lists the rules that cover the task, or says
  that there is none.

A message a channel didn't accept is tried up to 5 times. After that, the inbox
shows **Notification delivery failed** with the reason.

If the station itself is down, it can't tell you. Let something outside watch
it, see [Monitoring](monitoring.md#watch-the-station-from-outside).

## Events

The names in the first column are the ones under **Specific events**. The second
column is what the event is called in [webhooks](channels.md#webhook).

### Included in Failures

These need someone's attention:

| Event | Name | Severity | When |
| --- | --- | --- | --- |
| Run failed | `run.failed` | error | A run ended with an error, usually an exit code other than 0. |
| Run timed out | `run.timeout` | error | A run took longer than the task's [timeout](tasks.md#timeout) and was stopped. |
| Run crashed | `run.crashed` | error | The server went down or lost its connection for more than 30 seconds while the task was running. |
| Run missed | `run.missed` | warning | A run never started: its server stayed offline for about 25 days. |
| Run skipped (queue full) | `run.queue_full` | warning | A run was dropped because earlier runs were still going and the task's [queue](tasks.md#concurrency) was full. You get one message, and a reminder once a day while the queue stays full. |
| Run late to start | `run.late` | warning | A run hasn't started 15 minutes after it was due. Its server is offline, or it's waiting for other runs. |
| Run taking too long | `run.long_running` | warning | A run passed the task's **Warn after** time. It isn't stopped. |
| Service failed (fatal) | `service.fatal` | error | A [service](services.md) kept crashing and won't be restarted anymore. |
| Service degraded | `service.degraded` | warning | Some instances of a service are down. |
| Runner offline | `runner.offline` | error | A server disconnected and didn't come back within 30 seconds. |
| Runner token expiring | `runner.token_expiring` | warning | A [token](runners.md#runner-tokens) that a server connects with expires within 14 days. |
| Check-in failed | `checkin.failed` | error | A cron job reported a failure to its [check-in](check-ins.md). |
| Check-in missed | `checkin.missed` | error | A cron job didn't report in time. |
| Machine stopped pinging | `checkin.machine_missed` | error | Several check-ins of one machine were missed. You get this one message for all of them. |

These tell you it's over:

| Event | Name | Severity | When |
| --- | --- | --- | --- |
| Run recovered | `run.recovered` | info | A run succeeded and the one before it hadn't. |
| Service recovered | `service.recovered` | info | A service that was reported is running again. |
| Runner back online | `runner.online` | info | A server reported offline is connected again. |
| Check-in back on time | `checkin.recovered` | info | A failed or missed check-in is fine again. |
| Machine pinging again | `checkin.machine_recovered` | info | A machine that stopped pinging is back. |

A task can say that a timeout or another ending [isn't a
failure](tasks.md#what-counts-as-a-failure). Then the event is a warning instead
of an error.

### Not included in Failures

| Event | Name | Severity | When |
| --- | --- | --- | --- |
| Run succeeded | `run.succeeded` | info | A run finished without an error. |
| Run stopped | `run.stopped` | info | Someone stopped a run. |
| Run started | `run.started` | info | A run started. Not even **Everything** includes this one, so tick it under **Specific events** if you need it. |
