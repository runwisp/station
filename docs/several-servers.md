# Several servers

Often the same script belongs on more than one server: clear the cache on web-01 and web-02,
rotate logs everywhere, or process a queue on whichever machine is free. You don't need to
create the task once per server.

There are two ways to do it, and the choice depends on how you think about the servers.

![Three cases. With two runners, clear-cache runs on web-01 and on web-02. With one shared runner "web" and fan out, it runs on web-03 and web-04. With the shared runner and load balanced, it runs on web-04 only.](images/several-servers.svg)

1. Each server has its own name in Station, and you pick the ones the task runs on. This is
   the usual way. You see how it went on web-01 and on web-02, and you can run it on one of
   them. Read [One task on several runners](#one-task-on-several-runners).
2. The servers are a group under one name, like `web`, and you don't care which is which. A
   server that joins the group gets all of its tasks by itself, which suits machines that an
   autoscaler adds and removes. Read [One runner for a group](#one-runner-for-a-group).

A runner is a server's name in Station plus the token its daemon connects with. In the first
way there's one runner per server, in the second one runner for all of them.

If you're not sure, take the first.

## One task on several runners

1. [Connect](connect.md) every server under its own name.
2. Click **New task** and tick all the servers under **Runners**.

   ![The Runners list in the New task form with web-01 and web-02 ticked](images/pick-two-runners.webp)

3. Fill in the rest and click **Create task**.

For a task that exists already, open it and choose **Add to another runner** in the menu at the
top right.

The list shows it as one task, and it has one page. The buttons under its name choose which
server the page is about:

![The page of clear-cache with the buttons All, web-01 and web-02 under its name, the button "Run now on all 2 runners", and a list of runs from both servers](images/task-on-two-runners.webp)

With **All**, **Run now** starts it on both servers, and a change to the script or the schedule
is saved for both. Click `web-01` to see and change only that one.

Behind the scenes each server has its own copy. If web-01 is offline, web-02 still runs on
time. If you gave the two different values, for example another schedule, the field shows
**Mixed** with both of them. **Set one value** makes them equal again.

What usually differs is a single value, like a domain or a region. Keep the script the same,
write `$SITE_DOMAIN` in it, and set that variable on each runner. See [Runner
variables](variables.md#runner-variables).

Tasks belong together by their name. If you rename the task on only one of the servers, that
one becomes a separate task.

## One runner for a group

1. Go to **Runners → Connect runner** and name it after the group, for example `web`.
2. Run the same command, with the same token, on every server of the group. The runner's
   page then says **Online · 2 daemons**.
3. To add a server later, click **Connect a daemon** on that page, then **Generate token**, and
   run the command it shows.

When you create a task on such a runner, the form has one more choice, **Distribution**. It
appears once two or more servers of the group are connected.

![The Runners list with the group web ticked, and under it Distribution with Load balanced and Fan out, Fan out picked](images/fan-out.webp)

With **Load balanced**, each run happens on one of the connected servers. Use it for work that
has to be done once, like sending the invoices, when any machine will do. It goes on working
when one server is down.

With **Fan out**, each run happens on every connected server. Use it for things every machine
needs, like clearing a cache.

If you pick fan out, also open **More settings** and raise **Max concurrent runs** to at least
the number of servers in the group, or empty the field. Every server's part counts as one run,
and the default is 1. If you leave it at 1, only one server runs the task.

A few more things to know about groups:

- With fan out, a server that's offline at that moment misses the run. It doesn't catch up.
- A retry of a failed fan-out run goes to one server, and it may not be the one that failed.
- A [service](services.md) always runs on every server of the group.
- If the servers have tasks in `runwisp.toml`, all of them need [the same
  file](runwisp-toml.md).

## Both at once

Sometimes a server is in a group and also has work of its own: web-03 clears its cache with the
group, and also makes a backup. Give it two runners. Run a second daemon container on it, with
its own container name and volume and the other runner's token. The scripts of that second runner
see only the directories you mount into its container, so mount what the backup needs.
