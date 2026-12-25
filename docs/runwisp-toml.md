# Tasks in runwisp.toml

You can create tasks by clicking in Station, or write them into a file on the server,
`/etc/runwisp/runwisp.toml`. Both kinds show up in Station, run on time and send alerts in
the same way.

A file is worth it when:

- You want every change to a script reviewed in git before it reaches a server.
- You set up servers with Ansible or a similar tool, and the tasks should come with them.
- The security rules for a server say that nobody may put new scripts on it from a web page.

If none of that is true for you, create your [tasks in Station](tasks.md). It's less work.

## Add a task from a file

This example has a task for web-02 that compresses the shop's logs every night, and a
[service](services.md), a program that should always be running.

1. On web-02, put this into `/etc/runwisp/runwisp.toml`. Create the file if it isn't there.

   ```toml
   # Compress yesterday's logs of the shop, every night at 4:30
   [tasks.rotate-logs]
   description = "Compress yesterday's shop logs"
   cron = "30 4 * * *"
   timezone = "Europe/Berlin"
   timeout = "10m"
   retry_attempts = 2
   retry_delay = "1m"
   run = """
   cd /var/log/shop
   for f in *.log.1; do
     [ -e "$f" ] || continue
     gzip -c "$f" > "$f.$(date +%F).gz"
   done
   find . -name '*.gz' -mtime +$KEEP_DAYS -delete
   """

   [tasks.rotate-logs.env]
   KEEP_DAYS = "30"

   # Resizes uploaded product photos, always running, two at a time
   [services.image-worker]
   run = "exec /srv/shop/bin/image-worker"
   instances = 2
   ```

   `rotate-logs` and `image-worker` are the names you'll see in Station. A line like
   `[tasks.rotate-logs]` starts a task, and the lines below it belong to it until the next
   line in brackets.

2. Check the file for mistakes. This changes nothing yet:

   ```sh
   sudo runwisp validate
   ```

3. Tell the daemon, the RunWisp program on the server, to read it:

   ```sh
   sudo runwisp reload
   ```

   ```
   Configuration reloaded.
     + added   rotate-logs
     + added   image-worker
   ```

Look at **Tasks & services** in Station. Both are there after a few seconds, and their own
pages have the label **runwisp.toml**. You can use **Run now**, read the logs and set up alerts as for any other
task.

Repeat steps 2 and 3 after each change. If the file has an error, `reload` refuses it, and
the tasks go on as they were.

If the daemon runs in Docker, add `-v /etc/runwisp:/etc/runwisp` to its [docker run
command](connect.md#the-docker-command), so that it sees the file, and reload with `docker
exec runwisp runwisp reload`. The scripts then run inside the container, or in containers of
their own.

## What you can write in it

These are the settings you'll need most, next to their names in Station:

| In the file | In Station |
| --- | --- |
| `run = "..."` | The script |
| `cron = "30 4 * * *"`, `timezone = "Europe/Berlin"` | [Schedule](schedules.md) and its time zone. Without `timezone` it's the time zone of the server. |
| `timeout = "10m"` | [Timeout](tasks.md#timeout) |
| `retry_attempts = 2`, `retry_delay = "1m"` | [Max retries and Retry delay](tasks.md#retries) |
| `on_overlap = "skip"` | [When the limit is reached](tasks.md#concurrency): `queue`, `skip` or `kill`, which is **Terminate** |
| `[tasks.rotate-logs.env]` | [Environment variables](variables.md#variables) |

The [RunWisp documentation](https://docs.runwisp.com/configuration/tasks/) lists all of
them.

Two things can only be done in the file:

- Tasks that run in one of your Docker Compose projects.
- Secrets that stay on the server. Put them under `[tasks.rotate-logs.secrets]`. Station
  shows their names, and never gets the values.

## Change a setting in Station

At night `rotate-logs` hits its timeout, and the person who can change the file is asleep.
You can change most settings in Station, as with any other task. Click **Save override**.

![The Settings tab of rotate-logs. The timeout is 20 minutes, marked Overridden in Station, and next to it are the value from the file, 10m, and a link Reset to runwisp.toml.](images/toml-override.webp)

Station uses your value from now on, whatever the file says. The field is marked
**Overridden in Station** and shows what's in the file. Once the file has the right value
too, click **Reset to runwisp.toml**. Otherwise a later change in the file would have no
effect, and somebody will wonder why.

The name and the type can't be changed here. For the script and the variables, the server
has to [allow it](connect.md#what-station-may-do-on-the-server): someone set up its daemon
with `RUNWISP_ALLOW`, as the command from **Connect runner** does. Leave that out on a
server where only the file may decide what runs.

## Removing and renaming

To remove a task, delete it from the file and reload. It stops running, disappears from the
list, and after 7 days Station deletes it with its runs. If that was a mistake, put it back
into the file within the 7 days. It returns with its runs and overrides.

To rename one, change the name in the file and reload. It keeps its runs, as long as you
leave the script as it is. If you change both at once, Station can't tell that it's the same
task, and treats it as a new one. So do it in two steps, with a reload after each.

## The same file on several servers

Each server has its own file, so when you want the task on web-01 too, copy it there. In
Station it's then one task with two runners.

If several servers [share one runner](several-servers.md#one-runner-for-a-group), they must
have the same file. Station takes the tasks from the server that connected or reloaded last.
One server without the file would remove them for the whole group.
