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
   of them (see [below](#load-balanced-and-fan-out)).

A host can join a shared runner and keep its own one too: run a second daemon
container with the other token.

## Connecting a machine

**Runners → Connect runner** creates the runner, mints its token and shows
the command to run on the machine, with the URL and token filled in. It turns
green once the daemon connects. The daemon must be 1.12 or newer.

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
| `RUNWISP_STATION_ALLOW_INSECURE` | Needed for an `http://` station. The wizard adds it for you. Use it only on a network you trust; the token and every command travel unencrypted. |

The Docker socket and the `-docker` image let Container and Compose tasks
start containers on the host. That also means anyone who can create tasks in
Station has root on that host. For Shell and HTTP tasks only, drop the socket
mount and use `runwisp/runwisp:latest`; the task editor then greys out
Container and Compose and says why.

Shell tasks in the Docker install run inside the daemon's container, not on
the host. Use the binary install when shell tasks need the host itself.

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

