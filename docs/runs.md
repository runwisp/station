# Runs and logs

Every start of a task is a run, numbered per task (`#42`). On a run page, `[`
and `]` jump to the previous and next run of the same task.

## Statuses

| Status | |
| --- | --- |
| Queued | Waiting for its runner to come online or for a concurrency slot. |
| Dispatching | Sent to a daemon, not confirmed yet. |
| Running | Running on the daemon. |
| Stopping | A stop was requested; waiting for the daemon to finish it. |
| Succeeded | Finished fine. |
| Failed | Failed by the task's [failure rules](tasks.md#what-counts-as-a-failure), usually a non-zero exit. |
| Timed out | Hit the task's timeout and was stopped. |
| Crashed | Lost: the process died, its daemon disconnected for more than 30 seconds, or it waited for an offline runner too long. |
| Stopped | Stopped by someone. |
| Skipped | Never ran: the task was full and set to skip, its queue was full, or the task was disabled before it started. |

A run marked crashed because its daemon disconnected takes its real outcome
if the daemon comes back and reports it.

## Stopping and rerunning

**Stop** on a running run sends `SIGTERM`, waits the task's graceful stop
(5 seconds by default), then `SIGKILL`. A queued run is stopped right away.
If the daemon never confirms, the run ends as stopped anyway and the stop is
sent again when the daemon reconnects.

**Rerun** starts a new manual run of the same task with the same inputs.

A deleted run can be restored from the **Deleted** filter for 7 days.

## Where logs are kept

Each task picks where its logs go (**Log storage**), or follows the
organization's default under **Settings**:

1. Upload while running (`stream`, the station default): the daemon uploads
   output every few seconds and the full log at the end, so a run's log
   survives its machine dying mid-run.
2. Upload when finished (`archive`): one upload when the run ends. Nothing
   reaches the station until then.
3. Keep on runner (`runner`): nothing is uploaded. Station reads the log from
   the daemon when you open it, so it's only readable while the runner is
   online.

Uploaded logs are stored gzipped on the station's disk. Each run's log is
capped by the task's **Log size cap** (100 MB by default); the station takes
at most 1 GiB for one run either way.

## Reading logs

The run page streams output live, showing the last 1000 lines and loading
older ones as you scroll up. **Find in log** searches one run's log, plain
text or RE2, case-insensitive unless you ask otherwise. The search box in the
top bar searches every run's logs at once; see [Log search](log-search.md).

## Retention

Old runs are trimmed per task. A task keeps:

1. its own **Max runs** and **Keep for**, when set. With both, a run goes
   only once it's past both the count and the age;
2. otherwise the organization's **Runs kept per task** (**Settings →
   Retention**), where `0` keeps everything;
3. otherwise the station default, 1000 runs.

Trimming happens as new runs start. Trimmed and deleted runs go to the trash
and are deleted with their logs 7 days later.

The station operator can also cap each organization's total log storage
(`RUNWISP_STORAGE_ORG_QUOTA`); past it, new logs fail to upload until
retention frees space.
