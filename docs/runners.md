# Runners

A runner is a server as Station knows it: a name, like `db-01`, and a secret token. The
daemon, the small RunWisp program on the server, connects with that token and runs the
runner's tasks. [Connect a server](connect.md) shows how to add one.

This page is for later: what happens when a server or the station goes down, how to
replace a token, and how to limit or remove a runner.

![The page of the runner db-01: Connectivity & access with the button Manage runner tokens, Live vitals with CPU and memory, and Task activity with nightly-backup and vacuum-database](images/runner-page.webp)

Click a runner on the **Runners** page to open this. **Connectivity & access** describes
the machine and the connection, **Live vitals** shows how busy it is, and **Task
activity** how its tasks last went.

## CPU and memory history

The **Resources** tab shows which tasks, services and runs use the server, for the last
hour up to the last year. **Resources** in the sidebar has the same for all your servers
together, and can compare the servers too.

- **CPU time** is how long a task kept a processor busy. Two processors for half an hour are
  one hour.
- **RAM time** is memory times how long it was held. 2 GB for half an hour are `1 GB·h`. A
  small service that never stops can use more of it than a big job at night.
- **Peak RAM** is the most memory a task had at once.

**Change** compares with the period before, for example the 30 days before the last 30.
**Runs** lists the single runs that used the most, and how far each is from what is usual for
its task. The dashed **Whole server** under the chart adds everything else on the machine;
click it to turn it on.

A task has a **Resources** tab too. It has a dot for each run and a line through what's
usual, so you see when a script is slowly getting heavier. For a service, dashed lines mark
its restarts.

The numbers are kept in Station, by the hour for 13 months and by the minute for the last
48 hours, so they're there while the server is offline. The chart then ends at the server's
last report, and you can see whether memory was filling up before it went down. Servers
report every 10 minutes, and every minute while they're short of memory. What they recorded
while Station was unreachable is sent once it's back, up to 7 days.

Only commands and agents are measured. Containers, Compose services and HTTP requests aren't.
You see the names of tasks you may read, the others are added up as **Other tasks**.

This needs a daemon newer than 1.15.0. For a single run, see [its own
chart](runs.md#cpu-and-memory-of-a-run).

## Online and offline

A runner is online while its daemon is connected. If the connection drops, Station waits
30 seconds, since most drops are a restart or a short network problem. After that:

1. The runner shows **Offline**, and you get a notification. Its page says why, as far as
   Station knows: the daemon was stopped, its token expired, or the connection was lost.
2. Runs that were going on are marked **Crashed**, because Station can't see them anymore.
   The script itself may well be running. When the daemon comes back and reports how it
   ended, the run gets its real result.
3. Runs that come due wait for the server.

When db-01 is down over the weekend, the backup task doesn't start twice on Monday.
By default each task keeps one waiting run, so even a task that runs every minute starts
once when the server is back. [Max queue size](tasks.md#concurrency) changes that.

If a server stays away, you hear about it again: 15 minutes after a run was due you get one
"late" notification. A run that has waited about 25 days is dropped, and you're told about
that too.

To get a server back online, look at its daemon:

```sh
sudo systemctl status runwisp      # binary
sudo journalctl -u runwisp -n 50
docker logs --tail 50 runwisp      # Docker
```

## When the station is down

The daemons don't start anything on their own while they belong to a station. That includes
cron tasks from a server's own [`runwisp.toml`](runwisp-toml.md). So while the station is
down, for an upgrade or by accident:

1. No schedule fires, on any server.
2. Runs that already started carry on. They report their result when the station is back.
3. [Services](services.md), the programs that should always be running, stay up. The daemon
   still restarts them if they exit.

When the station returns, every schedule that missed something runs once to catch up.
If it missed several ticks, [On missed ticks](schedules.md#missed-ticks) on the task can
change that to one run for each, or none.

A restart for an upgrade takes seconds. For anything longer, let something outside the
station [watch it](monitoring.md#health-checks), because it can't alert you while it's down.

## Runner tokens

The token proves to Station that a daemon belongs to this runner. It starts with `rwrun_`
and is valid for one year. Station shows it once and stores only a hash, so a lost token
can't be looked up, only replaced.

Two weeks before a token in use expires you get a notification, and the runner's page shows
a banner. Once it has expired, the daemon can't connect. Replace it before that:

1. Open the runner and click **Connect command**, then **Generate token**. The old token keeps
   working.
2. Pick the tab for how the daemon is installed, copy the command and run it on the server. It
   contains the new token and all other settings. With Docker, run `docker rm -f runwisp` first.
   The `runwisp-data` volume stays.
3. Check that the runner is **Online** again, then open **Manage runner
   tokens** and click **Revoke token** on the old one.

Do the same at once when a token has leaked, but revoke the old one first. A revoked token
disconnects its daemon immediately.

To replace the tokens of many runners, tick them on the **Runners** page and choose
**Rotate tokens**.

## Limit how much runs at once

**Max parallel runs** on the runner's page caps how many runs the server does at the same
time, across all its tasks. Set it when several heavy tasks meet, for example `2` on a small
db-01 where three backups start at 3:00. The third waits for a free place. Empty means no
limit. Each task also has a [limit of its own](tasks.md#concurrency).

## Values that differ per server

**Runner variables** at the bottom of the page are environment variables for every run on
this server. Use them when the same task runs on several servers but needs, say, a different
domain on each. See [Runner variables](variables.md#runner-variables).

## Pause or remove a runner

The menu at the top right has:

- **Disable runner** stops new runs until you enable it again, also ones started with **Run
  now**. Use it during maintenance. The daemon stays connected.
- **Restart daemons** restarts the RunWisp program on the server. The server itself keeps
  running.
- **Delete runner** disconnects the daemon and permanently deletes the runner's tasks, with
  their schedules, runs and logs. There's no undo. The daemon stays installed on the server;
  `sudo runwisp service uninstall` removes it.

Replacing a machine with a new one? Don't delete the runner. Connect the new machine with a
new token of the same runner, and it takes over the tasks and their history.

A runner marked **runwisp.toml only** doesn't accept tasks from Station. The server decides
that, see [What Station may do on the
server](connect.md#what-station-may-do-on-the-server).
