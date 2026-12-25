# Tasks

A task is a script plus the rules for when and how it runs. Every task belongs
to one runner. **New task** can create the same task on several runners at
once; opened from a runner's page, or the task list filtered to one runner,
it starts on that runner. **Duplicate**, in a task's menu, opens New task filled in as a copy of
it, schedules and parameters included; pick the runners and create.
Tasks with the same name on several runners show as one task; see
[One task on several runners](#one-task-on-several-runners).

Most tasks run to completion, on a schedule, a trigger or by hand. A
[service](services.md) is a task that is kept running instead. This page
covers what both share and what's specific to run-to-completion tasks.

## Types

A task is a Script or HTTP. The editor greys out what the runner's daemons
can't run, with the reason the daemon gave.

1. Script runs a shell script, in one of two places (**Runs in**). Switching
   between them keeps the script.
   - Container: a container built from a base image and the packages you
     list. The daemon decides which host paths may be mounted.
   - Without a container: directly on the daemon, as its user. With the Docker
     install the daemon itself runs in a container, so the script runs in that
     container; use the binary install for scripts that need the machine
     itself.
2. HTTP makes one request from the daemon, so it reaches whatever the
   machine's network does. The task's timeout applies to the request.
   `${NAME}` in the URL, a header value or the body is replaced with the
   task's or runner's variable or [secret](#secrets) of that name, so
   `Authorization: Bearer ${API_TOKEN}` never stores the token in the task.
   `$${` is a literal `${`, and a name the run doesn't define stays as it
   is. Needs daemon 1.14.0 or newer.

Docker Compose tasks come only from a daemon's `runwisp.toml`
(`[compose.<alias>]`); they show in Station and can be overridden there, but
can't be created there.

## runwisp.toml tasks and Station tasks

Tasks come from two places.

Tasks in a daemon's `runwisp.toml` sync to Station every time the daemon
connects, and the file stays the source of truth. You can still change most
settings in the dashboard. A changed field is marked **Overridden in Station**
and wins over the file until you reset it. A field set back to the file's
value stops being an override by itself.

Tasks created in the dashboard or the [API](api.md) only run on daemons
started with `RUNWISP_ALLOW=station-defaults`; see
[Runners](runners.md#what-the-settings-mean).

When a task disappears from `runwisp.toml`, Station moves it to the trash
instead of deleting it: it stops running, keeps its runs, and is deleted with
them 7 days later. Put it back in the file and it returns with its runs and
overrides. A task renamed in the file keeps its runs too, as long as its
script didn't change at the same time. Only trashed `runwisp.toml` tasks can
be deleted from the dashboard.

## One task on several runners

Tasks with the same name are one task, whichever runners they are on and
however they got there (created together, added later, or from each
daemon's `runwisp.toml`). The task list shows them as one row naming their
runners, and the task page picks runners under its title: **All**, or
click a runner to pick it alone, then more to add them. The runners you
pick are what the page shows and acts on: their runs in one list, **Run
now** starts a run on each, and the menu enables, disables or deletes the
task on them. The page opens on All.

Edits go to the picked runners. Each runner keeps its own unsaved edits,
and picking other runners never moves or drops them; a dot marks the runners
that have some, as it marks the tabs. A field whose value isn't the same on the picked
runners says **Mixed** and lists each value with its runners: click one to
pick just those runners, or **Set one value** to give them all the first
runner's value. Editing needs permission to edit the task on every picked
runner.

The bar at the bottom names each unsaved edit and its runners. **Review**
lists them runner by runner, and **Save** saves every runner's edits, also
those of runners not picked (the bar says so, with **Pick them**). A save
sends only the fields you edited, so a value a runner has on its own stays.
The **Changes** tab shows one save across runners as one change.

**Add to another runner** in the menu opens New task filled in from this
task, to put it on another runner. A new machine joining a
[shared runner](runners.md) gets the runner's tasks by itself; that is the
way to run a task on every machine, including future ones.

Each runner's copy still runs on its own: its own schedule firing,
concurrency, queue, retention and run numbers, and its triggers fire on its
own runs.

Renaming the task with every runner picked renames it everywhere; renaming
it on some of them splits those off into a separate task. **Delete** removes
the Station copies on the picked runners and names the runners whose
`runwisp.toml` keeps the task.

## Concurrency

**Max concurrent runs** counts across all the runner's daemons; empty is
unlimited. When it's full, the task's **When full** setting decides: Queue
waits for a slot, Skip drops the new run (status Skipped), Terminate stops the
oldest running run to make room.

**Max queue size** caps how many runs of this task may wait. Empty means 1,
`0` is unlimited. It caps every waiting run: waiting for a concurrency slot,
and waiting for an offline runner. With the default of 1, an every-minute task
whose machine is down for the night keeps one run for when it's back, not 600.
Runs that can start right away don't count, however many arrive at once.
When the queue is full, Queue and Skip drop the new run; Terminate drops the
oldest waiting one instead. Either way `run.queue_full` goes out once, not
once per dropped run. Retries and service restarts don't count against the
queue.

The runner has its own **Max parallel runs** shared by all its tasks; a run
needs a slot in both.

Priority (API and `runwisp.toml` only) orders waiting runs: higher first.

## Timeout

A run that takes longer than the timeout is stopped and marked **Timed out**.
Empty is no timeout. **Graceful stop** (5 seconds by default) is how long a
stopping run gets after `SIGTERM` before `SIGKILL`; it applies to timeouts and
to stopping by hand.

**Warn after** sends one `run.long_running` [notification](notifications.md)
when a run is still going after that long, and lets it run. Empty is no
warning. Each retry has its own clock, and a value at or past the timeout
never fires. A change applies to runs that start after it. Services don't
have it. It's Station's own setting: a `warn_after` in `runwisp.toml` stays
with the daemon and its own notifications, and Station doesn't show it.

A run that hasn't started 15 minutes after it was due sends `run.late`; there
is nothing to set up.

## Retries

The retry delay is 5 seconds by default. Linear backoff multiplies it by the
attempt, exponential doubles it, and either is capped at 5 minutes. **Always
rerun** retries after successes too.

A retry is a new run linked to the one it retries, with the same trigger and
inputs. A stopped run is never retried. [Triggers](schedules.md#triggers)
fire only after the last attempt, not after each retry.

## What counts as a failure

By default a run fails when it exits non-zero, times out, crashes, can't
start, hits its log limit or misses its schedule. A `runwisp.toml` task uses
the file's `failures` list if it has one. **Custom rules** change that:

1. Which exit codes fail: any non-zero, only some (`1, 3-5, 42`), or none.
2. Output patterns: a line matching a regular expression (RE2, like
   `(?i)error|fatal`) fails the run even when it exits with 0.
3. Which other endings count as a failure.

What counts as a failure decides retries, `run.failed` notifications and
failure triggers.

## Environment variables

Overlaid on the process environment for every run. Up to 64 KiB in total.
They're stored in plain text and anyone who can see the task can read them;
lock the ones that are [secrets](#secrets).

A runner's own [variables](runners.md#runner-variables) go under the task's:
a task variable with the same name wins. They reach Station tasks and
`runwisp.toml` tasks whose variables were changed in Station; a
`runwisp.toml` task that keeps the file's variables doesn't get them.

### Secrets

A variable with its lock closed is a secret. Its value goes to the daemon
on each run and can't be read back: not in the dashboard, the REST API
(which lists the names only), the audit log or a database backup, where
it's encrypted with a key derived from `RUNWISP_AUTH_SECRET_KEY`. The
daemon prints it as `[redacted]` in the run's output, so live logs,
archives and search never hold it.

A row whose name looks like a credential (`DB_PASSWORD`, `API_TOKEN`,
`AWS_SECRET_ACCESS_KEY`) or whose value does (a URL with a password, a
`-----BEGIN` key) locks itself. Pasting a `.env` into a name field adds a
row per line. A saved secret can be replaced, renamed or removed without
being shown, and duplicating a task copies its secrets.

Secrets of a `runwisp.toml` task (`[tasks.<name>.secrets]`,
`secrets_file`) show by name only and stay on the machine. Setting a
secret in Station on such a task changes its variables, so it needs the
daemon's `RUNWISP_ALLOW=station-dispatch` like any changed variable.

Secrets need daemon 1.14.0 or newer: an older daemon refuses the run, and
the editor says so before you save. Changing `RUNWISP_AUTH_SECRET_KEY`
makes saved secrets unreadable; their runs fail with the names to set
again.

Anyone who can edit the task's script, or log in to the machine, can still
get the value out (an `echo $DB_PASSWORD | base64` isn't redacted). Give
edit access accordingly.

## Parameters

A task's parameters are the values a run can be started with. **Add
parameter** on the **Definition** tab (or in New task) takes a name, a type, a
default and the choices to pick from, and how the value reaches the script:

- Environment variable: read it as `$NAME`. In an HTTP task it fills `${NAME}`.
- Argument: the value alone. The name is only its label.
- Option: the name, then the value (`--limit 10`). A name ending in `=` glues
  them (`--limit=10`).
- Flag: the name when it's on (`--dry-run`), nothing when it's off.

Arguments, options and flags are added to the script's last command, in the
order listed. To use them elsewhere in the script, wrap it in a function
called on the last line (`main() { ... }`, then `main`) and read `$1` or `$@`
there. Container and HTTP tasks take environment variables only.

Scheduled runs use the defaults, so on a task with a schedule a required
parameter needs one, unless the schedule passes a value.

A `runwisp.toml` task's parameters (`[[tasks.<name>.params]]`) belong to its
command, so they can be changed in Station once the script is overridden.
Going back to the TOML's command brings its parameters back too.

**Run now** on the task's page asks for their values, filled in with the
defaults. Changing them needs the **Choose input values** permission; without
it, and from the task list, Run now uses the defaults. The
[API](api.md#starting-a-run) and schedules can pass values too.

## Logs and retention

A run may write 100 MB of log by default. Past the cap, old lines are dropped
unless the task says to drop new lines or kill the run. Where the log is kept
is in [Runs and logs](runs.md#where-logs-are-kept), and how many runs a task
keeps in [Retention](runs.md#retention).

## Disabling and deleting

**Disable task** stops its schedules and triggers. **Run now** and retries
still work, so you can test a task without it firing on its own.

**Delete task** removes a Station task with its schedules, runs and logs at
once; there is no trash for it. A `runwisp.toml` task is removed from the
file instead (see above).

A bulk run from the task list leaves out services, disabled and trashed
tasks.
