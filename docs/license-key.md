# License key

Station is free, with any number of servers and people. Three features need a license key, and the
key is free too during Early Access, which is now:

- the [audit log](access.md#audit-log), which shows who changed what
- [your own roles](access.md#your-own-roles), and extra permissions for one person
- sign-in with [enterprise providers](single-sign-on.md#enterprise-identity-providers), such as
  Entra ID and Okta

If you don't need these, you don't need a key.

## Get a free key

You need to be the station's operator, the person who created its first account. Nobody else sees the
**Station** page. If that person is gone, see [When the station's operator leaves](access.md#when-the-stations-operator-leaves).

1. Open **Station** in the sidebar and find the card **License**.

   ![The License card: Kind Community, 3 machines connected, a field for the license key, and the button Get a free Early Access key.](images/license.webp)

2. Click **Get a free Early Access key**. A small window of `license.runwisp.com` opens, with your name
   and email filled in. If nothing opens, allow popups for the station in your browser.
3. Confirm your email address there. The window hands the key to the station, so you don't have to copy
   anything.
4. The card now shows **Kind: Early Access**, and until when the key covers your release.

You can also get a key at <https://license.runwisp.com> and paste it into **License key**. If you set up
your station with a script, put the key into `RUNWISP_LICENSE_KEY` ([how](configuration.md#set-a-variable)).
A key set there wins over one from the page.

The station's server has to reach `https://license.runwisp.com`.

## When it runs out

An Early Access key covers each release of Station for 90 days after that release came out. When you
upgrade, the 90 days start again with the date of the new release. So if you
[upgrade](backups.md#upgrade) every month or two, the key never runs out. The dashboard warns
owners at least two weeks ahead.

If it does run out, the three features turn off until you upgrade:

- The audit log stops recording, and you can't open it. The older entries are back when you have a
  key again.
- Your own roles keep working for the people who have them, but you can't change them.
- Nobody new can sign in through an enterprise provider. People who are signed in stay signed in, and
  the operator can always use a password.

Your tasks, schedules and alerts run on, and nothing is deleted.

## Moving to another server

A key works on one station at a time. If you moved the station, or restored a backup on a new server,
the License card says "This key is in use on another station". Click **Move license here**. The old
station goes back to the free Community version the next time it checks its key.

If you do nothing and the old station is turned off, the key moves by itself after 7 days.

## What is sent

Once a day the station sends this to the license server: the key, a random ID of your installation, its
version and the number of machines. It sends nothing about your tasks, servers or people. Without a key
it never contacts the license server.

If the license server can't be reached, the station tries again every hour. The features keep working
for about a week without contact. The card shows the exact date.

## How machines are counted

This matters only for a paid license, which is for a certain number of machines. A machine is a server
with a connected daemon, the RunWisp program that runs your scripts. One that's offline doesn't count.

The station counts once an hour and leaves out the busiest 36 hours of the last 30 days. So you can
start ten extra servers for a day without needing a bigger license.

Nothing is blocked if you have more machines than the license is for. The operator sees a notice, and
the number is adjusted when the license is renewed.

[About licensing](https://runwisp.com/licensing) has the prices and terms.
