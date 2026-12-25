# Install

RunWisp Station is the web dashboard and scheduler you install once, for all your servers.
This page has the three ways to install it. If this is your first time, follow the [Quick
start](getting-started.md) instead: it uses the first way and continues to a working task and
alert.

![Browsers and API clients reach Station over HTTPS. The daemons on web-01, web-02 and db-01 connect to it over a WebSocket. Station keeps tasks, runs and settings in Postgres, and the logs in files.](images/overview.svg)

An installation has three parts:

1. The station itself, one program. It serves the dashboard and accepts the connections from
   your servers, both on port 8787.
2. A Postgres database for accounts, tasks, schedules and results.
3. A directory for logs, the output of your scripts.

A small VM is enough to begin with. It runs on Linux, on amd64 and arm64. Your servers must be
able to reach it, so don't put it on a laptop.

| Way | Take it when |
| --- | --- |
| [Docker Compose](#docker-compose) | You have Docker, or you're not sure. It brings its own Postgres and can get an HTTPS certificate. |
| [One container](#container-with-your-own-postgres) | You already run a Postgres server and want to use that. |
| [Binary with systemd](#binary-with-systemd) | You don't want Docker on the machine. You need a Postgres server. |

## Docker Compose

```sh
mkdir runwisp-station && cd runwisp-station
curl -fsSLO https://raw.githubusercontent.com/runwisp/station/main/compose.yml
grep -qs '^RUNWISP_AUTH_SECRET_KEY=' .env || echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" >> .env
grep -qs '^RUNWISP_DB_PASSWORD=' .env || echo "RUNWISP_DB_PASSWORD=$(openssl rand -hex 24)" >> .env
docker compose up -d
docker compose logs station | grep setup=
```

`.env` holds two values, and you need both for as long as the station lives:

- `RUNWISP_AUTH_SECRET_KEY` signs links and encrypts stored passwords, like those of your
  notification channels.
- `RUNWISP_DB_PASSWORD` is for the Postgres container. Postgres takes it when it creates the
  database, so changing it here later locks the station out. The `grep` lines add each value
  only if it's missing, so you can safely run them again.

The last command prints the setup link. Continue at [First account](#first-account).

To change a setting, see [Set a variable](configuration.md#set-a-variable). Only a few can go
in `.env`, the rest belong in `compose.yml`. Run `docker compose up -d` after a change.

With Podman, use `podman-compose` in place of `docker compose`.

## Container with your own Postgres

1. Create the database, see [Postgres requirements](#postgres-requirements).
2. Write the settings to a file. Replace the database address and password with yours:

   ```sh
   echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" > station.env
   echo "RUNWISP_DATABASE_URL=postgres://station:secret@db.internal/station" >> station.env
   chmod 600 station.env
   ```

   Keep this file with your backups. A station restored with another secret key can't read some
   of its data.
3. Start the station and get its setup link:

   ```sh
   docker run -d --name runwisp-station --restart=unless-stopped \
     --env-file station.env -p 8787:8787 -v station-data:/data \
     docker.io/runwisp/station:0
   docker logs runwisp-station 2>&1 | grep setup=
   ```

`:0` is the newest release before 1.0. The volume `station-data` holds the logs. If Postgres
runs on this same machine, `localhost` in the database address won't work, because inside a
container it means the container. Use the machine's own address.

No setup link? `docker logs runwisp-station` shows why the station stopped. Most often it can't
reach the database, or the database has the wrong collation.

Continue at [First account](#first-account).

## Binary with systemd

1. Create the database, see [Postgres requirements](#postgres-requirements).
2. Download the [latest release](https://github.com/runwisp/station/releases/latest), check it
   and install it. Set `VERSION` to the newest one from that page:

   ```sh
   VERSION=v0.2.0
   ARCH=amd64   # or arm64
   URL=https://github.com/runwisp/station/releases/download/$VERSION
   curl -fsSLO "$URL/runwisp-station-$VERSION-linux-$ARCH"
   curl -fsSLO "$URL/SHA256SUMS"
   sha256sum -c --ignore-missing SHA256SUMS
   sudo install -m 755 "runwisp-station-$VERSION-linux-$ARCH" /usr/local/bin/station
   ```

3. Create a user without a login for the station, and a file with the settings that only root
   can read. Replace the database address and password with yours:

   ```sh
   sudo useradd --system --no-create-home --shell /usr/sbin/nologin runwisp-station
   sudo install -m 600 /dev/null /etc/runwisp-station.env
   sudo tee /etc/runwisp-station.env >/dev/null <<ENV
   RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)
   RUNWISP_DATABASE_URL=postgres://station:secret@db.internal/station
   RUNWISP_DATA_DIR=/var/lib/runwisp-station
   ENV
   ```

   Do this once. A new secret key would make some stored data unreadable.
4. Create `/etc/systemd/system/runwisp-station.service`, so that the station starts on boot:

   ```ini
   [Unit]
   Description=RunWisp Station
   Wants=network-online.target
   After=network-online.target

   [Service]
   User=runwisp-station
   EnvironmentFile=/etc/runwisp-station.env
   StateDirectory=runwisp-station
   ExecStart=/usr/local/bin/station
   Restart=on-failure

   [Install]
   WantedBy=multi-user.target
   ```

   `StateDirectory` creates `/var/lib/runwisp-station`, where the logs go.
5. Start it and get the setup link:

   ```sh
   sudo systemctl daemon-reload
   sudo systemctl enable --now runwisp-station
   sudo journalctl -u runwisp-station | grep setup=
   ```

To change a setting, edit `/etc/runwisp-station.env` and run `sudo systemctl restart
runwisp-station`. To upgrade, [back up](backups.md), replace the binary as in step 2, and
restart the same way.

## First account

If the station can be reached from the internet, set up [HTTPS](reverse-proxy.md) first, so that
your password travels encrypted.

A new station has no users. Until the first one signs up, it writes a setup link to its log each
time it starts:

```
http://localhost:8787/signup?setup=k3VtQm8ZsR1w
```

Only somebody with this link can create the first account, so a station that's already on the
internet is safe from strangers.

If there's no link yet, the station is still starting. Wait ten seconds and look again.

Open the link. If your browser is on another machine, open `http://<the station's
address>:8787`, or your `https://` address if you've set up HTTPS, and paste the whole link into **Setup link or code**.

![The page "Finish setting up this station" with the setup link in the field "Setup link or code" and the button Continue](images/setup-link.webp)

Sign up, then give your organization a name. The first account is the station's operator. Only
it sees **Station** in the sidebar, with the license and a list of all organizations and users.
Everybody else needs [an invitation](access.md#inviting-people).

If you install with a script, set `RUNWISP_SETUP_TOKEN` to a long random value yourself. The link
is then `/signup?setup=<that value>`.

## Check that it works

```sh
curl http://localhost:8787/healthz
```

A running station answers with `"status":"ok"`. Try the same from one of your servers, with the
station's address instead of `localhost`. If that works, the server can be
[connected](connect.md).

## Postgres requirements

Station is tested with Postgres 18. Docker Compose sets all of this up for you. On your own
server, run this as a superuser, for example in `sudo -u postgres psql`:

```sql
CREATE ROLE station LOGIN PASSWORD 'secret';
CREATE DATABASE station OWNER station TEMPLATE template0 LOCALE 'C' ENCODING 'UTF8';
```

- The `C` locale and UTF-8 are required, and can't be changed later. Station relies on the way
  they sort text, and refuses to start on a database without them.
- Station creates its tables at the first start and updates them after an upgrade.
- It opens up to 40 connections. Leave room for them in Postgres's `max_connections`, or lower
  `RUNWISP_DATABASE_MAX_CONNS`.
- Use a database for one station only. A second station on the same database refuses to start,
  because both would run every task.

## Commands

If somebody is [locked out](sign-in.md) and email isn't set up, you can help from the shell of the
station's machine. `station reset-password` sets a new random password and prints it.
`station reset-two-factor` turns off two-factor sign-in, for a lost phone, and `station set-operator`
[hands the operator role on](access.md#when-the-stations-operator-leaves). They work whether the station is running or not:

```sh
# Docker Compose
docker compose exec station /station reset-password alex@example.com

# One container
docker exec runwisp-station /station reset-password alex@example.com

# Binary
sudo systemd-run --pipe --wait -p EnvironmentFile=/etc/runwisp-station.env \
  /usr/local/bin/station reset-password alex@example.com
```

## Next

1. Set up [HTTPS](reverse-proxy.md), unless only a network you trust can reach the station.
2. [Connect a server](connect.md).
3. Set up [backups](backups.md).
