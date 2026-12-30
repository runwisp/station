# Members and roles

Give your colleagues their own accounts, so that everyone can look into a failed run, and
choose who may change things. This page shows how to invite somebody, which role to give them,
and what to do when they leave.

People, servers and tasks all belong to an organization. Whoever is in it sees it, and nobody
else does. Most companies need one.

## Inviting people

You need to be an owner of the organization. The example invites Sam, who should be able to
restart things but not change them.

1. Open **Members** and click **Invite member**.
2. Enter Sam's **Email** address, and the name if you like.
3. Under **Assigned roles**, pick **Operator**, then click **Developer** to take that one
   away. The [next section](#roles) compares the roles.
4. Click **Send invitation**.

   ![The Invite member page with Sam Lee's address, the role Operator selected and the button Send invitation.](images/invite-member.webp)

5. If the station [can send email](email.md), Sam gets the invite by mail and you're done. If it
   can't, you see a link. Copy it and send it to Sam yourself, over a channel only Sam reads.

   ![The page after sending: "Email isn't configured. Send this link to the invitee yourself" with the link and a copy button.](images/invite-link.webp)

Sam opens the link, clicks **Create account to accept** and chooses a password. Somebody who
already has an account on this station signs in instead.

![What Sam sees: Join Acme, invited by Alex Morgan as Operator, with the button Create account to accept.](images/invite-accept.webp)

Until then, Sam is on the **Members** page with the badge **Invited**. After accepting, Sam sees
Acme's dashboard.

The link works for 7 days and for the invited address only. If it has expired or got lost, open the
**⋮** menu next to the invited person. **Create new invite link** makes a new one, and the old one
stops working. If the station sends the invites by mail, open the person and click **Re-send
invite**.

## Roles

A role says what somebody may do. Everybody can see everything, including what your scripts print.
So don't invite people who mustn't see the output, or [make a role](#your-own-roles) for them.

| Role | What they can do | Good for |
| --- | --- | --- |
| **Viewer** | Look at everything, change nothing | A manager, or a customer who wants to see that the backups run |
| **Operator** | Also start, stop and restart tasks and services | Whoever is on call or runs deploys |
| **Developer** | Also create, change and delete tasks, runners and check-ins | The people who write the scripts |
| **Owner** | Everything: members, notification channels, API tokens, settings | Two people, so that one can be on vacation |

The role **Operator** isn't the same as the station's operator. That's the account that was created
first, and the only one that sees the **Station** page.

A developer can put any script on any connected server, which usually means running it as root. Give
this role only to people you'd also give a login on the servers.

To change somebody's role, open them on the **Members** page. If they have several roles, they can do
what any of them allows. Nobody can change their own role, or give somebody more than they have
themselves.

An organization always has at least one owner. If you're the only one and want to hand it over, make
somebody else an owner first.

## When somebody leaves

Open **Members**, then the **⋮** menu next to the person, and choose **Remove**. They lose access right
away, and the API tokens they created for this organization stop working. If a script or your CI uses
one of those, create a new one before you remove them.

Their tasks stay. Tasks belong to the organization.

You can leave an organization yourself with **Leave organization** in the **⋯** menu on the
**Settings** page. To delete your account, use the **⋯** menu on your profile page.
You can't while you're the last owner of an organization that has other members. The station's operator
also can't while anyone else has an account, and has to [hand the role over](#when-the-stations-operator-leaves) first.

An owner can delete the whole organization, also from the **⋯** menu in **Settings**. Its servers are
disconnected, and its tasks, runs and logs are gone for good.

### When the station's operator leaves

The station's operator is the account that was created first. To hand that role to somebody else,
also when the operator is already gone, go to the directory with `compose.yml` on the station's server
(`docker compose ls` shows it) and run:

```sh
docker compose exec station /station set-operator colleague@example.com
```

The account has to exist already. If the station isn't running, use
`docker compose run --rm station set-operator colleague@example.com`.

## Several organizations

Use a second organization when two teams or customers mustn't see each other's tasks. Each has its own
members, runners and alerts. An account can belong to several, and you switch between them at the top
of the sidebar.

Each account can create one organization. Whoever runs the station can allow more with
[`RUNWISP_ORGS_PER_USER`](configuration.md#accounts-and-sign-in).

## Your own roles

The four roles are enough for most teams. If you need something in between, a
[license key](license-key.md) lets you change them, add your own, and give one person extra
permissions.

Say an outside agency looks after web-01 and web-02. They should see everything, and start and stop
tasks on those two servers only:

1. Open **Roles** and click **New role**. Call it `Web agency`.
2. Next to **Presets**, click **Viewer**. That lets them see everything.
3. Open the tab **Granular & custom**. Under **Type**, choose **Tasks on runner**. Under **Runner
   name**, pick `web-01` and click **Add**.
4. Tick **Start**, **Inputs**, **Stop** and **Restart**.
5. Do the same for `web-02` and click **Create role**.

Now invite the agency with this role. When they open a task on db-01, the buttons to run it aren't
there.

If your license ends, the roles you made keep working. You can still take them away from people, but not
change them or hand them out.

### Roles and permissions

Behind each choice in the role editor is a permission with a name. You need the names for
**Advanced / raw permissions** in the editor, and for the [REST API](api.md).

A permission includes everything below it: `tasks.run` contains `tasks.run.start` and
`tasks.run.stop`. A star stands for anything, so `*.read` is seeing everything.

| Role | Permissions |
| --- | --- |
| Owner | `*` |
| Developer | `*.read`, `tasks.*`, `runners.*`, `checkins.*` |
| Operator | `*.read`, `tasks.run.start`, `tasks.run.inputs`, `tasks.run.stop`, `tasks.run.restart` |
| Viewer | `*.read` |

| Permissions | What they allow |
| --- | --- |
| `tasks.read` | See tasks and runs |
| `tasks.manage.create`, `.edit`, `.delete` | Create, change and delete tasks |
| `tasks.run.start`, `.stop`, `.restart` | Start and stop tasks and services, restart services |
| `tasks.run.inputs` | Fill in the [inputs](variables.md#inputs) of a task. Without it, a run starts with the defaults |
| `tasks.run.delete` | Delete runs |
| `logs.read` | See what runs printed |
| `runners.read` | See runners |
| `runners.manage.create`, `.edit`, `.delete` | Add, change and delete runners |
| `runners.manage.tokens` | Create and revoke runner tokens |
| `runners.manage.restart`, `.upgrade` | Restart and upgrade daemons |
| `checkins.read` | See check-ins |
| `checkins.manage.edit`, `.delete`, `.key` | Set up, change and delete check-ins, rotate the ping key |
| `notifications.read` | See notifications |
| `notifications.manage.channels`, `.rules` | Set up channels and rules |
| `members.read` | See members and roles |
| `members.manage.invite`, `.edit`, `.remove` | Invite people, change their roles, remove them |
| `org.read` | See the organization's settings |
| `org.manage.settings`, `.roles`, `.tokens`, `.audit` | Change settings, edit roles, manage API tokens, read the audit log |

To limit a permission to one runner or task, put its name in brackets after the first word:

| Permission | What it allows |
| --- | --- |
| `runners.[web-01].read` | See the runner web-01 |
| `runners.[web-01].tasks.run` | Start, stop and restart tasks on web-01, and delete their runs |
| `runners.[web-01].tasks.*` | Everything with the tasks on web-01 |
| `tasks.[01JD...].run.start` | Start one task. The ID is the part of the task's address after `/tasks/` |
| `logs.[01JD...].read` | See the output of one task |

## Audit log

The audit log answers "who changed this?". It records who created, changed or deleted tasks, runners,
members, roles, tokens and notification settings, and who started or stopped something by hand, each
with the time and IP address. Runs started by a schedule and sign-ins aren't in it.

When a task was changed, click the entry to see [what changed in
it](tasks.md#see-what-changed-and-go-back).

It needs a [license key](license-key.md). Owners find it at the bottom of **Settings**, under **Audit
log**. **Export CSV** saves it as a file.

Entries are kept for 90 days. You can make that longer with **Keep audit log for** in **Settings**, but
not shorter, so that nobody can cover their tracks.
