# Administration

The station operator is the account that claimed the station: the first
account ever created. Only that account sees **Station** in the sidebar.
Organization owners run their own organization; the operator looks after the
station as a whole.

## The Station page

1. Settings, read-only: signup mode, whether email and single sign-on are
   configured, whether the update check is on. These change through
   [environment variables](configuration.md) and a restart.
2. The license: machine count, the key, Early Access status.
3. Every organization (name, members, runners, created) and every user
   (email, name, last active, verified), searchable.

## First account

Until someone signs up, the station logs a setup link at every boot:

```
no account exists yet; open this link to create the first (owner) account url=https://station.example.com/signup?setup=...
```

(`docker compose logs station`.) Only that link can create the first account,
so a station whose port is open to the internet can't be claimed by a
stranger. The link uses `RUNWISP_DASH_URL`, or the listen address when that
isn't set. If you reach the station on another address, open that address
and paste the link (or just its `setup=` code) into the sign-in page. The link
stays the same across restarts. It works again if every account is deleted.

The first account becomes the operator and creates the first organization.
After that, who else can sign up is the [signup mode](sign-in.md#who-can-sign-up).

The operator also teaches the station its address: unless `RUNWISP_DASH_URL`
is set, links in emails and notifications use the address the operator last
signed in through.

## Changing the operator

To hand the role to another account, or to fill it when the operator is gone,
use the station's shell:

```sh
docker compose exec station /station set-operator you@example.com
# with the station stopped:
docker compose run --rm station set-operator you@example.com
```

## License key

Without a license key a station runs as Community: free, with any number of
machines and users. A key unlocks the [audit log](access.md#audit-log), custom
roles and permissions given to a single member (see
[Roles and permissions](access.md#roles-and-permissions)), and single sign-on
through [enterprise identity providers](sign-in.md#enterprise-identity-providers)
such as Microsoft Entra ID, ADFS and Okta. Single sign-on with any other
provider is free.

During Early Access, a key is free. On the Station page,
**Get a free Early Access key** opens a window from the license server that
asks for your email and a code it sends, then sets the key. Without a
dashboard (infrastructure as code), get one at <https://license.runwisp.com>
and set `RUNWISP_LICENSE_KEY`, which overrides the dashboard. Keys start
with `rwlic_`.

An Early Access key covers each official Early Access release for 90 days
after it ships, and updating starts the 90 days over. The Station page shows
the date and a banner warns a month ahead once a newer release is out (two
weeks ahead while none is known). If you don't update in time, nothing
breaks: the station goes back to Community, runs and machines carry
on, roles you made keep working, people signed in through an enterprise
identity provider stay signed in, and the licensed features wait until you
update. Nothing is deleted.

The station renews its key with the license server once a day and keeps it
through a week without contact. The renewal sends the key, a random
installation ID, the release version and the machine count, and
nothing else. Without a key, the station never contacts the license server.

A key works on one station at a time. Restored or rebuilt somewhere new, the
key moves over by itself once the old station has been silent for 7 days;
**Move license here** on the new station's Station page does it at once.

### How machines are counted

Once an hour the station counts the daemons connected at that moment, across
every organization. Each connected daemon is one machine, so two daemons on
one host count twice; daemons that are offline don't count. The Station page
shows the 95th percentile of those hourly counts over the last 30 days, so
the busiest 36 hours of a month, a migration or a short spike, don't count.

A paid license is sized for a number of machines. Going over it never refuses
anything: the operator sees a notice, and the license is adjusted when it
renews.

## Deleting an organization

An owner deletes the organization at the bottom of **Settings**, confirming
with their password (single sign-on accounts: a sign-in within the last 10
minutes). It disappears at once: its API calls answer `410 Gone`, its API
tokens stop working and its daemons are disconnected. Its runners, tasks,
runs, logs and members are removed in the background; a delete cut short by a
restart finishes at the next boot.

## Deleting an account

Users delete their own account on their profile page, with their password
(single sign-on accounts: a sign-in within the last 10 minutes). That's
refused while they're the last owner of an organization that has other
members, and for the operator while anyone else has an account ([hand the
role over](#changing-the-operator) first). Otherwise their memberships, API
tokens and sessions go with the account, and so does every organization where
they were the only member.

## Lost passwords

See [Lost password](sign-in.md#lost-password). The operator can reset any
account's password from the station's shell with `station reset-password`.
