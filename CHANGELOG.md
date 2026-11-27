# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0/).

## [Unreleased]

First public release. Station needs RunWisp daemon 1.12 or newer.

### Added

#### Scheduling and dispatch

- Cron schedules in the daemon's grammar (optional seconds field, `@daily`, `@every 1h30m`, `L`, `W`, `FRI#3`) with the same DST rules: a time skipped by spring-forward runs once, shifted past the gap, and a time repeated by fall-back runs once
- Manual runs, retries, trigger chains, timeouts and per-task concurrency limits
- Tasks from each host's `runwisp.toml` sync to Station when the daemon connects; tasks created in the dashboard or REST API run on daemons started with `RUNWISP_ALLOW=station-defaults`
- A runner is one token that any number of daemons connect with; each task is load-balanced (one daemon per run, spread across them) or fan-out (every daemon)
- Always-on services, with status combined across the runner's daemons
- Runs for an offline runner wait and dispatch when it reconnects
- A run crashed because its runner disconnected takes the real outcome if the runner comes back and reports it, and can still be stopped
- `RUNWISP_SCHED_DISCONNECT_GRACE`: how long a disconnected runner has before its runs are marked crashed (default `30s`)
- Container and Compose are greyed out on runners whose daemon has no Docker or Podman
- `POST /api/v1/orgs/{orgId}/runners/{runnerId}/tasks/{task}/dispatch` takes the task's ID or its name on the runner
- Create a task on several runners at once, and run several tasks at once from the tasks list

