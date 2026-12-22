# Members and access

## Organizations

Everything (runners, tasks, runs, notification settings, members) belongs to
an organization. One account can be a member of several and switches between
them in the sidebar. Members of one organization see nothing of another.

How many organizations an account may create is up to the station
(`RUNWISP_ORGS_PER_USER`, one by default). **Settings** renames an
organization, sets its defaults (log storage, retention) and, for an owner,
deletes it; see [Deleting an organization](administration.md#deleting-an-organization).

## Inviting people

**Members → Invite** takes an email address and the roles or permissions the
person gets. You can't hand out more than you have yourself.

With email configured, the invite is mailed. Without it, the dashboard shows
the invite link for you to send yourself; a new link from the member's page
makes the old one stop working. Invites expire after 7 days
(`RUNWISP_AUTH_INVITE_TTL`); **Resend** sends a fresh one.

The invited person signs in or signs up with that address and joins. Signed
in already, they see pending invites on their account and accept from there.

## Roles and permissions

A member's access is the sum of their roles plus any permissions granted to
them directly. A role is a named list of permissions, edited under **Roles**.

Without a license key, an organization has the [default roles](#default-roles)
and members get those. Creating and editing roles, and giving one member
permissions of their own, need a [license key](administration.md#license-key).
When a key lapses, roles and permissions already given keep working and can
still be taken away.

Permissions form a tree. A grant covers everything below it: `tasks.run`
covers `tasks.run.start`, `tasks.run.stop` and the rest, `tasks.run.*` is
the same, `tasks.*` is every task permission, `*` is everything, and `*.read`
is every permission ending in `.read`.

The permission picker lists every permission. Services are started, stopped
and restarted with the `tasks.run.*` permissions.

Without `tasks.run.inputs`, a run starts with the task's default input
values; a task with a required parameter that has no default can't be
started. Running a past run again reuses its values and needs only
`tasks.run.start`.

### Narrowing to one runner or one task

A grant can be scoped to one runner (by its name) or one task (by its ID,
the `01J...` part of the task's URL):

| Grant | Allows |
| --- | --- |
| `runners.[web-01].read` | See runner `web-01` |
| `runners.[web-01].manage.restart` | Restart `web-01`'s daemons |
| `runners.[web-01].tasks.run` | Start, stop, restart and delete runs of every task on `web-01` |
| `runners.[web-01].tasks.*` | Do anything to tasks on `web-01` |
| `tasks.[01JD...].run.start` | Start one task, with its default inputs |
| `logs.[01JD...].read` | Read one task's logs |

A typical "on-call for the web servers" role is
`runners.[web].tasks.run.start`, `runners.[web].tasks.run.stop` and
`logs.read`.

### Default roles

| Role | Permissions | Can |
| --- | --- | --- |
| Owner | `*` | Everything, including members, roles, API tokens and settings |
| Developer | `*.read`, `tasks.*`, `runners.*`, `checkins.*` | See everything; create and edit tasks, runners and check-ins, run tasks |
| Operator | `*.read`, `tasks.run.start`, `tasks.run.inputs`, `tasks.run.stop`, `tasks.run.restart` | See everything; start, stop and restart runs and services |
| Viewer | `*.read` | See everything, including run output; change nothing |

With a license key, edit them or add your own (up to 100). A role can't be
deleted while someone has it.

### Owners

An owner is a member who holds every permission (`*`). An organization always
keeps at least one: the last owner can't leave, be removed or be demoted. To
hand an organization over, make someone else an owner first.

Nobody can change their own membership, and nobody can give anyone more than
they hold.

## API tokens

**Settings → API tokens** creates tokens for scripts, CI and other tools
calling the Station API. A token belongs to the organization and works only
on its endpoints. It starts with `rwapi_` and is shown once; Station keeps
only a hash of it. See [REST API](api.md) for using it.

A token can never do more than the person who created it can do right now:
lose a permission and your tokens lose it too, and tokens that went over your
new access are revoked. Changing or resetting your password revokes every
token you created, in every organization. So does leaving or being removed
from the organization.

Creating tokens needs `org.manage.tokens`.

## Audit log

**Settings → Audit log** records who changed what and from which IP address:
changes to tasks, runners, runner tokens, members, roles, API tokens,
notification channels and rules, and organization settings, plus runs and
services started, stopped, restarted, deleted or restored by hand. Each entry
says whether a person, an API token or Station itself did it. Scheduled and
triggered runs aren't in it (they're in **Runs**), and neither are sign-ins.

It needs a license key: without one nothing is recorded. Events are kept 90
days by default (the station's `RUNWISP_AUDIT_RETENTION`). An organization
can keep them longer in **Settings → Retention**, never shorter, so nobody
in it can erase its trail. Reading it, and changing how long it is kept,
needs `org.manage.audit`.
