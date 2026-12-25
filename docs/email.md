# Email

Station can send mail through a mail server you already have: invites, password resets
and, if you like, alerts. Station works without it too. Then you send invite links to
people yourself, and somebody with access to the server has to reset lost passwords.

You need the address of an SMTP server and usually a username and password for it. Your
company's mail provider has these, and so do services like Amazon SES or Mailgun.

## Set it up

Keep one browser window signed in to Station until the test mail has arrived. The first sign-in
after this change needs a working mail server. [The reason](#confirmed-addresses) is below.

1. On the server where Station is installed, add these lines under the station's
   `environment:` in `compose.yml`, with your own values:

   ```yaml
         RUNWISP_SMTP_HOST: smtp.example.com
         RUNWISP_SMTP_PORT: "587"
         RUNWISP_SMTP_USERNAME: station@example.com
         RUNWISP_SMTP_PASSWORD: ${RUNWISP_SMTP_PASSWORD}
         RUNWISP_SMTP_FROM: "RunWisp Station <station@example.com>"
   ```

   Put the password into `.env` in the same directory:

   ```sh
   RUNWISP_SMTP_PASSWORD='the password'
   ```

   [Set a variable](configuration.md#set-a-variable) explains the two files, and what to do
   if you don't use Docker Compose.

2. Restart the station with the new values:

   ```sh
   docker compose up -d
   docker compose logs station | grep "email delivery"
   ```

   The last line should say `email delivery enabled`, with your mail server's name.

3. Test it. Open the station in a private browser window, click **Forgot password?** and
   enter your address. You get a mail with the subject "Reset your RunWisp password" within
   a minute. Open its link and choose a password.

   This signs you out everywhere and deletes the API tokens you made. If scripts use your tokens,
   only check that the mail arrives, and don't open the link.

If the links in the mails don't start with the address people use, set `RUNWISP_DASH_URL`
in `.env`, for example `RUNWISP_DASH_URL=https://station.example.com`.

To get alerts by email too, add an [email channel](channels.md#email).

## When no mail arrives

The page can't tell you why, because it never says whether an address has an account. This
finds the reason:

1. Look into the spam folder.
2. In Station, open **Settings → Notifications → Channels**. Create a channel of the type
   **Email (SMTP)** with your own address under **Recipients** and nothing under **SMTP host**.
3. Click **Send test**. If the mail server refuses, you see its answer right there.

| The message contains | What to do |
| --- | --- |
| `connection refused`, `i/o timeout` | The host or port is wrong, or a firewall is in between. Many hosting providers block port 25. Use 587 or 465. |
| `no such host` | The name in `RUNWISP_SMTP_HOST` has a typing error. |
| `relay does not offer STARTTLS` | The server can't encrypt on this port. See [Encryption](#encryption). |
| `535` | The username or password is wrong. Some providers want an app password in place of your normal one. |
| `is not a verified member` | You entered an address that's not a member's, or one that's [not confirmed](#confirmed-addresses) yet. |

If the station doesn't start at all and its log says `RUNWISP_SMTP_FROM is empty`, add
that variable.

## Confirmed addresses

Once email is set up, Station wants to know that everybody's address is their own. Whoever
hasn't shown that gets a mail with a link at their next sign-in and has to open it first.
The link works for 48 hours. That includes you, and accounts that existed before you set
up email. Resetting a password by mail confirms the address as well, so the test above
takes care of yours.

A changed email address takes effect when the link mailed to the new address is opened, within 48
hours. Until then the old one stays in use for signing in, password resets and invites. To call the
change off, put the old address back on the **Profile** page. A new password calls it off too.

If mail doesn't work and you can't sign in anymore, there are two ways back:

1. Reset your password on the server. This also marks your address as confirmed:

   ```sh
   docker compose exec station /station reset-password alex@example.com
   ```

2. Turn the check off for everyone by setting `RUNWISP_REQUIRE_EMAIL_VERIFICATION` to
   `"false"`.

## Encryption

Station encrypts the connection to the mail server. On port 465 it does so from the start,
on any other port with STARTTLS. If the server offers neither, nothing is sent.

Some companies have a mail relay on the internal network that has no encryption and wants no
password. For that, set `RUNWISP_SMTP_TLS: none` and leave the username out. Station never
sends a password over an unencrypted connection, unless the mail server runs on the same
machine.
