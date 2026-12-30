# Check-ins

Say cron on db-01 cleans up old exports every night at 2:00. One day the script
starts to fail, or somebody reinstalls the server and forgets the crontab. Cron
tells nobody, and you find out when the disk is full.

A check-in catches both. Cron still runs the script. You add a short command to
the end of the crontab line, and it tells Station when the script has ended and
whether it worked. That message is called a ping. Station alerts you when:

- a ping says that the script failed, or
- the time has come and there is no ping.

You install nothing on the server. It only needs `curl` and has to reach the
station's address.

You don't see the script's output in Station, and you can't start it from there.
For that, [move it into Station](crontab.md) as a task.

## Watch one crontab line

The example is this line on db-01:

```text
0 2 * * * /usr/local/bin/rotate-exports.sh
```

1. On the server, run `crontab -l` and copy the line. You can also copy the whole
   crontab. Every line in it becomes a check-in of its own.

   That's the crontab of the user you're signed in as. For root's, run `sudo crontab -l`, and for
   another user's `sudo crontab -u deploy -l`. Lines from `/etc/crontab` and `/etc/cron.d` work
   too. Put the changed line back where it came from.
2. In Station, open **Check-ins** and click **New check-in**. Paste into **Paste
   from crontab -l**.
3. Station takes the name from the command and the time from the line. Change the
   name if you like. Below, check **Server's time zone**: cron uses the server's
   own, and `timedatectl` on the server shows it.
4. Click **Copy** next to the new line. This also saves the check-in.

   ![The New check-in page: the crontab line is pasted in, the name rotate-exports and the time 02:00 were read from it, and the new line below ends with a curl command.](images/check-in-crontab.webp)

5. On the server, run `crontab -e`, replace the old line with the one you copied,
   and save.
6. Try it out. Don't skip this, because Station watches the script only after its first ping. The
   page now shows a command under **Test it from the server**. Run
   it on db-01. It prints `OK`, and the page says **Connected from db-01**:

   ![The same page after the test: Connected from db-01, first due tomorrow 02:00.](images/check-in-connected.webp)

That's all. From the next night on, Station expects a ping soon after 2:00.

The line in your crontab now looks like this:

```text
0 2 * * * /usr/local/bin/rotate-exports.sh; curl -fsS -m 10 --retry 5 -o /dev/null https://station.example.com/ping/rwping_.../rotate-exports -d exit=$? -d machine=$(hostname)
```

The part after the semicolon runs when the script has ended. `exit=$?` is the
script's exit code: 0 means it worked, anything else is a failure. `machine` is
the server's name. The long `rwping_` part is your [ping key](#the-ping-key). If
the station can't be reached, `curl` gives up after a while, and your script has
already done its work.

Station believes the exit code. A shell script returns the code of its last
command, so one that fails halfway and ends with `echo done` reports success. Put
`set -e` at the top of the script to make it stop at the first error.

## What an alert looks like

When no ping comes, the check-in turns to **Missed**, and you get a notification:

```text
Check-in rotate-exports missed a ping
No ping from db-01 · expected Thu 24 Dec 02:00 CET
```

![The check-in's page with the state Missed, a row of green bars with a red one at the end, and the list of pings.](images/check-in-missed.webp)

When the script fails, the title says that it failed and the text is `Machine
db-01 · Exit code 1`. You hear about it once, and not again every night while it
stays broken. With the next good ping you get "Check-in rotate-exports is back on
time". An alert also ends when you delete or disable the check-in, change its schedule
so nothing is overdue, or remove the machine. The all-clear then says that the alert
was closed and why.

These go where your other alerts go. The rule every organization starts with
includes them, so once you have [a Slack channel or another one](notifications.md)
on that rule, there's nothing more to set up.

To find out why a ping is missing, look on the server:

1. Is the line still in `crontab -l`, and did cron start it? `journalctl -t CRON`
   shows that on Debian and Ubuntu, `journalctl -t CROND` on Red Hat and Fedora.
2. Does the test command from step 6 still print `OK`? **Add machine** on the
   check-in's page shows it again. If it prints an error, the server can't reach
   the station.
3. Does the script take longer than Station waits? See [When it's
   late](#when-its-late).

## Something other than crontab

The tabs on the **New check-in** page have the right snippet for other ways to run
things. There you enter the name and the schedule yourself.

| Tab | Where the snippet goes |
| --- | --- |
| **Shell script** | Near the top of the script. It pings when the script ends, also when it fails halfway. |
| **systemd** | Into the timer's service, with `systemctl edit <name>.service`. |
| **Kubernetes** | The first line of the script in a CronJob's container. The image needs `curl`. |
| **PowerShell** | The last line of the script, for Windows scheduled tasks. |
| **Just the URL** | For anything that can open a URL when it's done. |

A PowerShell script that stops with an error never gets to its last line, so you
hear about it as **Missed**. The same goes for any script that's killed.

## The same line on many servers

Put the same line on 40 servers, for example with Ansible or in the image they're
made from. You still have one check-in, and each server shows up in it as a machine
after its first ping.

If one of them goes silent, the alert names it. A server that has several check-ins and
misses two of them is probably off, so you get one alert, "Machine db-01 stopped pinging",
in place of one for each check-in.

When you take a server away for good, it soon counts as missed. Open the check-in then
and click **Remove** below its name. Its history stays and its alerts are closed. If
the server ever pings again, it comes back by itself.

## When it's late

A ping comes when the script ends. If the script starts at 2:00 and needs 20 minutes,
the ping comes at 2:20. So Station waits a while before it alerts you.

With **Auto**, it waits a tenth of the time between two runs, at least 1 minute and
at most 1 hour. For a nightly script that's 1 hour, for an hourly one 6 minutes. If
yours takes longer, open the check-in's **Settings**, set **Alert when late by** to
**Set time**, and enter an **Allowed delay** that covers a slow night. When a ping
came after the alert, the page offers a delay that would have been enough.

![The Settings tab of the check-in: Schedule, Cron Schedule, Timezone, Alert when late by, and a link to the notification rules.](images/check-in-settings.webp)

**Schedule** has three choices:

- **At set times** follows a cron expression, like the example above. If you change
  the time in the crontab, change it here too.
- **Every** counts from the last ping. Use it for things that run every 2 hours after
  they last finished, whatever the clock says.
- **No schedule** means Station can't know when a ping is missing, so only failures
  alert you. When it sees a pattern in the pings, the page offers it as a schedule.

If the station itself was down when a ping was due, it doesn't count as missed.

When the clocks go forward over a job's time, its ping may come right after the jump, when Debian's
cron runs it, or an hour later, as other schedulers do.

## Tests don't count

A ping that comes at another time than scheduled is taken as a test. It turns the
machine to **Connected**.

After the very first test, Station expects the next scheduled ping and alerts you if it doesn't
come. Once a server has pinged on schedule, tests from other machines change nothing. You can then
run the test command from your laptop, and Station won't expect your laptop to ping every night.

A test that reports a failure does alert you. That's a good way to see what your
alert looks like. Add `-d exit=1` to the test command, then run it again without
that to clear the failure.

With **Every**, there's no fixed time, so each ping counts and the next one is
expected after the interval.

## Statuses

| Status | Meaning |
| --- | --- |
| **On time** | The last ping reported success, and the next one isn't due yet. |
| **Late** | The time has passed, but Station is still waiting before it alerts. |
| **Missed** | No ping came in time. |
| **Failed** | The last ping reported a failure. |
| **Connected** | Only tests so far. |
| **No pings yet** | Never pinged. You get no alerts until the first ping has come. |
| **No schedule** | Only failures alert. |
| **Disabled** | You turned it off in the **⋯** menu. No alerts until you turn it on. |

The list has the ones with a problem at the top. A check-in with several machines
shows the worst of them.

## The ping key

The key in the URL belongs to the organization. Whoever has it can send pings and
nothing else. If it leaks, replace it:

1. Open **Check-ins**, then **⋮ → Ping key**, and click **Rotate key**.
2. Put the new key into your crontabs within 7 days. The old one works until then.
3. A banner on the page counts the machines that still ping with the old key.
   **Show them** lists them.

## Details for scripts and automation

The ping address is `https://station.example.com/ping/<key>/<name>`. It takes `GET`,
`HEAD` and `POST`, with two optional fields in the query or as form data:

| Field | Meaning |
| --- | --- |
| `exit` | The exit code. 0, or no field at all, is a success. |
| `machine` | The machine's name. Leave it out if it's different on every run, like the name of a Kubernetes pod. |

A name Station doesn't know yet creates a check-in with no schedule. Names can have
letters, digits, `.`, `_` and `-`, up to 64 characters. Capital letters are turned into
lowercase.

The answer is `OK`, or an error: `404` for a wrong key, `400` for a name that isn't
allowed, `429` for more than 60 pings a minute from one machine to the same check-in.

An organization can have 1000 check-ins with 1000 machines each. Station keeps the last
100 pings of each machine.

To create check-ins from Ansible or Terraform, use the [REST API](api.md). This makes one,
or changes it if it exists. `$ORG` and the token come from **Settings → API tokens**:

```sh
curl -X PUT https://station.example.com/api/v1/orgs/$ORG/check-ins/rotate-exports \
  -H "Authorization: Bearer rwapi_..." \
  -H "Content-Type: application/json" \
  -d '{"cron": "0 2 * * *", "timezone": "Europe/Berlin", "lateSeconds": 1800}'
```

For an interval, write `"cron": "@every 2h"`.
