# Changelog

All notable changes to this project will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0/).

## [Unreleased]

### Added

- Task history: a task's Changes tab opens each saved change to show what it did, line by line, and restores the version before it, on every runner the change reached. It keeps the last 50 changes per task and needs no license key; secret values and who made a change are never in it
- REST API: `GET /api/v1/orgs/{orgId}/tasks/{taskId}/changes`, `GET …/changes/{changeId}` and `POST …/changes/{changeId}/restore`
- Audit log: a task change opens what it did, line by line, and a restored version shows as `task.restore`. In the API, those events carry the change's id as `changeId`

### Changed

- A task's Changes tab is there for everyone who can see the task. A license key and the audit log permission, which it used to need, now add who made each change and the audit log's other events

### Fixed

- Runs no longer show as crashed, and their runner as offline, when a server's RunWisp restarts about 30 seconds after the station starts or after an organization's first activity
- Opening a task whose script was saved through the API no longer shows unsaved changes
- A notification that folds several late runs opens the run its title names, not the first one
- Pasting a `.env` file with an empty value and a comment after it (`TOKEN= # ask the admin`) leaves the value empty instead of using the comment
- Emails carry a `Date` header, so mail servers and apps no longer have to guess it
- Jobs imported from a crontab always get different check-in names
- The audit log describes renamed tasks and every check-in change in words instead of codes

## [0.3.0] - 2026-12-30

### Added

- Two-factor sign-in: turn it on from your profile page with an authenticator app, and signing in with your password also asks for a code. Ten one-time recovery codes cover a lost phone, and `station reset-two-factor <email>` turns it off for someone who lost those too. [Two-factor sign-in](docs/sign-in.md#two-factor-sign-in) covers how it goes with single sign-on
- `POST /api/v1/auth/login` takes a `code`. For an account with two-factor sign-in, a request without one answers `twoFactorRequired: true` with no `user` and no session
- Microsoft Teams notification channel, through a webhook from the Workflows app in Teams
- PagerDuty notification channel: a failure opens an incident and its all-clear resolves it, even when the rule sends only the failure
- Webhook notifications have fields for programs next to `title` and `body`: event kind, severity, organization, runner, task, run, exit code, link and more
- Webhook notifications can be signed ([Standard Webhooks](https://www.standardwebhooks.com)), so the receiver can check they come from your station. New webhook channels get a signing secret; add one to an existing channel by editing it
- Task parameters can be added, changed, reordered and removed in the dashboard, on New task and on the Definition tab: environment variables, arguments, options and flags, with a type, default, choices and required. On a `runwisp.toml` task this needs the script overridden
- **Warn after** on a task sends one `run.long_running` notification when a run is still going after that long, without stopping it (`warnAfter` in the API)
- `run.late` notifies when a run hasn't started 15 minutes after it was due, because it's queued behind other runs or its runner is offline. Late runs on one runner fold into one notification
- Both are part of **Failures**, so rules about Failures send them from now on
- A run killed for passing its `max_memory` (daemon newer than 1.15.0) says so, and `out_of_memory` can be listed in a task's `failures` (it counts as a failure by default)
- A run's **Details** charts its CPU and memory from start to end, live while it runs (daemon 1.15.0 and newer)
- **Resources** in the sidebar ranks tasks, services, runners and runs by the CPU time, RAM time (memory times how long it was held) and peak RAM they used, from the last hour to the last year, with a trend and the change from the period before. Needs a daemon newer than 1.15.0
- The same ranking for one server is on the runner's new **Resources** tab, and a task's **Resources** tab charts each of its runs, so you can see it getting heavier and which run was unusual. Hourly numbers are kept for 13 months and the last 48 hours by the minute, also while the server is offline
- A run's **Details** shows its RAM time
- `GET /api/v1/orgs/{orgId}/usage` and `GET /api/v1/orgs/{orgId}/usage/runs` return the same numbers, and `GET /api/v1/orgs/{orgId}/runners/{runnerId}/runs/{runId}/usage` the chart of a run
- `RUNWISP_HUB_USAGE_HISTORY=false` stops servers from reporting what their tasks use
- `station set-operator <email>` makes another account the station's operator, also when the previous one is gone
- Docs are rewritten from start to end with screenshots, one topic per page. New are a [quick start](docs/getting-started.md), [a tour of the dashboard](docs/dashboard.md), [moving a crontab](docs/crontab.md), [running a task on several servers](docs/several-servers.md), [installing without Compose](docs/install.md) and [what happens while the station is down](docs/runners.md#when-the-station-is-down)

### Changed

- Resetting a `runwisp.toml` task's script resets its parameters too, and the API refuses changed parameters on a task that still runs its TOML's command
- A runner's CPU figure is its actual CPU use instead of the load average, with a daemon newer than 1.15.0
- Every duration in the dashboard is entered as a number and a unit (`1` `hours`), audit log retention and API token expiry included
- With email verification on, a changed email address takes effect once the link sent to it is opened. Until then you sign in with the old one
- The operator can't delete their account while other accounts exist
- The station refuses to start when `RUNWISP_SMTP_FROM` isn't an email address

### Fixed

- Runs that arrive together are no longer dropped by **Max queue size** while nothing is queued, and a concurrency limit set during a run is enforced
- Queued runs and waiting retries use the task's current script, and renaming a `runwisp.toml` task no longer fails them
- Schedules with seconds run on time, and start jitter no longer makes a task miss runs
- Saving a task sends only what you changed, so it no longer undoes someone else's edits. Text typed during a save is kept
- Forms name the field that can't be saved, instead of dropping or changing the value
- The date filter on Runs uses your time zone and includes runs that never started. In the API, `dateFrom` and `dateTo` also accept RFC 3339 times
- Find in log matches colored lines and error output
- Failure alerts and all-clears that went missing are sent: after a quick second failure, when an email recipient leaves, for rules narrowed to tasks, and when a check-in is changed or deleted
- `RUNWISP_SMTP_FROM` works with a name, like `RunWisp Station <station@example.com>`
- With a daemon newer than 1.15.0, editing a running service restarts it with the new settings, lowering its instances stops only the extra ones, and multi-line secrets print as `[redacted]` in run logs
- "Run with parameters" says what's wrong when a number or a choice with a default is emptied, instead of failing on Run
- Resetting an override of a task on several runners no longer leaves the old value behind as an unsaved edit
- An API update with an empty `inputDefinition` no longer marks the parameters of a `runwisp.toml` task without any as overridden
- Links in the built-in docs to a heading with an apostrophe, like "A daemon doesn't connect", jump to it
- Task patterns in notification rules match task names with a slash: `billing*` and `*` match `billing/nightly`
- The check-in API finds a check-in by its name in any case, and setting up several refuses a name listed twice
- A check-in's schedule can't expect more than one ping a minute, also when written with seconds
- The time zone `Local`, which meant the station server's own zone, is refused. Schedules already saved with it keep running
- Names of tasks, organizations, roles, API tokens and accounts can't be blank, task names can have up to 255 characters, and a task's `timeout` can't be negative
- Text with a NUL character or an address with invalid characters gets a clear 400 from the API, instead of a server error or a task whose runs fail without an explanation
- A line a script prints that starts with `[ERR]` is no longer taken for error output, with a daemon newer than 1.15.0
- Rerunning a selection of runs that lists one twice reruns it once, and notifications can only be muted for a task or runner that exists

## [0.2.0] - 2026-12-23

### Added

- Check-ins watch jobs that run outside RunWisp (crontab, systemd timers, Kubernetes CronJobs, Windows tasks): paste a crontab, put the changed lines back, and Station alerts when a job fails or doesn't run on time, on any of its machines. A machine that stops pinging raises one alert, not one per job
- Secrets: lock a task or runner variable and its value is encrypted, never shown again and printed as `[redacted]` in run logs (daemon 1.14.0 or newer)
- Variables that look like credentials lock themselves, and pasting a `.env` into the variables editor adds its rows
- HTTP tasks fill `${NAME}` in the URL, headers and body from the run's variables and secrets
- A `runwisp.toml` task's secrets show by name
- `compose.yml` has an optional Caddy service for HTTPS: `COMPOSE_PROFILES=tls`, `RUNWISP_DOMAIN` and `RUNWISP_HTTP_PUBLISH=127.0.0.1:8787` in `.env` give the station a Let's Encrypt certificate
- `RUNWISP_HTTP_TRUSTED_PROXIES` accepts hostnames, for a proxy container whose address changes
- The setup page takes the setup link or its code, so a link that names `localhost` works from the server's own address
- Docs: running the station's own backup on a schedule as a Station task, and a daemon in a rootless Podman container reaching a station on the same host
- Notification rules pick their tasks from a searchable list; a pattern such as `backup-*` still works
- `GET /api/v1/orgs/{orgId}/tasks` takes `kind=task` or `kind=service`

### Changed

- The quick start's `.env` lines only add missing values, so running them again no longer replaces the database password an existing Postgres volume was created with
- At boot the station waits up to two minutes for a Postgres that isn't reachable yet or refuses the login, instead of exiting at once into a fast restart loop; a refused password says right away that an existing Postgres volume keeps its first password
- The first account's setup link stays the same across restarts (derived from `RUNWISP_AUTH_SECRET_KEY` unless `RUNWISP_SETUP_TOKEN` pins it); signing up with an outdated link says where to find the current one
- The "Running on http://localhost:8787" line is left out in a container, where that address is the container's own
- Single sign-on never links or takes over the installation operator's account by email; the operator links it from their profile page, and keeps the password form under `RUNWISP_OIDC_ONLY` until they do
- `RUNWISP_STORAGE_SECRET`, when set, must be at least 32 bytes; a shorter one stops the station at boot
- `compose.yml` tracks the `station:0` image tag, so `docker compose pull` brings every release before 1.0. A `compose.yml` from 0.1 says `station:0.1`: change it to `station:0` to get this release
- Built with Go 1.27.5 and SvelteKit 3.1.1
- The bundled `compose.yml` no longer publishes the ops listener (`/metrics`, `/readyz`, pprof); [Monitoring](docs/monitoring.md) says how to turn it back on
- An organization's audit log retention can only lengthen `RUNWISP_AUDIT_RETENTION`, and changing it needs `org.manage.audit`; shorter values saved before are ignored
- The dashboard is simpler: explanatory text is gone, Create buttons sit next to the list they add to, and deleting or leaving something is in the page's overflow menu
- "Run now" for an offline runner queues the run without asking first; cancel it from the Runs tab
- Runner tokens created in the dashboard always last a year; the API still takes another lifetime
- Package blocks in a task have Move up and Move down buttons, for keyboard and touch
- Removing `log_max_size`, `priority`, `catch_up`, `max_catch_up_runs`, `jitter` or a task's parameters from `runwisp.toml` clears them in Station too. The upgrade keeps values Station already has for keys missing from the TOML as overrides (except parameters); reset one to follow the TOML
- A bulk rerun, stop, delete or restore that fails on one run carries on with the rest and reports that run as skipped, with the reason
- Inviting someone again updates their name
- Lists show ages the same way ("5m ago"), and times are always 24-hour
- New task, Invite member and New role have their main button at the end of the form, with the reason beside it when it is blocked
- A task's distribution (load balanced or fan-out) shows only when a runner has several daemons or the task already fans out
- Roles and the script editor say why New role or Container is unavailable, without hovering
- A new check-in starts without a name, and says when the name you type already exists
- On a phone, task names and notification titles show in full, a run's time sits under its task, search and the create button share a row where they fit, and the docs index folds
- The search field in the top bar no longer jumps around between pages
- Overview folds more than two failing tasks of one runner into a single row, "3 tasks failing on web-1"
- Fields and checkboxes are easier to see in dark mode

### Fixed

- Pages with only a title (Connect runner) no longer get an empty band under the top bar
- The Connect runner wizard says plain `http://` uploads logs unencrypted; the runner token never travels
- The Station page's machine count leads with the machines connected now, then the counted figure
- Revoking a runner token or deleting its runner also refuses daemons that were mid-handshake at that moment
- A daemon whose token was revoked closes at its next ping even if the disconnect got lost in a busy moment
- Wrong passwords sent for an address no longer stop its owner from signing in from a browser they signed in from before
- `RUNWISP_HTTP_RATELIMIT_DISABLED` no longer turns off the per-account password limits
- Linking an account to single sign-on ends its password sessions
- Revoking someone else's API token needs every permission the token has, so a member can't cut off the tokens of those who out-rank them
- The station no longer crashes when someone closes a page with live updates at the moment an update is sent
- Pages no longer stop loading after a few visits over plain HTTP, where live streams of earlier pages used up the browser's connections
- Live logs open on the daemon that has the run, also when a runner has several daemons or the station restarted
- Unsaved edits of a task, runner or member survive a reload; before, only an edit made right after the page loaded did
- Switching runners on a task page with an edited script, schedule or variables works, and so does "Set one value"
- Run, runner and notification rule pages ignore a slow response that a newer one has overtaken
- Schedules, dispatches and timeouts are no longer held up to 30 seconds while old runs are being cleaned up
- An organization whose creation failed partway no longer shows in the switcher
- The bulk remove button of members and roles counts only the rows it will remove
- A runner's page shows whether its daemons can run Docker Compose tasks
- The API returns the creation time of a new runner token
- `GET .../runs/{runId}/logs` returns the log of a finished run; once the log was uploaded, it answered with no lines
- Overview lists a service that keeps crashing or exits too soon under what needs attention, and no longer counts it as up
- A run its runner never picked up gives the same reason on Overview and on its own page
- Overview and the run page agree on which runs count as failures, and the run page counts longer failure streaks
- The runner picker of a new task shows each runner's real task count and whether it ever connected
- A task, run, runner, role or member that was deleted says it doesn't exist instead of offering Retry
- A page that fails to load keeps its title
- The runs list no longer cuts off the status on a phone, and phone pages no longer scroll past their end
- The password reset command on the sign-in page is shown in full
- "Auto-scroll" is gone from runs that already finished
- Page content no longer shows above the top bar while scrolling

## [0.1.0] - 2026-12-12

First public release. Station needs RunWisp daemon 1.13.0 or newer.

### Added

#### Scheduling and dispatch

- Cron schedules in the daemon's grammar (optional seconds field, `@daily`, `@every 1h30m`, `L`, `W`, `FRI#3`) with the same DST rules: a time skipped by spring-forward runs once, shifted past the gap, and a time repeated by fall-back runs once
- Manual runs, retries, trigger chains, timeouts and per-task concurrency limits
- Tasks from each host's `runwisp.toml` sync to Station when the daemon connects; tasks created in the dashboard or REST API run on daemons started with `RUNWISP_ALLOW=station-defaults`
- A runner is one token that any number of daemons connect with; each task is load-balanced (one daemon per run, spread across them) or fan-out (every daemon)
- Always-on services, with status combined across the runner's daemons
- Runs for an offline runner wait and dispatch when it reconnects
- An offline runner's page says why: its daemon stopped, its heartbeat was lost, or its token expired or was revoked
- A run crashed because its runner disconnected takes the real outcome if the runner comes back and reports it, and can still be stopped
- `RUNWISP_SCHED_DISCONNECT_GRACE`: how long a disconnected runner has before its runs are marked crashed (default `30s`)
- Tasks are a Script or an HTTP request; a script runs in a container or without one, and switching keeps the script
- Container is greyed out on runners whose daemon has no Docker or Podman
- Docker Compose tasks come from `runwisp.toml` (`[compose.<alias>]`) and can be overridden in Station, not created there
- `POST /api/v1/orgs/{orgId}/runners/{runnerId}/tasks/{task}/dispatch` takes the task's ID or its name on the runner
- Create a task on several runners at once, and run several tasks at once from the tasks list

#### Logs

- Live tail of a run in the browser, and live output of each service instance across its last restarts
- Three log storage modes: `stream` (uploaded every few seconds), `archive` (one upload at the end) and `runner` (read from the runner while it is online); `RUNWISP_LOG_STORAGE_DEFAULT` picks the default
- Search across every run's logs, on the connected runners and in the logs stored on the station
- Daemons upload logs to the address they connected to, so neither `RUNWISP_DASH_URL` nor `RUNWISP_STORAGE_BASE_URL` is needed for them
- `RUNWISP_RETENTION_RUNS`: runs a task keeps when neither it nor its organization sets a limit (default 1000, `0` keeps everything); tasks can also trim by age
- `RUNWISP_STORAGE_ORG_QUOTA`: bytes of logs one organization may store (unset: unlimited)

#### Teams and access

- Organizations, invites, API tokens (`rwapi_...`), and default Owner, Developer, Operator and Viewer roles
- Permissions as a tree: a parent such as `tasks.run` grants everything below it, and a grant can be scoped to one runner or one task. Without `tasks.run.inputs` a run starts with the task's default input values
- First-account setup link logged at boot: in every signup mode, only that link can create the owner account
- Single sign-on with one OpenID Connect provider (`RUNWISP_OIDC_ISSUER`, `RUNWISP_OIDC_CLIENT_ID`, `RUNWISP_OIDC_CLIENT_SECRET`, optional `RUNWISP_OIDC_NAME`, `RUNWISP_OIDC_ALLOWED_DOMAINS`, `RUNWISP_OIDC_SCOPES`); `RUNWISP_OIDC_ONLY=true` turns off password sign-in
- An organization always keeps at least one owner; owners can delete it, and users can delete their own account
- Copy invite link for stations without email

#### Notifications

- Slack, Discord, Telegram, ntfy, Gotify, Pushover, webhooks, email, sendmail (`RUNWISP_NOTIFY_SENDMAIL_PATH`) and an in-app inbox, with routing rules per organization
- Email channels without their own SMTP server send through the station's `RUNWISP_SMTP_*` relay
- `runner.token_expiring` warns 14 days before a runner token that daemons still use expires
- `run.recovered` and `service.recovered` say when a failed task or service works again; the Failures rule includes them and `runner.online`, and an all-clear marks the failures it clears read in the inbox

#### Licensing

- Free with any number of machines and users (Community). A license key (`rwlic_...`) unlocks the audit log, custom roles, permissions given to a single member, and single sign-on through enterprise identity providers (Microsoft Entra ID, ADFS, Okta, Ping Identity, IBM Verify, Oracle, SAP, CyberArk, OneLogin, Cisco Duo). Every other OpenID Connect provider is free
- Audit log (Settings, `GET /api/v1/orgs/{orgId}/audit-events`) of changes and of runs started or stopped by hand, with the actor's IP and CSV export; `RUNWISP_AUDIT_RETENTION` keeps it 90 days by default
- Keys are set on the Station page or in `RUNWISP_LICENSE_KEY`, renewed with the license server once a day and tied to one station; "Move license here" takes a key over from another station. A week without the license server changes nothing, and a station without a key never contacts it
- Free Early Access keys from the Station page. A key works on official Early Access releases for 90 days after each one ships, and updating renews it. A banner warns a month ahead once a newer release is out. If a key lapses nothing stops: the station goes back to Community and the licensed features wait
- A paid license is sized in machines (connected daemons, the 95th percentile of hourly counts over 30 days); going over only shows the operator a notice

#### Operations

- One binary or container; data lives in Postgres and is migrated at boot, and `compose.yml` runs a Postgres alongside the station
- `RUNWISP_DATABASE_URL` (required) and `RUNWISP_DATABASE_MAX_CONNS` (default 32)
- `RUNWISP_DASH_URL` is optional: unset, links in emails and notifications use the address the first account last signed in through
- API reference at `/api-docs/`, and these docs inside the dashboard at `/docs`, readable without signing in
- Connect a runner with Docker: the wizard prefills the station's public address, warns about `localhost`, and helps when the daemon doesn't show up within 30 seconds
- An operator-only Station page with signup, email, sign-in and license status and every organization and user
- `/healthz`, `/readyz`, Prometheus `/metrics` and pprof on a separate ops listener (`RUNWISP_METRICS_ADDR`); the public listener has `/healthz` too, without the version
- A banner for the operator when requests come through a reverse proxy missing from `RUNWISP_HTTP_TRUSTED_PROXIES`
- `station reset-password <email>`, `station healthcheck` and `station --version`
- Update check: release builds ask for the latest release every few hours (the update server sets the interval, at most hourly, six hours when it doesn't say) and the dashboard footer shows when a newer one is out. The request carries an anonymous usage ping; `RUNWISP_CHECK_UPDATES=false` turns both off
- Signed multi-arch images (amd64, arm64) and checksums (cosign), with SBOM and provenance attestations

### Security

- Daemons never send their runner token: they prove they hold it in a handshake that relies only on symmetric cryptography and ML-KEM, and every frame after it is encrypted end to end, so the connection stays private and authenticated even through a TLS-terminating proxy or a forged certificate
- Sessions, API tokens and emailed links (verification, reset, invite) are stored as SHA-256 hashes; runner token keys, notification credentials and webhook headers are encrypted at rest. Changing `RUNWISP_AUTH_SECRET_KEY` invalidates every runner token
- With email enabled, signup doesn't reveal whether an address already has an account
- Per-IP rate limits on the auth and runner routes, keying IPv6 clients by their /64
- Revoking a runner token or deleting a runner closes its daemon connections at once; removing a member revokes their API tokens and their sessions' access to the organization
- Notification channels can't reach `localhost` or private addresses unless `RUNWISP_NOTIFY_ALLOW_PRIVATE` is set
- Stored log archives can't be overwritten through their upload URL
- API tokens of a single sign-on user pause when the provider stops vouching for them for `RUNWISP_OIDC_API_TOKEN_DAYS` (default 30)
- `RUNWISP_AUTH_COOKIE_SECURE=auto` (default) marks the session cookie `Secure` on HTTPS requests, and HTTPS responses carry HSTS
- Password guesses are limited per account, and reset and verification emails per address
- Changing an account's email tells the old address
- Per-organization caps on invites, uploads, live log bandwidth, run updates and queued notifications, so one organization can't starve the others

[Unreleased]: https://github.com/runwisp/station/compare/v0.3.0...main
[0.3.0]: https://github.com/runwisp/station/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/runwisp/station/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/runwisp/station/releases/tag/v0.1.0
