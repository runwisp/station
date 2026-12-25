# RunWisp Station docs

RunWisp Station runs the scheduled scripts on all your servers from one web page.
You see every script's schedule, its output and whether it worked, and you get a
message when one fails.

It replaces the usual setup: a crontab on each server, SSH to find out what ran,
and a broken backup nobody notices until they need it.

![The Overview page of an organization called Acme: a chart of the last 24 hours of runs, a list of recent runs with one failure, and three servers online](images/dashboard.webp)

## How it works

There are two parts:

1. Station is the web dashboard and the scheduler. You install it once, on a
   machine you choose, with Docker or as a single binary. It keeps everything in a
   Postgres database, which the default install brings along.
2. The daemon is a small program called [RunWisp](https://github.com/runwisp/runwisp).
   You install it on every server that should run something. It waits for Station to
   tell it what to run, runs it, and sends the output back.

Here is one task from start to end. Alex wants the database server, db-01, to
make a backup every night at 3:00.

![Five steps between you, Station and db-01. You add the task nightly-backup for 03:00. Station starts it at 03:00 on db-01. The daemon on db-01 runs backup.sh. The output and the exit code come back to Station. You see the result, and get an alert if it failed.](images/steps.svg)

1. Alex opens the dashboard and creates a task: the name `nightly-backup`, the
   script, the server db-01, and the schedule `0 3 * * *`.
2. At 3:00, Station tells the daemon on db-01 to start it. Alex's laptop can be off.
3. The daemon runs the script on db-01, like cron would.
4. Everything the script prints goes to Station while it runs, and its exit code when
   it ends. Exit code 0 means it succeeded.
5. In the morning Alex reads the output in the browser. Had it failed, Alex would have
   got a message in Slack, by email or on the phone a few seconds later.

The daemon opens the connection to Station, never the other way round. Your servers
need no open ports, and Station has no SSH keys to them.

## Is it for you?

It fits when you have a few servers or a few hundred, with backups, cleanups,
reports, deploys or queue workers on them, and want to know that they work. You
need Linux servers, and one place that all of them can reach over the network.

With only one server, the daemon alone may be enough: it has a schedule and a web
page [of its own](https://docs.runwisp.com). And if you only want an alert when an
existing cron job fails, you can leave the job in crontab, install nothing on the
server, and add a [check-in](check-ins.md).

Station is free for any number of servers and people. A few features for larger
companies need a [license key](license-key.md).

## Where to start

The [Quick start](getting-started.md) takes about 15 minutes. At the end you have a
station, one connected server, a task on a schedule and an alert that reached you.
Then [move your crontab](crontab.md) over.

Joining a station that somebody else runs? Read [A tour of the
dashboard](dashboard.md).

## Words you'll meet

| Word | What it means |
| --- | --- |
| Station | The server with the dashboard. "The station" is your installation of it. |
| Daemon | The RunWisp program on each of your servers. |
| Runner | A server as Station knows it: a name, like `db-01`, and a secret token its daemon connects with. |
| Task | A script or an HTTP request, the runners it runs on, and usually a schedule. |
| Run | One time a task ran, with its output, exit code and duration. A nightly task has 30 runs a month. |
| Service | A program that should never stop, like a queue worker. It's started again when it exits. |
| Check-in | A cron job that stays in crontab and only tells Station how it went. Station alerts you when it fails or doesn't run. |
| Channel | A place alerts go to, like a Slack channel or an email address. |
| Organization | A team's own runners, tasks and members. Most stations have one. |

## All pages

### Get started

- [Quick start](getting-started.md): from nothing to a scheduled task that alerts you when it fails
- [A tour of the dashboard](dashboard.md): what each screen is for
- [Move a crontab](crontab.md): bring the cron jobs you already have

### Servers

- [Connect a server](connect.md): install the daemon, and choose what Station may do there
- [Runners](runners.md): tokens, limits, and what happens when a server or the station is down
- [Several servers](several-servers.md): the same task on many servers, or on any one of them

### Tasks

- [Tasks](tasks.md): scripts, containers and HTTP requests, with timeouts and retries
- [Schedules and triggers](schedules.md): when a task runs, time zones, one task after another
- [Variables and inputs](variables.md): settings, passwords, and values asked for at start
- [Services](services.md): programs that should always be running
- [Tasks in runwisp.toml](runwisp-toml.md): keep tasks in a file on the server, or in git

### Runs and alerts

- [Runs and logs](runs.md): did it work, what did it print, how long logs are kept
- [Notifications](notifications.md): what you're told about and where it goes
- [Notification channels](channels.md): set up Slack, Teams, PagerDuty, email or a webhook
- [Check-ins](check-ins.md): alerts for cron jobs that stay in crontab

### People

- [Members and roles](access.md): invite people and choose what they can do
- [Signing in](sign-in.md): lost passwords, two-factor sign-in, who can sign up
- [Single sign-on](single-sign-on.md): sign in with Keycloak, Google, Entra ID or Okta

### Run the station

- [Install](install.md): with Docker Compose, your own Postgres, or as a binary
- [HTTPS](reverse-proxy.md): a certificate from the bundled Caddy, or your own proxy
- [Email](email.md): let the station send invites, password resets and alerts
- [Backups and upgrades](backups.md): back up, restore, move to a new version
- [Monitoring](monitoring.md): notice when the station itself is down
- [License key](license-key.md): what needs one and how to get it

### Reference

- [Troubleshooting](troubleshooting.md): find your symptom, get the fix
- [REST API](api.md): start runs from scripts and CI
- [Environment variables](configuration.md): every setting of the station
