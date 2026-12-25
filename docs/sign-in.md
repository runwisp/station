# Email and single sign-on

## Email

Without SMTP the station works, but nothing is mailed: no invites (you copy
the invite link instead), no "Forgot password", no email verification, no
email notification channels that use the station's relay.

```sh
RUNWISP_SMTP_HOST=smtp.example.com
RUNWISP_SMTP_PORT=587
RUNWISP_SMTP_USERNAME=station@example.com
RUNWISP_SMTP_PASSWORD=...
RUNWISP_SMTP_FROM=RunWisp Station <station@example.com>
```

TLS follows the port. On `465` the station connects with TLS straight away;
on any other port it requires STARTTLS and fails the send when the relay
doesn't offer it, so password reset links never cross the network in
plaintext. Two exceptions: a relay on `localhost`/`127.0.0.1`/`::1` may fall
back to plaintext, and `RUNWISP_SMTP_TLS=none` allows a plaintext relay
anywhere. Credentials are never sent over an unencrypted connection to a
non-loopback host. Certificates are checked against `RUNWISP_SMTP_HOST`.

Links in emails use `RUNWISP_DASH_URL`. When it's unset, the station uses the
address the instance operator (the first account) last signed in through.

### Email verification

`RUNWISP_REQUIRE_EMAIL_VERIFICATION` defaults to `auto`: on when SMTP is
configured. While it is on, an unverified account can't sign in. Someone who
signs up through an invite joins the organization right away and gets a
verification link they need before their next sign-in.

A changed email address takes effect when the link mailed to the new address
is opened, within 48 hours. Until then the old one stays in use for signing
in, password resets and invites. To call the change off, put the old address
back on the profile page. A new password calls it off too.

## Who can sign up

The first account always needs the setup link the station logs at boot; see
[First account](administration.md#first-account). After that,
`RUNWISP_SIGNUP_MODE` decides (the Station page shows the current mode):

| Mode | |
| --- | --- |
| `invite-only` | People join through an invite. The default (`auto`). |
| `open` | Anyone who can reach the station can create an account and their own organization. |
| `disabled` | No new accounts at all, invites included. |

`RUNWISP_ORGS_PER_USER` (1) caps how many organizations one account may
create.

## Lost password

With SMTP configured, use "Forgot password" on the sign-in page. Without it,
reset the password from the station's shell:

```sh
docker compose exec station /station reset-password you@example.com
# with the station stopped:
docker compose run --rm station reset-password you@example.com
```

It prints a new random password and signs that user out everywhere. Change it
on the profile page after signing in. It works whether the station is running
or not, and also when password sign-in is turned off for single sign-on.

Neither way turns off [two-factor sign-in](#two-factor-sign-in): the new
password still needs a code.

## Two-factor sign-in

Turn it on from your profile page: confirm your password, scan the QR code
with an authenticator app (any that does TOTP) and type the code it shows.
From then on, signing in with your password also asks for a code. Turning it
on signs out your other sessions.

You also get ten recovery codes. Each signs you in once in place of an app
code; keep them somewhere other than your phone. They are shown only then,
but the profile page makes new ones, which replace the old. That, and turning
two-factor sign-in off, takes your password.

An app code works once and for about a minute, so the station's clock has to
be right. After 10 tries at a code in 15 minutes the account has to wait,
whichever browser they came from.

API tokens and runner tokens never need a code.

### Lost phone

Sign in with a recovery code ("Use a recovery code" on the sign-in page), then
turn two-factor sign-in off and on again to set up the new phone.

If the recovery codes are gone too, whoever runs the station turns it off from
the station's shell, whether the station is running or not:

```sh
docker compose exec station /station reset-two-factor you@example.com
# with the station stopped:
docker compose run --rm station reset-two-factor you@example.com
```

Their password then signs them in alone. If it may be known to someone else,
[reset it](#lost-password) first.

### With single sign-on

Signing in through a provider never asks for a Station code; require the
second factor at the provider. An account without a password has no two-factor
sign-in in Station.

An account that turned it on and [is linked](#what-linking-changes) to a
provider later keeps it. It isn't asked for while the account signs in through
the provider, and applies again whenever its password does, for example after
`RUNWISP_OIDC_*` is removed.

## Single sign-on (OpenID Connect)

Station signs users in through one OpenID Connect provider (Keycloak,
Authentik, Dex and so on), next to passwords or instead of them.

Register a confidential client at the provider with this redirect URI:

```
https://station.example.com/api/v1/auth/oidc/callback
```

(`RUNWISP_DASH_URL` plus `/api/v1/auth/oidc/callback`, or the address the
browser uses when that's unset.) Then:

```sh
RUNWISP_OIDC_ISSUER=https://id.example.com/realms/main
RUNWISP_OIDC_CLIENT_ID=runwisp-station
RUNWISP_OIDC_CLIENT_SECRET=...
RUNWISP_OIDC_NAME=Keycloak                    # button: "Sign in with Keycloak"
# RUNWISP_OIDC_ALLOWED_DOMAINS=example.com     # only these email domains
# RUNWISP_OIDC_ONLY=true                       # turn password sign-in off
```

The issuer must be `https://` (plain `http://` only on loopback). If it's down
when the station boots, the station starts anyway and tries discovery again
on the next sign-in.

### Enterprise identity providers

Any provider works without a license key, except these enterprise ones,
recognized by the issuer's host:

| Provider | Issuer |
| --- | --- |
| Microsoft Entra ID (Azure AD) | `login.microsoftonline.com`, `.us`, `login.partner.microsoftonline.cn`, `sts.windows.net`, `sts.chinacloudapi.cn` |
| ADFS | any host, path `/adfs` |
| Okta | `*.okta.com`, `*.oktapreview.com`, `*.okta-emea.com`, `*.okta-gov.com`, `*.okta.mil` |
| Ping Identity | `auth.pingone.*`, `*.forgeblocks.com`, `*.id.forgerock.io` (ex ForgeRock) |
| IBM Verify | `*.verify.ibm.com`, `*.ice.ibmcloud.com` |
| Oracle Identity Cloud / OCI IAM | `identity.oraclecloud.com` and its subdomains |
| SAP Cloud Identity Services | `*.accounts.ondemand.com`, `*.accounts.cloud.sap`, `*.accounts400.ondemand.com`, `*.trial-accounts.ondemand.com`, `*.accounts.sapcloud.cn` |
| CyberArk Identity | `*.id.cyberark.cloud`, `*.my.idaptive.app` |
| OneLogin | `*.onelogin.com` |
| Cisco Duo SSO | `*.sso.duosecurity.com` |

Google Workspace, Keycloak, Authentik, Authelia, Zitadel, Kanidm, Pocket ID,
Dex, Auth0, JumpCloud, AWS IAM Identity Center, GitHub, GitLab and any other
provider are free. So are personal Microsoft accounts and Microsoft's
customer tenants (B2C, External ID).

These need a [license key](administration.md#license-key). Without one, or
when the key lapses, sign-in through the provider pauses:

- The sign-in button is replaced by a note that the provider needs a license
  key, and a sign-in already under way is refused. The station logs a warning
  at boot and on each refused attempt, and the Station page says so.
- People already signed in stay signed in, with the usual hourly check with
  the provider. Accounts, links, roles and API tokens are kept.
- The installation operator (the first account) can still sign in with a
  password, even with `RUNWISP_OIDC_ONLY=true` or an account linked to the
  provider, and set a key on the Station page. Without a password, give
  yourself one with [`station reset-password`](#lost-password). A fresh
  station can be claimed with a password through the setup link.
- Everyone else keeps the usual rules: no password for linked accounts, none
  at all with `RUNWISP_OIDC_ONLY=true`.

Single sign-on comes back as soon as a key is set, no restart needed.

### Keycloak

In your realm, *Clients → Create client*: type *OpenID Connect*, client ID
`runwisp-station`. Turn *Client authentication* on and keep only *Standard
flow*. Set *Valid redirect URIs* to the callback above and *Web origins* to
`https://station.example.com`. The secret is on the client's *Credentials*
tab, and the issuer is `https://<keycloak host>/realms/<realm>`.

Users need an email with *Email verified* on. Keycloak sets it when they
confirm the address; an admin can switch it on in the user's details.

### Authentik

Create an *OAuth2/OpenID Provider* (confidential client, the callback above,
the `openid`, `email` and `profile` scope mappings) and an application for
it. The issuer is `https://<authentik host>/application/o/<application slug>/`,
trailing slash included. Check that its email mapping reports
`email_verified` as true.

### Dex

Dex hands out a refresh token only for the `offline_access` scope:

```sh
RUNWISP_OIDC_SCOPES=openid email profile offline_access
```

Without it, sessions end when the ID token expires.

### How accounts are matched

The provider must send a verified email (`email` and `email_verified: true`
in the ID token), or the sign-in is refused.

The first sign-in through the provider matches an existing account by email
and links the two. Later sign-ins follow that link, so changing the email at
the provider keeps the account. An account whose address was never proven
(typed in while the station didn't verify email) is taken over instead, the
way "Forgot password" would: the provider's verified email proves who owns the
address, so the account's sessions and the API tokens it created end, its
password and two-factor sign-in are removed, and the person signing in gets the account with its
organization memberships.

The installation operator's account is the exception: it is never matched by
email, since a provider that lets people pick their own verified address would
hand over the whole station. The operator signs in with their password and
links the provider from their profile page. Until they do, they keep the
password form even with `RUNWISP_OIDC_ONLY`.

Someone without an account gets one only where signup allows it: anyone in
`open` mode, an invited address (the sign-in button on the invite page carries
the invite), or the first account through the setup link.

### What linking changes

Once an account is linked, it signs in through the provider only. Its
password sessions end, and its password and "Forgot password" stop working
while single sign-on is configured, so disabling someone at the provider
doesn't leave a password behind.

Every session is checked with the provider about once an hour using its
refresh token (stored encrypted). When the provider refuses, for example
because the user was disabled there, the session ends. When the provider
can't be reached, nobody is signed out and the check runs again a few minutes
later.

API tokens of a linked user only work while the provider has vouched for that
user recently: a sign-in or an accepted session check within the last
`RUNWISP_OIDC_API_TOKEN_DAYS` (30). A refused session check pauses them at
once. Paused tokens answer `401` with the reason and resume after the user
signs in through the provider again. So when you offboard someone at the
provider, their tokens stop within 30 days of their last sign-in, or right
away if they still had a session. `0` turns this check off.

### Locked out

Single sign-on paused for a missing license key: see
[Enterprise identity providers](#enterprise-identity-providers).

When the provider is down and nobody can sign in, remove the `RUNWISP_OIDC_*`
variables and restart. Linked accounts get their passwords back; with
`RUNWISP_OIDC_ONLY=true` set before, use
[`station reset-password`](#lost-password) to give yourself one.
