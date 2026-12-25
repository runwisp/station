# Connect a server

Station can only run something on a server that has the RunWisp daemon on it. The
daemon is a small program that connects to Station, waits for work, runs it, and
sends the output back. This page shows how to install it and how to decide what
Station may do on that server.

To Station, a connected server is a **runner**: a name like `db-01`, plus a secret
token its daemon signs in with.

## Connect one

You need a shell on the server, and the server must be able to open Station's address,
for example `https://station.example.com`. It needs no open ports of its own.

1. Go to **Runners** and click **Connect runner**.
2. Type a **Runner ID**. The server's own name, like `db-01`, is a good choice: it's
   what you'll see in every list. Lowercase letters, digits and dashes are allowed.
   Click **Create runner**.
3. Check **Station URL the runner connects to**. It must be the address as the server
   sees it.
4. Pick **Docker**, **Docker Compose** or **Binary**. [Docker or
   binary](#docker-or-binary) helps you choose.
5. Copy the command and run it on the server. The binary's installer lists what it will do and
   asks **Proceed?** Type `y` and press Enter. **Docker Compose** gives you a file instead: save
   it as `compose.yml` in an empty directory on the server, and run `docker compose up -d` there.

![The connect page for a new runner: its token, the station URL, the Binary tab and the command to copy](images/connect-command.webp)

The page waits with you. Within a few seconds of the command finishing it says
**Connected. Your runner is online.** Station shows the token only this once, but you
can always make a new one, see [Runner tokens](runners.md#runner-tokens).

If it keeps waiting, the daemon's log says why:

```sh
sudo journalctl -u runwisp -n 20   # binary
docker logs --tail 20 runwisp      # Docker
docker compose logs --tail 20      # Docker Compose, in its directory
```

A daemon that got through logs `Station connected`. For anything else, see [A daemon
doesn't connect](troubleshooting.md#a-daemon-doesnt-connect).

## Docker or binary

They're the same daemon. The difference is where your scripts run.

Take the **binary** if the scripts need the server itself: its files, its installed
programs, its services. That's true for most things people have in crontab, like
`pg_dump`, `certbot renew` or a cleanup in `/var/www`. The binary runs as a systemd
service, as root, and starts on boot. It needs Linux with systemd.

Take **Docker** if everything on the server already lives in containers, or you don't
want to install anything on it. The daemon runs in a container and starts your tasks in
containers next to it. Such a container sees only the server's files you list in the task.
A script that runs **Without a container** runs inside the daemon's own container, where
the server's programs and files don't exist.

You can switch later. Remove the one, install the other with the same token, and the
tasks stay as they are.

### The binary command

```sh
curl -fsSL https://get.runwisp.com | sudo sh
sudo \
  RUNWISP_STATION_URL=https://station.example.com \
  RUNWISP_STATION_TOKEN=rwrun_... \
  RUNWISP_ALLOW=station-defaults \
  /usr/local/bin/runwisp service install --station
```

The first line installs the program to `/usr/local/bin/runwisp`. The second creates the
systemd service and saves the three settings with it, readable only by root. To change a
setting later, such as the token, run the second command again with all the settings. Any you
leave out are removed.

If the server has cron jobs, the installer ends with a note about `runwisp takeover`. Don't run
that. It's for servers without a station. [Move a crontab](crontab.md) shows how to bring cron
jobs into Station.

`sudo runwisp service uninstall` removes the service.

### The Docker command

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

- `/var/run/docker.sock` lets the daemon start containers for your tasks.
- `runwisp-data` holds the daemon's identity and the logs it hasn't sent yet. Keep the
  volume when you recreate the container, so that Station knows it's the same machine.
- To let scripts without a container of their own reach files on the server, mount them
  here, for example `-v /srv/backups:/srv/backups`.

To change a setting, `docker rm -f runwisp` and start it again with the new values.

## What Station may do on the server

With the commands above, anyone who may create tasks in Station can run anything on the
server as root. The binary runs as root, and access to the Docker socket gives the same
power. For most teams that's the point. Limit it with [roles](access.md) in Station, or
on the server itself.

`RUNWISP_ALLOW` on the server decides, and nobody can change it from the dashboard:

| Value | What Station may do |
| --- | --- |
| `station-defaults` | Run tasks made in Station, restart the daemon, and upgrade it if it's a binary install. Also whatever later versions add to this list. |
| `station-dispatch` | Run tasks made in Station and restart the daemon. |
| `station-dispatch,station-upgrade` | The same as `station-defaults` today, without future additions. |
| not set | Only show and start the tasks written in the server's own [`runwisp.toml`](runwisp-toml.md). Nobody can add others from the dashboard. |

Leaving it out suits a server where every script has to go through git or a review.
Station then marks the runner **runwisp.toml only**.

With Docker you can also keep the daemon away from the rest of the server: leave out the
line with `docker.sock` and use the image `runwisp/runwisp:latest`. Scripts then stay
inside the daemon's container, and tasks can't start containers of their own.

## Settings

The command from **Connect runner** fills these in for you.

| Variable | What it's for |
| --- | --- |
| `RUNWISP_STATION_URL` | Station's address as this server sees it. Inside a container `localhost` means the container itself, so use a real name or address there. |
| `RUNWISP_STATION_TOKEN` | The runner's [token](runners.md#runner-tokens). Whoever has it can pose as this runner, so treat it like a password. |
| `RUNWISP_ALLOW` | What Station may do here, see above. |
| `RUNWISP_STATION_ALLOW_INSECURE` | Set to `true` if the station's address starts with `http://`. Without it the daemon refuses, because the logs it uploads would travel unencrypted. Only for a network you trust. |

The daemon must be version 1.13.0 or newer. The commands install the latest one.

## Many servers at once

Only the name and the token differ from server to server, so let your usual tool run the
command. For servers with work of their own, create a runner and a token for each, by hand
or through the [REST API](api.md). Servers that are all alike, such as ten web servers, can
share one token: see [Several servers](several-servers.md#one-runner-for-a-group).

With Ansible and the binary:

```yaml
- name: Install the RunWisp daemon
  become: true
  ansible.builtin.shell: |
    set -e
    curl -fsSL https://get.runwisp.com | sh
    /usr/local/bin/runwisp service install --station --yes
  args:
    creates: /etc/systemd/system/runwisp.service
  environment:
    RUNWISP_STATION_URL: https://station.example.com
    RUNWISP_STATION_TOKEN: "{{ runwisp_token }}"   # from ansible-vault
    RUNWISP_ALLOW: station-defaults
```

With Ansible and Docker:

```yaml
- name: Run the RunWisp daemon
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

For virtual machines made from one image, put the command in the first-boot script. Don't
install the daemon in the image itself: all copies would share one identity and keep
disconnecting each other. If that already happened, stop the daemon on the copy, run
`sudo runwisp station reset-id` there, and start it again.
