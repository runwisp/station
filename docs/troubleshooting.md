# Troubleshooting

Press Ctrl+F and search for the message you see. Each entry says why it happens and how to fix it.

When the station is down, these pages are down with it. Save this link, which always works:
<https://github.com/runwisp/station/blob/main/docs/troubleshooting.md>

Two logs answer most questions. The daemon is the RunWisp program on each of your servers, and its log
says why a server doesn't connect:

```sh
sudo journalctl -u runwisp -n 50       # binary
docker logs --tail 50 runwisp          # Docker
```

The station's log says why Station itself doesn't work. Run this in the directory with `compose.yml`:

```sh
docker compose logs --tail 50 station
```

With the binary, it's `sudo journalctl -u runwisp-station -n 50`.

## A run failed

That's usually the script and not Station. The end of the run's log says what went wrong. [My run
failed](runs.md#my-run-failed) explains exit codes, and why a script can work in SSH but not here.

## A daemon doesn't connect

The runner stays **Offline**, or the page after **Connect runner** keeps waiting. First check that the
server can reach the station at all. Run this on the server, with your station's address:

```sh
curl https://station.example.com/healthz
```

If the answer contains `"status":"ok"`, the network is fine. If not, look for a firewall, a wrong DNS
name or a missing certificate. In both cases, the daemon's log has the reason:

| The daemon's log says | Why, and what to do |
| --- | --- |
| `insecure http:// station URL rejected` | The daemon doesn't send its token over an unencrypted connection. Set up [HTTPS](reverse-proxy.md). On a network you trust, set `RUNWISP_STATION_ALLOW_INSECURE=true` for the daemon. |
| `connection refused` | Nothing listens at that address. Check `RUNWISP_STATION_URL`. If it contains `localhost` and the daemon runs in Docker, that means its own container. Use the machine's address. |
| `no such host` | The name in `RUNWISP_STATION_URL` has a typing error, or DNS doesn't know it yet. |
| `i/o timeout` | A firewall between the server and the station drops the connection. |
| `RUNWISP_STATION_TOKEN is required` | The token is missing. Copy the whole install command from **Connect runner** again. |
| `is not a runner token` | The value isn't a token from a runner's page. A token starts with `rwrun_`. |
| `runner token rejected: unknown_token` | The token has a typing error, or belongs to another station. [Make a new one](runners.md#runner-tokens). |
| `runner token rejected: expired` | Tokens are valid for a limited time. [Make a new one](runners.md#runner-tokens). |
| `code=protocol_error` | The daemon is older than 1.13.0 and can't talk to Station. Upgrade it. |

After changing something, restart the daemon. When it works, its log says `station session started`, and
the runner turns **Online**.

One special case: with rootless Podman, a container can't reach its own machine by the machine's
address. If the daemon runs next to the station like that, use `http://host.containers.internal:8787` as
the station's address.

## A server goes offline again and again

The daemon connects and is thrown out after a short time. Usually there's a proxy in front of the
station that closes connections which seem idle, or doesn't pass on WebSockets, the kind of connection the
daemon uses.

Compare your proxy's settings with the examples in [HTTPS](reverse-proxy.md#with-your-own-proxy). nginx
in particular needs the `Upgrade` and `Connection` lines and `proxy_read_timeout 1h`.

If you can't change the proxy, set `RUNWISP_HUB_HEARTBEAT_INTERVAL` on the station to less than the
time after which the proxy closes idle connections, for example `5s`. The daemon then sends something that
often. See [Set a variable](configuration.md#set-a-variable).

## The runner says "runwisp.toml only"

The server is connected, but its daemon refuses tasks made in Station. It only runs the tasks in its own
file, [`runwisp.toml`](runwisp-toml.md). Somebody may have wanted it that way, so ask first.

To allow Station's tasks, set `RUNWISP_ALLOW=station-defaults` for the daemon and restart it. The install
command from **Connect runner** already contains this line. [What Station may do on the
server](connect.md#what-station-may-do-on-the-server) explains the choices.

## Runs stay queued

Open the run. The page says what it's waiting for:

| The page says | Why, and what to do |
| --- | --- |
| **Waiting for runner** | The server isn't connected. The run starts when it's back. See [A daemon doesn't connect](#a-daemon-doesnt-connect). |
| **Waiting for a free slot** | An earlier run of the task is still going, or the server has reached its limit. If the earlier run hangs, open it and click **Stop**, and give the task a [timeout](tasks.md#timeout). Otherwise raise [Max concurrent runs](tasks.md#concurrency) or the [runner's limit](runners.md#limit-how-much-runs-at-once). |

## A scheduled run is missing

[It didn't run](schedules.md#it-didnt-run) goes through the reasons, such as a wrong time zone or a disabled
task.

If the run is there with the status **Skipped**, the task's queue was full, because its earlier runs take
longer than the time between them. Make the script faster, run it less often, or raise
[Max queue size](tasks.md#concurrency). The notification for this is called "Run skipped (queue full)".

If the station was down at that time, the task runs once when it's back, unless you chose otherwise under
[On missed ticks](schedules.md#missed-ticks).

## A run's output is missing or cut off

The daemon uploads what a script prints to the station. If the run's page says that the log couldn't be
loaded, or the end is missing, the upload didn't work. The daemon keeps the log and tries again.

"The log is kept on the runner that ran this, which is offline" means that the task is set to [keep its
logs on the server](runs.md#where-logs-are-kept). Get the server back online to read it.

In other cases, look in the daemon's log for lines with `log archive` or `log chunk`. They contain one of
these:

| The daemon's log contains | Why, and what to do |
| --- | --- |
| `413` | Your proxy doesn't accept large uploads. With nginx, set `client_max_body_size 1g;`. |
| An address with `http://` or `127.0.0.1:8787` | The station doesn't know its real address, because it doesn't trust your proxy or the proxy changes the `Host` header. See [With your own proxy](reverse-proxy.md#with-your-own-proxy). |
| `timeout`, always after about a minute | Your proxy cuts long uploads off. With Traefik, set `readTimeout: 0` as in the [example](reverse-proxy.md#traefik). |
| `403` | The upload link has expired. Check that the clocks of the server and the station are right. |
| `507` | The organization has used up its space for logs. Delete old runs, keep [fewer runs](runs.md#retention), or raise `RUNWISP_STORAGE_ORG_QUOTA`. |

If the script printed nothing at all, look into the script. Many people send the output to a file with
`>> /var/log/...`. Take that out, and the output goes to Station.

## "Container" is grayed out

You're editing a task and can't choose **Container**. Station can only start containers on a server where the
daemon can use Docker or Podman. The reason is shown below the grayed out choice.

- If the daemon was installed as a binary, install Docker on the server and restart the daemon.
- If the daemon runs in Docker, it needs access to Docker on its host. The command from **Connect runner** has
  the line for it, `-v /var/run/docker.sock:/var/run/docker.sock`, and the image
  `runwisp/runwisp:latest-docker`. Remove the container and run the command again.

You can also choose **Without a container**. The script then runs directly on the server.

## No notification arrives

[When nothing arrives](notifications.md#when-nothing-arrives) goes through channels and rules. For email, see
[When no mail arrives](email.md#when-no-mail-arrives).

## You can't sign in

| What happened | Where to look |
| --- | --- |
| You forgot the password | [Lost password](sign-in.md#lost-password) |
| Your phone with the codes is gone | [Lost phone](sign-in.md#lost-phone) |
| Codes from the app are refused | [If a code is refused](sign-in.md#if-a-code-is-refused) |
| Your company's sign-in is down | [Locked out](single-sign-on.md#locked-out) |
| Station wants you to confirm your email, but no mail comes | [Confirmed addresses](email.md#confirmed-addresses) |
| You installed Station and don't have the setup link | It's written to the log at every start until the first account exists. Run `docker compose restart station`, then `docker compose logs station \| grep setup=`. |

## You sign in and land on the sign-in page again

The browser didn't keep the session. This happens when `RUNWISP_AUTH_COOKIE_SECURE` is `true` and you open the
station with `http://`. Browsers then throw the session away. Open it with `https://`, or remove that variable.

It can also happen when `RUNWISP_AUTH_COOKIE_DOMAIN` is set to another domain than the one you open.

## "Your reverse proxy isn't trusted"

The dashboard shows this banner to the operator when requests come through a proxy the station doesn't know.
The station then takes every visitor for the proxy, and may think that people use `http://`. The banner contains the
address to trust. Add it to `.env`:

```sh
RUNWISP_HTTP_TRUSTED_PROXIES=172.18.0.1
```

Then run `docker compose up -d`. More about this in [With your own proxy](reverse-proxy.md#with-your-own-proxy).

## The station doesn't start

Look at the station's log, as shown at the top of this page. The last lines have the reason:

| The station's log says | Why, and what to do |
| --- | --- |
| `set RUNWISP_AUTH_SECRET_KEY in .env` | Printed by Docker Compose. `.env` is missing, or you're in another directory. If the station ever ran, find the old `.env`. For a new one, see [Install](install.md#docker-compose). |
| `RUNWISP_AUTH_SECRET_KEY must be at least 32 bytes` | The key is too short. Make one with `openssl rand -hex 32`. |
| `RUNWISP_DATABASE_URL is required` | The database address isn't set. |
| `waiting for the database` | Postgres doesn't answer. The station tries for two minutes. The rest of the line says why, for example `connection refused` when Postgres isn't running. Check it with `docker compose ps` and `docker compose logs postgres`. |
| `Postgres refused the password` | See [below](#postgres-refuses-the-password). |
| `the database has collation` | The database was created with other language settings than Station needs, and they can't be changed. Create it again as described in [Postgres requirements](install.md#postgres-requirements). |
| `another station holds the instance lease` | A station that was using this database stopped a moment ago, or is still running. Wait up to 40 seconds. |
| `is running against this database` | Two stations use the same database. Stop one. Both would run every task. |
| `RUNWISP_SMTP_FROM is empty` | Add `RUNWISP_SMTP_FROM`, the [sender's address](email.md#set-it-up). |

If the log shows nothing wrong but the page doesn't open, try `curl http://localhost:8787/healthz` on the
station's machine. If that works, the problem is the firewall or the [HTTPS proxy](reverse-proxy.md).

### Postgres refuses the password

Postgres takes `RUNWISP_DB_PASSWORD` from `.env` only once, when it creates the database. If you changed it
later, the database still has the old password. Put the old one back into `.env` and run `docker compose up -d`.

If you don't have the old password, give the database the one that's in `.env` now:

```sh
docker compose exec postgres psql -U station -c "ALTER USER station PASSWORD 'the password from .env'"
docker compose up -d
```

## A setting has no effect

You added a variable to `.env`, and nothing changed. Most variables have to be in `compose.yml`, and the station
only reads them when it starts. [Set a variable](configuration.md#set-a-variable) shows how.

## Limits

These are the most you can have. Going over one is refused with a message.

| What | Limit |
| --- | --- |
| Runners in an organization | 5,000 |
| Tasks in an organization, including deleted ones you can still restore | 20,000 |
| Members, including open invites | 10,000 |
| Schedules of one task | 100 |
| Triggers of one task | 100 |
| Valid tokens of one runner | 100 |
| Notification channels | 200 |
| Notification rules | 200 |
| Roles | 100 |
| API tokens | 500 |
| Check-ins | 1,000, each with up to 1,000 machines |
| Size of a script | 256 KiB |
| All environment variables of a task | 64 KiB |
| Description of a task | 16 KiB |
| Log of one run on the station | 1 GiB |

Two things to know about restarts of the station: if you click **Run now** in the very second it restarts, the run can
get lost, and so can a notification it was trying to send again. Scheduled runs are safe. And there can be only one
station for each database, so you can't run a second one as a spare.
