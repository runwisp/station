# Quick start

In about 15 minutes you'll have your own station, one server connected to it, a
script that runs every night, and an alert on your phone or in your browser when it
fails.

RunWisp Station is a web dashboard that runs scheduled scripts on your servers.
Station itself is installed once. Each server gets a small program, the
daemon, that connects to Station and runs the scripts there. New to the idea?
[How it works](README.md#how-it-works) follows one script from start to end.

You need:

1. A Linux machine with Docker Compose for the station. A small VM will do. If
   you'd rather not use Docker, [Install](install.md) covers a single binary; come
   back here for step 2.
2. A Linux server to run scripts on. This guide calls it db-01. It can be the same
   machine, which is fine for trying things out.

## 1. Start the station

On the machine for the station:

```sh
mkdir runwisp-station && cd runwisp-station
curl -fsSLO https://raw.githubusercontent.com/runwisp/station/main/compose.yml
grep -qs '^RUNWISP_AUTH_SECRET_KEY=' .env || echo "RUNWISP_AUTH_SECRET_KEY=$(openssl rand -hex 32)" >> .env
grep -qs '^RUNWISP_DB_PASSWORD=' .env || echo "RUNWISP_DB_PASSWORD=$(openssl rand -hex 24)" >> .env
docker compose up -d
```

`compose.yml` describes two containers: the station and a Postgres database for it.
The two `grep` lines put a random secret key and a database password in `.env`,
unless they're already there. Keep that file: without it you can't restore a
backup.

Check that it's up:

```sh
docker compose ps
```

After up to half a minute both containers say `healthy`. If the station keeps
restarting, `docker compose logs station` says why.

The station listens on port 8787, over plain HTTP. That's fine on your own network.
If the machine is on the internet, set up [HTTPS](reverse-proxy.md) first. It takes
a domain and three lines in `.env`, and you'll sign in and connect your servers
through the right address from the start.

## 2. Create your account

A new station has no users. It writes a one-time setup link to its log, so only
someone with access to the machine can take the first account:

```sh
docker compose logs station | grep setup=
```

The end of the line looks like
`http://localhost:8787/signup?setup=k3VtQm8ZsR1w`. If your browser is on that same
machine, open the link.

If the station is on another machine, open `http://<its address>:8787` instead, or
`https://station.example.com` if you've already set up HTTPS. Paste the link in **Setup link or
code** and click **Continue**.

Nothing printed? The station may still be starting. Wait ten seconds and run the command again.

![The page "Finish setting up this station" with the setup link pasted in the field "Setup link or code" and the Continue button](images/setup-link.webp)

Then:

1. Fill in **Full name**, **Email** and **Password** (at least 8 characters) and
   click **Sign up**. This account can do everything on the station.
2. Type an **Organization name**, for example `Acme`, and click **Create
   organization**. An organization holds your servers, tasks and colleagues. One is
   enough for most companies.

You land on **Overview**, with a short checklist.

![The empty Overview page of Acme with the checklist Connect a runner, Bring it online, Add a task](images/first-overview.webp)

Page doesn't open? Check that a firewall or your cloud provider's security group
lets you reach port 8787.

## 3. Connect a server

Now you tell Station about db-01 and install the daemon there. To Station, a
connected server is a **runner**.

1. Click **Connect a runner** in the checklist.
2. In **Runner ID** type a name for the server, `db-01`, and click **Create runner**.
3. Check **Station URL the runner connects to**. db-01 must be able to reach this
   address. If it says `localhost` and db-01 is another machine, replace it with the
   station's real address.
4. Open the **Binary** tab. The daemon then runs directly on the server, so your
   scripts can use its files and programs, as cron jobs do. The **Docker** tabs keep
   everything in containers; [Connect a server](connect.md) compares them.
5. Copy the command from the page and run it on db-01. It lists what it will do and asks
   **Proceed?** Type `y` and press Enter.

![The connect page with the runner token, the station URL, the Binary tab and the install command with its copy button](images/connect-command.webp)

The first line of the command installs the `runwisp` program. The second sets it up as
a systemd service with the station's address and the runner's token, so it starts on
every boot. The daemon and your scripts run as root. If your station's address starts with
`http://`, the command has one more line, `RUNWISP_STATION_ALLOW_INSECURE=true`.

Does db-01 have cron jobs? Then the installer ends with a note about `runwisp takeover`. Don't
run that. It's for servers without a station. Your cron jobs keep running as before, and [Move a
crontab](crontab.md) shows how to bring them over.

Leave the page open. A few seconds after the command finishes it says **Connected. Your
runner is online.**

![The message "Connected. Your runner is online." with the button Create your first task](images/connected.webp)

Still waiting after a minute? Look at the daemon's log on db-01:

```sh
sudo journalctl -u runwisp -n 20
```

`connection refused` or a timeout means that db-01 can't reach the station's address.
[A daemon doesn't connect](troubleshooting.md#a-daemon-doesnt-connect) has the other
cases.

## 4. Create a task and run it

A **task** is a script plus the servers it runs on. This one packs `/etc` into an
archive, a small backup you can see working.

1. Click **Create your first task**.
2. In **Name** type `nightly-backup`. Under **Runners**, db-01 is already ticked.
3. At **Runs in** pick **Without a container**, so that the script sees the server's
   own `/etc`. If db-01 has no Docker, it's picked already, and a note says why.
4. Replace the example script with this one:

   ```sh
   #!/bin/sh
   set -eu

   echo "Backing up /etc on $(hostname)"
   tar -czf /var/tmp/etc-backup.tar.gz -C / etc
   ls -lh /var/tmp/etc-backup.tar.gz
   ```

   `set -eu` stops the script at the first error. Without it, a script can fail in
   the middle and still look successful.
5. Click **Create task**.

![The New task form with the name nightly-backup, the runner db-01 and the script filled in, and the Create task button at the bottom](images/first-task.webp)

The task has no schedule yet, so nothing happens by itself. Click **Run now**.

![The page of the task nightly-backup with the button Run now at the top right](images/run-now.webp)

The page of the new **run** opens. A run is one time the task ran, with its output
and result. You should see **Succeeded** and what the script printed on db-01.

![The run's page: Succeeded, and two lines of output from db-01](images/first-run.webp)

## 5. Run it every night

1. Click **nightly-backup** at the top of the run's page to go back to the task.
2. Open the **Scheduling** tab and click **Add schedule**.
3. In **Cron Schedule** type `0 3 * * *`. The five fields are the same as in crontab:
   minute, hour, day, month, weekday.
4. Check **Timezone**. It starts as your browser's time zone, and the 3 o'clock is
   meant in it.
5. Click **Save changes**.

![The Scheduling tab with the cron schedule 0 3 * * * and the text "At 03:00 AM, next run Fri 25 Dec, 03:00 CET"](images/add-schedule.webp)

The box under the field says in words when it will run next. From now on Station starts
the backup every night, and each one shows up on the task's **Runs** tab.

Don't want to wait until 3:00 to see one? Change the schedule to `* * * * *` (every
minute), save, and watch the **Runs** tab. Then change it back.

## 6. Get an alert when it fails

Station already notes every failure under the bell at the top. To hear about it when the
dashboard is closed, you add a **channel**, which is a place Station can send messages to.

This guide uses ntfy, a free push service, because it needs no account. Slack, Teams,
email and [others](channels.md) work the same way, with their own fields.

1. Open <https://ntfy.sh/acme-alerts-7k2m9> in a browser tab, or subscribe to the topic
   in the ntfy app on your phone. Pick your own topic name in place of
   `acme-alerts-7k2m9`: anyone who knows the name can read the messages.
2. In Station, go to **Settings → Notifications → Channels** and click **New channel**.
3. In **Channel type** pick **ntfy**. Fill in a **Name**, for example `Phone`, and your
   **Topic**.
4. Click **Create channel**, then **Send test** in the message that pops up. The test
   arrives in your tab or on your phone.

![The New channel form with the type ntfy, the name Phone and a topic](images/new-channel.webp)

The channel exists, but nothing sends to it yet. That's decided by **rules**. There is
one already: when anything fails or recovers, tell the inbox under the bell.

5. Open the **Rules** tab. In the menu (**⋮**) of that rule choose **Edit**.
6. Under **Send to** tick your new channel, and click **Save changes**.

![The Edit rule form with the channel Phone ticked under Send to](images/edit-rule.webp)

## 7. Break it on purpose

Make the backup fail once, to see that the alert reaches you:

1. Open **Tasks & services → nightly-backup → Definition**.
2. In the script, change `-C / etc` to `-C / nothing-here`, and click **Save & run**.

The run fails, a red number appears on the bell, and a message titled
`db-01/nightly-backup failed` arrives with the exit code and a link to the run.

![The failed run with the error from tar, and the open bell menu with the entry "db-01/nightly-backup failed"](images/failed-run.webp)

Change the script back and click **Save & run** again. Another message tells you that it
works again.

## Before you rely on it

1. Set up [HTTPS](reverse-proxy.md) if the station can be reached from the internet.
2. [Back up](backups.md) the station's database and `.env`.
3. Set up [email](email.md). Without it, a lost password can only be reset from the
   shell of the station's machine.
4. Let something outside the station [watch the station](monitoring.md#health-checks). If
   it's down, no task starts and it can't send you an alert about it.

## Next

- [Connect a server](connect.md) adds your other servers, and [Several
  servers](several-servers.md) runs one task on many of them.
- [A tour of the dashboard](dashboard.md) shows the screens you haven't opened yet.
- [Move a crontab](crontab.md) brings over the cron jobs you already have.
- [Members and roles](access.md) explains how to invite your team.
