# Tasks

A task is a script, the server it runs on, and when it should start. Say the shop database
on db-01 needs a backup every night. In crontab that's one line and a script file on the
server. In Station it's a task called `nightly-backup`, and you can see every morning
whether it worked and what it printed.

This page creates that task step by step, then goes through its settings by the problem each
one solves.

## Create a task

You need a server that's [connected](connect.md). Station calls it a **runner**: it has a
name, here `db-01`, and a small program called the daemon runs on it and starts your
scripts. You also need the role **Developer** or **Owner**. If there's no **New task** button,
ask an owner of your organization for it.

1. Open **Tasks & services** in the sidebar and click **New task**. Leave the type at
   **Task**. The other one, **Service**, is for programs that should [never
   stop](services.md).
2. Type `nightly-backup` in **Name**, and tick the server under **Runners**. One is ticked
   already, so untick it if it's not the one you want. **Description** is optional, but the person who gets the alert at 3 in the morning will be glad to know
   what the task is for.

   ![The Details card of the New task form. The name nightly-backup is filled in and the runner db-01 is ticked.](images/new-task.webp)

3. Under **Runs in**, pick **Without a container**. The script then runs directly on db-01,
   with the programs installed there, such as `pg_dump`. When you'd want a container instead
   is explained [below](#where-the-script-runs).
4. Replace the example with your script. This one dumps the database `shop` to a file and
   copies it to S3:

   ```sh
   #!/bin/sh
   set -eu
   file=/var/backups/shop.sql.gz

   echo "Dumping database shop"
   sudo -u postgres pg_dump --compress=6 shop > "$file"
   echo "Wrote $file ($(du -h "$file" | cut -f1))"

   aws s3 cp --only-show-errors "$file" s3://acme-backups/
   echo "Copied to s3://acme-backups"
   ```

   The file has the same name every night, so it replaces yesterday's. To keep older backups,
   turn on versioning for the S3 bucket.

   If you only want to try Station out, keep the example. It prints one line and changes
   nothing on the server.

   ![The Script card with Without a container selected and the backup script in the editor. Container is grayed out, with the reason that db-01 has no Docker or Podman.](images/new-task-script.webp)

5. Click **Create task**. The page of the new task opens.

If the button is grey, the text next to it says what's missing.

## Run it once by hand

Don't wait until 3:00 to find out that a path is wrong. Click **Run now** at the top of the
task's page. That starts a **run**: one time the task ran, with its own page, output and
result.

![The page of a run of nightly-backup. It says Succeeded in 3s, and the log shows three lines: Dumping database shop, Wrote /var/backups/shop.sql.gz (1.8G), Copied to s3://acme-backups.](images/run-succeeded.webp)

**Succeeded** means the script ended with exit code 0, the usual way for a program to say
that all went well. Below it is everything the script printed. That's why the `echo` lines
are worth having: next month you'll see at a glance how big the backup was.

If it says **Failed**, the last lines of the log usually tell you why. [My run
failed](runs.md#my-run-failed) goes through the common causes.

To change the script, open the **Definition** tab, edit it, and click **Save & run**.

## Give it a schedule

So far the task only starts when someone clicks. Open the **Scheduling** tab, click **Add
schedule**, and type `0 3 * * *` in **Cron Schedule** for every night at 3:00. Then click
**Save changes**. The text under the field says when the next run is.

[Schedules and triggers](schedules.md) has more: a list of cron examples, time zones, and
how to start one task after another.

## Write scripts that fail when they should

Station can only tell you about a failure if the script reports one. Two things about shell
scripts are good to know:

- Station runs shell scripts with `sh -e`, so they stop at the first command that fails.
  Without that, a broken `pg_dump` followed by a working `echo` would count as a success.
- In a pipe, only the last command counts. If `pg_dump` fails in `pg_dump shop | gzip >
  file`, the script goes on with an empty backup. Avoid the pipe, as the script above does
  with `--compress`, or use bash and put `set -o pipefail` at the top.

To use bash, set **Shell** to `/bin/bash`. The `#!` line at the top of a script is ignored
here. For a Python script, set **Shell** to `/usr/bin/python3` and paste the script. If the script
is already on the server, start it with `python3 -u /opt/scripts/report.py`. With `-u` its output
appears while it runs, not only at the end.

## Where the script runs

The form first asks for **Script** or **HTTP**. For a script there are two places it can
run.

**Without a container**, it runs on the server as the user the daemon runs as. That's root
if you installed the binary. It can use everything on that server, so it's right for
backups, cleanups, certificates and most other things you'd put in crontab. If the daemon
itself runs in Docker, the script runs inside the daemon's container, where the server's
files and programs [aren't available](connect.md#docker-or-binary).

Root is too much for some scripts. A deploy that runs as root, for example, leaves files the
web server can't change. To run a command as another user, here `www-data`, put this in front
of it:

```sh
setpriv --reuid=www-data --regid=www-data --init-groups /srv/shop/bin/refresh-prices
```

It's part of every common Linux. Unlike `sudo`, it keeps the
[variables](variables.md) Station gives to the script.

In a **Container**, the script gets a small, clean Linux of its own. Use it when the script
needs something you don't want to install on the server, for example Node.js 22 or a newer
Python. Pick a base image and the packages to add on the **Build** tab, and Station takes
care of building it. The container sees none of the server's files until you list them on
the **Env & volumes** tab. The server needs Docker or Podman. If it has neither, the choice
is grayed out and [the reason](troubleshooting.md#container-is-grayed-out) is shown.

**HTTP** runs no script. The server sends one web request, for example to
`https://shop.example.com/cron/refresh-prices`, and the answer goes into the log. Any answer
from 200 to 399 is a success. The address has to be public: requests to `localhost` or to
your internal network are refused, so use a script with `curl` for those. HTTP tasks need
daemon 1.14.0 or newer.

## Settings

A new task works without touching any of these. They're on the task's **Settings** tab, or
under **More settings** while you create it.

![The Settings tab of nightly-backup. Max concurrent runs is 1, Timeout is 60 minutes, Warn after is 20 minutes, and Retry on failure is selected with 3 retries.](images/task-settings.webp)

### Timeout

The backup usually takes 10 minutes. One night the connection to S3 hangs, and the script
waits forever. By default nothing stops it, and the next night's backup can't start because
this one is still going.

Set **Timeout** to a time a healthy run never needs, for example 60 minutes. A run that
takes longer is stopped and marked **Timed out**, and you get a notification.

**Warn after** is the gentler version. At 20 minutes you're told that the backup is slower
than usual, but it carries on.

When Station stops a run, the script first gets the signal `SIGTERM`, so it can clean up. If
it's still there after 5 seconds, it's killed. Raise **Graceful stop** if your cleanup needs
longer.

### Retries

Some failures go away by themselves: a short network problem, or a mail server that was
restarting. With the default, **Never retry**, nothing happens until you look at it or until
the next night.

Pick **Retry on failure** and the task gets another try. For the backup, set **Max retries**
to 3 and **Retry delay** to 1 minute. **Backoff** makes each wait longer than the one
before, so that a longer outage has time to pass. With **Exponential** the wait doubles: the
tries come after 1, 2 and 4 minutes. With **Linear** they come after 1, 2 and 3. No wait is
longer than 5 minutes, even if you set a longer delay.

Each try is a run of its own with its own log. A run that someone stopped by hand isn't
tried again.

Only retry a script that can safely run twice. A backup can. A script that sends invoices
might send half of them again.

**Always rerun** starts the task again after a success too, up to the same number of times.
You'll rarely need it. For a program that should keep running, make a
[service](services.md).

### Concurrency

Two backups writing to the same file at once would ruin it. So by default a new task never
overlaps with itself: **Max concurrent runs** is 1. Raise it for tasks that don't get in
each other's way, or leave it empty for no limit.

**When the limit is reached** decides what happens to a run that comes too early:

| Choice | What happens | Good for |
| --- | --- | --- |
| **Queue** (default) | The new run waits until the current one ends. | Work that has to be done, even if late |
| **Skip** | The new run is dropped and marked **Skipped**. | Frequent tasks, where the next run does the same work anyway |
| **Terminate** | The oldest running one is stopped, and the new one starts. | Tasks where only the newest matters, like building a preview |

**Max queue size** is how many runs may wait. The default is 1, and that's on purpose: if a
task that runs every minute is stuck for an hour, one run afterwards is enough, and 60 in a
row would only keep the server busy. Further runs are skipped, and you get one notification
that the queue is full. Runs that wait for an offline server count too,
while runs that can start right away don't, however many arrive at once. `0` means any number
may wait.

The server can have a limit as well, for all its tasks together. See [Limit how much runs at
once](runners.md#limit-how-much-runs-at-once).

### What counts as a failure

By default a run has failed when its exit code isn't 0, when it timed out, crashed, couldn't
start, was stopped for writing too much log, or was dropped because its server stayed offline
for about 25 days. A **Skipped** run isn't a failure. That's right for most scripts, but some programs have their own ideas. `rsync` returns 24 when a file disappeared
while it was copying, which you may not mind. Others print `ERROR` and still return 0.

Pick **Custom rules** under **What counts as a failure**, and set what applies:

1. Which exit codes fail. **Only some codes fail** takes a list like `1, 3-5, 42`.
2. Which output fails. A line in the log that matches a pattern makes the run fail even with
   exit code 0. `^ERROR` matches lines that start with ERROR, and `(?i)error|fatal` finds
   both words in capitals or not. The patterns are regular expressions.
3. Which other endings are failures, for example whether a run that was stopped by hand is
   one.

![The Custom rules. Any non-zero code fails is selected, the output pattern is ^ERROR, and below is a list of endings such as Timed out and Crashed with a tick on the ones that count.](images/task-failures.webp)

This decides more than the color of the run. Retries, notifications and [tasks that start
after a failure](schedules.md#start-one-task-after-another) all follow it.

## Who hears about a failure

Every failure shows up under the bell at the top of the dashboard. To get it in Slack or by
email, set that up [once for all tasks](notifications.md#send-failures-to-slack). The task's
**Notifications** tab shows which rules cover it, and has a switch to silence this one task.

## See what changed, and go back

The backup worked for months, and since Tuesday it fails. Open the **Changes** tab to see
what was saved since then: the script, schedules, triggers, variables and settings. Click a
change to compare it with the version before, line by line.

**Restore version before this change** brings that version back. If the task was changed
again since, **If restored now** shows everything that would be different, because the later
changes are undone too. A restore is a change like any other, so you can go back from it the
same way.

Anyone who can see the task can see its changes. To restore, you need the permission to edit
it. For a task on [several servers](several-servers.md), one save is one change, and a restore
covers all the servers it reached that you have picked.

Some things don't come back:

- Secrets. Station keeps only their names here, never the values, and a restore leaves the
  task's secrets as they are. If one was deleted since, you have to type it in again. When you
  turn a value into a secret, it's hidden in the task's older versions too, unless it's
  shorter than 4 characters. A script that had it inside keeps its current text.
- Triggers of tasks that no longer exist.
- For a task from [runwisp.toml](runwisp-toml.md#change-a-setting-in-station), the file. You
  get back what was overridden in Station then, and everything else is as in the file today.

The last 50 changes are kept, and they're deleted with the task. Who made a change is in the
[audit log](access.md#audit-log), which needs a license key. If you can read it, you see the
names here too.

## Pause, copy or delete a task

These are in the **⋯** menu at the top right of the task's page:

- **Disable task** stops its schedules, and other tasks can't start it. **Run now** still
  works, so you can test while it's off. Enable it again when you're done.
- **Duplicate** opens the form for a new task, filled in with the values of this one.
- **Add to another runner** puts the same task on one more server. Read [Several
  servers](several-servers.md) first.
- **Delete task** removes the task with its schedules, runs and logs. You can't undo it, so
  if you're not sure, disable it.

A task that's defined in a file on the server is [removed
there](runwisp-toml.md#removing-and-renaming).
