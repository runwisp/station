# Configuration

Station is configured with environment variables only. With the bundled
`compose.yml`, put them in `.env` or under the station's `environment:`, then
`docker compose up -d` to apply. Every change needs a restart.

Two are required: `RUNWISP_AUTH_SECRET_KEY` and `RUNWISP_DATABASE_URL`.
Durations take Go syntax (`30s`, `15m`, `168h`).

## Ports and files

| | |
| --- | --- |
| `:8787` | Public listener: dashboard, REST API, live event streams, daemon WebSocket (`/api/v1/runner/ws`), log uploads (`/_obj/...`). |
| `127.0.0.1:9787` | Ops listener: `/healthz`, `/readyz`, `/metrics`, `/debug/pprof/`. See [Monitoring](monitoring.md). |
| Postgres | Everything except log files. See [Postgres requirements](backups.md#postgres-requirements). |
| `RUNWISP_DATA_DIR/blobs/` | Log archives, one gzip file per run (`<org>/<yyyy-mm>/<run>.log.gz`). |

The container runs as uid 65532. A host directory mounted at `/data` instead
of the volume must be owned by that uid
(`chown 65532:65532 /srv/station`), or the station can't write logs.

## Core

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_AUTH_SECRET_KEY` | required | At least 32 bytes (`openssl rand -hex 32`). Signs email links; the notification and log URL keys are derived from it unless set. See [Rotating the auth secret](backups.md#rotating-the-auth-secret). |
| `RUNWISP_DATABASE_URL` | required | Postgres URL, e.g. `postgres://station:secret@db.internal/station`. |
| `RUNWISP_DATABASE_MAX_CONNS` | `32` | Connections for organization data. The platform pool adds 8. |
| `RUNWISP_DASH_URL` | | Public dashboard origin (`https://station.example.com`) for links in emails and notifications. Unset, the station uses the address the instance operator last signed in through. Daemons don't need it. |
| `RUNWISP_LOG_FORMAT` | `text` | `text` or `json`. |
| `RUNWISP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `NO_COLOR` | | Any value turns off colors in `text` logs. Set in the container image. |
| `RUNWISP_CHECK_UPDATES` | `true` | Check for a newer release, sending an anonymous usage ping. See [Update check](monitoring.md#update-check). |
| `RUNWISP_LICENSE_KEY` | | License key; overrides the one set on the Station page. See [License key](administration.md#license-key). |
| `RUNWISP_LICENSE_SERVER` | `https://license.runwisp.com` | Where license keys are renewed. |

## HTTP

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_HTTP_ADDR` | `:8787` | Public listener address. |
| `RUNWISP_HTTP_TRUSTED_PROXIES` | | Comma-separated IPs, CIDRs or hostnames whose `X-Forwarded-*` headers are believed. A hostname (a proxy container such as `caddy` on the compose network) is looked up again at most every 10 seconds; one that doesn't resolve trusts nothing. `compose.yml` sets `caddy`. See [Reverse proxy](reverse-proxy.md). |
| `RUNWISP_HTTP_READ_TIMEOUT` | `30s` | Log uploads and downloads are exempt. |
| `RUNWISP_HTTP_WRITE_TIMEOUT` | `30s` | Log uploads and downloads are exempt. |
| `RUNWISP_HTTP_IDLE_TIMEOUT` | `120s` | |
| `RUNWISP_HTTP_SHUTDOWN_GRACE` | `15s` | How long open requests get to finish on shutdown. |
| `RUNWISP_HTTP_RATELIMIT_DISABLED` | `false` | Turns off per-IP limits on sign-in and runner routes (per-account password limits stay on). For test setups only. |
| `RUNWISP_METRICS_ADDR` | `127.0.0.1:9787` | Ops listener address. Empty turns it off. |
| `RUNWISP_METRICS_READ_TIMEOUT` | `5s` | |
| `RUNWISP_METRICS_SHUTDOWN_GRACE` | `5s` | |

## Logs and storage

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_DATA_DIR` | `runwisp-data` | Log archives go under `<dir>/blobs`. Relative to the working directory; `compose.yml` sets `/data`. |
| `RUNWISP_LOG_STORAGE_DEFAULT` | `stream` | Where run logs go when neither the task nor the organization picks: `stream`, `archive` or `runner`. See [Where logs are kept](runs.md#where-logs-are-kept). |
| `RUNWISP_STORAGE_ORG_QUOTA` | | Bytes of logs one organization may keep. Unset or `0` is unlimited. Past it, uploads fail with `507` until retention frees space. Set it when organizations you don't run share the station. |
| `RUNWISP_STORAGE_BASE_URL` | | Base URL daemons upload logs to. Unset, each daemon uploads to the address it connected to, which is right almost always. |
| `RUNWISP_STORAGE_SECRET` | derived | Signing key for log URLs, at least 32 bytes. |
| `RUNWISP_RETENTION_RUNS` | `1000` | Runs a task keeps unless the task or organization sets its own. `0` keeps everything. See [Retention](runs.md#retention). |
| `RUNWISP_AUDIT_RETENTION` | `2160h` | How long audit events are kept (90 days). `0` keeps everything. Organizations can only lengthen it. |

## Accounts and sign-in

See [Email and single sign-on](sign-in.md).

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_SIGNUP_MODE` | `auto` | `open`, `invite-only` or `disabled`. `auto` is `invite-only`. |
| `RUNWISP_SETUP_TOKEN` | | Fixes the token in the first account's setup link, for scripted installs (`setupToken` in the signup request). Empty derives one from `RUNWISP_AUTH_SECRET_KEY`, so the link stays the same across restarts. Ignored once an account exists. |
| `RUNWISP_ORGS_PER_USER` | `1` | Organizations one account may create. `0` is no cap. |
| `RUNWISP_REQUIRE_EMAIL_VERIFICATION` | `auto` | `true`, `false`, or `auto` (on when SMTP is configured). |
| `RUNWISP_AUTH_COOKIE_SECURE` | `auto` | Mark the session cookie `Secure`: `auto` when the request came over HTTPS, or `true`/`false` always. |
| `RUNWISP_AUTH_COOKIE_NAME` | `runwisp_session` | |
| `RUNWISP_AUTH_COOKIE_DOMAIN` | | |
| `RUNWISP_AUTH_MAGIC_LINK_TTL` | `15m` | Password reset links. Email verification links last 48 hours. |
| `RUNWISP_AUTH_INVITE_TTL` | `168h` | Invite links. |

### Email

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_SMTP_HOST` | | Empty turns email off. |
| `RUNWISP_SMTP_PORT` | `587` | |
| `RUNWISP_SMTP_TLS` | | `starttls`, `implicit` or `none`. Empty: `implicit` on port 465, `starttls` elsewhere. |
| `RUNWISP_SMTP_USERNAME`, `RUNWISP_SMTP_PASSWORD` | | Empty username skips authentication. |
| `RUNWISP_SMTP_FROM` | | Sender address, with or without a name: `RunWisp Station <station@example.com>`. Required with `RUNWISP_SMTP_HOST`. |

### Single sign-on

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_OIDC_ISSUER`, `RUNWISP_OIDC_CLIENT_ID`, `RUNWISP_OIDC_CLIENT_SECRET` | | All three or none. |
| `RUNWISP_OIDC_NAME` | `SSO` | Button label: "Sign in with *name*". |
| `RUNWISP_OIDC_ALLOWED_DOMAINS` | | Comma-separated email domains allowed in. Empty allows any. |
| `RUNWISP_OIDC_SCOPES` | `openid email profile` | Must include `openid`. |
| `RUNWISP_OIDC_ONLY` | `false` | Turn password sign-in and signup off. |
| `RUNWISP_OIDC_API_TOKEN_DAYS` | `30` | API tokens of a linked user stop this many days after the provider last vouched for them. `0` turns it off. |

## Notifications

See [Notifications](notifications.md).

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_NOTIFY_ALLOW_PRIVATE` | `false` | Let channels reach loopback, private and link-local addresses (a LAN ntfy or Gotify). Off, because any org admin can type a channel URL. While off, channels also ignore `HTTP_PROXY`/`HTTPS_PROXY`. |
| `RUNWISP_NOTIFY_MAIL_DOMAINS` | | Extra domains that email channels sending through the station's own mail may reach. Members' verified addresses are always allowed. |
| `RUNWISP_NOTIFY_SENDMAIL_PATH` | | Path to a sendmail binary. Enables the sendmail channel. |
| `RUNWISP_NOTIFY_SECRET_KEY` | derived | Base64 32-byte key encrypting channel credentials. |

## Daemon connections

The defaults suit almost everyone. Change the heartbeat only to get under a
proxy's idle timeout you can't raise.

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_HUB_HEARTBEAT_INTERVAL` | `15s` | How often daemons ping. Sent to each daemon when it connects. |
| `RUNWISP_HUB_HEARTBEAT_TIMEOUT` | `45s` | A connection silent for this long is closed. |
| `RUNWISP_HUB_STATS_INTERVAL` | `30s` | How often daemons report CPU and memory. `0` turns it off. |
| `RUNWISP_HUB_CONNECTION_TTL` | `90s` | A connection with no heartbeat for this long leaves the live list. At least twice the heartbeat timeout. |
| `RUNWISP_HUB_HELLO_TIMEOUT` | `10s` | Time a connecting daemon has to introduce itself. |
| `RUNWISP_HUB_AUTH_TIMEOUT` | `5s` | Time the token check may take. |
| `RUNWISP_HUB_COMMAND_TIMEOUT` | `30s` | How long the station waits for a daemon to answer a command. |
| `RUNWISP_HUB_CMD_ACK_WAIT` | `30s` | Delay before an undelivered run or stop command is sent again. |
| `RUNWISP_HUB_SEND_BUFFER_SIZE` | `64` | Messages queued per connection. |
| `RUNWISP_HUB_MAX_FRAME_BYTES` | `4194304` | Largest message either side may send. At least `1048576`. |
| `RUNWISP_HUB_WATCHDOG_INTERVAL` | `2s` | How often idle connections are checked. |

## Scheduler

| Variable | Default | |
| --- | --- | --- |
| `RUNWISP_SCHED_DISCONNECT_GRACE` | `30s` | How long a disconnected daemon has to come back before its running runs are marked crashed and its runner goes offline. `0` does it at once. |
| `RUNWISP_SCHED_WORKER_CLAIM_MAX` | `1` | Organizations scheduled in parallel. Raise it on a busy station with many organizations so one slow organization doesn't hold up the rest. |
