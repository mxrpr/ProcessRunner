# ProcessRunner

Draw a process in the browser with BPMN shapes, and the server runs it step by step.

- [General overview](#general-overview)
- [Installation from source](#installation-from-source)
- [Installation from Docker](#installation-from-docker)
- [How to configure](#how-to-configure): server, sending email (SMTP), receiving email (IMAP), AI, logging
- [Examples](#examples)
- [How to add new elements to the UI](#how-to-add-new-elements-to-the-ui)
- [Reference](#reference)

## General overview

ProcessRunner lets people build small automations by drawing them instead of writing a program.
A **process** is a BPMN diagram that starts at a *start* element, follows the arrows from element to element,
and ends at a *stop* element. Each **element** does one operation, such as checking a condition, running a
script, sending a mail or asking an AI. Each process has its own **data**, a key/value store. Elements read
their **inputs** from it and write their **outputs** to it, and the user configures that mapping for every
element in the editor.

| Element | What it does |
|---|---|
| start / stop | where a process begins and ends |
| if / else | branch on a condition such as `${usage} > 80`; chain `else` elements for else-if |
| run_bash_ps | run a bash or PowerShell script; map stdout, stderr, the exit code and `key=value` lines to data (admin only) |
| send_mail | send an email through SMTP |
| receive_mail | wait for a matching unread email in an IMAP inbox |
| ai_prompt | send a prompt to Claude or to any OpenAI-compatible model (OpenAI, Ollama, LM Studio, vLLM...) |
| call_process | run another process, passing data in and copying results back |

What else is included:

- **Dashboard:** host CPU, memory, load and disk; the server's own memory; run counts; running processes;
  recent runs.
- **Run log:** for every run, each step with its inputs, outputs, error and duration.
- **Logs:** the server log, plus one log file per process with an on/off switch and a level setting.
- **Users and roles:** `viewer` (read only), `editor` (edit and run, but no script steps), `admin` (everything,
  including script steps, users and secrets).
- **Secrets:** passwords and API keys are stored only on the server. Each one is tied to the host it may be
  sent to, and the values never appear in logs or data.

Architecture:

- `backend/`: Go server (stdlib `net/http`). It provides the REST API, the process engine, auth, and file storage in `DATA_DIR`.
- `frontend/`: Angular UI with the [bpmn-js](https://bpmn.io) modeler. The server serves the built UI too.

Everything is stored as JSON/XML files; there is no database. A run executes inside the HTTP request that
started it.

## Installation from source

Requirements: Linux (the dashboard stats read `/proc`, and the script runner uses Unix process groups),
Go 1.25.5 or newer, Node.js 24 with npm, and `bash`. `pwsh` is optional and only needed for PowerShell steps.

```sh
git clone https://github.com/mxrpr/ProcessRunner.git
cd ProcessRunner
(cd frontend && npm ci)      # once, and after package.json changes
./start.sh                   # builds the UI (if not built) and the server, starts it in the background
```

`./start.sh` listens on `0.0.0.0:8080`, which is reachable from your network. Use `ADDR=127.0.0.1:8080 ./start.sh` for this machine
only. It writes the log to `backend/data/server.log` and the PID to `backend/data/server.pid`. `./stop.sh` stops the server.
After changing frontend code, run `(cd frontend && npx ng build)` or delete `frontend/dist`, then restart.

**First login:** on the first start the server creates the user `admin` with a random password. The password is printed
once: `./start.sh` shows it, and it is also in `backend/data/server.log`. Log in at `http://<host>:8080`, then create
your own users on the Users page.

Development mode, in two terminals, with live reload of the UI:

```sh
cd backend && go run .                     # API on http://127.0.0.1:8080
cd frontend && npx ng serve                # UI on http://localhost:4200, /api proxied to :8080
```

Tests: `./run_tests.sh` runs the backend (`go vet`, `go test -race`) and frontend (unit tests and build) checks;
`./run_tests.sh backend` and `./run_tests.sh frontend` run one side only.

## Installation from Docker

The `Dockerfile` builds the UI and the server into one small Alpine image, which includes `bash` and `coreutils` for script steps.
The server runs as an unprivileged user and keeps all its data in the volume `/data`.

```sh
git clone https://github.com/mxrpr/ProcessRunner.git
cd ProcessRunner
docker build -t process-runner .
docker run -d --name process-runner -p 8080:8080 -v process-runner-data:/data process-runner
docker logs process-runner 2>&1 | grep 'Created user'     # the first admin password
```

Then open `http://<host>:8080`. Pass configuration with `-e`, for example
`-e LOG_LEVEL=debug -e SMTP_HOST=mail.example.com` (see [Server](#server)). To update, rebuild the image,
then `docker rm -f process-runner` and run it again with the same volume.

Things to know when running in Docker:

- **Scripts** run inside the container. They see the container's files and tools, not the host's. `pwsh` is not
  installed; extend the image if you need it.
- **Local AI:** to reach a model running on the host, such as Ollama, use
  `--add-host=host.docker.internal:host-gateway` and the base URL `http://host.docker.internal:11434/v1`.
- **Dashboard stats:** memory and load show the host's values; the disk is the `/data` volume.

## How to configure

Most configuration is per process, in the editor's **Process settings**. To see them, click the empty canvas so
nothing is selected. Each section (SMTP, IMAP, AI, Logging) is a card that opens on click.
Passwords and API keys are never typed into a process. An admin stores them on the **Secrets** page, and
the process settings only pick a secret by name.

### Server

Environment variables, read at startup:

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` (`./start.sh` and Docker: `0.0.0.0:8080`) | listen address |
| `DATA_DIR` | `./data` (Docker: `/data`) | where processes, runs, data, logs, users and secrets are stored |
| `STATIC_DIR` | `../frontend/dist/frontend/browser` | the built UI |
| `LOG_LEVEL` | `info` | server log level: `debug`, `info`, `warn`, `error` |
| `SMTP_HOST`, `SMTP_PORT` (25), `SMTP_FROM`, `SMTP_USER`, `SMTP_PASS` | | fallback mail server for processes without their own SMTP settings |

The server speaks plain HTTP. Passwords and session cookies are not encrypted on the network, so put a TLS
reverse proxy (nginx, Caddy, Traefik) in front of it when it is reachable from other machines.

### Secrets

Admin only. Open **Secrets** in the sidebar and add an entry with these fields:

- **Name:** what process settings refer to, for example `gmail-app-password` or `anthropic`.
- **Host:** where the secret may be sent:
  - SMTP and IMAP: `host:port`, for example `smtp.gmail.com:587` or `imap.gmail.com:993`.
  - AI: the exact base URL, for example `https://api.anthropic.com`.

  The engine refuses to send the secret anywhere else. Editors can change process settings, so this binding
  keeps them from sending an admin's password to their own server.
- **Value:** the password or API key. It is never shown again, and only its name and host are listed.

### Email: sending (SMTP)

Used by `send_mail` steps. In **Process settings → SMTP**:

| Field | Example | Notes |
|---|---|---|
| Host | `smtp.gmail.com` | empty means the server-wide `SMTP_*` environment variables are used |
| Port | `587` | default 587 (starttls), 465 (tls), 25 (none) |
| TLS | `starttls` | `starttls` (required, default), `tls` (implicit TLS, port 465), `none` |
| User | `me@gmail.com` | |
| Password | secret `gmail-app-password` | a secret bound to `smtp.gmail.com:587` |
| From address | `me@gmail.com` | |

Then set the `send_mail` element's inputs `to`, `subject` and `body`. Each one is either a data key or a text, and text may
contain `${key}`. Its `status` output (`sent`) can be saved to a data key.
Gmail and Outlook need an *app password* when 2-step verification is on.

### Email: receiving (IMAP)

Used by `receive_mail` steps. In **Process settings → IMAP**: host (e.g. `imap.gmail.com`), port (default 993 for
`tls`, 143 for `starttls`/`none`), TLS (`tls` default, `starttls`, `none` only for localhost), user, and the
password secret bound to `imap.gmail.com:993`.

On the `receive_mail` element you set:

- inputs `from` and `subject`: optional "contains" filters;
- settings `timeoutSec` (default 300, max 3600) and `pollSec` (default 10);
- outputs `from`, `subject`, `body` and `date`: map them to data keys.

The step checks the INBOX for **unread** mail that matches, takes the oldest, marks it read, and fails if nothing
arrives before the timeout.

### AI

Used by `ai_prompt` steps. In **Process settings → AI**:

| Provider | Model | Base URL | API key |
|---|---|---|---|
| `claude` (default) | default `claude-opus-5-5` | default `https://api.anthropic.com` | required: a secret bound to `https://api.anthropic.com` |
| `openai` (OpenAI-compatible) | required, e.g. `gpt-5`, `llama3.2`, `qwen2.5-coder:7b` | required, e.g. `https://api.openai.com/v1`, `http://localhost:11434/v1` (Ollama), `http://localhost:1234/v1` (LM Studio) | optional; local models need none |

- **Claude** is called through the official Anthropic Go SDK. Server-side refusal fallback is on by default: if
  the model declines, the API retries on a fallback model. Set **Fallback** to `false` to turn it off. A refusal
  fails the step with its reason.
- **openai** sends `POST {baseURL}/chat/completions`.

On the `ai_prompt` element, set the inputs `system` (optional) and `prompt`. `${key}` works in both. Then map the outputs:
`reply` is the answer text, `kv:<name>` picks a `name=value` line from the reply, and `kv:*` saves every such line.
Asking the model to answer with lines like `sentiment=positive` lets a following `if` branch on the answer.

### Logging

- **Server log:** `LOG_LEVEL` (see [Server](#server)). With `./start.sh` it goes to `backend/data/server.log`; in Docker, see
  `docker logs`.
- **Process log:** **Process settings → Logging** has **Enable process log** (on by default) and **Level** (`info`
  by default; `debug` adds every step's inputs and outputs). View it in the editor's **Log** tab. The files are
  `DATA_DIR/logs/<processId>.log`, rotated at 5 MiB.

## Examples

`scripts/seed.py` creates a set of example processes on a running server. Each one shows one feature.
Processes are matched by name, so running it again updates them and resets their data to the start values.

```sh
python3 scripts/seed.py http://127.0.0.1:8080 admin '<password>'
```

| Example | Shows | Expected result |
|---|---|---|
| 01 Hello world | a script reading process data | `greeting=Hello, World!` |
| 02 Disk check | `if` against a threshold stored in data | `status=ok` (or `critical` when the disk is fuller than `threshold`) |
| 03 Grade (else-if chain) | if → else-if → else | `score=72` gives `grade=B` |
| 04 Loop counter | a flow going back to an earlier step | counts to `limit`: `i=5` |
| 05a Double (callee) | a process meant to be called | `y = 2 × x` |
| 05b Call demo (caller) | `call_process` twice, with input/output mapping | `n=21` → `doubled=42` → `quadrupled=84` |
| 06 AI joke (local Ollama) | `ai_prompt` with an OpenAI-compatible local model | a joke in `joke` (needs Ollama with `qwen2.5-coder:7b`) |
| 07 Mail notify | `send_mail` with `${}` in subject and body | configure SMTP and the `to` input first |
| 08 Wait for mail | `receive_mail` waiting for subject "approve", 60 s | configure IMAP first |
| 09 Always fails | what an error looks like in the run log and process log | fails: unknown variable `${missing}` |

Examples 01–05 and 09 contain script steps, so only an admin can run them. To experiment, change the data on the
editor's **Data** tab, for example `score=95` in 03 or `threshold=50` in 02, then run again.

## How to add new elements to the UI

If the behaviour you need can be built from existing elements, you don't need code: draw it as a process and use it from
other processes with **call_process**. Its inputs and outputs work like parameters and return values.

A genuinely new element (a new protocol, an API, an operation) needs code on both sides. The simplest way is a
`bpmn:ServiceTask` with its own `runner:kind`, the same way `ai_prompt` (`kind="ai"`) is built, so no free BPMN element
type is needed. The example below adds an element of kind `http`.

**Backend** (`backend/`):

1. `bpmn.go`: `parseBPMN` turns `serviceTask` into a type by its `runner:kind`. Map the new kind to a type name, for example
   `kind="http"` → `http_request`. In `checkNode`, add a `case` for save checks: required settings, number limits
   with `checkInt`, and `wantOut(n, 1)` for exactly one outgoing flow.
2. `io.go`: add the element's parameters to `ioSpecs`: input names (`in`), output names (`out`), and the
   flags `extraIn`/`extraOut` (user-named parameters) and `kv` (`key=value` outputs). Validation, conversion and
   the input/output mapping then work automatically.
3. `engine.go`: in the step switch of `execNode`, add a `case` that calls your step function. It receives the
   resolved inputs (`in`) and returns `results`, a map from output name to value, and an error. `mapOutputs` writes the
   mapped ones to data, and the run log, process log, secret scrubbing and step limit apply automatically.
4. `<element>.go` and `<element>_test.go`: the behaviour and its tests (see `ai.go`/`ai_test.go` and
   `receive.go`). Respect `ctx` for cancellation and timeouts, cap the sizes of what you read, and take
   credentials only from secrets through `r.secret(name, host)` so that the host binding applies.

**Frontend** (`frontend/src/`):

5. `app/editor/runner-types.ts`: add one entry to `RUNNER_TYPES` with `type`, `bpmnType` (`bpmn:ServiceTask`),
   `kind`, `icon` (a `bpmn-icon-*` class from bpmn-font), `title`, `fields` (non-data settings), `inputs`,
   `outputs` and the flags. They must be the same as `ioSpecs`. The palette, the context pad and the Inputs/Outputs cards
   are built from this list.
6. `assets/runner-moddle.json`: declare any new `runner:*` setting attribute, unless its name clashes with a
   built-in BPMN property (as `script` and `from` do). Leave clashing names undeclared; they still round-trip.
7. `app/editor/editor.ts`: give the new settings a label, and a special input such as a select or textarea if they need one.

**Then:**

8. Add a row to the tables in this README, and an example process to `scripts/seed.py`.
9. Run `./run_tests.sh` and restart the server. Reload the browser, because an open old UI does not know the new element.

Security rules for new elements:

- Anything that runs commands on the machine must stay admin-only, the way `run_bash_ps` is checked in `main.go`
  (`reachesScript`) and in the engine.
- Network credentials go in the secrets store.
- Never put data values into shell command text; pass them as environment variables.

## Reference

### Roles

- `viewer`: read only.
- `editor`: edit processes and their data, run processes without a `run_bash_ps` step (also none in a called process).
- `admin`: everything, including saving and running processes with `run_bash_ps`, and managing users and secrets.

`send_mail`, `receive_mail` and `ai_prompt` have no role restriction beyond `editor`.

### Data

Each process has its own data: a flat map of string keys (1-64 characters of `A-Z a-z 0-9 _ . -`) to string
values, stored in `DATA_DIR/pdata/<processId>.json`. A run reads and writes the data of the process it runs;
deleting a process deletes its data. Edit it on the process page (`GET`/`PUT /api/processes/{id}/data`).

Older versions had one global `data.json`. On startup it is copied into every process that has no data
file yet and then renamed to `data.json.migrated`.

### Elements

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

### Parameters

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

### Process settings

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

### Logs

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

### Dashboard API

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

### Secrets (API)

Admins manage secrets on the Secrets page (`PUT`/`DELETE /api/secrets/{name}`, body `{value,host}`);
editors can list names and hosts (`GET /api/secrets`), never values. Each secret is bound to one host:
`host:port` for SMTP and IMAP (with the default port filled in), or the exact base URL for AI.
Editors can change process settings, so the engine uses a secret only when the process's
host:port or base URL matches the binding exactly; otherwise the step fails. Secret values never go into
run logs, errors, data or script env vars: any value used in a run is replaced by `[secret]` in step
inputs, outputs, errors and data writes.
