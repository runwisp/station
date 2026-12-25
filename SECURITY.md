# Security Policy

## Reporting a vulnerability

If you find a security issue in RunWisp Station, report it privately, not in a public GitHub issue. Email runwisp@poppycake.eu with:

- A description of the vulnerability and its impact
- Steps to reproduce (a proof-of-concept is ideal)
- The version or commit you tested against
- Any suggested mitigation (optional)

If you'd like to encrypt the report, ask in the first message and we'll exchange a key out-of-band.

We usually acknowledge a report within a few days and assess it within two weeks of that, then tell you when to expect a fix. If you haven't heard back within a week, write again. Reporters are credited in the release notes and [CHANGELOG.md](CHANGELOG.md) unless they ask not to be. There is no bug bounty.

## Supported versions

Security fixes ship only on the latest release; there are no patch backports for older releases.

## Verifying a download

Images and the `SHA256SUMS` attached to each release are signed with cosign (keyless, from this repository's release workflow):

```sh
cosign verify docker.io/runwisp/station:<tag> \
  --certificate-identity-regexp '^https://github.com/runwisp/station/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com

cosign verify-blob SHA256SUMS --bundle SHA256SUMS.sigstore.json \
  --certificate-identity-regexp '^https://github.com/runwisp/station/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
sha256sum -c SHA256SUMS --ignore-missing
```

## Trust model

- Station never runs task code itself. Tasks run on daemons, as the daemon's user. Anyone who can create or edit a task in an organization can run code on that organization's runners. That's what the `tasks.manage` permission grants; give it accordingly.
- Organizations are the tenant boundary. A member sees and acts only on the organizations they belong to, limited by their role's permissions.
- There are three credentials:
  - A session cookie for the dashboard, issued after email and password sign-in (passwords are hashed with bcrypt) or single sign-on through the configured OpenID Connect provider.
  - API tokens (`rwapi_...`) for scripts, scoped to one organization and the creating user's permissions.
  - Runner tokens (`rwrun_...`) authenticate a daemon's WebSocket. The daemon never sends the token: it proves it holds it, and the session is encrypted with keys derived from it. A runner token can pick up that runner's runs and report their results, nothing more.
- Sessions, API tokens and emailed links (verification, reset, invite) are stored as SHA-256 digests. A runner token is stored as a key derived from it, encrypted with a key derived from `RUNWISP_AUTH_SECRET_KEY`. Notification channel credentials are encrypted with `RUNWISP_NOTIFY_SECRET_KEY`, or a key derived from `RUNWISP_AUTH_SECRET_KEY` when it's unset.
- The data directory and the database are inside the trust boundary. Anyone who can read them, or who holds `RUNWISP_AUTH_SECRET_KEY`, can impersonate the station.
- In every signup mode, the first account can only be created with the one-time setup link the station logs at boot.

## In scope

- Authentication bypass, session forgery, or misuse of email links (verification, reset, invite)
- Cross-organization access: reading or changing another organization's tasks, runs, logs, runners or settings
- Privilege escalation within an organization past the member's role
- A runner token reaching anything beyond its own runner's runs
- Injection into the REST API, SSE streams, notification channels or emails
- CSRF against the dashboard
- Path traversal or arbitrary file access through log storage
- Spoofing the client IP or scheme past `RUNWISP_HTTP_TRUSTED_PROXIES`
- Insecure defaults in the binary or the image
- Vulnerabilities in direct dependencies that meaningfully affect Station

## Out of scope

- Code execution through a task by a member who is allowed to edit tasks. That's what tasks are for.
- Anything reachable after reading the data directory, the database or the environment.
- Open signup when the operator set `RUNWISP_SIGNUP_MODE=open`.
- Missing security headers when a reverse proxy is in front of the station; those are the proxy's job.
- Findings against `runwisp.com` or `docs.runwisp.com`. Those are separate properties, but email us and we'll route it.
- Social engineering, physical access, or supply-chain attacks against contributors.

## Deployment hardening

1. Serve it over HTTPS. Put a TLS-terminating reverse proxy in front, keep the station listening on loopback, and set `RUNWISP_HTTP_TRUSTED_PROXIES` to the proxy's address. Over plain HTTP, passwords, the session cookie, API tokens and log uploads travel in cleartext.
2. Keep `RUNWISP_AUTH_SECRET_KEY` secret and at least 32 random bytes (`openssl rand -hex 32`). See [Changing the auth secret](docs/backups.md#changing-the-auth-secret) for what rotating it invalidates.
3. Leave signup at its default unless you mean to let anyone who reaches the station create an account. Invite the rest of your team.
4. Give `tasks.manage` only to people you'd trust with a shell on your runners.
5. Back up the Postgres database and the data directory ([Backups](docs/backups.md)) and keep the backups as private as the station itself.
6. Stay on the latest release.
