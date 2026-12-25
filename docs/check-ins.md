# Check-ins

A check-in watches a job that runs outside RunWisp: a crontab line, a
systemd timer, a Kubernetes CronJob, a Windows scheduled task. The job pings
Station when it ends, and Station alerts when a ping reports a failure or
doesn't come.

## Set one up

1. Open **Check-ins → New check-in** and pick how the job runs.
2. For cron, paste your crontab. Every line in it becomes a check-in, named
   after its command and with the line's own schedule. For anything else, set
   the name and schedule yourself.
3. **Copy** the result and put it where the page says. Copying also saves the
   check-ins.
4. Run the test command on the server. The page shows **Connected** when the
   ping arrives.

A crontab line ends up like this:

```sh
0 3 * * * /path/to/backup.sh; curl -fsS -m 10 --retry 5 -o /dev/null https://station.example.com/ping/<key>/backup -d exit=$? -d machine=$(hostname)
```

The ping URL takes `GET`, `HEAD` and `POST`, with these fields in the query
or a URL-encoded form body (`curl -d`):

| Field     | Meaning                                                                        |
| --------- | ------------------------------------------------------------------------------ |
| `exit`    | The job's exit code. `0`, or no field, is a success; anything else a failure   |
| `machine` | The machine's name. Leave it out when it changes on every run, as Kubernetes job names do |

A ping with a name Station doesn't know creates that check-in, without a
schedule.

### Many machines

The same line on 40 machines is one check-in with 40 machines. Put it in the
base image or the Ansible role: each machine appears with its first ping.
**Add machine** on a check-in shows the line again.

### Tests

A ping at no scheduled time is a test. The machine shows **Connected** and the
ping doesn't count as a run. The first machine is expected from the next
scheduled time on; one that joins others is expected once it pings on
schedule, so a test from your laptop never turns into an alert. A test that
reports a failure does alert.

With an interval schedule ("every 2 hours") any ping starts the count.

## Schedule

**Settings** on a check-in has its schedule: at set times (a cron expression
and time zone), at an interval counted from the last ping, or none. Without
one, only failures alert. Once the pings of a check-in without a schedule
follow a pattern, its page offers that pattern as the schedule.

**Alert when late by** is how long after its time a ping may come. **Auto** is
a tenth of the gap between two runs, from 1 minute to 1 hour. Jobs ping when
they end, so allow for how long the job takes; when a ping comes later than
that, the page offers a delay that fits.

Pings that were due while the station itself was down don't count as missed.

When the clocks go forward over a job's time, its ping may come right after
the jump, when Debian's cron runs it, or an hour later, as other schedulers do.

A job that dies before it pings, like a PowerShell script that throws, shows as
missed instead of failed.

## Status

| Status       | Meaning                                                |
| ------------ | ------------------------------------------------------ |
| Failed       | The last ping reported a failure                       |
| Missed       | No ping within the allowed delay                       |
| Late         | Past its time, still within the allowed delay          |
| No schedule  | Only failures alert                                    |
| No pings yet | Set up, never pinged                                   |
| Connected    | Only tests so far                                      |
| On time      | The last ping was a success and the next one isn't due |
| Disabled     | No alerts until it is enabled                          |

The list puts check-ins that need attention first. One with several machines
shows its worst.

## When a machine goes away

A machine that misses two of its check-ins without pinging in between gets
one alert for the machine (`db-3 stopped pinging`) in place of one per
check-in. It clears when the machine pings again.

**Remove** a machine that is gone for good. Its history stays, its alerts are
closed, and a new ping brings it back.

## Notifications

`checkin.failed`, `checkin.missed` and `checkin.machine_missed` raise
[notifications](notifications.md); `checkin.recovered` and
`checkin.machine_recovered` resolve them. The default Failures rule includes
all five.

An alert also ends when you delete or disable the check-in, change its schedule
so nothing is overdue, or remove the machine. The all-clear then says that the
alert was closed and why.

## Ping key

The key in the URL belongs to the organization and can only send pings.
**Check-ins → ⋯ → Ping key** shows it. After **Rotate key** the old one keeps
working for 7 days, and the list names the machines that still use it.

## API

`PUT /api/v1/orgs/{orgId}/check-ins/{name}` creates a check-in or replaces its
settings, for infrastructure as code:

```json
{ "cron": "0 3 * * *", "timezone": "Europe/Berlin", "lateSeconds": 1800 }
```

An interval is `"cron": "@every 2h"`. See the [REST API](api.md).
