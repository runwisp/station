# Move a crontab

You have servers with working crontabs and want to see those cron jobs in Station. You
can keep them in crontab and only get alerts, or let Station run them. You don't have to
decide for all of them at once.

1. You can [leave a job in crontab](#leave-it-in-crontab). Cron keeps running it, and
   Station alerts you when it fails or doesn't run. You change one line and install nothing.
   It's a good first step, and enough for many jobs. You don't see the output in Station.
2. You can [import the crontab](#import-it). A command turns all of it into a file for the
   daemon, the RunWisp program on the server. Station then runs the jobs and keeps their
   output. Choose this when a server has many cron jobs.
3. You can [create the tasks in Station](#create-the-tasks-in-station), copying the commands
   into the dashboard one by one. Choose this for a handful of jobs, or for the same job on
   several servers.

With 2 and 3 you also get retries, timeouts and a **Run now** button.

## Leave it in crontab

At the end of the crontab line you add a short command that tells Station how the job went.
Station calls this a [check-in](check-ins.md).

1. On the server, print the crontab with `crontab -l` and copy it.
2. In Station, go to **Check-ins → New check-in** and paste it. Station reads the names and
   times from it.
3. Check **Server's time zone**. Cron uses the server's own; `timedatectl` shows it.
4. Click **Copy**. This also saves the check-ins.
5. On the server, run `crontab -e` and replace the lines with the ones you copied.
6. The page shows a command under **Test it from the server**. Run it there. It prints `OK`, and
   the page says **Connected**. Don't skip this, because Station watches a check-in only after its
   first ping.

![The New check-in page with two crontab lines pasted in, the names and times Station read from them, and the changed lines with a Copy button](images/crontab-check-in.webp)

Each line now ends with a `curl` that sends the exit code. After the next run the check-in
says **On time** or **Failed**. If no message comes when it should, it says **Missed**, and
you get an alert.

## Import it

Take the crontab of the user `deploy` on db-01:

```
0 2 * * * /usr/local/bin/rotate-exports.sh >> /var/log/rotate.log 2>&1
30 6 * * MON /usr/local/bin/weekly-report.sh
```

First [connect the server](connect.md) with the **Binary** install, so that the jobs find
the same files and programs as before. Then, on the server:

1. Import the crontab file of that user:

   ```sh
   sudo runwisp import cron /var/spool/cron/crontabs/deploy --write
   ```

   `sudo ls /var/spool/cron/crontabs` lists the users that have a crontab. Repeat the steps for
   each. On Red Hat, Fedora and similar systems the file is `/var/spool/cron/deploy`. For the
   system crontab use `/etc/crontab`, and for a package's jobs a file from `/etc/cron.d`.

   If `sudo runwisp` isn't found, use its full path, `sudo /usr/local/bin/runwisp`.

   The command prints the tasks it made and what needs a look. For the example:

   ```
   Imported crontab → 2 tasks
     ~ rotate-exports-deploy   0 2 * * *
         /usr/local/bin/rotate-exports.sh >> /var/log/rotate.log 2>&1
         • its output goes to /var/log/rotate.log, so RunWisp can't show it in the run's log. Remove the redirect to capture it.
     ✓ weekly-report-deploy    30 6 * * MON
         /usr/local/bin/weekly-report.sh
   ```

2. Look at the result in `/etc/runwisp/runwisp.d/imported.toml` and fix what the command
   pointed out. In the example you'd delete `>> /var/log/rotate.log 2>&1`, so the output
   shows up in Station. The jobs still run as `deploy`.

3. Take the lines out of the old crontab, or every job runs twice:

   ```sh
   sudo crontab -u deploy -l > ~/deploy-crontab.backup
   sudo crontab -u deploy -e
   ```

   If you imported `/etc/crontab`, put a `#` in front of the lines there. Move an imported file
   from `/etc/cron.d` to another directory.

4. Load the new file:

   ```sh
   sudo runwisp reload
   ```

A few seconds later the tasks are in Station under **Tasks & services**, with the server's
name in front.

![The Tasks & services page with db-01/rotate-exports-deploy, db-01/weekly-report-deploy and their schedules](images/imported-crontab.webp)

Open one and click **Run now** to check that it works. If it fails, the output says why.
Most often a program isn't found, because cron jobs and login shells look in different
places. Use the full path, or add `PATH` to the task.

These tasks belong to the file on the server. You can change their schedule and most other
settings in Station, and the change wins over the file. [Tasks in
runwisp.toml](runwisp-toml.md) explains how the two work together.

## Create the tasks in Station

1. Click **New task** and name it after the job.
2. Tick the server, or several servers that should run the same job.
3. At **Runs in** pick **Without a container** and paste the command into the script.
4. Click **Add schedule** and paste the five fields from the crontab line. Set **Timezone** to
   the server's, or choose your own.
5. Click **Create task**, then **Run now** to see that it works.
6. Remove the line from the crontab.

The script runs as root when the daemon was installed as a binary. To run it as another user,
start it like this:

```sh
setpriv --reuid=deploy --regid=deploy --init-groups /usr/local/bin/weekly-report.sh
```

## What's different from cron

Once Station runs the jobs, a few things change:

1. Station has to be up. While it's down [nothing starts](runners.md#when-the-station-is-down),
   on any server.
2. A job doesn't start a second time while its last run is still going. The next run waits.
   Cron would start both. [Max concurrent runs](tasks.md#concurrency) changes that.
3. When clocks change for daylight saving time, a job set for 2:30 runs exactly once. See
   [Time zones](schedules.md#time-zones).
4. Cron's `MAILTO` isn't used. Failures go to your [channels](channels.md) instead, and the
   output is on the run's page.
