# Runs and logs

Each time a task runs, Station keeps a record of it: when it started, how long it took, how
it ended and everything it printed. That record is called a run. If `nightly-backup` runs
every night, it has 30 runs a month, numbered #1, #2, #3 and so on.

You find them on the **Runs** page in the sidebar, which has the runs of all tasks, and on
the **Runs** tab of each task. Click one to open it.

## Read a run

Here `send-invoices` on web-01 failed:

![The page of run #9 of web-01/send-invoices. The headline says Failed after 1s, exit 1, 2nd failure in a row. Below it are Started, Trigger, Run by and Runner, and the log with the error connection refused.](images/run-failed.webp)

Read the page from the top:

1. The headline says how it ended, how long it took and, for a failure, the exit code. **2nd
   failure in a row** tells you that this isn't a one-off.
2. **Trigger** says why it started: on its schedule, because someone clicked **Run now**, or
   after another task. **Runner** is the server it ran on.
3. The log is what the script printed. Lines marked `[ERR]` were printed as errors (on
   stderr). Many programs print harmless messages there too, so the mark alone doesn't mean
   that something is broken. `[OUT]` is only on output that itself starts with a mark like
   `[ERR]`, to tell the two apart.

While a run is going, the log grows as the script prints. **Stop** ends the run early.

A long log opens at its end, since that's where the error usually is. Scroll up to load
older lines. The magnifier icon beside the log searches in this log, and the
download icon saves the whole log as a file.

## CPU and memory of a run

Switch from **Output** to **Details** to see how much CPU and memory the run used from start
to end. It updates while the run is going. Memory that only climbs until the run dies with
exit code 137 means that the script needs more than the server has.

**RAM time** is memory times how long it was held: 2 GB for half an hour are `1 GB·h`.

The chart of a failed run is stored with it. For other runs the server keeps it, and Station
stores it once somebody opens it. Runs shorter than 5 seconds have none,
and neither do runs from daemons older than 1.15.0. To compare runs and
tasks, open [**Resources**](runners.md#cpu-and-memory-history).

## My run failed

1. Read the last lines of the log. In the picture, `connection refused` says that the script
   works but couldn't reach the mail server.
2. Is the log empty or unclear? Look at the headline and the [table below](#statuses). A
   timeout or a lost server isn't the script's fault. If there's an exit code, it can help:

   | Exit code | Usually means |
   | --- | --- |
   | 1, 2 | The program itself reported an error. Its message is in the log. |
   | 126 | The file exists but isn't executable. `chmod +x` it. |
   | 127 | Command not found. A program isn't installed, or it isn't in the `PATH`. Write the full path, such as `/usr/local/bin/aws`. |
   | 137 | Killed, often because the server ran out of memory. |
   | 143 | Asked to stop by another program, for example during a shutdown. |

3. Works when you type it in SSH, but fails here? The script runs as another user and
   doesn't read your `.bashrc` or `.profile`. Check the user, the full paths and the
   environment variables. [Variables and inputs](variables.md) shows how to set those.
4. Fix it. If the cause was outside the script, click **Rerun** to start the same thing
   again with the same inputs. If the script is wrong, click the task's name at the top,
   change it on the **Definition** tab and click **Save & run**.

If failures like this one pass by themselves, let the task [try again on its
own](tasks.md#retries). If you found out about it by chance, set up
[notifications](notifications.md).

## Statuses

Before and during a run:

| Status | What's happening | What to do |
| --- | --- | --- |
| Queued | It waits because its server is offline, or because earlier runs are still going. The page says which. | Usually nothing. If it takes long, see [Runs stay queued](troubleshooting.md#runs-stay-queued). |
| Dispatching | It was sent to the server, which hasn't confirmed yet. Normally over in a moment. | Nothing. |
| Running | The script is running. | |
| Stopping | Someone clicked **Stop**, and the script is finishing. | Nothing. It's killed if it doesn't end within 5 seconds, or the task's [Graceful stop](tasks.md#timeout). |

After it:

| Status | What happened | What to do |
| --- | --- | --- |
| Succeeded | It ended with exit code 0. | |
| Failed | The script reported an error, or couldn't be started. | [Read the log](#my-run-failed). |
| Timed out | It ran longer than the task's [timeout](tasks.md#timeout) and was stopped. | Find out what it was waiting for in the last lines of the log, or raise the timeout. |
| Crashed | Station lost it. Usually the server went down or lost its connection for more than 30 seconds. | Look at the [runner](runners.md#online-and-offline). If the script was still running and the server comes back, the status is corrected to how it really ended. |
| Stopped | Someone stopped it, or it had to make room for a newer run. | |
| Skipped | It never ran, because an earlier run was still going or too many were waiting. | Fine for frequent tasks. Otherwise change the task's [concurrency](tasks.md#concurrency), or make it faster. |

A task can have [its own rules](tasks.md#what-counts-as-a-failure) for what is a failure, so
a run with exit code 0 can say **Failed** when its output matched a pattern.

## Find a run

On the **Runs** page, choose a **Status**, or click **Filter** to narrow it by trigger, exit
code or date. To see what broke last night, choose yesterday's date and pick
**Failed**. Then pick **Timed out** and **Crashed** too, since each is a status of its own.

Tick several runs to rerun, stop or delete them together. A deleted run can be brought back
for 7 days: choose **Deleted** in the filters, tick it and click **Restore**.

## Searching all logs

Which tasks have trouble with the mail server? You don't need to open run after run. Press
Ctrl+K (Cmd+K on a Mac), or click the search box or magnifier in the bar at the top. Type
`connection refused` and choose **Search logs for connection refused**.

![The Log search page for connection refused. It found 2 matches in 2 runs over the last 7 days, each shown with its line, task and server.](images/log-search.webp)

You see the matching lines with the run they came from. Click one to open the log at that
line. It searches the last 7 days until you choose another time range. If you start from the
page of a task or a runner, only its logs are searched; remove its name from the search box
to search all.

A line is found when it contains every word you typed, in any order:

| You type | It finds |
| --- | --- |
| `disk full` | Lines with both words, also `full disk` |
| `"connection refused"` | The two words next to each other |
| `timeout` | `timeout` and `request-timeout`, but not `timeouts` |
| `timeout*` | `timeout`, `timeouts`, `timeoutError` |
| `*Exception` | `RuntimeException`, `IOException` |
| `status*error` | `status: 500 internal error` |

Whole words are searched, and `*` stands for any characters. At least one word needs 3
letters or digits, and you can use up to 8 words. If nothing matches, Station tries again
with a `*` around every word and tells you so.

Some logs are only on the servers: those of runs still going, and of tasks set to **Keep on
runner**. Station asks the connected servers for these, and says above the results when one
couldn't answer. From the servers you get at most 500 matching lines.

## Where logs are kept

By default the output travels to the station every few seconds while the script runs, and
stays there. You can read it even if the server is gone. The setting is **Log storage**, for
all tasks under **Settings** in the sidebar or for one task on its **Settings** tab:

| Choice | When to use it |
| --- | --- |
| **Upload while running** (default) | Nearly always. If the server dies in the middle, you still have what the script printed until then. |
| **Upload when finished** | For less traffic. The log is sent once, after the run ends. |
| **Keep on runner** | When the output must not leave the server, for example because it contains customer data. You can still read it in Station, but only while the server is online. |

One run may write 100 MB of log. After that, the oldest lines are dropped, so you keep the
end. A script in an endless loop therefore can't fill the disk. On the task's **Settings**
tab, **Log size cap** changes the limit, and **On log overflow** can keep the beginning
instead or stop the run.

## Retention

Station keeps the last 1000 runs of each task and removes older ones with their logs. For a
nightly backup that's almost three years. For a task that runs every minute it's 17 hours,
so you may want more there.

To change it for all tasks, open **Settings** in the sidebar and set **Runs kept per task**
under **Retention**. For one task, use its **Settings** tab:

- **Max runs** keeps that many.
- **Keep for** keeps runs for a time, for example 30 days, at most 365. If you set only
  this, the number of runs no longer matters.
- With both, a run is removed only when it's older than **Keep for** and also not among the
  last **Max runs**. So a task that rarely runs always has some history.

Removed runs stay in the trash for 7 days, where you can [restore them](#find-a-run), and
are then gone for good. If you restore one, raise the limit first. Otherwise it's removed
again the next time the task runs. That's also when old runs are cleaned up, so a disabled
task keeps what it has.
