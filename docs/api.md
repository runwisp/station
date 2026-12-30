# REST API

The API lets a script do what you do in the dashboard: start a run, see how it ended, create
tasks. A common use is a deploy from CI. When the tests have passed, your GitHub Actions or
GitLab pipeline starts the task `deploy-shop` on web-02, waits for the result, and turns red
if the deploy failed.

This page goes from the first request to that pipeline. The full list of requests and fields
is on your own station at `https://station.example.com/api-docs/`, or under **API** at the
bottom of the sidebar. The OpenAPI file, for code generators, is at `/openapi.yaml`.

## Create a token

A script can't sign in with a password, so it sends a token with each request.

1. Open **Settings → API tokens** and click **New token**. Only owners of the organization
   can do this. If you aren't one, ask an owner to create the token for you.
2. Give it a **Name** that says where it's used, so that you know later what stops working
   when you delete it.
3. Under **Permissions**, **Trigger runs** is right for CI: it can look at tasks and runs,
   and start them, and nothing else. If the script should also read logs, choose **Custom**
   and add **View logs**.
4. Click **Create token** and copy it. It's shown only this once.

![The New API token dialog. The name is GitHub Actions deploy, it expires after 90 days, and the permission is Trigger runs.](images/api-token.webp)

The next screen also shows a finished `curl` command for one of your tasks. In its address,
`/orgs/acme/` has the ID of your organization, which you need for every request. You also
find the ID at the top of the sidebar, in small letters under the organization's name.

Treat the token like a password: store it in the secrets of your CI, never in git. A token
can't do more than the person who created it. It stops working when it expires, and also
when that person changes their password or leaves the organization. For CI, it's better to
create it with an account that doesn't belong to one person.

## Make a first request

Put the token and the address in variables, so that the commands stay short. Use your own
address and organization ID:

```sh
STATION_TOKEN=rwapi_...
api=https://station.example.com/api/v1/orgs/acme
```

Now ask for the task `deploy-shop`:

```sh
curl -H "Authorization: Bearer $STATION_TOKEN" "$api/tasks?q=deploy-shop"
```

The answer is JSON. This is a shortened version:

```json
{
  "tasks": [
    {
      "id": "01MAM5RZ7GSX3MKD0ZXKQ0VJ1T",
      "runnerId": "web-02",
      "name": "deploy-shop",
      "lastRunStatus": "ok",
      "runnerOnline": true
    }
  ],
  "total": 1
}
```

If you get an error instead, `detail` says why. "You are not signed in." means that the
token is wrong, expired or incomplete.

## Starting a run

This is what **Run now** does, with a version typed into the dialog:

```sh
curl -X POST "$api/runners/web-02/tasks/deploy-shop/dispatch" \
  -H "Authorization: Bearer $STATION_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{"inputValues": {"VERSION": "1.4.2"}}'
```

The answer has the ID of the new run:

```json
{ "accepted": true, "runId": "01MAM6SV1YS4R14ZK58WHWYJVJ" }
```

The address contains the runner and the name of the task. `inputValues` has the task's
[inputs](variables.md#inputs). For a task without any, or to use the defaults, send `-d
'{}'`; a request without a body is refused.

`accepted` means that the run is created. It doesn't say that it worked, or even that it has
started. If web-02 is offline, the run [waits for it](runners.md#online-and-offline).

If the network fails while you send this, you can't know whether the run was created, and
sending it again could deploy twice. Add a header with a text that's unique for this attempt.
In GitHub Actions that can be
`-H "Idempotency-Key: deploy-$GITHUB_RUN_ID-$GITHUB_RUN_ATTEMPT"`. If Station has seen the key in the last 24 hours,
it answers with the first run and doesn't start another. That's also why the version alone is
a bad key: after a failed deploy, you couldn't start the same version again.

## Waiting for the result

This script starts the deploy, asks every 5 seconds how it's going, and ends with an error
if the deploy failed. That's what makes the pipeline red. It needs `curl` and `jq`, and two
variables from your CI: the secret `STATION_TOKEN`, and `VERSION`.

```bash
#!/bin/bash
set -euo pipefail

api=https://station.example.com/api/v1/orgs/acme
auth="Authorization: Bearer $STATION_TOKEN"

# The task's ID, needed to look up its runs
task=$(curl -fsS -H "$auth" "$api/tasks?q=deploy-shop" \
  | jq -r '.tasks[0].id')

# Start a run and remember its ID
run=$(curl -fsS -X POST -H "$auth" -H "Content-Type: application/json" \
  -d "{\"inputValues\": {\"VERSION\": \"$VERSION\"}}" \
  "$api/runners/web-02/tasks/deploy-shop/dispatch" | jq -r .runId)

# Ask every 5 seconds until it's over
while true; do
  status=$(curl -fsS -H "$auth" "$api/tasks/$task/runs/$run" \
    | jq -r .run.status)
  echo "Run $run: $status"
  case $status in
    ok) exit 0 ;;
    pending | dispatched | running | stopping) sleep 5 ;;
    *) exit 1 ;;
  esac
done
```

It prints:

```
Run 01MAM6SV1YS4R14ZK58WHWYJVJ: pending
Run 01MAM6SV1YS4R14ZK58WHWYJVJ: running
Run 01MAM6SV1YS4R14ZK58WHWYJVJ: ok
```

To use it in GitHub Actions, save it as `deploy.sh` in your repository and add the token to
the repository's secrets as `STATION_TOKEN`. Then add this step to your workflow. Here it
deploys the tag or branch the workflow runs for:

```yaml
- name: Deploy the shop
  run: bash deploy.sh
  timeout-minutes: 15
  env:
    STATION_TOKEN: ${{ secrets.STATION_TOKEN }}
    VERSION: ${{ github.ref_name }}
```

The machine that runs your CI has to reach the station. If the station is only on your
company's network, you need a CI runner of your own there.

The script watches only the first try. If the task has [retries](tasks.md#retries), CI can
turn red although a later try works, so leave this one on **Never retry**.

`q=deploy-shop` finds every task whose name contains that text. If you also have
`deploy-shop-staging`, write the ID into the script instead of looking it up. It's the last
part of the address when you have the task open in the dashboard.

Give the CI step a time limit. If web-02 is offline, the script waits as long as you let it.

These are the statuses, with their names in the dashboard:

| In the API | In the dashboard | Is it over? |
| --- | --- | --- |
| `pending` | Queued | no |
| `dispatched` | Dispatching | no |
| `running` | Running | no |
| `stopping` | Stopping | no |
| `ok` | Succeeded | yes |
| `err` | Failed | yes |
| `timeout` | Timed out | yes |
| `crashed` | Crashed | yes |
| `stopped` | Stopped | yes |
| `skip` | Skipped | yes |

## Reading the log

To show the end of the script's output in your pipeline, read the last 100 lines. The token
needs the permission **View logs**:

```sh
curl -H "Authorization: Bearer $STATION_TOKEN" \
  "$api/runners/web-02/runs/$run/logs?fromLine=-100"
```

The answer has one entry for each line:

```json
{
  "lines": [
    { "n": 0, "stream": "stdout", "text": "Deploying 1.4.2" },
    { "n": 1, "stream": "stdout", "text": "Done" }
  ],
  "final": true
}
```

`final` is `true` when nothing more will come. To see only the text, add `| jq -r
'.lines[].text'`.

## Useful requests

All addresses start with `/api/v1/orgs/{orgId}`. Fields and answers are described in
`/api-docs/` on your station.

### Runs and services

| Request | What it does |
| --- | --- |
| `POST /runners/{runnerId}/tasks/{task}/dispatch` | Start a run. `{task}` is the name or the ID. |
| `GET /tasks/{taskId}/runs/{runId}` | One run with its status. |
| `GET /runs` | All runs, newest first. Narrow it with `status`, `trigger`, `exitCode`, `dateFrom`, `dateTo`, `runnerId` and `taskId`. |
| `POST /runners/{runnerId}/runs/{runId}/stop` | Stop a run. Send `{}`. |
| `GET /runners/{runnerId}/runs/{runId}/logs` | Read a log. |
| `GET /runners/{runnerId}/runs/{runId}/logs/download` | The whole log of a finished run as a gzip file. Use `curl -L`, since the answer sends you on to another address. |
| `POST /tasks/{taskId}/service/control` | Start, stop or restart a [service](services.md): `{"action": "restart"}`. Restarting needs the permission **Restart services**. |

### Tasks

| Request | What it does |
| --- | --- |
| `GET /tasks` | List tasks. `q` searches in names, runners, groups and IDs; `runnerId` and `group` narrow it. |
| `GET /tasks/upcoming` | What will run next, and when. |
| `POST /tasks` | Create a task. `runnerIds` takes several runners, and each gets the task. |
| `PATCH /tasks/{taskId}` | Change the fields you send, and leave the rest. |
| `DELETE /tasks/{taskId}` | Delete a task with its runs. |
| `GET /tasks/{taskId}/runners` | The same task on all its runners. `differs` lists the settings that aren't equal everywhere. |
| `PATCH /tasks/{taskId}/runners` | Change it on several runners at once. The body is like the one above, plus `runnerIds`. |
| `GET /tasks/{taskId}/changes`, `GET /tasks/{taskId}/changes/{changeId}` | The last 50 [changes](tasks.md#see-what-changed-and-go-back), and what one of them changed. |
| `POST /tasks/{taskId}/changes/{changeId}/restore` | Bring back the version before a change, on `runnerIds`. |

A task created here gets no limits unless you send them. The form in the dashboard fills in
one run at a time, so for the same, send `"concurrencyLimit": 1`.

### Runners and check-ins

| Request | What it does |
| --- | --- |
| `GET /runners`, `POST /runners` | List or create [runners](runners.md). |
| `PATCH /runners/{runnerId}` | Change a runner. `env` replaces all its [variables](variables.md#runner-variables). |
| `POST /runners/{runnerId}/tokens` | Create a token for a daemon, for example to [connect many servers](connect.md#many-servers-at-once). |
| `GET /check-ins` | List [check-ins](check-ins.md), the ones with problems first. |
| `PUT /check-ins/{name}`, `PATCH /check-ins/{name}`, `DELETE /check-ins/{name}` | Create or replace, change, or delete one. |
| `GET /check-ins/{name}/pings` | Its pings, newest first. `bad=true` leaves out the good ones. |

## Good to know

- Lists come in pages of 50. Ask for up to 200 with `limit`. If there's more, the answer has
  a `nextCursor`. Send it back as `after` to get the next page.
- Errors are JSON with `title`, `status` and `detail`. `detail` is a sentence you can show
  to a person. `403` means that the token lacks a permission, and `detail` names it.
- Before version 1.0, requests and fields can still change. Read the
  [changelog](../CHANGELOG.md) before you upgrade a station that scripts depend on.
