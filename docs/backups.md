# Backups and upgrades

If the station's disk dies, your scripts are still on the servers or in git, but
everything you set up in Station is gone: tasks, schedules, members, alerts and the
history of runs. A backup takes a few seconds, and Station can make it itself every night.

This page is for whoever runs the station. The commands are for the
[Docker Compose](install.md#docker-compose) installation; for the others, see
[Without Docker Compose](#without-docker-compose). Run them in the directory with
`compose.yml`.

## What to back up

1. The Postgres database. It has everything except the output of your runs.
2. The logs, which are the output of your runs, in the volume `station-data`.
3. The files `.env` and `compose.yml`. `.env` has the key that protects stored passwords. Restore a
   station with another key, and it [can't read some of its data](#changing-the-auth-secret).

If the logs are too big to copy, or you don't need old output, leave them out. The station
works without them, and old runs then show no output.

## Back up now

The station can keep running.

```sh
mkdir -p backups
D=$(date +%F-%H%M)
docker compose exec -T postgres pg_dump -Fc -U station station > backups/station-$D.dump
docker run --rm -v runwisp-station_station-data:/v -v "$PWD/backups":/b alpine \
    tar -C /v -czf /b/station-data-$D.tgz .
cp .env backups/env
cp compose.yml backups/
```

The files have the date and time in their names, like `station-2026-12-23-0300.dump`.

Now check them. The first command reads the whole database backup and prints `OK` if it's complete.
The second lists some of the log files:

```sh
docker compose exec -T postgres pg_restore -f /dev/null < backups/station-$D.dump && echo OK
tar -tzf backups/station-data-$D.tgz | head
```

If the second shows only `./` although your tasks have run, your volume has another name. `docker
volume ls` shows it; it ends with `_station-data`. Use that name on this whole page.

Copy the `backups` directory to another machine. Keep it somewhere safe, because `env` can
unlock the passwords in the database.

## Back up every night

Station can run its own backup as a task, and you get an alert when it fails, like for any
other task.

1. [Connect](connect.md) the station's own server as a runner. Choose the **Binary** install,
   because the script needs the server's `docker` command.
2. Click **New task** and name it `station-backup`. Pick that runner, and at **Runs in** pick
   **Without a container**.
3. Paste this script. Change the directory in the second line to yours:

   ```sh
   set -e
   cd /srv/runwisp-station
   mkdir -p backups
   D=$(date +%F-%H%M)
   docker compose exec -T postgres pg_dump -Fc -U station station > backups/station-$D.dump
   docker run --rm -v runwisp-station_station-data:/v -v "$PWD/backups":/b alpine \
       tar -C /v -czf /b/station-data-$D.tgz .
   cp .env backups/env
   cp compose.yml backups/
   find backups -mtime +14 -delete
   ```

   `set -e` stops the script at the first error, so that a failed dump counts as a failed
   run. The last line deletes backups older than two weeks.
4. Click **Add schedule** and enter `0 3 * * *`, which is every night at 3:00.
5. Click **Create task**, then **Run now**. When the run says **Succeeded**, look into the
   `backups` directory.

Add a line at the end that copies the files to another machine, for example with `rsync` or
`rclone`. A backup on the same disk doesn't help when the disk breaks.

## Restore

Try this once on a spare machine before you need it. Then you know that your backup is
complete, and what to do on a bad day. The copy also has your notification channels and would send
false alerts, such as "Runner offline". So run `docker compose pull` on the spare machine, then cut
it off from the internet before you restore. When you're done, `docker compose down -v` removes the
copy.

The commands below delete what the station has now and load the backup. First say which backup, with
the date and time from your file names, and check that the files are there:

```sh
D=2026-12-23-0300
ls -l backups/station-$D.dump backups/station-data-$D.tgz
```

Go on only if both are listed. If you didn't back up the logs, the first one is enough.

```sh
docker compose stop station
docker compose exec -T postgres dropdb -U station --force station
docker compose exec -T postgres createdb -U station station
docker compose exec -T postgres pg_restore -U station -d station < backups/station-$D.dump
docker run --rm -v runwisp-station_station-data:/v -v "$PWD/backups":/b alpine \
    sh -c "tar -tzf /b/station-data-$D.tgz >/dev/null && find /v -mindepth 1 -delete && tar -C /v -xzf /b/station-data-$D.tgz"
docker compose up -d
```

The second command deletes the current database, and the fifth the current logs. Leave out the
fifth if you didn't back up the logs.

Then open the dashboard and sign in with the password you had at the time. Your tasks, runs and
their output are there.

If the log says `another station holds the instance lease`, wait half a minute. The station
starts by itself after that.

### On a new server

When the old server is gone, install an empty station first and then load the backup into it:

1. Install Docker. Create a directory, put the `backups` directory into it, and copy the two files
   back. You need the old key, so don't create a new one:

   ```sh
   cp backups/env .env
   cp backups/compose.yml .
   ```

2. Run `docker compose up -d`. This starts an empty station. Ignore the setup link in its log.
3. Run the commands above.
4. Point the station's DNS name to the new server. The daemons on your servers use that name and
   connect again by themselves. If they were set up with an IP address, run the
   [install command](connect.md) again on each of them.
5. If the old station can still start, turn it off. If you have a license key,
   [move it](license-key.md#moving-to-another-server).

## Upgrade

1. Read the [changelog](../CHANGELOG.md). It says when a release needs something from you.
2. Make a [backup](#back-up-now). It's the only way back.
3. Get the new version and start it:

   ```sh
   docker compose pull
   docker compose up -d
   ```

4. Open the dashboard and check that your servers are **Online**.

The station is away for a few seconds. Scripts that are running aren't interrupted, and
schedules that were due in that time run right after. The station changes the database by
itself when it starts.

You can skip versions and go straight to the newest. The daemons on your servers don't have to
be upgraded at the same time. Every daemon from version 1.13.0 on works with every newer
station.

`compose.yml` uses `docker.io/runwisp/station:0`, which is the newest release before 1.0. If
you'd rather choose the version yourself, write it there, like
`docker.io/runwisp/station:0.2.0`, and change it when you want to upgrade. If your file is from
Station 0.1, it says `station:0.1`. Change that to `0`, or you won't get newer releases.

### Before 1.0

Until version 1.0, a release can change the [REST API](api.md). If you have scripts that use it, look
in the changelog before you upgrade. Everything else keeps working from one release to the next.

Version 1.0 is the one upgrade that may remove old features. Its release notes will list them.

### Go back to an older version

An older station can't use the database of a newer one, so you need the backup from before the
upgrade. Write the old version into `compose.yml`, for example `docker.io/runwisp/station:0.1.0`,
and [restore](#restore) that backup. What happened after the upgrade is lost.

### Upgrade Postgres

Changing `postgres:18` to a newer number in `compose.yml` isn't enough, because the new version
can't read the old files. Load the data from a backup instead:

1. Make a [backup](#back-up-now), check it, and copy it to another machine. The next step deletes
   the database.
2. Stop everything and delete the old database files:

   ```sh
   docker compose down
   docker volume rm runwisp-station_postgres-data
   ```

3. Change the number in `compose.yml` and run `docker compose up -d`.
4. [Restore](#restore) the backup.

## Without Docker Compose

With the [binary](install.md#binary-with-systemd), the settings are in
`/etc/runwisp-station.env` and the logs in `/var/lib/runwisp-station`. Run these as root. The
first line reads the database address from the settings:

```sh
DB=$(sed -n 's/^RUNWISP_DATABASE_URL=//p' /etc/runwisp-station.env)
D=$(date +%F-%H%M)
mkdir -p /backup
pg_dump -Fc -d "$DB" > /backup/station-$D.dump
pg_restore -f /dev/null /backup/station-$D.dump && echo OK
tar -C /var/lib -czf /backup/station-data-$D.tgz runwisp-station
cp /etc/runwisp-station.env /backup/
```

`pg_dump` has to be the same version as your Postgres server or newer.

To restore, first say which backup, and check that both files are there:

```sh
D=2026-12-23-0300
ls -l /backup/station-$D.dump /backup/station-data-$D.tgz
```

Then replace what the station has now:

```sh
DB=$(sed -n 's/^RUNWISP_DATABASE_URL=//p' /etc/runwisp-station.env)
systemctl stop runwisp-station
sudo -u postgres dropdb station
sudo -u postgres createdb -O station -T template0 --locale=C --encoding=UTF8 station
pg_restore -d "$DB" /backup/station-$D.dump
rm -rf /var/lib/runwisp-station
tar -C /var/lib -xzf /backup/station-data-$D.tgz
chown -R runwisp-station: /var/lib/runwisp-station
systemctl start runwisp-station
```

The two `sudo -u postgres` lines assume that Postgres runs on the same machine. If it doesn't, run
`dropdb` and `createdb` over there, as a Postgres superuser.

To upgrade, make a backup, install the new binary as in
[step 2 of the installation](install.md#binary-with-systemd), and run
`systemctl restart runwisp-station`.

With a [single container](install.md#container-with-your-own-postgres), back up the database with
the same `pg_dump` command and your own address, and the volume `station-data` with the
`docker run` command from [Back up now](#back-up-now), without the `runwisp-station_` in front. To
upgrade, run `docker pull docker.io/runwisp/station:0`, then
[create the container again](configuration.md#with-a-single-container).

## Changing the auth secret

`RUNWISP_AUTH_SECRET_KEY` protects the passwords and tokens Station stores. You'd change it if
somebody else has seen it, or if you lost it and have to make a new one. The station can't read
what it stored with the old key, so there's some work afterwards:

1. Enter the credentials of your [notification channels](channels.md) and your
   [secrets](variables.md#secrets) again.
2. Everybody with [two-factor sign-in](sign-in.md#two-factor-sign-in) has to set up their
   authenticator app again. Until then they sign in with a recovery code. If they have none left,
   use [`reset-two-factor`](sign-in.md#lost-phone).
3. Invite links, password reset links and links to confirm an address stop working. Send new ones.
4. People who came in through [single sign-on](single-sign-on.md) have to sign in again.
5. Runs that are going on at that moment can't upload their output.

Everybody else stays signed in, and the tokens of your servers and the API keep working.

If you only want to replace the key for channels or for log uploads, set
`RUNWISP_NOTIFY_SECRET_KEY` or `RUNWISP_STORAGE_SECRET`. Then only those have to be renewed.
