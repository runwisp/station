# Notification channels

A channel is a place Station sends [notifications](notifications.md) to, such as
a Slack channel, your phone or an on-call service. This page says what each kind
needs, where you get it, and what arrives.

Every channel is added the same way:

1. Open **Settings → Notifications**, go to the **Channels** tab and click **New
   channel**.
2. Choose the **Channel type** and give it a **Name**. The name is only for you.
3. Fill in the fields described below and click **Create channel**.
4. Click **Send test** in the message that appears. "RunWisp Station test
   notification" should arrive within a few seconds.
5. Add the channel to a [rule](notifications.md#rules). Until you do, nothing
   but tests is sent to it. The [Slack walkthrough](notifications.md#send-failures-to-slack)
   shows this with pictures.

Tokens, passwords and webhook URLs are stored encrypted and never shown again.
When you edit a channel, leave such a field blank to keep what's stored.

If you haven't picked one yet: [ntfy](#ntfy) takes two minutes and needs no
account, and [PagerDuty](#pagerduty) is for teams with an on-call rota.

## Slack

Slack needs a small app of your own that is allowed to post into one channel.
You make it once, without writing code.

1. Open <https://api.slack.com/apps> and click **Create New App**. If it
   asks how, choose **From scratch**. Name it `RunWisp` and pick your workspace. In some companies
   an administrator has to approve the app first.
2. In the app's settings, open **Incoming Webhooks** and switch **Activate
   Incoming Webhooks** on.
3. Click **Add New Webhook to Workspace**, choose the channel the messages should
   go to and confirm. For a private channel, you have to be a member of it.
4. Copy the URL that appears under **Webhook URLs for Your Workspace**. It starts
   with `https://hooks.slack.com/services/`.
5. In Station, paste it into **Incoming webhook URL**.

Leave **Channel override** empty. Slack only follows it for webhooks made the old
way, before Slack apps. To post to a second Slack channel, add another webhook in
the same Slack app and another channel in Station.

## Microsoft Teams

Teams takes messages through its Workflows app:

1. In Teams, open **Workflows** from the channel's **More options (…)** menu.
2. Pick the template **Send webhook alerts to a channel**.
3. Choose the team and the channel and click **Save**.
4. Copy the webhook URL Teams shows, and paste it into **Workflow URL** in
   Station.

Take that template and not one of the similar ones for "specific people" or
"people in an org". Those want the sender to sign in, which Station can't.

You get a card with the title, the details and a button that opens the run.

A workflow belongs to the person who made it and stops when their Microsoft
account is removed. Add a colleague as its co-owner.

If Station says "Workflow URL is an Office 365 connector", you pasted a link from
the old Incoming Webhook connector. Microsoft has shut those down, so create a
workflow as above.

## Discord

You need the Manage Webhooks permission on the Discord server.

1. In Discord, open **Server Settings → Integrations → Webhooks** and click
   **New Webhook**.
2. Click the new webhook, choose the channel it posts to and click **Copy Webhook
   URL**.
3. In Station, paste it into **Webhook URL**.

## Telegram

Messages come from a bot you create, and Station needs to know which chat to
write to.

1. In Telegram, open a chat with [@BotFather](https://t.me/botfather) and send
   `/newbot`. Answer its two questions. It replies with a token like
   `123456:ABC-DEF...`. That's the **Bot token**.
2. Open a chat with your new bot and send it any message. For a group, add the
   bot to the group instead and send `/start` there.
3. Find out the chat's number. Put your token in this command:

   ```sh
   curl https://api.telegram.org/bot123456:ABC-DEF.../getUpdates
   ```

   In the answer, look for `"chat":{"id":`. The number after it is the **Chat
   ID**. A group's number is negative, and the minus sign belongs to it.

If the answer is `"result":[]`, send the bot another message and run the command
again.

Leave **Parse mode** on **Plain text**. The messages have no formatting, so the
other modes look the same.

## ntfy

[ntfy](https://ntfy.sh) sends push messages to your phone. You don't need an
account:

1. Install the ntfy app and subscribe to a topic. A topic is a name you make up.
   On the public server anybody who knows the name can read your messages, so
   make it hard to guess, like `acme-alerts-7k2m9`.
2. In Station, enter the same name as the **Topic**.

The other two fields are for your own ntfy server: its address goes into **Server
URL**. If the server asks for a login, create a token on it with `ntfy token add
<user>` and paste it into **Access token**.

Failures arrive with high priority and warnings with the normal one. Good news
comes with low priority.

## Gotify

[Gotify](https://gotify.net) is a push server you run yourself.

1. In Gotify, open **Apps**, create an application called `RunWisp` and copy its
   token. Newer versions show the token only once.
2. In Station, enter your Gotify address as the **Server URL** and the token as
   the **Application token**.

If Gotify is on your own network, see [On your own network](#on-your-own-network).

## Pushover

1. Register an application at <https://pushover.net/apps/build> and copy its API
   token. That's the **Application token**.
2. Your user key is on <https://pushover.net/dashboard>. Enter it as the **User or
   group key**. With the key of a delivery group, everyone in the group gets the
   messages.

Failures and warnings come with normal priority, so your quiet hours in Pushover
still apply. Good news comes quietly.

## Email

Pick the type **Email (SMTP)**. If the station itself [can send email](email.md), all you fill in
is **Recipients**. Leave **SMTP host** empty.

Mail sent this way only reaches people who are members of the organization and
have confirmed their address. The reason: anyone who can add a channel could
otherwise send mail to the whole world through the company's mail server. Two
ways around it, for example for `alerts@example.com`:

1. Whoever runs the station can allow a whole domain with
   `RUNWISP_NOTIFY_MAIL_DOMAINS=example.com`. See
   [how to set a variable](configuration.md#set-a-variable).
2. Give the channel its own mail server: **SMTP host**, **Port**, **From
   address**, **Username** and **Password**. Then it can write to anyone.

Anyone else under **Recipients**, such as a member who left, is skipped and the rest get the mail.
**Send test** fails and names them.

The title of the notification becomes the subject.

## PagerDuty

PagerDuty calls whoever is on duty. You need the Manager role or higher there.

1. In PagerDuty, open **Services → Service Directory** and select the service the
   alerts belong to.
2. On its **Integrations** tab, click **Add another integration**, search for
   **Events API V2** and click **Add**.
3. Open the new integration in the list and copy its **Integration Key**.
4. In Station, paste it into **Integration key**. If your PagerDuty address
   contains `.eu.`, set **Service region** to **EU**.

**Send test** opens a real incident with low severity. Resolve it in PagerDuty
yourself.

After that, Station opens an incident when something fails and resolves it when
it works again:

| Opens an incident | Resolved by |
| --- | --- |
| Run failed, timed out, crashed or missed | The task's next successful run |
| Service failed or degraded | The service running again |
| Runner offline | The runner connecting again |
| Check-in failed or missed | A successful ping in time |
| Machine stopped pinging | The machine pinging again |
| Run skipped, run late, run taking too long, runner token expiring | You, in PagerDuty |

A task that keeps failing has one open incident, and later failures are added to
it. Events that are only information, such as a successful run, aren't sent.

An incident can be left open if you change something while it's open: you delete
or disable the task, turn off its notifications or the channel, or
edit the rule so it no longer covers it. Resolve such incidents in PagerDuty.

## Webhook

Use a webhook to receive notifications in a program of your own, or in any
service that accepts them as JSON. Station sends an HTTP `POST` to your URL for
every notification.

1. Enter your address as the **Endpoint URL**.
2. The form has already made a **Signing secret**. Copy it now and give it to your
   program, because Station never shows it again. With it, your program can check
   that a request really comes from your station.
3. If your endpoint needs a header of its own, such as `Authorization`, click
   **Add header**.

![The New channel form for a webhook with the endpoint URL and a generated signing secret with a Copy button.](images/webhook-channel.webp)

### A receiver you can run

This Python script checks the signature and prints each notification. It needs
nothing but Python 3.9 or newer. Save it as `receiver.py`:

```python
import base64, hashlib, hmac, json, os, time
from http.server import BaseHTTPRequestHandler, HTTPServer

SECRET = os.environ["WEBHOOK_SECRET"]  # whsec_..., from the channel's form


def verify(headers, body):
    msg_id, ts = headers["webhook-id"], headers["webhook-timestamp"]
    if not msg_id or not ts or abs(time.time() - int(ts)) > 300:
        return False  # unsigned, or older than 5 minutes
    key = base64.b64decode(SECRET.removeprefix("whsec_"))
    mac = hmac.new(key, f"{msg_id}.{ts}.".encode() + body, hashlib.sha256)
    expected = "v1," + base64.b64encode(mac.digest()).decode()
    return hmac.compare_digest(expected, headers["webhook-signature"] or "")


class Handler(BaseHTTPRequestHandler):
    def do_POST(self):
        body = self.rfile.read(int(self.headers["content-length"]))
        if not verify(self.headers, body):
            self.send_response(401)
            self.end_headers()
            return
        event = json.loads(body)
        print(event["kind"], event["severity"], event["title"], flush=True)
        self.send_response(204)
        self.end_headers()


HTTPServer(("", 9000), Handler).serve_forever()
```

Start it with the secret from the form:

```sh
WEBHOOK_SECRET='whsec_...' python3 receiver.py
```

It listens on port 9000. With `http://<its address>:9000/` as the **Endpoint
URL**, **Send test** makes it print:

```text
test info RunWisp Station test notification
```

If it runs on your own network, you have to
[allow that first](#on-your-own-network). If **Send test** says "HTTP 401", the
secret in the channel and the one in the script differ.

### What is sent

```http
POST / HTTP/1.1
Content-Type: application/json
webhook-id: 01MAM5F0DTK6H5KVP4DHA7WDBQ
webhook-timestamp: 1798120636
webhook-signature: v1,vEskd8m4v8Mxb2LDJbNsf5iKosSYI47Xc3Q9re3OY9U=

{
  "title": "web-01/send-invoices failed",
  "body": "Exit code 1\nThu 24 Dec 2026, 13:57:16 UTC\nView run: https://station.example.com/tasks/...",
  "id": "01MAM5F0DTK6H5KVP4DHA7WDBQ",
  "kind": "run.failed",
  "severity": "error",
  "occurredAt": "2026-12-24T13:57:16.925Z",
  "count": 1,
  "orgId": "acme",
  "runnerId": "web-01",
  "taskId": "01MAM5DH6B53DNC23Q749V8Q1D",
  "taskName": "send-invoices",
  "runId": "01MAM5F0DTK6H5KVP4DHA7WDBQ",
  "exitCode": 1,
  "link": "https://station.example.com/tasks/..."
}
```

| Field | Meaning |
| --- | --- |
| `title`, `body` | The message as people read it. The wording can change, so use the other fields in a program. |
| `id` | Identifies the notification. If Station sends it again because the first try failed, the `id` is the same, so you can skip duplicates. |
| `kind` | The [event](notifications.md#events), such as `run.failed`, or `test`. |
| `severity` | `info`, `warn` or `error`. |
| `occurredAt` | When it happened. |
| `count` | How many times it happened lately. See [Repeats](notifications.md#repeats). |
| `orgId`, `runnerId` | The organization and the runner. |
| `taskId`, `taskName` | The task or service. |
| `runId`, `exitCode` | The run and its exit code. For a check-in, the exit code it reported. |
| `endReason` | Why the run ended, if the server said so. `closed` on a [check-in all-clear](check-ins.md) that no ping brought. |
| `checkIn`, `machine` | The check-in, or the machine that stopped pinging. |
| `detail` | More about it, such as an error message. |
| `link` | The page about it in the dashboard. |

A field that doesn't apply is left out. New fields may be added later, so ignore
the ones you don't know.

Answer with any `2xx` status. After anything else, or no answer within 15
seconds, Station tries again, up to 5 times in all.

### Check the signature in other languages

The signature follows [Standard Webhooks](https://www.standardwebhooks.com), and
that project has ready-made libraries for most languages. Give the library the
secret, the three `webhook-` headers and the body exactly as it arrived, before
parsing the JSON.

To replace the secret, edit the channel, click **Generate** next to **Signing
secret**, copy the new one to your program and save.

## On your own network

Station refuses to send to private addresses, such as `192.168.1.20` or
`localhost`. You see "points at a private address". This protects your internal
servers: everyone who may add channels could otherwise use the station to reach
them.

If you trust those people, for example because it's only you, whoever runs the
station can allow it by setting `RUNWISP_NOTIFY_ALLOW_PRIVATE` to `true`. See
[how to set a variable](configuration.md#set-a-variable).

In that case, `localhost` means the station's own container when it runs in
Docker. Use the machine's address on the network instead.
