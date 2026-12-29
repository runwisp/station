# Environment variables

The dashboard has the settings of your organization, such as notification rules and how
long runs are kept. Settings of the station itself, such as its mail server, are
environment variables. You set them where you installed the station, and it reads them
once, when it starts. This page explains how to set one and lists them all.

A new installation needs none of them changed. Most people set one or two of these:

| You want to | Variables |
| --- | --- |
| Send invites and password resets by email | `RUNWISP_SMTP_...`, see [Email](email.md) |
| Put the station behind your own HTTPS proxy | `RUNWISP_HTTP_TRUSTED_PROXIES`, see [HTTPS](reverse-proxy.md) |
| Sign in with company accounts | `RUNWISP_OIDC_...`, see [Single sign-on](single-sign-on.md) |
| Send alerts to a Gotify or ntfy server on your own network | [`RUNWISP_NOTIFY_ALLOW_PRIVATE`](#notifications) |
| Let anyone create an account, or nobody | [`RUNWISP_SIGNUP_MODE`](#accounts-and-sign-in) |

The **Station** page in the dashboard shows whether email, sign-up and single sign-on
are set up. Only the operator sees it, the person who created the first account. If that person is
gone, see [When the station's operator leaves](access.md#when-the-stations-operator-leaves).

## Set a variable

### With Docker Compose

Open `compose.yml` in the directory where you installed the station. Under `station:`
there's a list called `environment:`. Add your variable to the end of that list, with the
same indentation as the lines above it. This example sets up email:

```yaml
services:
  station:
    environment:
      # ... the lines that are already there ...
      RUNWISP_SMTP_HOST: smtp.example.com
      RUNWISP_SMTP_USERNAME: station@example.com
      RUNWISP_SMTP_PASSWORD: ${RUNWISP_SMTP_PASSWORD}
      RUNWISP_SMTP_FROM: "RunWisp Station <station@example.com>"
```

`${RUNWISP_SMTP_PASSWORD}` means "take the value from `.env`". That keeps the password
out of `compose.yml`, which you might share or keep in git. Put it in the file `.env` in
the same directory:

```sh
RUNWISP_SMTP_PASSWORD='the password'
```

Then apply the change:

```sh
docker compose up -d
```

Compose restarts the station with the new values. It's back after a few seconds, and
scripts that are running on your servers aren't interrupted. If something is wrong with a
value, the station doesn't start, and `docker compose logs station` says why.

Put quotes around `true`, `false` and values with special characters:
`RUNWISP_NOTIFY_ALLOW_PRIVATE: "true"`.

These few go straight into `.env`, because `compose.yml` already refers to them:

- `RUNWISP_AUTH_SECRET_KEY` and `RUNWISP_DB_PASSWORD`, which you created during the
  installation
- `RUNWISP_DASH_URL`
- `RUNWISP_HTTP_TRUSTED_PROXIES`
- `COMPOSE_PROFILES`, `RUNWISP_DOMAIN` and `RUNWISP_HTTP_PUBLISH`, used for
  [HTTPS](reverse-proxy.md)

Any other variable in `.env` has no effect on its own. If a setting seems to be ignored,
this is the usual reason.

### With a single container

Add the variable as a line `NAME=value` to `station.env`, without quotes. The container
only reads the file when it's created, so remove it and create it again. Your data is in
Postgres and in the volume, and stays:

```sh
docker rm -f runwisp-station
```

Then run the `docker run` command from [Install](install.md#container-with-your-own-postgres)
again.

### With the binary

Add the variable as a line `NAME=value` to `/etc/runwisp-station.env`. Put quotes around a
value with spaces. Then restart the station:

```sh
sudo systemctl restart runwisp-station
```

## How to read the lists

Durations are written like `30s`, `15m` or `168h`. There's no unit for days, so 7 days are
`168h`. "Derived" means that Station makes the value from `RUNWISP_AUTH_SECRET_KEY`.

## The basics

The first two are required. The installation sets them for you.

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_AUTH_SECRET_KEY` | required | Protects stored passwords and signs links. At least 32 characters, made with `openssl rand -hex 32`. Keep it for good: [changing it](backups.md#changing-the-auth-secret) makes some data unreadable. |
| `RUNWISP_DATABASE_URL` | required | Where Postgres is, like `postgres://station:secret@db/station`. |
| `RUNWISP_DASH_URL` | | The address people open, like `https://station.example.com`. It's used for links in emails and notifications. If you leave it empty, Station uses the address the operator last signed in at. Set it if the address has changed or the operator has left. |
| `RUNWISP_LICENSE_KEY` | | The [license key](license-key.md), if you don't want to enter it on the **Station** page. This one wins. |
| `RUNWISP_CHECK_UPDATES` | `true` | Look for new releases. [This is what's sent](monitoring.md#update-check). |
| `RUNWISP_LOG_LEVEL` | `info` | How much the station writes to its own log: `debug`, `info`, `warn` or `error`. |
| `RUNWISP_LOG_FORMAT` | `text` | `json` is easier for log collectors. |

## Accounts and sign-in

`RUNWISP_SIGNUP_MODE` decides [who can create an account](sign-in.md#who-can-sign-up):

- `invite-only`: people with an invite. This is what `auto` means.
- `open`: everyone who can reach the station.
- `disabled`: nobody, not even with an invite.

Changing it later keeps the accounts that exist.

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_SIGNUP_MODE` | `auto` | Who can create an account, see above. |
| `RUNWISP_ORGS_PER_USER` | `1` | How many organizations one account may create. `0` is no limit. |
| `RUNWISP_REQUIRE_EMAIL_VERIFICATION` | `auto` | Whether people must confirm their address before they can sign in. `auto` is yes when email is set up. |
| `RUNWISP_AUTH_INVITE_TTL` | `168h` | How long an invite link works. |
| `RUNWISP_AUTH_MAGIC_LINK_TTL` | `15m` | How long a password reset link works. |
| `RUNWISP_SETUP_TOKEN` | derived | The code in the setup link for the first account. Set your own if a script installs the station. It has no effect once an account exists. |
| `RUNWISP_AUTH_COOKIE_SECURE` | `auto` | Whether the browser may send the session cookie only over HTTPS. `auto` follows how you opened the station. `true` makes sign-in over plain `http://` impossible. |

## Email

[Email](email.md) has a walkthrough.

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_SMTP_HOST` | | Your mail server. Empty turns email off. |
| `RUNWISP_SMTP_PORT` | `587` | Its port. |
| `RUNWISP_SMTP_TLS` | | `starttls`, `implicit` or `none`. Empty picks `implicit` for port 465 and `starttls` for any other. |
| `RUNWISP_SMTP_USERNAME` | | Leave it empty if the server needs no sign-in. |
| `RUNWISP_SMTP_PASSWORD` | | The password for it. |
| `RUNWISP_SMTP_FROM` | | The sender, like `RunWisp Station <station@example.com>`. Required when a host is set. |

## Single sign-on

[Single sign-on](single-sign-on.md) has a walkthrough.

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_OIDC_ISSUER` | | The provider's address. Set this one, the ID and the secret together. |
| `RUNWISP_OIDC_CLIENT_ID` | | The ID the provider gave this station. |
| `RUNWISP_OIDC_CLIENT_SECRET` | | The secret that belongs to it. |
| `RUNWISP_OIDC_NAME` | `SSO` | The name on the button: **Sign in with SSO**. |
| `RUNWISP_OIDC_ALLOWED_DOMAINS` | | Only let these email domains in, separated by commas. Empty allows all. |
| `RUNWISP_OIDC_ONLY` | `false` | `true` turns signing in with a password off. |
| `RUNWISP_OIDC_SCOPES` | `openid email profile` | What Station asks the provider for. It has to include `openid`. |
| `RUNWISP_OIDC_API_TOKEN_DAYS` | `30` | A member's API tokens stop working when the provider hasn't confirmed the member for this many days. `0` turns that off. |

## Notifications

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_NOTIFY_ALLOW_PRIVATE` | `false` | `true` lets [channels](channels.md#on-your-own-network) send to addresses on your own network. It's off because everyone who may add a channel could use it to reach internal servers. While it's off, channels also ignore `HTTP_PROXY` and `HTTPS_PROXY`. |
| `RUNWISP_NOTIFY_MAIL_DOMAINS` | | Email domains that [email channels](channels.md#email) may write to, besides the members of the organization. Separated by commas. |
| `RUNWISP_NOTIFY_SENDMAIL_PATH` | | The path of a `sendmail` program. Adds a channel type that sends through it. |
| `RUNWISP_NOTIFY_SECRET_KEY` | derived | A key of its own for the stored credentials of channels, 32 bytes in base64. |

## Logs and storage

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_RETENTION_RUNS` | `1000` | How many runs of each task are [kept](runs.md#retention), unless the task or organization says otherwise. `0` keeps all. |
| `RUNWISP_LOG_STORAGE_DEFAULT` | `stream` | [Where the output of runs is kept](runs.md#where-logs-are-kept), unless the task or organization says otherwise: `stream`, `archive` or `runner`. |
| `RUNWISP_STORAGE_ORG_QUOTA` | | How many bytes of logs one organization may keep. When it's full, new logs are refused until old runs are deleted. Useful if you share the station with other teams. |
| `RUNWISP_AUDIT_RETENTION` | `2160h` | How long the [audit log](access.md#audit-log) goes back. The default is 90 days. `0` keeps everything. An organization can choose longer, never shorter. |
| `RUNWISP_DATA_DIR` | `runwisp-data` | The directory for logs. `compose.yml` sets it to `/data`. |
| `RUNWISP_STORAGE_BASE_URL` | | The address servers upload logs to. Empty is the one they connected to, which is almost always right. |
| `RUNWISP_STORAGE_SECRET` | derived | A key of its own for signing upload links, at least 32 characters. |

## Network

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_HTTP_TRUSTED_PROXIES` | | The addresses of your [HTTPS proxy](reverse-proxy.md), separated by commas: IPs, ranges like `172.16.0.0/12`, or host names. Station believes only these about who the visitor is. `compose.yml` sets the bundled `caddy`. |
| `RUNWISP_HTTP_ADDR` | `:8787` | Where the station listens. `127.0.0.1:8787` accepts only connections from the same machine. |
| `RUNWISP_METRICS_ADDR` | `127.0.0.1:9787` | Where the port for [monitoring](monitoring.md#more-detail-on-a-second-port) listens. |
| `RUNWISP_HTTP_READ_TIMEOUT` | `30s` | How long a request may take to arrive. Logs are exempt. |
| `RUNWISP_HTTP_WRITE_TIMEOUT` | `30s` | How long an answer may take. Logs are exempt. |
| `RUNWISP_HTTP_IDLE_TIMEOUT` | `120s` | When an unused connection is closed. |
| `RUNWISP_HTTP_SHUTDOWN_GRACE` | `15s` | How long open requests may take to finish when the station stops. |
| `RUNWISP_METRICS_READ_TIMEOUT` | `5s` | The same as above for the monitoring port. |
| `RUNWISP_METRICS_SHUTDOWN_GRACE` | `5s` | The same as above for the monitoring port. |
| `RUNWISP_HTTP_RATELIMIT_DISABLED` | `false` | Turns off the limits on requests per address. Only for test setups. |

## Rarely needed

These have defaults that suit almost everyone. The first two matter if you have a proxy
that closes quiet connections after less than 15 seconds and you can't change that.

| Variable | Default | What it does |
| --- | --- | --- |
| `RUNWISP_HUB_HEARTBEAT_INTERVAL` | `15s` | How often each connected server says that it's still there. |
| `RUNWISP_HUB_HEARTBEAT_TIMEOUT` | `45s` | A connection that's silent for this long is closed. |
| `RUNWISP_SCHED_DISCONNECT_GRACE` | `30s` | How long a server may be disconnected before it counts as offline and its running tasks as crashed. |
| `RUNWISP_HUB_STATS_INTERVAL` | `30s` | How often servers report CPU and memory. `0` turns it off. |
| `RUNWISP_HUB_USAGE_HISTORY` | `true` | Whether servers report [what each task used](runners.md#cpu-and-memory-history). `false` turns it off. |
| `RUNWISP_DATABASE_MAX_CONNS` | `32` | Connections to Postgres. Another 8 come on top. |
| `RUNWISP_SCHED_WORKER_CLAIM_MAX` | `1` | How many organizations are scheduled at the same time. Raise it if you have many busy ones. |
| `RUNWISP_HUB_CONNECTION_TTL` | `90s` | When a silent connection leaves the list of live ones. At least twice the heartbeat timeout. |
| `RUNWISP_HUB_HELLO_TIMEOUT` | `10s` | How long a connecting server has to introduce itself. |
| `RUNWISP_HUB_AUTH_TIMEOUT` | `5s` | How long checking its token may take. |
| `RUNWISP_HUB_COMMAND_TIMEOUT` | `30s` | How long the station waits for a server to answer a command. |
| `RUNWISP_HUB_CMD_ACK_WAIT` | `30s` | When a start or stop that didn't arrive is sent again. |
| `RUNWISP_HUB_SEND_BUFFER_SIZE` | `64` | Messages waiting to be sent per connection. |
| `RUNWISP_HUB_MAX_FRAME_BYTES` | `4194304` | The largest message, in bytes. At least `1048576`. |
| `RUNWISP_HUB_WATCHDOG_INTERVAL` | `2s` | How often connections are checked for silence. |
| `RUNWISP_AUTH_COOKIE_NAME` | `runwisp_session` | Change it if two stations share a cookie domain. |
| `RUNWISP_AUTH_COOKIE_DOMAIN` | | The domain the cookie is valid for. Empty is only the station's own address. |
| `RUNWISP_LICENSE_SERVER` | `https://license.runwisp.com` | Where license keys are checked. |
| `NO_COLOR` | | Any value turns off colors in the station's log. The container image sets it. |

## Ports and files

You need these for firewalls, proxies and backups.

| Where | What it is |
| --- | --- |
| Port 8787 | Everything people and servers use: the dashboard, the API, the connections of your servers and their log uploads. |
| Port 9787 | For monitoring. Only open inside the container, or on the machine itself with the binary. |
| Postgres | Everything except the logs. |
| `blobs` in `RUNWISP_DATA_DIR` | The logs, one compressed file for each run. |

The container runs as user 65532. If you mount a directory of the host at `/data` in place
of the volume, give it to that user, or the station can't write logs:

```sh
sudo chown 65532:65532 /srv/station
```
