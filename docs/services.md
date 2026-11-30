# Services

A service is a task that should always be running: a queue worker, an
exporter, a small API. Create one with **New task** and pick **Service** as
the kind. It uses the same types and script editor as a task.

The daemon supervises it: it starts the instances, restarts them when they
exit, and backs off when they keep crashing. Station tells the daemon what
the service should be doing and shows what it reports.

## Settings

**Instances** is how many copies run on each daemon of the runner, 1 to 64.
The restart delay and backoff apply to repeated crashes, and an instance that
stays up for the backoff reset starts its restart count over. Empty fields use
the daemon's defaults. Failed health checks count as failures on top of the
usual [failure rules](tasks.md#what-counts-as-a-failure).

Services have no schedules, triggers or retries; restarts take their place.

## Start, stop, restart

A stopped service stays down, across daemon restarts too, until someone
starts it again. When the runner is offline the command waits and applies
once it reconnects.

A service on a runner with several daemons runs its instances on every one
of them. **Restart this run** on a single run restarts just that instance:
the daemon stops it and starts it again as a new run.

## Status

A service is degraded when some instances are down or its daemons disagree,
and fatal when a daemon gave up restarting it. With several daemons, instance
counts add up, and the service is fatal when any daemon reports it fatal.

Degraded and fatal raise `service.degraded` and `service.fatal`
[notifications](notifications.md). Degraded waits 60 seconds after a daemon
connects, so instances still starting up don't page anyone.

## Runs of a service

Each start of an instance is a run, so a service's output, exit codes and
crashes are under **Runs** like any task's. Retention trims old ones the same
way.
