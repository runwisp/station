# Single sign-on

If your company already has one login for everything, people can use it for Station too. They
click **Sign in with Keycloak** (or whatever yours is called) and don't need another password.
When you disable somebody's company account, they also lose access to Station.

Station works with login servers that speak OpenID Connect, a common standard. These are free:
Keycloak, Google Workspace, Authentik, Authelia, Zitadel, Auth0, GitLab, Dex and most others.
[Microsoft Entra ID, Okta and some others](#enterprise-identity-providers) need a license key.

This page calls the login server "the provider". A station can have one. You need to be an
administrator there, and you need access to the server where Station is installed.

## Set it up

The example uses Keycloak and a station at `https://station.example.com`. With another provider,
do step 1 there. Notes on [other providers](#other-providers) are below.

1. Tell the provider about Station. In Keycloak's admin console, choose your realm, then:
   1. Open **Clients** and click **Create client**. Leave the type at **OpenID Connect**, enter the
      **Client ID** `runwisp-station` and click **Next**.
   2. Switch **Client authentication** on. Keep **Standard flow** ticked and nothing else. Click
      **Next**.
   3. Under **Valid redirect URIs**, enter this address with your station's name, and click **Save**.
      Keycloak sends people back there after they sign in:

      ```text
      https://station.example.com/api/v1/auth/oidc/callback
      ```

   4. Open the tab **Credentials** and copy the **Client Secret**.

2. Give these values to the station. On its server, add them under the station's `environment:` in
   `compose.yml`:

   ```yaml
         RUNWISP_OIDC_NAME: Keycloak
         RUNWISP_OIDC_ISSUER: https://id.example.com/realms/main
         RUNWISP_OIDC_CLIENT_ID: runwisp-station
         RUNWISP_OIDC_CLIENT_SECRET: ${RUNWISP_OIDC_CLIENT_SECRET}
   ```

   The issuer is the provider's address. For Keycloak it ends with `/realms/` and the name of your
   realm. The name is what people see on the button.

   Put the secret into `.env` in the same directory, and also your station's address if it isn't
   there yet:

   ```sh
   RUNWISP_OIDC_CLIENT_SECRET='the client secret'
   RUNWISP_DASH_URL=https://station.example.com
   ```

   [Set a variable](configuration.md#set-a-variable) explains the two files, and what to do if you
   don't use Docker Compose.

3. Restart the station with the new values:

   ```sh
   docker compose up -d
   docker compose logs station | grep "single sign-on"
   ```

   You should see `single sign-on enabled`. If it also says `provider unreachable`, the station can't
   open the issuer's address. Check it for typos and try it with `curl` on the station's server.

4. Link your own account. If you created the first account on this station, you're its operator, and
   the station doesn't connect that account to the provider by itself. Sign in with your password as
   before, click your name at the top right, choose **Profile** and click **Link Keycloak**.

5. Test it with a colleague who already has an account. The sign-in page now has the button **Sign in
   with Keycloak** above the password fields.

## Who gets in

- People who already have an account with the same email address. The account is linked to the
  provider the first time they use the button. It keeps its organizations and roles, and they're
  signed out in their other browsers.
- People with an [invite](access.md#inviting-people). They open the link in the invite and sign in with
  the button.
- Everybody else at the provider is refused, unless [sign-up is open](sign-in.md#who-can-sign-up).

Being in the company directory doesn't put anybody into your organization, and Station doesn't take
over groups. You still invite people and choose their role in Station.

To let in only addresses of your company, set `RUNWISP_OIDC_ALLOWED_DOMAINS: example.com`. Separate
several with commas.

One case can surprise people. If an account's address was never confirmed, somebody else could have
typed it in. So when its real owner comes in through the provider, Station deletes the account's old
password, two-factor sign-in and API tokens.

## Turn passwords off

Once everybody has used the button, set `RUNWISP_OIDC_ONLY: "true"`. The sign-in page then shows only
the button, and everybody who signed in with a password is signed out.

Link your own account first, or you lock yourself out. [Locked out](#locked-out) has the way back.

## What changes for a linked account

- Its password no longer works in Station. The password stays stored, for the day you turn single
  sign-on off.
- Station doesn't ask for a [two-factor code](sign-in.md#two-factor-sign-in). Turn on two-factor
  sign-in at the provider.
- About once an hour, Station asks the provider whether the person may still sign in. If you've
  disabled them, they're signed out. If the provider can't be reached, everybody stays signed in.
- Its API tokens stop working when the provider refuses the person, or hasn't confirmed them for 30
  days. They work again after the next sign-in. If a script uses such a token, its owner has to sign
  in now and then, or you change the limit with
  [`RUNWISP_OIDC_API_TOKEN_DAYS`](configuration.md#single-sign-on).

The hourly check needs a refresh token from the provider. Keycloak sends one by itself. Some other
providers don't, and then people have to click the button again when their sign-in expires, often
after an hour. The notes below say what to do.

## Other providers

Every provider asks for the same things under slightly different names: a web application with a
secret, and the redirect address ending in `/api/v1/auth/oidc/callback`.

The provider also has to confirm that the person's email address is verified, with the field
`email_verified`. Without it, Station refuses the sign-in, because it finds accounts by their address.

### Keycloak

Each user needs an email address with **Email verified** on. Keycloak turns it on when people confirm
their address. An administrator can also do it, on the user's page under **Users**.

### Google Workspace

1. In the [Google Cloud console](https://console.cloud.google.com/auth/clients), open **Clients** and
   create one of the type **Web application**.
2. Add the redirect address under **Authorized redirect URIs**. Google accepts only `https://` and a
   real domain name.
3. Copy the client ID and the secret. Google shows the secret only once.

Use this in `compose.yml`, with the secret in `.env` as above:

```yaml
      RUNWISP_OIDC_NAME: Google
      RUNWISP_OIDC_ISSUER: https://accounts.google.com
      RUNWISP_OIDC_CLIENT_ID: 1234567890-abc.apps.googleusercontent.com
      RUNWISP_OIDC_CLIENT_SECRET: ${RUNWISP_OIDC_CLIENT_SECRET}
      RUNWISP_OIDC_ALLOWED_DOMAINS: example.com
```

If Google shows an error right after the setup, wait. Its changes can take from five minutes to a few
hours.

With Google, people have to click the button again after about an hour, because Station gets no refresh
token from it.

### Authentik

1. Under **Applications**, create an application with the provider type **OAuth2/OIDC**. Choose a
   confidential client and add the redirect address.
2. Since version 2025.10, Authentik says about every address that it isn't verified. If you know that
   the addresses of your users are right, create a **Scope Mapping** under **Customization → Property
   Mappings** with the scope name `email` and this expression:

   ```python
   return {
       "email": request.user.email,
       "email_verified": True,
   }
   ```

3. In the provider's settings, replace the default `email` mapping with yours, and add the mapping
   `offline_access`. That one allows the refresh token.

Then set these in `compose.yml`, next to the name, ID and secret:

```yaml
      RUNWISP_OIDC_ISSUER: https://auth.example.com/application/o/station/
      RUNWISP_OIDC_SCOPES: openid email profile offline_access
```

`station` is the slug of your application in Authentik. Keep the slash at the end.

### Dex

Dex sends a refresh token only if Station asks for it. Add this line:

```yaml
      RUNWISP_OIDC_SCOPES: openid email profile offline_access
```

## When it doesn't work

The sign-in page shows the reason. The station's log has more: `docker compose logs station | grep
"single sign-on"`.

| Message | What to do |
| --- | --- |
| Keycloak did not confirm a verified email address for your account. | Turn on **Email verified** for this user at the provider. See the notes on your provider above. |
| There is no account for this email, and this station only lets new users join with an invite. | [Invite](access.md#inviting-people) the person, with the address they have at the provider. |
| This email belongs to the station's operator. | Sign in with your password and link the provider on your profile. |
| Your email domain is not allowed to sign in to this station. | Add the domain to `RUNWISP_OIDC_ALLOWED_DOMAINS`. |
| This email belongs to an account linked to a different Keycloak identity. | The person was deleted and created again at the provider, or somebody else had the address before. The old account has to go first. [Turn single sign-on off](#locked-out) for a moment, sign in as that account with a password from [`reset-password`](sign-in.md#lost-password), and delete it on its profile page. Then invite the person again. |
| Keycloak can't be reached right now. | The station can't open the issuer's address, or the issuer isn't written exactly as the provider writes it. A missing slash at the end is enough. |
| Sign-in with Okta needs a license key on this station. | [Get a key](license-key.md). |
| An error page of the provider about the redirect URI | The address there has to match exactly. Compare it with `RUNWISP_DASH_URL`. |

## Enterprise identity providers

These need a [license key](license-key.md), which is free during Early Access. Station recognizes them
by the address in `RUNWISP_OIDC_ISSUER`:

| Provider | Address |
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

Personal Microsoft accounts and Microsoft's customer tenants (B2C, External ID) don't need a key.

Entra ID doesn't send `email_verified` by itself, and Station refuses its users without it. Microsoft
describes how to add a [claim with a constant value](https://learn.microsoft.com/en-us/entra/identity-platform/jwt-claims-customization)
to the token. It would be `email_verified` with the value `true`. This isn't tested with Station yet,
so try it with one person before you plan on it.

If the key is missing or runs out, nobody new can sign in through the provider. People who are signed
in stay signed in, and nothing is deleted. The operator can sign in with a password and enter a key on
the **Station** page.

## Locked out

If the provider is down or a setting is wrong, turn single sign-on off for a while:

1. Put a `#` in front of the `RUNWISP_OIDC_...` lines in `compose.yml` and run `docker compose up -d`.
2. Sign in with your password. Linked accounts can use theirs again. If you never had one,
   [make one on the server](sign-in.md#lost-password).
3. When the provider works again, remove the `#` and run `docker compose up -d` once more.
