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
| `DATA_DIR` | `./data` | `processes/`, `runs/`, `pdata/` (data of each process), `logs/` (log of each process), `users.json`, `secrets.json` |
| `LOG_LEVEL` | `info` | level of the server log: `debug`, `info`, `warn` or `error`; any other value stops the server at startup |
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

Settings that are not data are attributes in the namespace `http://bpmn-runner/schema/1.0` (prefix `runner`).
What an element reads from and writes to the process data is its parameter mapping (see "Parameters").

| Type | BPMN element | Settings |
|---|---|---|
| start | `bpmn:StartEvent` | |
| stop | `bpmn:EndEvent` | |
| if | `bpmn:ExclusiveGateway runner:kind="if"` | two flows: the true target and an `else` |
| else | `bpmn:ExclusiveGateway runner:kind="else"` | with a condition (else-if) two flows like `if`; without one a plain else, one flow |
| send_mail | `bpmn:SendTask` | |
| run_bash_ps | `bpmn:ScriptTask` | `runner:shell` (`bash` default, or `pwsh`), `runner:timeoutSec` (default 30, max 3600) |
| call_process | `bpmn:CallActivity` | `runner:process` (id of an existing process; it may call itself) |
| receive_mail | `bpmn:ReceiveTask` | `runner:timeoutSec` (default 300, max 3600), `runner:pollSec` (default 10, min 2) |
| ai_prompt | `bpmn:ServiceTask runner:kind="ai"` | `runner:timeoutSec` (default 120, max 3600) |

- Conditions: `<operand> <op> <operand>`, op one of `== != < > <= >= contains` (with spaces around it).
  `${key}` in an operand is a data value; an unknown key fails the run.
  Both sides are compared as numbers when both parse as numbers. Use `""` for an empty string.
- Scripts get every data value and every mapped input as environment variables `RUNNER_<NAME>` (name
  upper-cased, other characters turned into `_`; a mapped input wins over a data value with the same env name),
  never pasted into the script text. The script text is used as written (`${...}` is left to the shell).
  stdout and stderr are kept up to 64 KiB each. A non-zero exit code is not an error; a timeout is.
- `call_process` runs the current version of the called process inline, on the called process's own data.
  Its inputs are written into the callee's data before the call (input name = callee key); after the called
  process finished without error, each mapped output (output name = callee key) is copied back into the
  caller's data. A missing data key fails the call step (nothing of that list is copied). The call step
  logs the copied-in values as inputs and the copied-back values as outputs. The called process's steps go
  into the same run log with the node id prefixed by the call's id (`call1/call2/node`). A failing called
  process fails the run. Calls nest at most 10 deep.
- `receive_mail` logs in to IMAP on every poll, searches INBOX for UNSEEN mail (plus the From and Subject
  "contains" filters), takes the oldest match and marks it `\Seen`. `from` is the address, `body` the text/plain
  part (or the raw mail when there is none; first 64 KiB), `date` RFC 3339 in UTC.
  No match before `timeoutSec` fails the step. Only UTF-8 and US-ASCII bodies are decoded.
- `ai_prompt`'s `reply` is the first 64 KiB of the model's answer.
- A run stops at the first error (status `failed`) or after 1000 steps, nested steps included.

## Parameters

Each element has inputs and outputs, mapped per element in the editor's Inputs and Outputs cards.

| Element | Inputs | Outputs |
|---|---|---|
| if, else | `condition` (text only) | none (the result is in the step log) |
| send_mail | `to`, `subject`, `body` | `status` (`sent`) |
| run_bash_ps | `script` (text only, required), plus any user-named inputs → `RUNNER_<NAME>` | `stdout` (trailing newlines cut), `stderr`, `exitCode`, `kv:<name>`, `kv:*` |
| receive_mail | `from`, `subject` (filters) | `from`, `subject`, `body`, `date` |
| ai_prompt | `system`, `prompt` (required) | `reply`, `kv:<name>`, `kv:*` |
| call_process | user-named: callee data keys | user-named: callee data keys, each copied to a caller key |

- An input comes from a data key (`source="data"`; a missing key fails the step) or is a text
  (`source="text"`) in which `${key}` is replaced by a data value. The script and the condition are text only and
  used as written (see above).
- Nothing is written to the data unless it is mapped: each output is saved to the data key it is mapped to.
  `kv:<name>` is the value of the line `<name>=value` in stdout or the reply (not written when there is none);
  `kv:*` saves every `key=value` line (key a valid data key) under its own name. A mapped output wins over a
  `kv:*` line with the same key.
- Checked on save: the names are parameters of the element (user-named ones and data keys: 1-64 characters of
  `A-Z a-z 0-9 _ . -`), each input and output once (a call may copy one callee key to several caller keys),
  no data key is the target of two outputs, `kv:*` is saved only to `*`, and the required inputs are set.
- Step log: `inputs` are the resolved input values (plus `shell` for scripts, `provider` and `model` for AI),
  `outputs` the values written, by data key (plus, as before, `result` for conditions and a script's
  `stderr`, which are not written unless mapped).

Storage, in the element's `bpmn:extensionElements` (other extension elements are ignored):

```xml
<bpmn:sendTask id="m" name="Send report">
  <bpmn:extensionElements>
    <runner:io>
      <runner:in name="to" source="data" value="recipient"/>
      <runner:in name="subject" source="text" value="Report: ${status}"/>
      <runner:out name="status" key="mail_status"/>
    </runner:io>
  </bpmn:extensionElements>
</bpmn:sendTask>
```

An output without `key` (or `key=""`) is not saved. An element with `runner:io` (even an empty one) uses only it.

Older processes stored the mapping in attributes. An element without `runner:io` is converted when the
backend parses it and when the editor opens it (the editor removes the old attributes; the next save stores
the new form), so it runs as before:

- the text attributes `condition`, `to`, `subject`, `body`, `script`, `from`, `system`, `prompt` → text inputs;
- run_bash_ps `outputVar="X"` → `stdout`→`X`, `exitCode`→`X_exit`; every script also gets `kv:*`→`*`
  (scripts always wrote their `key=value` lines);
- ai_prompt `outputVar="X"` → `reply`→`X` and `kv:*`→`*`;
- receive_mail `outputVar="X"` → `from`→`X_from`, `subject`→`X_subject`, `body`→`X_body`, `date`→`X_date`;
- send_mail → `status`→`mail_status`;
- call_process `inputs="a=b, c"` → input `a` from data key `b` and `c` from `c`; `outputs="res=y"` → output
  `y`→`res`.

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
| `logEnabled` | `true` (default) or `false`: write the process log (see below) |
| `logLevel` | `debug`, `info` (default), `warn` or `error` |

AI providers:

- `claude` uses the official Anthropic Go SDK (MaxTokens 16000, 2 retries on rate limits and server errors
  within the step timeout). By default the call uses server-side refusal fallback
  (beta `server-side-fallback-2026-07-01`): when the model refuses, the API retries on a fallback model.
  `aiFallback="false"` turns this off. A refusal fails the step with its category and explanation.
- `openai` sends `POST {aiBaseURL}/chat/completions` (OpenAI, Ollama, LM Studio, vLLM...) and reads
  `choices[0].message.content`. `Authorization: Bearer` is sent only when `aiSecret` is set.

## Logs

The server log goes to stderr (`./start.sh` appends it to `backend/data/server.log`) as `log/slog` text lines
(`time=... level=INFO msg=... key=value`), from level `LOG_LEVEL` up: startup, every API request (method, path,
status, duration, user; 403 at warn; static files only at debug), logins (failures at warn; never the password),
run start and finish, and internal errors. The first-start admin password line goes to stdout as before.

Each process also has its own log, `DATA_DIR/logs/<processId>.log` (mode 0600), at its `logLevel`. Every line
has `run=<runId>`; step lines also have `node=` (with the call prefix, as in the run log) and `type=`.

- `debug`: step start, step end with its inputs, outputs and duration (a step's inputs are only known once it
  ran, so they are on the end line), each condition with its result (on the step end line), each `receive_mail` poll;
- `info`: run started (startedBy), run finished (status, duration, steps), entering and leaving a `call_process`;
- `warn`: a `run_bash_ps` exit code other than 0, its stderr (first 1 KiB), `receive_mail` giving up;
- `error`: a failed step with its error, a failed run.

A called process logs its steps to its own log with its own settings; the caller's log gets the enter and leave
lines. With `logEnabled="false"` nothing is written for that process (the server log still has run start and
finish). Secret values are replaced by `[secret]`, as in the run log. Above 5 MiB the file is renamed to
`<processId>.log.1` (replacing an older one) and a new file starts. Deleting a process deletes its log files.

`GET /api/processes/{id}/log?lines=N` (any logged-in user) returns `{lines: [...]}`, the last N lines
(default 500, at most 5000) of the current file, oldest first; `[]` when there is no log yet, 404 for an
unknown process. The editor shows them in its Log tab, with a level filter (that level and above).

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
