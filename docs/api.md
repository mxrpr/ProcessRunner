# API reference

[Back to README](../README.md)

The UI uses this REST API, and so can a script. Every route is listed once below. The behaviour behind a route
(the webhook rules, versions, settings) is explained in the README [Reference](../README.md#reference); the
roles and the login in [Security model](configuration.md#security-model) and
[Authentication and sessions](configuration.md#authentication-and-sessions).

- [Rules for every request](#rules-for-every-request)
- [Errors](#errors)
- [Routes](#routes)
- [The run result](#the-run-result)
- [Examples](#examples)

## Rules for every request

- Bodies are JSON and at most 4 MiB (`maxBody`); a larger one gets 413. A webhook body is at most 1 MiB.
- A request with a body must send `Content-Type: application/json` (parameters such as `; charset=utf-8` are
  fine), else 415. This holds for every route except the webhook URL, which takes any body.
- Except for the login, the webhook URL and `GET /healthz`, a request needs the session cookie, see [Examples](#examples). Without a
  valid one the answer is 401, and with a role below the one in the table 403.
- A `POST`, `PUT` or `DELETE` that a browser sends from another origin (another port or host counts) gets 403
  `cross-origin request refused`. A request without an `Origin` header, as curl sends it, is not affected. The
  webhook URL is exempt.
- A path that is not in the table (or a method not listed for it) gets 404 `no such API route`. Only the webhook
  URL answers a wrong method with 405.

## Errors

A failed request answers with a status and a JSON body:

```json
{"error": "name must be 1 to 200 characters"}
```

| Status | When |
|---|---|
| 400 | invalid JSON or a value that fails the checks (the text names it); also deleting your own account |
| 401 | no session, an expired one, or a wrong login; for a webhook, a missing or wrong signature |
| 403 | the role is too low, a script rule applies (see [Security model](configuration.md#security-model)), or the request is cross-origin |
| 404 | unknown route, process, version, run, user or secret; for a webhook, any reason the URL cannot start a run |
| 405 | webhook URL called with a method other than `POST` |
| 409 | the user name exists already, or the change would delete or demote the last admin |
| 413 | body over the limit |
| 415 | `Content-Type` is not `application/json` |
| 429 | login: too many failed logins for the user name or from the client address (10 per 15 minutes), with `Retry-After` in seconds; webhook: 4 runs of that process, or 32 timer and webhook runs in all, are already in progress |
| 503 | webhook only: the server is shutting down |
| 500 | `internal server error`; the cause is in the server log |

A run that fails is not an error of the API: `POST /api/processes/{id}/run` answers 200 and the run has
`"status": "failed"`.

## Routes

Roles: `viewer` < `editor` < `admin`; a route needs at least the role shown. "any" means no login.
`{id}` is a process id (16 hex characters, as returned on create), `{v}` a version number.

| Method and path | Role | Request body | Success |
|---|---|---|---|
| `POST /api/login` | any | `{username, password}` | 200 `{username, role}` and the `session` cookie; 401 for a wrong login, 429 after too many, see [Authentication and sessions](configuration.md#authentication-and-sessions) |
| `POST /api/logout` | any | none | 204, the cookie is cleared |
| `GET /healthz` | any | none | 200 `{"status":"ok"}` when the database answers within 2 s, else 503 `{"status":"unavailable"}`; nothing else (no version). Outside `/api/`, logged at debug only |
| `POST /api/hooks/{token}` | any | any, up to 1 MiB; header `X-Hub-Signature-256` when the process has a signature secret | 202 `{runId}`, the run goes on in the background |
| `GET /api/me` | viewer | none | 200 `{username, role}` |
| `GET /api/processes` | viewer | none | 200 `[{id, name, lastRun: {id, status, startedAt} or null, nextRun}]`, by name |
| `POST /api/processes` | editor | `{name, xml}` | 201 `{id, name, xml, savedBy, currentVersion}` |
| `GET /api/processes/deleted` | admin | none | 200 `[{id, name, deletedAt}]` |
| `GET /api/processes/{id}` | viewer | none | 200 the process as above, plus `hasWebhook` |
| `PUT /api/processes/{id}` | editor | `{name, xml, note?}` (note up to 200 characters) | 200 the process; adds a version |
| `DELETE /api/processes/{id}` | editor | none | 204, a soft delete |
| `POST /api/processes/{id}/undelete` | admin | none | 204 |
| `GET /api/processes/{id}/versions` | viewer | none | 200 `[{version, name, savedBy, savedAt, note}]`, newest first |
| `GET /api/processes/{id}/versions/{v}` | viewer | none | 200 one version, with `xml` |
| `POST /api/processes/{id}/run` | editor (admin when the process reaches a script) | none | 200 the [run](#the-run-result), when it has ended |
| `GET /api/processes/{id}/data` | viewer | none | 200 `{key: value}` |
| `PUT /api/processes/{id}/data` | editor (admin when the process reaches a script) | `{key: value}`, strings only; replaces all data | 200 the data as stored |
| `GET /api/processes/{id}/log?lines=N` | viewer | none | 200 `{lines: [...]}`, last N lines (default 500, at most 5000) |
| `POST /api/processes/{id}/webhook` | editor (admin when the process reaches a script) | none | 200 `{path: "/api/hooks/<token>"}`, shown once; replaces the old URL |
| `DELETE /api/processes/{id}/webhook` | editor | none | 204; 404 when there is no URL |
| `GET /api/runs?process=<id>` | viewer | none | 200 `[run summary]` (see [the run result](#the-run-result)), newest first: 100 of that process, or 50 of all without `process` |
| `GET /api/runs/active` | viewer | none | 200 `[{id, processId, processName, startedBy, startedAt, currentNodeId, currentNodeName, stepCount}]` |
| `GET /api/runs/{id}` | viewer | none | 200 the [run](#the-run-result) |
| `GET /api/stats` | viewer | none | 200 host, server and run figures, see [Dashboard API](../README.md#dashboard-api) |
| `GET /api/users` | admin | none | 200 `[{username, role}]` |
| `POST /api/users` | admin | `{username, password, role}` | 201 `{username, role}` |
| `PUT /api/users/{name}` | admin | `{role?, password?}`, at least one | 204; the user is logged out everywhere. A new password of `admin` deletes `DATA_DIR/initial-admin-password` |
| `DELETE /api/users/{name}` | admin | none | 204; the user is logged out everywhere |
| `GET /api/secrets` | editor | none | 200 `[{name, host}]`, never values |
| `PUT /api/secrets/{name}` | admin | `{value, host}` | 200 `{name, host}` |
| `DELETE /api/secrets/{name}` | admin | none | 204 |
| `GET /api/settings` | editor | none | 200 `{setting: value}` |
| `PUT /api/settings` | admin | `{setting: value}`, replaces all | 200 the settings as stored; 400 for an unknown setting, a bad value (also a bad `outboundAllow` entry) or a secret that does not exist |
| `GET /api/settings/history` | admin | none | 200 `[{changedAt, changedBy, key, oldValue, newValue}]`, newest 200 |

Notes:

- The save checks (valid BPMN, existing called processes and secrets, the admin-only `run_bash_ps`) apply to
  `POST` and `PUT /api/processes`; the data keys, user names, passwords and secrets have their own rules, see
  [Data](../README.md#data), [Users (API)](../README.md#users-api) and [Secrets (API)](../README.md#secrets-api).
- `POST /api/processes/{id}/run` runs inside the request and answers when the run has ended, which can take
  minutes; the run stops when the client goes away. A background run (timer, webhook) is started with
  [the webhook URL](../README.md#webhook-api) or its schedule, not here.
- The webhook answers are in the table of the [Webhook API](../README.md#webhook-api).

## The run result

`POST /api/processes/{id}/run` and `GET /api/runs/{id}` return runs:

| Field | Meaning |
|---|---|
| `id` | run id, such as `1767000000000000000-1a2b3c4d` (start time in nanoseconds, then random hex) |
| `processId` | the process that ran |
| `status` | `running` (stored at the start; `steps` is still `[]`), `ok` or `failed` |
| `error` | the error that stopped the run, `""` when `ok` or `running`; `the server stopped during the run` for a run cut off by a server stop (marked at the next start) |
| `startedAt` | start time, RFC 3339 |
| `startedBy` | the user name, `scheduler:<user>` for a timer run, `webhook:<user>` for a webhook run |
| `version` | the process version that ran; missing on runs from before versions existed |
| `steps` | the steps in the order they ran, nested ones of `call_process` and `for_each` included |

Each step:

| Field | Meaning |
|---|---|
| `nodeId`, `nodeName`, `type` | the element; `nodeId` has the call prefix for a nested step (`call1/node`) |
| `inputs`, `outputs` | the resolved inputs and the values written, each a map of string to string |
| `error` | the step's error, `""` when it worked |
| `durationMs` | how long the step took |

Secret values in a run are replaced by `[secret]`. A run is stopped at the first error or after 1000 steps.

The lists of `GET /api/runs` return a summary of each run instead, without its steps: `id`, `processId`,
`status`, `error`, `startedAt` and `startedBy` as above, plus `stepCount` (the number of steps) and `durationMs`
(the sum of the top-level steps' durations; nested steps are inside their call step).

## Examples

Log in, keeping the session cookie in a file:

```sh
curl -c cookies.txt -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"<password>"}' http://127.0.0.1:8080/api/login
```

List the processes, and run one (use an `id` from the list):

```sh
curl -b cookies.txt http://127.0.0.1:8080/api/processes
curl -b cookies.txt -X POST http://127.0.0.1:8080/api/processes/<id>/run
```

The answer to the run is the run itself. Read it again later, or any other run, by its id:

```sh
curl -b cookies.txt http://127.0.0.1:8080/api/runs/<runId>
```

Log out (the cookie is dropped on the server, too):

```sh
curl -b cookies.txt -c cookies.txt -X POST http://127.0.0.1:8080/api/logout
```

Call a webhook with a signature (the process has **Signature secret** set, see
[Webhooks](configuration.md#webhooks); `$SECRET` is the secret's value and `<token>` the URL's token). The
HMAC is made over the exact bytes sent, so send the same file you signed:

```sh
printf %s '{"title":"signed"}' > body.json
sig=$(openssl dgst -sha256 -hmac "$SECRET" < body.json | sed 's/^.* //')
curl -X POST -H "X-Hub-Signature-256: sha256=$sig" --data-binary @body.json \
  http://127.0.0.1:8080/api/hooks/<token>
# {"runId":"..."}
```

Then read the run with the cookie as above (`GET /api/runs/<runId>`; it is in `GET /api/runs/active` while it
runs).
