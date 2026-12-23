# Runners and daemons

A runner is a name and a token. A daemon is the RunWisp process on a
machine; it connects to Station with a runner's token and runs that runner's
tasks. One runner can have any number of daemons.

Two layouts work, and you can mix them:

1. One runner per machine (`web-01`, `db-01`). Each machine has its own token
   and its own task list. The New task form can create the same task on
   several runners at once.
2. One runner for a group (`web`). Every web server joins with the same
   token, and each task decides whether a run goes to one of them or to all
   of them (see [below](#load-balanced-and-fan-out)). A machine that joins
   later gets the runner's tasks too, so use this layout for "every web
   server, including future ones".

A task with the same name on several runners shows as one task, with one
page for all of them; see
[Tasks](tasks.md#one-task-on-several-runners).

A host can join a shared runner and keep its own one too: run a second daemon
container with the other token.

## Connecting a machine

**Runners → Connect runner** creates the runner, mints its token and shows
the command to run on the machine, with the URL and token filled in. It turns
green once the daemon connects. The daemon must be 1.13.0 or newer.

Docker:

```sh
docker run -d \
  --name runwisp \
  --restart=unless-stopped \
  --pull=always \
  -e RUNWISP_STATION_URL=https://station.example.com \
  -e RUNWISP_STATION_TOKEN=rwrun_... \
  -e RUNWISP_ALLOW=station-defaults \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v runwisp-data:/var/lib/runwisp \
  runwisp/runwisp:latest-docker station
```

Docker Compose:

```yaml
services:
  runwisp:
    image: runwisp/runwisp:latest-docker
    command: station
    restart: unless-stopped
    environment:
      RUNWISP_STATION_URL: https://station.example.com
      RUNWISP_STATION_TOKEN: rwrun_...
      RUNWISP_ALLOW: station-defaults
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - runwisp-data:/var/lib/runwisp
volumes:
  runwisp-data:
```

Binary, as a systemd service that starts on boot:

```sh
curl -fsSL https://get.runwisp.com | sudo sh
sudo RUNWISP_STATION_URL=https://station.example.com \
  RUNWISP_STATION_TOKEN=rwrun_... \
  RUNWISP_ALLOW=station-defaults \
  /usr/local/bin/runwisp service install --station
```

### What the settings mean

| | |
| --- | --- |
| `RUNWISP_STATION_URL` | The station's address as the machine sees it, `https://...` (not `wss://`). From inside a container `localhost` is the container itself, so the wizard swaps in `host.docker.internal` when you're connecting the station's own host. |
| `RUNWISP_STATION_TOKEN` | The runner token. Keep it secret; whoever holds it can run as that runner. |
| `RUNWISP_ALLOW` | What Station may do on the machine. `station-defaults` lets it run tasks created in Station, restart the daemon and upgrade a binary install, plus whatever later daemon releases add. To pin the list, name `station-dispatch` and `station-upgrade` instead. Without it, the daemon only runs the tasks in its own `runwisp.toml`. |
| `RUNWISP_STATION_ALLOW_INSECURE` | Needed for an `http://` station. The wizard adds it for you. Use it only on a network you trust: the token never travels and the connection stays encrypted, but log archives upload unencrypted. |

The Docker socket and the `-docker` image let scripts run in a container,
and `runwisp.toml` Compose tasks start, on the host. That also means anyone
who can create tasks in Station has root on that host. For scripts without a
container and HTTP tasks only, drop the socket mount and use
`runwisp/runwisp:latest`; the task editor then greys out Container and says
why.

Scripts run without a container in the Docker install run inside the
daemon's container, not on the host. Use the binary install when they need
the host itself.

Keep the `runwisp-data` volume. It holds the daemon's identity, so a
recreated container is the same machine, for the runner page and for the
[license count](administration.md#how-machines-are-counted).

If the wizard doesn't turn green, the daemon's log (`docker logs runwisp`)
says why; see
[Troubleshooting](troubleshooting.md#a-daemon-doesnt-connect).

## Tasks from runwisp.toml

A daemon can bring its own tasks: whatever is in its `runwisp.toml` (in
Docker, mount it at `/etc/runwisp/runwisp.toml`) syncs to Station each time
it connects. See [Tasks](tasks.md#runwisptoml-tasks-and-station-tasks).

## Runner settings

A runner marked **runwisp.toml only** has daemons without
`RUNWISP_ALLOW=station-defaults` (or `station-dispatch`). Its own tasks run,
but tasks created in Station can't be put on it.

**Max parallel runs** caps runs across all the runner's daemons and all its
tasks; what a task does when it's full is the task's
[concurrency setting](tasks.md#concurrency). A disabled runner keeps its
daemons connected, but its schedules and triggers stop firing and **Run now**
is refused. Deleting a runner disconnects its daemons, revokes its tokens, and
permanently deletes its tasks with their schedules, runs and logs.

## Runner variables

A runner's page has its own environment variables, for the values that
differ between runners while the task stays the same: a domain, a region, a
database host. They go under each task's own variables on every run of the
runner's tasks; a task variable with the same name wins. A `runwisp.toml` task
gets them only once its variables are changed in Station.

Like task variables, they're stored in plain text, capped at 64 KiB, and
visible to anyone who can see the runner. A locked one is a
[secret](tasks.md#secrets), write-only and redacted from logs the same way.
A task's variable or secret with the same name wins over the runner's of
either kind. Changing them needs permission to edit the runner and its
tasks.

## Load-balanced and fan-out

Each task picks how it uses a runner with several daemons:

1. Load-balanced (the default): each run goes to one connected daemon, spread
   across runs. Right for a pool of interchangeable workers.
2. Fan-out: each run starts on every connected daemon. Right for "do this on
   every web server": clear a cache, rotate logs.

Each daemon's part of a fan-out run takes a concurrency slot, so the task's
and runner's limits must allow one per daemon or the fan-out stops at the
limit. A retry of a failed fan-out run runs once, on one daemon.

## Online and offline

A runner is online while at least one of its daemons is connected. When the
last one drops, Station waits 30 seconds for it to come back. After that the
runner is offline, a [`runner.offline`](notifications.md) notification goes
out, and runs that were going on are marked crashed. A daemon that reconnects
within those 30 seconds picks its runs up again as if nothing happened.

An offline runner's page says why, when Station knows: the daemon stopped
cleanly, its heartbeat was lost, or its token expired or was revoked. A
token problem gets a button to create a new one.

Runs due while a runner is offline wait for it. Each task keeps one waiting
run by default (its [queue size](tasks.md#concurrency)), so an every-minute
job behind a dead machine doesn't pile up 600 runs overnight: you get one run
when the machine is back, and a `run.queue_full` notification about the
rest. If the runner is still offline 15 minutes after a run was due, one
`run.late` goes out for the runner, at most once a day. A waiting run is retried with backoff (1 minute, 5, 30, 1 hour, 6, then
daily); after about 25 days it's dropped and raises `run.missed`.

## Runner tokens

Tokens start with `rwrun_`. They expire after one year by default, two at most,
and a runner can have several at once. Station keeps only a hash, so a token
is shown once, when you create it.

When a token that daemons still use gets within 14 days of expiring, Station
sends `runner.token_expiring`, puts a banner on the runner, and marks it on
the runners list.

Rotating without downtime:

1. Create a new token on the runner page, or select several runners on the
   runners list and pick **Rotate tokens**.
2. Roll the new token out to the machines. Daemons on the old token stay
   connected meanwhile.
3. Revoke the old token. That closes the connections still using it at once.

A daemon whose token is refused (revoked or expired) logs that the station
asked it not to reconnect and stops trying until it restarts. Its local
`runwisp.toml` tasks keep running. Give it the new token and restart it.

## Rolling out to a fleet

The daemon setup is the same everywhere; only the URL and the token differ.
Any tool that can start a container can roll it out. Keep the token in your
secret store, not in the playbook.

Ansible:

```yaml
- name: RunWisp daemon
  community.docker.docker_container:
    name: runwisp
    image: runwisp/runwisp:latest-docker
    command: station
    restart_policy: unless-stopped
    env:
      RUNWISP_STATION_URL: https://station.example.com
      RUNWISP_STATION_TOKEN: "{{ runwisp_token }}"   # from ansible-vault
      RUNWISP_ALLOW: station-defaults
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - runwisp-data:/var/lib/runwisp
```

Any first-boot script (instance user-data, a provisioning hook):

```sh
#!/bin/sh
set -e
command -v docker >/dev/null || curl -fsSL https://get.docker.com | sh
install -m 600 /dev/null /etc/runwisp.env
cat > /etc/runwisp.env <<'ENV'
RUNWISP_STATION_URL=https://station.example.com
RUNWISP_STATION_TOKEN=rwrun_...
RUNWISP_ALLOW=station-defaults
ENV
docker run -d --name runwisp --restart=unless-stopped \
  --env-file /etc/runwisp.env \
  -v /var/run/docker.sock:/var/run/docker.sock \
  -v runwisp-data:/var/lib/runwisp \
  runwisp/runwisp:latest-docker station
```

With one runner per group, the whole group shares one token and new machines
just appear under the runner and run its tasks. With one runner per machine,
create the runners first (the [API](api.md) can do it) and hand each machine
its own token.
