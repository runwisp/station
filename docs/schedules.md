# Schedules and triggers

A task starts in three ways: on a schedule, when another task's run ends
(a trigger), or by hand (**Run now** or the [API](api.md)). A task with no
schedule and no trigger only runs when someone starts it.

## Schedules

A task can have up to 100 schedules, each a cron expression with its own
time zone. Each can be paused on its own; **Disable task** pauses all of them.

### Cron syntax

Five fields, or six with seconds first:

| Field | Values |
| --- | --- |
| second (six-field form only) | `0-59` |
| minute | `0-59` |
| hour | `0-23` |
| day of month | `1-31` |
| month | `1-12` or `JAN-DEC` |
| day of week | `0-6` or `SUN-SAT` |

| Expression | Runs |
| --- | --- |
| `0 3 * * *` | Every day at 03:00 |
| `*/15 * * * *` | Every 15 minutes |
| `30 */10 * * * *` | Every 10 minutes, at second 30 |
| `0 9 * * MON-FRI` | Weekdays at 09:00 |
| `0 0 L * *` | Midnight on the last day of each month |
| `0 9 15W * *` | 09:00 on the weekday nearest the 15th |
| `0 9 * * FRI#3` | 09:00 on the third Friday of the month |
| `@daily`, `@hourly`, `@weekly`, `@monthly`, `@yearly` | The usual shorthands |
| `@every 1h30m` | Every 90 minutes of elapsed time, whatever the clock says |

When both day of month and day of week are restricted, either one matching
is enough (classic cron behaviour). An expression that can never match
(`0 0 30 2 *`) is refused.

### Time zones

Each schedule runs in its own IANA time zone (`Europe/Bratislava`,
`America/New_York`). A new schedule in the dashboard starts in your browser's
zone; one created through the API without a zone uses UTC; `runwisp.toml`
schedules use the zone the daemon reports. The dashboard shows the zone next
to each next-run time. A `CRON_TZ=` prefix in the expression wins over the
zone field.

Daylight saving time:

1. A time skipped when clocks jump forward still runs once, shifted by the
   jump: with clocks going from 02:00 to 03:00, a 02:30 schedule runs at
   03:30.
2. A time that happens twice when clocks go back runs once, the first time.
3. `@every` counts elapsed time and ignores both.

### Missed ticks

When ticks were missed (the station was down, say), **On missed ticks**
decides what happens once it's back. Latest, the default, starts one run to
catch up. All starts one run per missed tick, up to **Max catch-up runs** (100
by default, at most 1000), dropping the oldest first. Skip waits for the next
tick.

This only kicks in when two or more ticks are overdue. A tick that comes due
while the runner is offline isn't missed: it creates a run that
[waits for the runner](runners.md#online-and-offline).

### Jitter

**Start jitter** delays each scheduled run by a random amount up to the value
you set (at most 24 hours). Use it when many tasks or many machines share
`0 * * * *` and you'd rather they didn't all hit the same database at the top
of the hour. The delay never reaches the schedule's next tick, so no tick is
lost to it. Manual runs never wait.

## Triggers

A trigger starts another task when this task's run ends: when it succeeds,
when it fails (failed, timed out or crashed), or when it finishes any way,
stopped and skipped included.

1. Triggers wait for retries. A run that fails and is retried fires its
   triggers only once the last attempt is done.
2. A chain stops after 10 hops, so a loop of tasks triggering each other
   can't run forever. A task can't trigger itself.
3. A disabled target is skipped, and a queued run skipped because its own task
   was disabled triggers nothing.
