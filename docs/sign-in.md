# Signing in

You sign in to Station with your email address and a password. This page is for the days when that
doesn't work, and shows how to protect an account with codes from your phone.

If your company has its own login, such as Keycloak or Google, Station can use that instead. See
[Single sign-on](single-sign-on.md).

## Lost password

If the station [can send email](email.md):

1. Click **Forgot password?** on the sign-in page and enter your address.
2. Open the link in the mail within 15 minutes and choose a new password.

If it can't, nothing arrives. Then ask the person who runs the station. They run this command on its
server, in the directory with `compose.yml`:

```sh
docker compose exec station /station reset-password sam@example.com
```

It prints a new password for you:

```text
New password for sam@example.com: K7QDM3XRVT5PHC2WN4LSZB6YFA
All their sessions were signed out. Change it from the profile page after signing in.
```

If the station isn't running, use `docker compose run --rm station reset-password sam@example.com`. For
the other ways to install Station, see [Commands](install.md#commands).

Every way to reset a password also deletes the API tokens you made, because whoever had your password
could have made some. Create new ones for your scripts.

To change a password you know, click your name at the top right and choose **Profile**. Use **Current
password** and **New password** there.

## Two-factor sign-in

With two-factor sign-in, a stolen password isn't enough. You also need a code from an app on your
phone, and it changes every 30 seconds. Turn it on at least for owners and developers, since they can
run any script on your servers.

You need an authenticator app, such as Google Authenticator, Aegis, or a password manager that shows
codes.

1. Click your name at the top right and choose **Profile**.
2. Switch on **Two-factor sign-in**, enter your password and click **Continue**.
3. Scan the picture with the app. If you can't scan it, copy the characters below it into the app.

   ![The dialog "Scan the QR code" with the code to scan, the same key as text, and a field for the code from the app.](images/two-factor.webp)

4. The app now shows six digits. Type them under **Code from your authenticator app** and click **Turn
   on**.
5. You see ten recovery codes, and only this once. Each lets you in one time without the phone. Save
   them somewhere else than on the phone, for example in a password manager, then click **Done**.

From now on, Station asks for a code after your password. Other browsers where you were signed in are
signed out.

Your profile shows how many recovery codes are left. **Replace** makes ten new ones, and the old ones
stop working.

### If a code is refused

"This code is wrong or was already used" usually has one of these reasons:

- The code has changed in the meantime. Wait for the next one, since each works only once.
- The clock of your phone is wrong. The codes depend on the time. Turn on automatic time in the phone's
  settings.
- The clock of the station's server is wrong. Then everybody has the problem. `timedatectl` on the
  server shows it.

After 10 wrong codes, Station refuses all codes for up to 15 minutes. The same goes for 10 wrong
passwords.

### Lost phone

1. Enter your password as usual. When Station asks for the code, click **Use a recovery code** and enter
   one of yours.
2. On your profile, switch **Two-factor sign-in** off, then on again with the new phone.

If you don't have the recovery codes either, the person who runs the station can turn it off for you:

```sh
docker compose exec station /station reset-two-factor sam@example.com
```

They should be sure that it's really you who's asking.

## Who can sign up

People can only create an account with an [invite](access.md#inviting-people). The one exception is the
first account, which needs the [setup link](install.md#first-account) from the station's log.

Whoever runs the station can change that with `RUNWISP_SIGNUP_MODE`:

| Value | Who can create an account |
| --- | --- |
| `invite-only` | People with an invite. This is the default. |
| `open` | Everyone who can reach the station. They don't see your organization. They make one of their own and connect their own servers. |
| `disabled` | Nobody, not even with an invite. |

[Set a variable](configuration.md#set-a-variable) explains how.

## Messages on the sign-in page

| Message | What to do |
| --- | --- |
| Invalid email or password. | Check both. Station doesn't say which one is wrong. If you're stuck, [reset the password](#lost-password). |
| Too many attempts. Try again in a few minutes. | Somebody tried 10 wrong passwords or codes. Wait up to 15 minutes. |
| Check your email | You have to confirm your address first. Open the link in the mail. If no mail comes, the person who runs the station finds help at [When no mail arrives](email.md#when-no-mail-arrives). |
| Password sign-in is turned off. Use single sign-on. | Use the button **Sign in with** and your company's login. |
| This station can't read your authenticator setup anymore. | The station's secret key was changed. Sign in with a recovery code, then set up two-factor sign-in again. |
| Sign-up on this station needs an invite. | Ask an owner of the organization to invite you. |
| This setup link isn't this station's current one. | Get the current one from the station's log: `docker compose logs station \| grep setup=`. |

If you sign in and land on the sign-in page again, the browser didn't keep the session.
[Troubleshooting](troubleshooting.md#you-sign-in-and-land-on-the-sign-in-page-again) says why.
