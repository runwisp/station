# Schedules and triggers

A schedule starts a task at set times, for example `nightly-backup` every night at 3:00. A
trigger starts a task when another one has ended, for example a check of the backup as soon
as the backup is done. A task can have both, or neither if you only start it by hand.

## Set a schedule

You can do this while creating a task, under **Schedules**, or later:

1. Open the task and go to the **Scheduling** tab.
2. Click **Add schedule**.
3. Type a cron expression in **Cron Schedule**. `0 3 * * *` is every night at 3:00. If you
   don't know the syntax, click **Examples** and pick the closest one, or read [Cron
   syntax](#cron-syntax).
4. Check **Timezone**. It starts as the time zone of your browser, and 3:00 means 3:00
   there.
5. Look at the text under the field. It says in words what you typed and when the next run
   is. If that's not what you meant, change it now.
6. Click **Save changes**.

![The Scheduling tab with 0 3 * * * in the Cron Schedule field and the time zone Berlin. The text below says At 03:00 AM, next run Fri 25 Dec, 03:00 CET.](images/schedule.webp)

A task can have several schedules, up to 100. That helps when one expression can't say it:
every 15 minutes on weekdays, but only once an hour on weekends. The switch **Active**
pauses one schedule. **Disable task** in the **⋯** menu pauses the whole task, with its
triggers.

The station itself starts the task, so your computer can be off at 3:00.

## Cron syntax

A cron expression is five fields with spaces between them. Read it from left to right:

```
┌──────── minute (0-59)
│ ┌────── hour (0-23)
│ │ ┌──── day of the month (1-31)
│ │ │ ┌── month (1-12 or JAN-DEC)
│ │ │ │ ┌ day of the week (0-7 or SUN-SAT, 0 and 7 are Sunday)
0 3 * * *
```

`*` means "every". So this is: at minute 0, in hour 3, on every day of the month, in every
month, on every day of the week.

In each field you can also write a list (`1,15`), a range (`MON-FRI`) and a step (`*/15`,
every 15 minutes in the first field).

| Expression | When it runs |
| --- | --- |
| `*/15 * * * *` | Every 15 minutes: 10:00, 10:15, 10:30, 10:45 |
| `0 * * * *` | Every hour, on the hour |
| `0 */6 * * *` | At 00:00, 06:00, 12:00 and 18:00 |
| `30 2 * * *` | Every day at 02:30 |
| `0 9 * * MON-FRI` | Monday to Friday at 09:00 |
| `0 4 * * SUN` | Sundays at 04:00 |
| `0 6 1 * *` | On the 1st of each month at 06:00 |
| `0 0 1 1 *` | Once a year, on January 1 at midnight |

`@hourly`, `@daily`, `@weekly`, `@monthly` and `@yearly` work too. All of them run at the
start of the period, so `@daily` is midnight.

A common mistake is `* 3 * * *`. That's every minute from 3:00 to 3:59, 60 runs. For once at
3:00 the minute has to be `0`.

Another surprise: if you fill in both the day of the month and the day of the week, either
one is enough. `0 9 13 * FRI` runs on every 13th and on every Friday. It has always been
like that in cron.

### What crontab can't do

| Expression | When it runs |
| --- | --- |
| `0 0 L * *` | Midnight at the start of the last day of each month (`L` is last) |
| `0 9 15W * *` | 09:00 on the weekday closest to the 15th, for example for salaries |
| `0 9 * * FRI#3` | 09:00 on the third Friday of the month |
| `@every 90m` | Every 90 minutes, whatever the clock says |
| `30 */10 * * * *` | Every 10 minutes, 30 seconds past. With six fields, the first one is seconds. |

A date that never comes, like `0 0 30 2 *` for February 30, is refused.

## Time zones

Each schedule has its own time zone. If your servers run in UTC and the shop is in Berlin,
pick `Europe/Berlin` and write the time as people in Berlin would say it. The clock settings
of the server don't matter.

A schedule created through the [API](api.md) uses UTC unless you say otherwise, and one from
a [`runwisp.toml`](runwisp-toml.md) file the time zone of its server.

Twice a year the clocks change, and with them the hour between 2:00 and 3:00:

- In spring that hour doesn't exist. A task set for 02:30 still runs once that night, at
  03:30.
- In autumn it happens twice. The task runs once, the first time.

`@every` ignores this, since it counts elapsed time.

## Start one task after another

The backup runs at 3:00, and you want to check it afterwards. You could put the check at
4:00 and hope that the backup is done by then. With a trigger it starts at the right moment,
and only if there's something to check.

Say there's a second task on db-01, `verify-backup`, without any schedule. This script
checks that the file is complete:

```sh
gunzip -t /var/backups/shop.sql.gz
echo "The backup file is complete"
```

1. Open the task that comes first, `nightly-backup`, and go to its **Scheduling** tab.
2. Open **Triggers**. Leave **Condition** at **When it succeeds**.
3. Under **Run task** choose `db-01/verify-backup`, and click **Add**. It's saved right
   away.

![The Triggers panel of nightly-backup. It has one entry: When this task succeeds, db-01/verify-backup.](images/trigger.webp)

To test it, click **Run now** on `nightly-backup`. When it's done, a run of `verify-backup`
appears on the **Runs** page. The second task can be on any server, so a backup on db-01 can
start a copy on web-01.

The other conditions are:

- **When it fails**, for a cleanup or a restart after something went wrong. It includes runs
  that timed out or crashed.
- **When it finishes**, for things that have to happen in any case. It includes runs that
  were stopped or skipped.

If the first task [retries](tasks.md#retries), the trigger waits for the last try. The
second task isn't started when it's disabled, and a queued run that's skipped because its own
task was disabled triggers nothing. Tasks that start each other in a circle stop
after 10 steps.

## Missed ticks

A tick is a moment at which a schedule is due. If the station itself is down at that moment,
for example during an upgrade, nobody starts the task. When the station is back, it makes up
for it. **On missed ticks**, under **Schedule recovery** on the **Scheduling** tab, says how
when a schedule missed more than one:

| Choice | What happens | Good for |
| --- | --- | --- |
| **Latest** (default) | One run, however many were missed. | Backups, cleanups and most other tasks |
| **All** | One run for each missed one, up to **Max catch-up runs** (100). | Tasks where each run does its own piece of work |
| **Skip** | None. The task waits for its next time. | Tasks that only make sense on time |

If only one was missed, the task runs once with any of the three. So after an outage from
2:00 to 6:00, the 3:00 backup starts at 6:00.

This is only about the station. If the station is up and db-01 is down, the run is created
on time and [waits for the server](runners.md#online-and-offline).

## Jitter

If a cleanup on 50 servers starts at exactly 3:00, all of them hit the same database in the
same second. **Start jitter**, also under **Schedule recovery**, spreads them out: with 10
minutes, each run starts at a random moment between 3:00 and 3:10. The most you can set is
24 hours. The delay never reaches
the schedule's next time, so no run is lost to it. **Run now** never waits.

## It didn't run

- Is the schedule **Active**, and the task enabled? A disabled task has **Disabled** next to
  its name.
- Does the next run on the task's page show the time you expect? If it's off by some hours,
  the time zone is wrong.
- Is there a run with the status **Queued**? Then its [server is offline or
  busy](troubleshooting.md#runs-stay-queued).
- Is the run there, but **Skipped**? The one before it was [still
  going](tasks.md#concurrency).
