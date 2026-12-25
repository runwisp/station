# Services

Some programs aren't supposed to end. The shop on web-01 puts every email it wants to send
into a queue, and a small program, `email-worker`, takes them out and sends them. If it
stops, customers get no emails, and nobody sees an error.

In Station you make this a service. The daemon, the RunWisp program on the server, starts
it, starts it again whenever it ends, and tells you when that doesn't help. If you've used
systemd services or supervisord, it's the same idea, with the output and the alerts in
Station.

For something that runs and then ends, such as a backup, make a [task](tasks.md).

## Create a service

1. Open **Tasks & services**, click **New task**, and choose **Service** at the top.
2. Type `email-worker` in **Name** and tick web-01 under **Runners**. If another server
   is ticked already, untick it.
3. Choose **Without a container** and enter the command that starts the program:

   ```sh
   cd /srv/shop
   exec setpriv --reuid=www-data --regid=www-data --init-groups \
       php artisan queue:work
   ```

   Use the command you'd type in a terminal, one that stays there until you press Ctrl+C.
   Leave out `&`, `nohup` and options like `--daemon`: if the program goes to the
   background, Station thinks that it has ended and starts another one.

   With `exec`, the shell hands over to the program, so a stop signal reaches it directly.
   `setpriv` starts it as the user `www-data`. Without that it runs as root, and the shop's
   website may not be able to change the files it writes.
4. Under **More settings**, set **Instances** if you want more than one copy. With 2, two
   workers empty the queue at the same time.
5. Click **Create task**. The service starts right away.

After a few seconds the page of the service should look like this:

![The page of email-worker on web-01. It says Running 2/2, with the buttons Restart and Stop, and lists two running instances, each with a link to its live output.](images/service.webp)

**Running 2/2** means that both copies are up. **Live output** shows what each one prints
right now. In the list below, each start of a copy is a [run](runs.md) with its own log. If
the worker crashed last night, its run is there with the last lines before the crash.

## Change it, stop it, restart it

After you change the script or a variable, click **Restart**. Saving alone doesn't touch the
copies that are running, so they'd carry on with the old version.

**Restart** also helps after a deploy, so that the worker loads the new code. To do that
from a deploy script, use the [API](api.md#runs-and-services). To restart only one copy,
open its run and choose **Restart this run** in the **⋯** menu.

**Stop** ends all copies. It stays stopped until someone clicks **Start**, even if the
server reboots in between. If the server is offline when you click, it follows as soon as
it's back.

Services don't need the station to stay up. While it's down, the daemon keeps them running
and restarts them as usual.

## When it crashes

The daemon starts it again after 1 second. If it crashes again right away, the next wait is
2 seconds, then 4, 8 and so on, up to a minute, so that a broken program doesn't keep the
server busy. Once a copy has stayed up for a minute, the count starts again from 1 second.

After 10 restarts that failed one after the other, about 5 minutes, the daemon gives up. You
get a notification, and the service stays down. Look at the log of the last run, fix the
cause, and click **Start**.

The state at the top of the page tells you where it is:

| State | What it means | What to do |
| --- | --- | --- |
| Running 2/2 | All copies are up. | |
| Degraded 1/2 | Some are down. You're told about it if it lasts. | Open the run of the copy that's down. |
| Crashing | It keeps ending with an error soon after the start. | Read the log of the newest run, at the bottom. |
| Exits too soon | It keeps ending without an error. | It isn't a program that stays, or it goes to the background. See step 3 above, or make it a task with a schedule. |
| Fatal | The daemon gave up. | Fix the cause, then **Start**. |
| Stopped | Someone stopped it. | |
| Runner offline | The server isn't connected, so Station can't see the service. It may well be running. | See [Online and offline](runners.md#online-and-offline). |

Both alerts, for a degraded and for a fatal service, are part of the usual failure
[notifications](notifications.md).

## Settings

These are on the **Settings** tab. The defaults are fine for most services.

| Setting | If empty | What it does |
| --- | --- | --- |
| **Instances** | 1 | How many copies run on each server, up to 64. |
| **Start automatically when applied** | on | A new service starts as soon as it's created. Turn it off if you want to click **Start** yourself. |
| **Graceful stop** | 5 seconds | How long a copy may finish its work after **Stop** or **Restart** before it's killed. For a queue worker, make it longer than its slowest job. |
| **Restart delay** | 1 second | The first wait after a crash. |
| **Backoff curve** | doubles | How the wait grows. **Constant** always waits the same time, **Linear** adds one delay each time, **Exponential** doubles it. No wait is longer than a minute. |
| **Backoff reset** | 1 minute | How long a copy has to stay up until its earlier crashes are forgotten. |

A service has no schedule, triggers, retries or timeout. Variables, secrets, containers and
[logs](runs.md#where-logs-are-kept) work the same as in a task.

If the program is easier to describe as a file on the server, you can define services in
[`runwisp.toml`](runwisp-toml.md) too.
