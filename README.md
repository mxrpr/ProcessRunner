# bpmn-runner

Draw a process in the browser (BPMN editor, 9 element types) and run it step by step on the server.
Go backend (`backend/`, stdlib `net/http`) and Angular frontend (`frontend/`).

## Run

Development (two terminals):

```sh
cd backend && go run .                 # API on http://127.0.0.1:8080
cd frontend && npm install && npx ng serve   # UI on http://localhost:4200, proxies /api to :8080 (proxy.conf.json)
```

Production (one server):

```sh
cd frontend && npx ng build            # writes frontend/dist/frontend/browser
cd ../backend && go run .              # serves the UI and the API on http://127.0.0.1:8080
```

Or in the background: `./start.sh` (builds the frontend if `dist/` is missing, rebuilds the backend, logs to
`backend/data/server.log`, PID in `backend/data/server.pid`) and `./stop.sh`. Listens on `0.0.0.0:8080` (reachable from the LAN) unless `ADDR` is set; other env vars below are passed through.
After changing frontend code, run `npx ng build` (or delete `frontend/dist`) before `./start.sh`.

On the first start the backend creates the user `admin` and prints its random password once to stdout.
Log in with it and create more users on the users page.

Tests: `./run_tests.sh` (or `./run_tests.sh backend` / `./run_tests.sh frontend`). Backend tests need `bash`.

## Configuration (environment variables)

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` | listen address |
| `DATA_DIR` | `./data` | `processes/`, `runs/`, `pdata/` (data of each process), `users.json`, `secrets.json` |
| `STATIC_DIR` | `../frontend/dist/frontend/browser` | built frontend; unknown paths get `index.html` |
| `SMTP_HOST`, `SMTP_PORT` (25), `SMTP_FROM` | | mail server for `send_mail` in processes without `smtpHost` setting; STARTTLS is used when offered |
| `SMTP_USER`, `SMTP_PASS` | | optional SMTP login (needs TLS unless the host is localhost) |

## Roles

- `viewer`: read only.
- `editor`: edit processes and their data, run processes without a `run_bash_ps` step (also none in a called process).
- `admin`: everything, including saving and running processes with `run_bash_ps`, and managing users and secrets.

`send_mail`, `receive_mail` and `ai_prompt` have no role restriction beyond `editor`.

## Data

Each process has its own data: a flat map of string keys (1-64 characters of `A-Z a-z 0-9 _ . -`) to string
values, stored in `DATA_DIR/pdata/<processId>.json`. A run reads and writes the data of the process it runs;
deleting a process deletes its data. Edit it on the process page (`GET`/`PUT /api/processes/{id}/data`).

Older versions had one global `data.json`. On startup it is copied into every process that has no data
file yet and then renamed to `data.json.migrated`.

## Elements

Settings are attributes in the namespace `http://bpmn-runner/schema/1.0` (prefix `runner`).

| Type | BPMN element | Settings |
|---|---|---|
| start | `bpmn:StartEvent` | |
| stop | `bpmn:EndEvent` | |
| if | `bpmn:ExclusiveGateway runner:kind="if"` | `runner:condition`; two flows: the true target and an `else` |
| else | `bpmn:ExclusiveGateway runner:kind="else"` | optional `runner:condition` (else-if, two flows like `if`); none = plain else, one flow |
| send_mail | `bpmn:SendTask` | `runner:to`, `runner:subject`, `runner:body`; writes `mail_status` |
| run_bash_ps | `bpmn:ScriptTask` | `runner:shell` (`bash` default, or `pwsh`), `runner:script`, `runner:outputVar`, `runner:timeoutSec` (default 30, max 3600) |
| call_process | `bpmn:CallActivity` | `runner:process` (id of an existing process; it may call itself), `runner:inputs`, `runner:outputs` (see below) |
| receive_mail | `bpmn:ReceiveTask` | `runner:from`, `runner:subject` (both optional "contains" filters), `runner:outputVar` (required), `runner:timeoutSec` (default 300, max 3600), `runner:pollSec` (default 10, min 2) |
| ai_prompt | `bpmn:ServiceTask runner:kind="ai"` | `runner:system` (optional), `runner:prompt`, `runner:outputVar` (both required), `runner:timeoutSec` (default 120, max 3600) |

- Text fields and conditions use `${key}` for data values of the running process. An unknown key fails the run.
- Conditions: `<operand> <op> <operand>`, op one of `== != < > <= >= contains` (with spaces around it).
  Both sides are compared as numbers when both parse as numbers. Use `""` for an empty string.
- Scripts get data values as environment variables `RUNNER_<KEY>` (key upper-cased, other characters
  turned into `_`), never pasted into the script text. stdout (first 64 KiB) goes to `outputVar`,
  the exit code to `outputVar_exit`, and every `key=value` line of stdout becomes a data value.
  A non-zero exit code is not an error; a timeout is.
- `call_process` runs the current version of the called process inline, on the called process's own data.
  `runner:inputs` and `runner:outputs` are comma-separated lists that copy values between the two:
  - `runner:inputs="calleeKey=callerKey, key"`: before the call, each caller value is written into the
    callee's data (a bare `key` means the same name on both sides);
  - `runner:outputs="callerKey=calleeKey, key"`: after the called process finished without error, each callee
    value is written back into the caller's data.

  A missing source key fails the call step (nothing of that list is copied). The syntax is checked on save.
  The call step logs the copied-in values as inputs and the copied-back values as outputs. The called
  process's steps go into the same run log with the node id prefixed by the call's id (`call1/call2/node`).
  A failing called process fails the run. Calls nest at most 10 deep.
- `receive_mail` logs in to IMAP on every poll, searches INBOX for UNSEEN mail (plus the From and Subject
  filters), takes the oldest match, marks it `\Seen` and writes `<outputVar>_from` (address), `_subject`,
  `_body` (the text/plain part, or the raw mail when there is none; first 64 KiB) and `_date` (RFC 3339, UTC).
  No match before `timeoutSec` fails the step. Only UTF-8 and US-ASCII bodies are decoded.
- `ai_prompt` writes the reply (first 64 KiB) to `outputVar`; every `key=value` line of the reply also
  becomes a data value, as with scripts.
- A run stops at the first error (status `failed`) or after 1000 steps, nested steps included.

## Process settings

Runner attributes on the `bpmn:process` element. In the editor they show when nothing is selected.
A called process uses its own settings. Enum values, ports, `aiBaseURL` and that the named secrets exist
are checked on save.

| Setting | Values |
|---|---|
| `smtpHost`, `smtpPort`, `smtpUser`, `smtpSecret`, `smtpFrom` | mail server for `send_mail`; without `smtpHost` the `SMTP_*` env vars are used |
| `smtpTLS` | `starttls` (default, required), `tls` (implicit TLS), `none`; default port 587, 465, 25 |
| `imapHost`, `imapPort`, `imapUser`, `imapSecret` | mailbox for `receive_mail`; host, user and secret are required |
| `imapTLS` | `tls` (default), `starttls`, `none` (localhost only); default port 993, 143, 143 |
| `aiProvider` | `claude` (default) or `openai` |
| `aiModel` | model; default `claude-opus-5-5` for Claude, required for openai |
| `aiBaseURL` | API base URL; required for openai (e.g. `http://localhost:11434/v1`), default `https://api.anthropic.com` for Claude |
| `aiSecret` | API key; required for Claude, optional for openai (local models need none) |
| `aiFallback` | `true` (default) or `false`; Claude only |

AI providers:

- `claude` uses the official Anthropic Go SDK (MaxTokens 16000, 2 retries on rate limits and server errors
  within the step timeout). By default the call uses server-side refusal fallback
  (beta `server-side-fallback-2026-07-01`): when the model refuses, the API retries on a fallback model.
  `aiFallback="false"` turns this off. A refusal fails the step with its category and explanation.
- `openai` sends `POST {aiBaseURL}/chat/completions` (OpenAI, Ollama, LM Studio, vLLM...) and reads
  `choices[0].message.content`. `Authorization: Bearer` is sent only when `aiSecret` is set.

## Dashboard API

All `GET`, for any logged-in user:

- `/api/processes`: `[{id, name, lastRun: {id, status, startedAt} | null}]`, sorted by name.
- `/api/runs`: the newest 50 runs of all processes (each with `processId`); `?process=<id>` gives the newest
  100 runs of one process.
- `/api/runs/active`: runs in progress, oldest first:
  `[{id, processId, processName, startedBy, startedAt, currentNodeId, currentNodeName, stepCount}]`.
  Runs execute inside the `POST /api/processes/{id}/run` request; the run record has `startedBy` (username).
- `/api/stats`:
  `{host: {cpuPercent, memTotalBytes, memUsedBytes, load1, load5, load15, uptimeSec, diskTotalBytes, diskFreeBytes, numCPU},
  server: {pid, uptimeSec, rssBytes, heapBytes, goroutines, goVersion},
  runs: {total, today, failedToday, active, avgDurationMsToday}, processes}`.
  Host values come from `/proc` (Linux; a value that cannot be read is 0) and the disk of `DATA_DIR`;
  CPU is sampled every 5 s (0 until the second sample). "Today" starts at local midnight. A run's duration is
  the sum of its top-level steps. Run counts are cached for 10 s and refreshed after every new run.

## Secrets

Admins manage secrets on the Secrets page (`PUT`/`DELETE /api/secrets/{name}`, body `{value,host}`);
editors can list names and hosts (`GET /api/secrets`), never values. Each secret is bound to one host:
`host:port` for SMTP and IMAP (with the default port filled in), or the exact base URL for AI.
Editors can change process settings, so the engine uses a secret only when the process's
host:port or base URL matches the binding exactly; otherwise the step fails. Secret values never go into
run logs, errors, data or script env vars: any value used in a run is replaced by `[secret]` in step
inputs, outputs, errors and data writes.
