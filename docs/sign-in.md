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

