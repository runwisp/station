# A tour of the dashboard

This page walks through the dashboard one screen at a time, in the order of the
sidebar. Read it when you've joined a station somebody else set up, or to see
what else is there after the [Quick start](getting-started.md).

The pictures show an organization called Acme with three servers: db-01, web-01 and
web-02. You may see fewer items in your sidebar, because it only shows what your
[role](access.md) lets you open.

## Overview

The first page after signing in answers one question: is everything all right?

![The Overview page: a chart of the runs of the last 24 hours, the list of recent runs, two red boxes with failures, and the list of runners](images/dashboard.webp)

- The chart at the top counts the last 24 hours of runs. A run is one time a task
  ran. Red in a bar means some of them failed.
- The red boxes on the right are the things that need you: a server that went
  offline, a task that failed, a cron job that didn't report. Click one to go
  straight to it. When nothing is wrong, there are no boxes.
- **Recent runs** lists what ran last. Runs of the same task that went fine are folded
  into one line, like `×39`.
- **Runners** shows which servers are connected, and **Up next** what starts soon.

## Runners

A runner is a server as Station knows it. The small RunWisp program on the server,
the daemon, connects to Station and runs the tasks.

![The Runners page with db-01, web-01 and web-02 online](images/tour-runners.webp)

**Online** means that Station can start tasks there right now. While a server is
**Offline** its tasks wait. **Connect runner** adds another server.

Click a runner to see its machine, how busy it is, its tasks, and the tokens its
daemon connects with. See [Connect a server](connect.md) and [Runners](runners.md).

## Tasks & services

Everything Station runs for you. A task is a script or an HTTP request with a
schedule. A service is a program that should always be running.

![The Tasks & services page with clear-cache on web-01 and web-02, deploy-shop, nightly-backup, send-invoices and vacuum-database, each with its schedule and last run](images/tour-tasks.webp)

- The name starts with the server: `db-01/nightly-backup`. A task that's on several
  servers, like clear-cache, has one row with the servers next to it.
- **Schedule** says when it runs next. **Manual** means somebody has to start it.
- **Last run** says how it went last time.
- The **Station** label marks tasks made in the dashboard. Tasks without it come from
  a [file on the server](runwisp-toml.md).

Click a task to open it. **Run now** starts it at once. Its tabs hold its past runs,
the script, the schedule, the limits and who gets told when it fails. See
[Tasks](tasks.md) and [Schedules and triggers](schedules.md).

## Check-ins

Not every cron job has to move to Station. A check-in is a job that stays in crontab,
or anywhere else, and sends Station a short message when it ends.

![The Check-ins page: sync-photos failed, renew-certificates and rotate-exports on time](images/tour-check-ins.webp)

You get an alert when the job reports a failure, or when its message doesn't come in
time. See [Check-ins](check-ins.md).

## Runs

Every run of every task, the newest first. This is where you look for "what happened
at 2 in the morning".

![The Runs page: a list of runs with time, task, status, trigger and duration, the newest one failed with exit 1](images/tour-runs.webp)

Narrow the list down by task, runner or status. **+ Filter** adds more, such as the
date or the exit code. **Trigger** says what started the run: its schedule, a person,
or another task.

Click a run to read its output. While it's still going, the output appears as the
script prints it. See [Runs and logs](runs.md).

## Resources

Which tasks, services, servers and runs use the most CPU and memory, and whether it's going
up. Look here before you buy a bigger server, or when one is slow and you don't know why. See
[CPU and memory history](runners.md#cpu-and-memory-history).

## Members and Roles

**Members** lists the people in your organization and has the button to invite more.
**Roles** says what each kind of member may do, for example look but not touch. See
[Members and roles](access.md).

## Settings

- At the top you change the organization's name, and how many runs and logs are kept.
- **Notifications** decides what you're told about, and where it's sent, like Slack or
  email. See [Notifications](notifications.md).
- **API tokens** are keys for scripts that talk to Station. See [REST API](api.md).
- **Audit log** shows who changed what. It needs a [license key](license-key.md).

## Station

Only the person who set up the station sees this page. It shows how the station is
configured, its license, and all organizations and users on it.

## The top bar

- The magnifying glass searches the output of all runs at once. Press `/` or Ctrl+K to
  open it from anywhere. [Searching all logs](runs.md#searching-all-logs) explains what
  you can type.
- The bell holds the notifications. A red number counts the ones you haven't read.
- Your name opens **Profile**, with your password and
  [two-factor sign-in](sign-in.md#two-factor-sign-in), and **Sign out**.

If you belong to several organizations, the box above the sidebar switches between them.
