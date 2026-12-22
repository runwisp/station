# REST API

Everything the dashboard does goes through the same REST API, so scripts and
CI can do it too. The full reference, generated from the code, is served by
your station at `/api-docs/` (the raw spec at `/openapi.yaml`).

Before 1.0, endpoints and fields can still change between releases. Every
change is in the [changelog](../CHANGELOG.md), so check it before upgrading a
station that scripts depend on ([what pre-1.0 means](backups.md#before-10)).

## Authentication

Create a token under **Settings → API tokens**
([details](access.md#api-tokens)) and send it as a bearer token:

```sh
curl -H "Authorization: Bearer rwapi_..." \
  https://station.example.com/api/v1/orgs/$ORG/tasks
```

API tokens only work on organization endpoints (`/api/v1/orgs/{orgId}/...`).
The organization ID is filled into the example `curl` the API tokens page
shows after creating a token.

## Starting a run

```sh
curl -X POST \
  -H "Authorization: Bearer rwapi_..." \
  -H "Content-Type: application/json" \
  -d '{}' \
  https://station.example.com/api/v1/orgs/$ORG/runners/web-01/tasks/deploy/dispatch
```

`{task}` is the task's ID or its name on that runner. The body is optional:

```json
{
  "inputValues": { "version": "1.4.2" },
  "priority": 10
}
```

`inputValues` fills the task's [parameters](tasks.md#parameters); a value
for a parameter the task doesn't declare is refused. The answer is
`202 {"accepted": true, "runId": "01J..."}`. The run appears a moment later.

A runner that's offline doesn't refuse the run; it waits for the runner like
any other ([Online and offline](runners.md#online-and-offline)). A service
can't be dispatched; use its start, stop and restart instead.

To make retries safe, send an `Idempotency-Key` header. Repeating a request
with the same key returns the first answer instead of starting a second run.

### Waiting for the result

Poll the run until it has a finished status:

```sh
curl -H "Authorization: Bearer rwapi_..." \
  "https://station.example.com/api/v1/orgs/$ORG/runs?taskId=$TASK&limit=1"
```

and read its log:

```sh
curl -H "Authorization: Bearer rwapi_..." \
  "https://station.example.com/api/v1/orgs/$ORG/runners/web-01/runs/$RUN/logs?fromLine=-100"
```

`fromLine=-100` gives the last 100 lines. Reading logs needs `logs.read` on the
token.

## Useful endpoints

All under `/api/v1/orgs/{orgId}`:

| | |
| --- | --- |
| `GET /tasks` | List tasks. `q` searches name, runner, group and ID; `runnerId` and `group` filter. Pages by task: the copies of one name on several runners come on the same page, and `limit` counts names. |
| `POST /tasks`, `PATCH /tasks/{taskId}`, `DELETE /tasks/{taskId}` | Create, change, delete a task. `POST` takes `runnerIds` and creates one copy on each runner, all or none. |
| `GET /tasks/{taskId}/runners` | The task's copies on every runner (same name), and in `differs` the fields whose value isn't the same on all of them. |
| `PATCH /tasks/{taskId}/runners` | Change the copies on `runnerIds` at once: the body is a task change plus `runnerIds`. Only the fields sent change; a trigger's target stands for the task of that name on each runner. |
| `GET /tasks/upcoming` | The next scheduled runs. |
| `POST /tasks/{taskId}/service/control` | Start, stop or restart a service: `{"action": "restart"}`. |
| `POST /runners/{runnerId}/tasks/{task}/dispatch` | Start a run. |
| `GET /runs` | List runs. Filters: `status`, `trigger`, `exitCode`, `dateFrom`, `dateTo`, `runnerId`, `taskId` (repeat it for several tasks). |
| `POST /runners/{runnerId}/runs/{runId}/stop` | Stop a run. |
| `GET /runners/{runnerId}/runs/{runId}/logs` | Read a run's log. |
| `GET /runners/{runnerId}/runs/{runId}/logs/download` | Download a finished run's log. |
| `GET /runners`, `POST /runners` | List and create runners. |
| `PATCH /runners/{runnerId}` | Change a runner; `env` replaces its [variables](runners.md#runner-variables), `{}` removes them. |
| `POST /runners/{runnerId}/tokens` | Create a runner token. |
| `GET /check-ins` | List [check-ins](check-ins.md), the ones that need attention first. |
| `PUT /check-ins/{name}`, `PATCH /check-ins/{name}`, `DELETE /check-ins/{name}` | Create or replace, change, delete a check-in. |
| `GET /check-ins/{name}/pings` | Its pings, newest first; `bad=true` for failed and missed ones only. |

## Conventions

1. Lists are paged: `limit` (50 by default, 200 at most), and the next page
   with `after` set to the previous answer's `nextCursor`.
2. Errors are `application/problem+json` with `title`, `status` and `detail`.
3. Run statuses in the API are `pending`, `dispatched`, `running`,
   `stopping`, `ok`, `err`, `timeout`, `crashed`, `stopped` and `skip`
   (Queued, Dispatching, Running, Stopping, Succeeded, Failed, Timed out,
   Crashed, Stopped, Skipped in the dashboard).
4. A deleted organization answers `410 Gone`.
5. Sign-in and other unauthenticated endpoints are rate-limited per IP.
   Authenticated calls aren't.
