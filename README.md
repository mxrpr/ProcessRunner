# Process Runner

Draw a process in the browser with BPMN shapes, and the server runs it step by step.

- [General overview](#general-overview)
- [Installation from source](#installation-from-source)
- [Installation from Docker](#installation-from-docker)
- [How to configure](#how-to-configure): server, sending email (SMTP), receiving email (IMAP), AI, HTTP requests, timers,
  webhooks, logging
- [Examples](#examples)
- [How to add new elements to the UI](#how-to-add-new-elements-to-the-ui)
- [Development](docs/development.md): one test, fuzzing, frontend tests, seeding, a scratch data directory
- [Reference](#reference)

## General overview

Process Runner lets people build small automations by drawing them instead of writing a program.
A **process** is a BPMN diagram that starts at a *start* element, follows the arrows from element to element,
and ends at a *stop* element. Each **element** does one operation, such as checking a condition, running a
script, sending a mail or asking an AI. Each process has its own **data**, a key/value store. Elements read
their **inputs** from it and write their **outputs** to it, and the user configures that mapping for every
element in the editor.

![The editor with example 18: a timer start every 15 minutes, a disk usage script, a switch on the usage level, an if on the webhook setting and an HTTP POST](docs/images/editor.png)

| Element | What it does |
|---|---|
| start / stop | where a process begins and ends |
| timer start | start the process on a schedule: every `10m`, or cron such as `*/15 * * * *` |
| webhook start | start the process with an HTTP POST from another system; map the body, JSON values, headers and URL parameters to data |
| if / else | branch on a condition such as `${usage} > 80`; chain `else` elements for else-if |
| switch | multi-way branch: the first outgoing flow whose condition is true, else the default flow |
| run_bash_ps | run a bash or PowerShell script; map stdout, stderr, the exit code and `key=value` lines to data (admin only) |
| send_mail | send an email through SMTP |
| receive_mail | wait for a matching unread email in an IMAP inbox |
| ai_prompt | send a prompt to Claude or to any OpenAI-compatible model (OpenAI, Ollama, LM Studio, vLLM...) |
| call_process | run another process, passing data in and copying results back |
| for_each | run another process once per item of a list (JSON array, lines or commas) and collect the results |
| http_request | call an HTTP API; map the status, the body, response headers and JSON values to data |
| set_data | set data values from text, other data values or calculations such as `${price} * ${qty}` |
| transform | change a value: pick from JSON, regex, split, replace, upper/lower case, trim, length |
| wait | pause for a number of seconds or until a time of day (at most 1 hour) |
| comment | a free text note anywhere on the diagram; it needs no connection and the engine ignores it |

In the editor each element type has its own icon, and its shape and palette icon are coloured by category: start
(start, timer start, webhook start), stop, decisions (if, else, switch), data & logic (set_data, transform, wait), integration
(http_request, send_mail, receive_mail), AI, processes (call_process, for_each) and scripts (run_bash_ps, admin only).
The **Legend** in the bottom-left corner of the canvas lists the colours. A colour set on a shape in the diagram
overrides its category colour.
The **Process data** box in the top-right corner shows the process's data keys and values (as last loaded or saved
on the Data tab; values a run writes show after reopening the Properties tab).
Under each element a small badge shows what it reads and writes, e.g. `in: url ← api_url, token` and
`out: status → http_status`. **Data flow** in the toolbar turns dashed lines on or off that run from the element
that writes a data key (an output, a set_data row, a start parameter) to each element that reads it (a data input,
`${key}` in a text, calculation or condition, a stop's return value), labelled with the keys.

What else is included:

- **Dashboard:** host CPU, memory, load and disk; the server's own memory; run counts; running processes;
  recent runs.
- **Help:** the Help page in the menu explains the editor, the data and every element; the **?** at a
  heading of the editor's Properties tab opens it at that element.
- **Run log:** for every run, each step with its inputs, outputs, error and duration.
- **Versions:** every save is kept as a version. The editor's History tab lists them, shows one read-only and
  restores it; a deleted process can be undeleted by an admin.
- **Logs:** the server log, plus one log file per process with an on/off switch and a level setting.
- **Users and roles:** `viewer` (read only), `editor` (edit and run, but no script steps), `admin` (everything,
  including script steps, users, secrets and settings).
- **Secrets:** passwords and API keys are stored only on the server, encrypted. Each one is tied to the host it
  may be sent to, and the values never appear in logs or data.
- **Settings:** mail, AI and log defaults for all processes on one admin page; a process can override them.

  ![The Settings page: global SMTP, IMAP, AI, process log and server log settings](docs/images/settings.png)

Architecture:

- `backend/`: Go server (stdlib `net/http`). It provides the REST API, the process engine, auth, and storage in `DATA_DIR`.
- `frontend/`: Angular UI with the [bpmn-js](https://bpmn.io) modeler. The server serves the built UI too.

Everything is stored in one SQLite file, `DATA_DIR/runner.db` (no database server); process logs are plain files,
and the key of the secret values is `DATA_DIR/secret.key`, see [Data directory and backup](docs/configuration.md#data-directory-and-backup). A run executes inside the HTTP request that
started it; a scheduled run (timer start) and a webhook run (webhook start) run in the background.

## Installation from source

Requirements: Linux (the dashboard stats read `/proc`, and the script runner uses Unix process groups),
Go 1.27 or newer (an older Go 1.21+ downloads the 1.27.4 toolchain that `backend/go.mod` names by itself), Node.js 24 with npm, and `bash`. `pwsh` is optional and only needed for PowerShell steps.

```sh
git clone https://github.com/mxrpr/ProcessRunner.git
cd ProcessRunner
(cd frontend && npm ci)      # once, and after package.json changes
./start.sh                   # builds the UI (when missing or older than its sources) and the server, starts it in the background
```

`./start.sh` listens on `0.0.0.0:8080`, which is reachable from your network over plain HTTP: the server log warns about it
at each start. Put a TLS proxy in front and set `COOKIE_SECURE=true`, or use `ADDR=127.0.0.1:8080 ./start.sh` for this machine
only (see [Server](docs/configuration.md#server)). It writes the log to `backend/data/server.log` (mode 0600; over 10 MB it
is moved to `server.log.1` at the next start, keeping `.1` to `.3`) and the PID to `backend/data/server.pid`. `./stop.sh` stops the server.
`./start.sh` rebuilds the UI when a file in `frontend/src`, `frontend/angular.json` or `frontend/package-lock.json` is
newer than the built one, so a restart after a `git pull` or a frontend change serves the new UI.

**First login:** on the first start the server creates the user `admin` with a random password and writes it to
`backend/data/initial-admin-password` (mode 0600; the server log has only the file name). `./start.sh` shows it once.
Log in at `http://<host>:8080`, change the password of `admin` on the Users page (that deletes the file), then create
your own users there.

**Upgrading:** read [CHANGELOG.md](CHANGELOG.md) first: it lists what changed, the steps after an upgrade, and how to
roll back. Before it changes the schema, the server copies the database to `runner.db.pre-v<old version>`.

**Upgrading from a version that stored JSON files:** stop the server and back up `backend/data` first
(`./stop.sh && cp -r backend/data backend/data.bak`), then start it with `./start.sh`. The first start imports everything into
`backend/data/runner.db` and renames the old files to `*.migrated`; every process becomes version 1. It also creates
`backend/data/secret.key`: back it up separately, as the secret values cannot be read without it. `SMTP_*` and
`LOG_LEVEL` are imported into the Settings page once and then ignored, so remove them when the log says so.
`secrets.json.migrated` and older backups still hold the secrets in plain text; delete them once all works.

**Upgrading to the version with the outbound filter:** processes no longer connect to internal addresses
(`localhost`, private networks, the cloud metadata address). The first start puts the internal SMTP, IMAP and AI
hosts of the global settings on **Settings → Outbound allow-list** and logs them. Add yourself what else your
processes need: internal hosts in process settings and in `http_request` URLs, and an internal `HTTP(S)_PROXY`.
Until then such a step fails with `... is an internal address: an admin can add <host> to Settings → Outbound
allow-list`. See [Outbound allow-list](docs/configuration.md#outbound-allow-list). Logins are now limited (10
failures per 15 minutes per user name and per client address, then 429), see
[Authentication and sessions](docs/configuration.md#authentication-and-sessions).

Development mode, in two terminals, with live reload of the UI:

```sh
cd backend && go run .                     # API on http://127.0.0.1:8080
cd frontend && npx ng serve                # UI on http://localhost:4200, /api proxied to :8080
```

The dev proxy passes the browser's same-origin headers on, so the server's cross-origin check (see
[Reference](#reference)) lets the UI on :4200 through; a page on any other port is refused.

More (one test, fuzzing, seeding, a scratch data directory): [docs/development.md](docs/development.md).

Tests: `./run_tests.sh` runs the backend (`go vet`, `go test -race`) and frontend (unit tests and build) checks;
`./run_tests.sh backend` and `./run_tests.sh frontend` run one side only.
GitHub Actions (`.github/workflows/ci.yml`) runs the same checks on every push and pull request, plus `gofmt`,
`govulncheck`, `npm audit` and a Docker build; Dependabot proposes dependency updates weekly. Make the `ci` checks
required for `main` in the repository settings (branch protection) so a failing change cannot be merged.

## Installation from Docker

The `Dockerfile` builds the UI and the server into one small Alpine image, which includes `bash` and `coreutils` for script steps.
The server runs as an unprivileged user and keeps all its data in the volume `/data`.

```sh
git clone https://github.com/mxrpr/ProcessRunner.git
cd ProcessRunner
docker build -t process-runner .
docker run -d --name process-runner -p 8080:8080 -v process-runner-data:/data \
  --log-opt max-size=10m --log-opt max-file=3 process-runner
docker exec process-runner cat /data/initial-admin-password   # the first admin password
```

Then open `http://<host>:8080`. Behind a TLS proxy publish the port on loopback only (`-p 127.0.0.1:8080:8080`), see
[Running in production](docs/configuration.md#running-in-production). The mail server, the AI provider and the log levels are set on the **Settings**
page, not with `-e`. To keep the key of the secret values outside the volume, create it once with
`openssl rand -base64 32`, store it safely, and pass that same value on every start with `-e SECRET_KEY=<key>`
(a different key refuses to start), see
[Secrets](docs/configuration.md#secrets) and [Server](docs/configuration.md#server). To update, rebuild the image,
then `docker rm -f process-runner` and run it again with the same volume.

Things to know when running in Docker:

- **Scripts** run inside the container. They see the container's files and tools, not the host's. `pwsh` is not
  installed; extend the image if you need it.
- **Local AI:** to reach a model running on the host, such as Ollama, use
  `--add-host=host.docker.internal:host-gateway` and the base URL `http://host.docker.internal:11434/v1`.
- **Dashboard stats:** memory and load show the host's values; the disk is the `/data` volume.
- **Health:** the image has a `HEALTHCHECK` on `GET /healthz` (port 8080; change it too if you change `ADDR`), so
  `docker ps` shows `healthy` or `unhealthy`.
- **Logs:** the server logs to stdout; without `--log-opt max-size` the default `json-file` driver keeps all of it.

## How to configure

The full guide is in [docs/configuration.md](docs/configuration.md):

- [Server](docs/configuration.md#server): environment variables (`ADDR`, `DATA_DIR`, `SECRET_KEY`, `COOKIE_SECURE`), TLS proxy,
  backup
- [Running in production](docs/configuration.md#running-in-production): nginx and Caddy, Docker, systemd, health check,
  [growth of the data](docs/configuration.md#growth)
- [Authentication and sessions](docs/configuration.md#authentication-and-sessions): login cookie, passwords, first
  admin, reverse proxy
- [Security model](docs/configuration.md#security-model): what each role may do, scripts, untrusted data, outgoing
  requests
- [Settings](docs/configuration.md#settings): global defaults for all processes, and the server log level
- [Secrets](docs/configuration.md#secrets): storing passwords and API keys, bound to a host; encryption and its key
- [Email: sending (SMTP)](docs/configuration.md#email-sending-smtp): settings for `send_mail`
- [Email: receiving (IMAP)](docs/configuration.md#email-receiving-imap): settings for `receive_mail`
- [AI](docs/configuration.md#ai): Claude, OpenAI and local models (Ollama, LM Studio) for `ai_prompt`
- [HTTP requests](docs/configuration.md#http-requests): API keys for `http_request`, bound to the URL's origin
- [Timers / schedules](docs/configuration.md#timers--schedules): schedule syntax, `timerEnabled`, and whose role a
  scheduled run has (`savedBy`)
- [Webhooks](docs/configuration.md#webhooks): the webhook URL, `webhookEnabled`, signed requests (GitHub), security
- [Logging](docs/configuration.md#logging): server log and per-process logs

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
| 10 HTTP: fetch JSON | `http_request` GET with `status` and `json:` outputs | `http_status=200`, `repo=golang/go`, the star count in `stars` (needs internet access) |
| 11 HTTP: ask local Ollama | `http_request` POST with a JSON body and a header | the answer in `answer` (needs Ollama with `qwen2.5-coder:7b`) |
| 12 Set data: calculator | `set_data` with `calc` and text rows, each row seeing the ones before; `price=19.99` and `qty=3` are on the Data tab | `total=59.97`, `vat=16.1919`, `gross=76.1619`, `summary=3 items: 76.1619 incl. VAT` |
| 13 Transform: parse text | a chain of `transform` steps: trim, regex, split, replace, upper, length, json | `id=4711`, `name=Alice`, `name_upper=ALICE`, `line_length=46`, `role=dev` |
| 14 Wait: 5 second pause | `wait` between two `set_data` steps | `started=yes`, `waited=5`, `finished=yes` after 5 s |
| 15 Switch: ticket router | `switch` with two conditions and a default branch | `priority=medium` gives `queue=normal` (`high` → `urgent`, anything else → `backlog`) |
| 16 For each: double a list | `for_each` calling 05a once per item, with `collect:` and `count` | `items=1,2,3,4` gives `doubled_list=["2","4","6","8"]` (a JSON array of strings: data values are text) and `n=4` |
| 17 Timer: heartbeat every minute (off by default) | timer start `1m`, then `set_data` with `calc` | each run: `beats` + 1, `last=alive`; turn on **Process settings → Timer → Enable schedule** |
| 18 Scheduled disk check (off by default) | timer start `*/15 * * * *`, a script, a `switch` on the usage, an `if` and an HTTP POST | `level=ok`, `warning` (> 75 %) or `critical` (> 90 %); only warning and critical POST to `webhook_url`, and only when it is set |
| 19 Webhook: ticket intake (off by default) | webhook start with `json:` and `header:` outputs, a `switch` on the priority, then `set_data` | turn on **Process settings → Webhook → Accept requests**, save, **Create URL**, then `curl -X POST -H 'Content-Type: application/json' -d '{"title":"Printer on fire","priority":"high"}' http://127.0.0.1:8080/api/hooks/<token>` gives `queue=urgent`, `summary=Printer on fire → urgent` and `client=curl/...` |

Examples 01–05, 09, 16 and 18 contain script steps (16 calls 05a), so only an admin can run them; 10–15, 17 and 19
can be run by editors. 17 and 18 are seeded with the schedule off, 19 with the webhook off and without a URL. To experiment, change the data on the
editor's **Data** tab, for example `score=95` in 03 or `threshold=50` in 02, then run again.

## How to add new elements to the UI

See [docs/adding-elements.md](docs/adding-elements.md). It covers when no code is needed (`call_process`),
the backend and frontend steps for a new element, and the security rules.

## Reference

Every route, its role, body and answer are in the [API reference](docs/api.md). The role rules are explained in
the [Security model](docs/configuration.md#security-model).

All `/api/` requests with a body must send `Content-Type: application/json` (others get 415). A browser may not
send a `POST`, `PUT` or `DELETE` from another origin, which includes another port of the same host: such a
request gets 403. Webhook URLs (`/api/hooks/<token>`) are the exception; they accept any origin and body.

### Roles

- `viewer`: read only.
- `editor`: edit processes and their data, run processes without a `run_bash_ps` step (also none in a process
  called through `call_process` or `for_each`). The data of a process that reaches a `run_bash_ps` step is
  admin only, because scripts read it as `RUNNER_*` variables.
- `admin`: everything, including saving and running processes with `run_bash_ps`, and managing users, secrets and settings.

Admin rights do not pass through a process that a non-admin saved last. When a run with admin rights (an
admin's manual run, timer or webhook) calls a process through `call_process` or `for_each`, that process and
everything it calls run with admin rights only if its last saver is an admin now. Otherwise the step fails if
the called process reaches a `run_bash_ps` step, and names the process; an admin who saves that process again
makes it run.

Admins manage users on the Users page: add and delete, change a role, set a password. A new role or password
logs that user out. The last admin cannot be deleted or get another role. A user name that is deleted and
created again is a new account: timers and webhook URLs of the old account stay off until someone saves the
process, or creates the URL, again.

`send_mail`, `receive_mail`, `ai_prompt`, `http_request`, `set_data`, `transform`, `wait` and `switch` have no role
restriction beyond `editor`. A scheduled run and a webhook run have the current role of the user who last saved
the process, see [Timers / schedules](docs/configuration.md#timers--schedules) and
[Webhooks](docs/configuration.md#webhooks).

### Data

Each process has its own data: a flat map of string keys (1-64 characters of `A-Z a-z 0-9 _ . -`) to string
values. A run reads and writes the data of the process it runs; a deleted process keeps its data until it is
undeleted, see [Versions and delete](#versions-and-delete). Edit it on the process page (`GET`/`PUT /api/processes/{id}/data`).
`PUT` answers 403 for an editor when the process reaches a `run_bash_ps` step, also through called processes.

Older versions stored JSON files, the oldest one global `data.json`. They are imported once, see
[Data directory and backup](docs/configuration.md#data-directory-and-backup).

### Elements

Settings that are not data are attributes in the namespace `http://bpmn-runner/schema/1.0` (prefix `runner`).
What an element reads from and writes to the process data is its parameter mapping (see "Parameters").

| Type | BPMN element | Settings |
|---|---|---|
| start | `bpmn:StartEvent` | |
| timer start | `bpmn:StartEvent` with a `bpmn:timerEventDefinition` | the schedule in `bpmn:timeCycle`; process setting `timerEnabled` |
| webhook start | `bpmn:StartEvent` with a `bpmn:messageEventDefinition` | process settings `webhookEnabled` and `webhookSecret`; the URL is not in the XML, see [Webhook API](#webhook-api) |
| stop | `bpmn:EndEvent` | |
| if | `bpmn:ExclusiveGateway runner:kind="if"` | two flows: the true target and an `else` |
| else | `bpmn:ExclusiveGateway runner:kind="else"` | with a condition (else-if) two flows like `if`; without one a plain else, one flow |
| switch | `bpmn:ExclusiveGateway runner:kind="switch"` | `default="<flowId>"` (standard BPMN); on each other outgoing `bpmn:SequenceFlow`: `runner:condition`, `runner:order` (optional) |
| send_mail | `bpmn:SendTask` | |
| run_bash_ps | `bpmn:ScriptTask` | `runner:shell` (`bash` default, or `pwsh`), `runner:timeoutSec` (default 30, max 3600) |
| call_process | `bpmn:CallActivity` | `runner:process` (id of an existing process; it may call itself) |
| for_each | `bpmn:ServiceTask runner:kind="foreach"` | `runner:process` (as for `call_process`), `runner:separator` (default `auto`), `runner:itemKey` (default `item`), `runner:indexKey` (default `index`), `runner:maxItems` (default 100, max 1000) |
| receive_mail | `bpmn:ReceiveTask` | `runner:timeoutSec` (default 300, max 3600), `runner:pollSec` (default 10, min 2) |
| ai_prompt | `bpmn:ServiceTask runner:kind="ai"` | `runner:timeoutSec` (default 120, max 3600) |
| http_request | `bpmn:ServiceTask runner:kind="http"` | `runner:timeoutSec` (default 30, max 300), `runner:authSecret` (optional secret), `runner:authHeader` (default `Authorization`), `runner:authPrefix` (default `Bearer ` for `Authorization`, none for another header) |
| set_data | `bpmn:ServiceTask runner:kind="set"` | |
| transform | `bpmn:ServiceTask runner:kind="transform"` | `runner:op` (required: `json`, `regex`, `split`, `replace`, `upper`, `lower`, `trim`, `length`), `runner:arg`, `runner:arg2` |
| wait | `bpmn:ServiceTask runner:kind="wait"` | |
| comment | `bpmn:TextAnnotation` | the text in `bpmn:text`; double-click it in the editor to edit. Not run, so no role needed |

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
- `switch` evaluates the conditions of its outgoing flows (same syntax as `if`) by `order` (a whole number,
  unset is 0; equal orders in document order) and takes the first true one; when none is true it takes the
  default flow. Evaluation stops at the first true condition, so a later one is not evaluated (and its unknown
  `${key}` does not fail the step). Checked on save: at least 2 outgoing flows, exactly one of them the default
  (the gateway's `default` attribute), every other flow has a condition that parses, the default has none, and
  `order` is a whole number. The editor shows a flow's condition as its label while the flow has no name of its own.
- `for_each` runs the called process once per item, each time like `call_process`: on its own data, nested in
  the same run (node ids `each/0/node`, `each/1/node`, ...: the step id, the item's index, the callee's node), with
  the depth limit and the step limit of the whole run. Before each iteration the extra inputs, the item (callee
  key `itemKey`) and its index (`indexKey`, 0 = first) are written into the callee's data. `items` is split by
  `separator`: `auto` (or empty) takes the elements of a JSON array (a string as it is, anything else as compact
  JSON), else splits on newlines when the text has one, else on commas; any other separator splits on exactly
  that text. Split items are trimmed and empty ones dropped. More items than `maxItems` fails the step. After each
  iteration `collect:<key>` appends the callee's value of `key` (`null` when it has none); after the last one the
  user-named outputs are copied back (the last value). A failing iteration fails the step (`item 2: ...`), and
  nothing is copied back. With no items nothing runs: `count=0`, every `collect:` is `[]`, and the user-named
  outputs are not copied. The permission rules of `call_process` apply.
- A timer start starts the process on its schedule (`bpmn:timeCycle`: an interval such as `10m`, at least `30s`,
  or a 5-field cron expression in the server's local time) when the process setting `timerEnabled` is `true`. The
  schedule is checked on save. See [Timers / schedules](docs/configuration.md#timers--schedules).
- A webhook start starts the process when its webhook URL gets a `POST` and the process setting `webhookEnabled`
  is `true`, see [Webhook API](#webhook-api). Its outputs come from that request: `body` (the first 64 KiB of
  the body as text), `method`, `json:<path>` (from a JSON body of up to 1 MiB; path as for `http_request`),
  `header:<Name>` (several values joined with `, `) and `query:<name>` (a URL parameter, its first value). An
  output that the request does not have is not written, so the data key keeps its old value: reset it in the
  process when that matters. Values are cut at 64 KiB, bytes that are not UTF-8 become `�` and NUL bytes are
  dropped. A start event has a timer or a message definition, not both. Run by hand or through `call_process`,
  a webhook start writes nothing.
- `receive_mail` logs in to IMAP on every poll, searches INBOX for UNSEEN mail (plus the From and Subject
  "contains" filters), takes the oldest match and marks it `\Seen`. `from` is the address, `body` the text/plain
  part (or the raw mail when there is none; first 64 KiB), `date` RFC 3339 in UTC.
  No match before `timeoutSec` fails the step. Only UTF-8 and US-ASCII bodies are decoded.
- `ai_prompt`'s `reply` is the first 64 KiB of the model's answer.
- `http_request` sends `method` (default `GET`; `GET POST PUT PATCH DELETE HEAD`, any case) to `url` (http or
  https) with `headers` (as text one `Name: value` per line, each line filled in on its own; from a data key
  exactly one such line) and `body`. A URL on an internal address needs an entry in the
  [outbound allow-list](docs/configuration.md#outbound-allow-list). A non-2xx status is a result, not an error:
  map `status` and branch on it. A network error or the timeout fails the step. Up to 1 MiB of the response is
  read; `body` keeps the first 64 KiB. `json:<path>` picks a value from the response JSON: keys and array
  indexes separated by dots (`items.0.id`; each part 1-64 characters of `A-Z a-z 0-9 _ . -`, so keys with
  other characters or dots cannot be picked). A string comes back as it is, anything else as compact JSON.
  `header:<Name>` is a response header (several values joined with `, `). A `json:` or `header:` output that is
  not in the response (or a body that is not JSON) is not written, so check `status` first. Redirects are
  followed (at most 10), but with `authSecret` only within the same origin. The secret is bound to the URL's
  origin, see [HTTP requests](docs/configuration.md#http-requests). Editors may use it.
- `set_data` writes each input to the data key of its name, in order, so a row sees the values of the rows
  above it. Besides `data` and `text`, its inputs have the source `calc`: an expression of numbers and
  `${key}` values with `+ - * / %`, parentheses and unary minus (`(${a} + 2) * -${b}`). A value that is not a
  number, an unknown key, division (or `%`) by zero and a result too large fail the step; nothing is written
  then. Results have up to 10 decimal places and no trailing zeros (`60`, `59.97`, `0.3333333333`). The syntax
  is checked on save.
- `transform` applies `op` to the input `value` and returns `result`. `arg` and `arg2` are used as written (no
  `${key}`). `json`: `arg` is a path, as for `http_request`; `regex`: `arg` is a Go (RE2) pattern, the result is
  the first capture group, or the whole match without groups; `split`: on `arg`, the part at index `arg2`
  (0 = first); `replace`: every `arg` with `arg2` (empty = remove); `upper`, `lower`, `trim` (white space at
  both ends); `length` (in characters). No match, a missing JSON key and an index out of range fail the step.
  Checked on save: `op` is known, `json`, `regex`, `split` and `replace` have an `arg`, the pattern compiles,
  `arg2` of `split` is a whole number from 0.
- `wait` waits `seconds` (a whole number from 0 to 3600) or `until` a time `HH:MM` in the server's local time:
  the next time the clock shows it, later than now (rounded up to whole seconds), at most 3600 s away. Exactly
  one of the two is set. Longer waits fail the step; a run that is stopped (the client goes away) ends the wait.
  `waitedSec` is the number of seconds waited.
- A run stops at the first error (status `failed`) or after 1000 steps, nested steps included.

### Parameters

Each element has inputs and outputs, mapped per element in the editor's Properties tab. Right under the element's
name it lists each input and output with its mapping as text (`← customer_email`, `= “Hello” (fixed text)`,
`→ http_status`, `not saved`) and a select to read it from, or save it to, a data key. **Values and advanced**
(collapsed below) is where fixed texts and calculations are typed and inputs and outputs are added; Set data's rows
there have the kinds fixed value, copy of data key and calculation.
**Open large view**, the **Map data** entry of an element's context pad, or a double-click on the element opens the
same mapping as three columns, inputs, data keys and outputs, with an arrow for each data key an input reads or an
output saves to. Drag a key onto a port (or a port onto a key), or select a port and then a key; ✕ disconnects.
A switch shows, read-only, the data keys its branch conditions read. As the double-click opens the mapping, a task's
name is edited with the E key (an event's or gateway's name: double-click its label).

| Element | Inputs | Outputs |
|---|---|---|
| if, else | `condition` (text only) | none (the result is in the step log) |
| start, timer start | none | user-named: the parameters, data keys the process expects (key = name) |
| stop | user-named: the return values, each from a data key | none |
| switch | none: the conditions are on the outgoing flows | none (the step log has each condition and result, and the flow taken) |
| send_mail | `to`, `subject`, `body` | `status` (`sent`) |
| run_bash_ps | `script` (text only, required), plus any user-named inputs → `RUNNER_<NAME>` | `stdout` (trailing newlines cut), `stderr`, `exitCode`, `kv:<name>`, `kv:*` |
| receive_mail | `from`, `subject` (filters) | `from`, `subject`, `body`, `date` |
| ai_prompt | `system`, `prompt` (required) | `reply`, `kv:<name>`, `kv:*` |
| call_process | user-named: callee data keys | user-named: callee data keys, each copied to a caller key |
| for_each | `items` (required), plus user-named: callee data keys | `count`, `collect:<calleeKey>` (a JSON array), user-named: callee data keys |
| http_request | `url` (required), `method`, `headers`, `body` | `status`, `body`, `json:<path>`, `header:<Name>` |
| webhook start | none | `body`, `method`, `json:<path>`, `header:<Name>`, `query:<name>` (of the request that started the run) |
| set_data | user-named: each one a data key to set, source `data`, `text` or `calc` | none: each input is written to the data key of its name |
| transform | `value` (required) | `result` |
| wait | `seconds` or `until` (exactly one) | `waitedSec` |

- An input comes from a data key (`source="data"`; a missing key fails the step) or is a text
  (`source="text"`) in which `${key}` is replaced by a data value. The script and the condition are text only and
  used as written (see above).
- The parameters of a start and the return values of a stop are a note for whoever calls the process: the engine
  ignores them (a run writes no parameter, and a missing return value does not fail it). When a call_process or
  for_each names the process, the editor offers them as names for its new inputs and outputs.
- Nothing is written to the data unless it is mapped: each output is saved to the data key it is mapped to.
  `kv:<name>` is the value of the line `<name>=value` in stdout or the reply (not written when there is none);
  `kv:*` saves every `key=value` line (key a valid data key) under its own name. A mapped output wins over a
  `kv:*` line with the same key.
- Checked on save: the names are parameters of the element (user-named ones and data keys: 1-64 characters of
  `A-Z a-z 0-9 _ . -`), each input and output once (a call may copy one callee key to several caller keys),
  no data key is the target of two outputs, `kv:*` is saved only to `*`, and the required inputs are set.
  A text without `${key}` in `url`, `method`, `seconds` and `until` is checked on save too.
- Step log: `inputs` are the resolved input values (plus `shell` for scripts, `provider` and `model` for AI),
  `outputs` the values written, by data key (plus, as before, `result` for conditions and a script's
  `stderr`, which are not written unless mapped). A `switch` logs `condition:<flowId>` inputs and
  `result:<flowId>` outputs for the conditions it evaluated, and `taken` (the flow id) and `takenName`.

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
Enum values, ports, `aiBaseURL` and that the named secrets exist are checked on save.

They override the global [settings](#settings-api), which have the same names. The merge is done when a step
needs a setting, per group, and a group is never mixed:

| Group | The process's own settings are used, whole, when it sets | Otherwise |
|---|---|---|
| SMTP (`smtp*`) | `smtpHost` | all global `smtp*` settings |
| IMAP (`imap*`) | `imapHost` | all global `imap*` settings |
| AI (`ai*`) | `aiProvider`, `aiBaseURL` or `aiSecret` | all global `ai*` settings |
| `logEnabled`, `logLevel` | each one by itself | the global one, then the built-in default |

So a process with its own `smtpHost` never gets the global `smtpUser` or `smtpSecret`, and its other `smtp*`
settings count only together with `smtpHost` (an `aiModel` alone is ignored the same way). A secret is still
only sent to the host it is bound to. A called process uses its own settings and the global ones, not the caller's.

| Setting | Values |
|---|---|
| `smtpHost`, `smtpPort`, `smtpUser`, `smtpSecret`, `smtpFrom` | mail server for `send_mail` |
| `smtpTLS` | `starttls` (default, required), `tls` (implicit TLS), `none`, `auto` (STARTTLS when the server offers it); default port 587, 465, 25, 25 |
| `imapHost`, `imapPort`, `imapUser`, `imapSecret` | mailbox for `receive_mail`; host, user and secret are required |
| `imapTLS` | `tls` (default), `starttls`, `none` (localhost only); default port 993, 143, 143 |
| `aiProvider` | `claude` (default) or `openai` |
| `aiModel` | model; default `claude-opus-5-5` for Claude, required for openai |
| `aiBaseURL` | API base URL; required for openai (e.g. `http://localhost:11434/v1`), default `https://api.anthropic.com` for Claude |
| `aiSecret` | API key; required for Claude, optional for openai (local models need none) |
| `aiFallback` | `true` (default) or `false`; Claude only |
| `logEnabled` | `true` (default) or `false`: write the process log (see below) |
| `logLevel` | `debug`, `info` (default), `warn` or `error` |
| `timerEnabled` | `true` or `false` (default): run the process on its timer start's schedule |
| `webhookEnabled` | `true` or `false` (default): start the process when its webhook URL gets a `POST` |
| `webhookSecret` | optional secret (bound to the host `webhook`, checked on save: 400 otherwise): requests must be signed with it in `X-Hub-Signature-256` |

AI providers:

- `claude` uses the official Anthropic Go SDK (MaxTokens 16000, 2 retries on rate limits and server errors
  within the step timeout). By default the call uses server-side refusal fallback
  (beta `server-side-fallback-2026-07-01`): when the model refuses, the API retries on a fallback model.
  `aiFallback="false"` turns this off. A refusal fails the step with its category and explanation.
- `openai` sends `POST {aiBaseURL}/chat/completions` (OpenAI, Ollama, LM Studio, vLLM...) and reads
  `choices[0].message.content`. `Authorization: Bearer` is sent only when `aiSecret` is set.

### Logs

The server log goes to stderr (`./start.sh` appends it to `backend/data/server.log`) as `log/slog` text lines
(`time=... level=INFO msg=... key=value`), from the level of the setting `serverLogLevel` up (default `info`;
a change on the Settings page applies at once): startup, every API request (method, path,
status, duration, user; 403 at warn; static files only at debug; a webhook URL as `/api/hooks/[token]`), every
webhook call (`msg=webhook` with the process and the status, 4xx at warn; never the token or the body), logins (failures at warn; never the password),
run start and finish, and internal errors. The first-start admin password line goes to stdout as before.

Each process also has its own log, `DATA_DIR/logs/<processId>.log` (mode 0600), at its `logLevel` (its own, else
the global one). Every line
has `run=<runId>`; step lines also have `node=` (with the call prefix, as in the run log) and `type=`.

- `debug`: step start, step end with its inputs, outputs and duration (a step's inputs are only known once it
  ran, so they are on the end line), each condition with its result (on the step end line), each `receive_mail` poll;
- `info`: run started (startedBy), run finished (status, duration, steps), entering and leaving a `call_process`;
- `warn`: a `run_bash_ps` exit code other than 0, its stderr (first 1 KiB), `receive_mail` giving up;
- `error`: a failed step with its error, a failed run.

A called process logs its steps to its own log with its own settings; the caller's log gets the enter and leave
lines. With `logEnabled="false"` nothing is written for that process (the server log still has run start and
finish). Secret values are replaced by `[secret]`, as in the run log. Above 5 MiB the file is renamed to
`<processId>.log.1` (replacing an older one) and a new file starts. A deleted process keeps its log files.

`GET /api/processes/{id}/log?lines=N` (any logged-in user) returns `{lines: [...]}`, the last N lines
(default 500, at most 5000) of the current file, oldest first; `[]` when there is no log yet, 404 for an
unknown process. The editor shows them in its Log tab, with a level filter (that level and above).

### Dashboard API

All `GET`, for any logged-in user:

- `/api/processes`: `[{id, name, lastRun: {id, status, startedAt} | null, nextRun}]`, sorted by name; `nextRun` is
  the time of the next scheduled run, `null` without an enabled timer start. `GET /api/processes/{id}` also has
  `savedBy`, the user who last saved the process, `currentVersion`, and `hasWebhook` (a webhook URL exists).
- `/api/runs`: the newest 50 runs of all processes (each with `processId`); `?process=<id>` gives the newest
  100 runs of one process.
- `/api/runs/active`: runs in progress, oldest first:
  `[{id, processId, processName, startedBy, startedAt, currentNodeId, currentNodeName, stepCount}]`.
  A run is also stored from its start with status `running` (in `/api/runs`, `/api/runs/{id}` and as `lastRun`),
  and replaced by its result when it ends; the dashboard lists it under *Running processes* only. A run that was
  still running when the server stopped is marked `failed` with the error `the server stopped during the run` at
  the next start.
  Runs execute inside the `POST /api/processes/{id}/run` request; the run record has `startedBy` (username, or
  `scheduler:<username>` for a scheduled run and `webhook:<username>` for a webhook run, which run in the
  background) and `version`, the process version that ran (missing on runs from before versions existed).
- `/api/stats`:
  `{host: {cpuPercent, memTotalBytes, memUsedBytes, load1, load5, load15, uptimeSec, diskTotalBytes, diskFreeBytes, numCPU},
  server: {pid, uptimeSec, rssBytes, heapBytes, goroutines, goVersion},
  runs: {total, today, failedToday, active, avgDurationMsToday}, processes}`.
  Host values come from `/proc` (Linux; a value that cannot be read is 0) and the disk of `DATA_DIR`;
  CPU is sampled every 5 s (0 until the second sample). "Today" starts at local midnight. A run's duration is
  the sum of its top-level steps; "today" counts the runs whose id (start time in nanoseconds) is after midnight.
  `total`, `today`, `failedToday` and `avgDurationMsToday` count finished runs only; `active` counts the running ones.

### Webhook API

Each process can have one webhook URL, `/api/hooks/<token>`. The token (32 random bytes) is not in the BPMN XML
and the database holds only its SHA-256, so the URL can be shown only when it is created.

- `POST /api/processes/{id}/webhook` (editor; admin when the process reaches a `run_bash_ps` step): creates the
  URL, or replaces it (the old one stops working at once), and returns `{path: "/api/hooks/<token>"}`, once.
- `DELETE /api/processes/{id}/webhook` (editor): removes it; 404 when there is none.
- `POST /api/hooks/<token>` (no login; the body is free, at most 1 MiB): starts a run in the background and
  answers `202 {runId}` at once. The run is in `/api/runs/active` while it runs, and in `/api/runs/{runId}` with
  status `running` from its start (a moment after the 202) and with its result once it has finished. The request's values are the outputs of the webhook start, written to the data as the first
  step of the run.

| Status | When |
|---|---|
| 202 | the run was started |
| 401 | `webhookSecret` is set and `X-Hub-Signature-256` is missing or wrong (or the secret is gone or not bound to `webhook`) |
| 403 | the user who last saved the process, or the one who created the URL, may not run it (the rules of a scheduled run; the reason is in the server log) |
| 404 | unknown token, deleted process, `webhookEnabled` not `true`, or the start is not a webhook start: the same answer for all |
| 405 | any method but `POST` |
| 413 | body over 1 MiB |
| 429 | 4 webhook runs of this process, or 32 timer and webhook runs of all processes, are in progress (there is no queue: send it again later, see [Webhooks](docs/configuration.md#webhooks)) |
| 503 | the server is shutting down |

With `webhookSecret` the request must carry `X-Hub-Signature-256: sha256=<hex>`, the HMAC-SHA256 of the raw body
with the secret's value as the key (GitHub's format), compared in constant time. The secret must be bound to the
host `webhook`: it is not sent anywhere, and no other secret can be used, so a process cannot be used to test
guesses of a mail password or an API key.

Security: the URL is a password. Anyone who has it can start the process with the rights of the user who last
saved it, so keep it out of chats and tickets, create a new URL when it may have leaked (also after adding a
script step to a process whose URL others know), and use `webhookSecret` when the sender can sign (GitHub).
Put the server behind TLS when the URL is used from other machines. The request's values are untrusted data:
scripts get them only as environment variables (never in the script text), but a process that puts them into
an `http_request` URL or header, a mail or a prompt passes them on as they are. Webhook runs of one process
that overlap share its data like any concurrent runs: each run reads the data once at its start and sees its
own writes, and the stored value of a key is the last one written. A deleted process keeps its URL, which
works again after an undelete. See [Webhooks](docs/configuration.md#webhooks).

### Versions and delete

Every save (`PUT /api/processes/{id}`, optional `note` of at most 200 characters) adds a version; a save of the
same name and XML by the same user adds none. Versions are kept forever.

- `GET /api/processes/{id}/versions` (any logged-in user): `[{version, name, savedBy, savedAt, note}]`, newest first.
- `GET /api/processes/{id}/versions/{v}`: one version with its `xml`; 404 for an unknown process or version.

There is no restore route: the editor loads the old version and saves it as a new one (note
`restored from version N`), so the usual save checks apply, such as the admin-only `run_bash_ps`.

`DELETE /api/processes/{id}` (editor) is a soft delete: the process is then not found anywhere (list, editor,
runs, schedule, webhook, `call_process`/`for_each`, data, log), but its versions, data, log files and runs are kept.
Admins see deleted processes on the Processes page: `GET /api/processes/deleted` gives `[{id, name, deletedAt}]`,
`POST /api/processes/{id}/undelete` brings one back with everything it had.

### Settings (API)

The global settings are a flat JSON object of setting name to value; a setting that is not set is missing.
The names are those of the [process settings](#process-settings) without `timerEnabled`, `webhookEnabled` and
`webhookSecret`, plus `serverLogLevel`
(`debug`, `info` (default), `warn`, `error`), `outboundAllow`: the host names, IP addresses and CIDR ranges
on internal networks that processes may connect to, separated by commas, spaces or line breaks, see
[Outbound allow-list](docs/configuration.md#outbound-allow-list), and `runRetentionDays` (0 to 36500; unset or 0
keeps runs forever), see [Retention](docs/configuration.md#retention). Secrets are named, never stored here.

- `GET /api/settings` (editor): the settings; the editor shows them as the defaults of empty process settings.
- `PUT /api/settings` (admin): replaces all of them with the body (a missing or empty setting is unset) and
  returns them as stored. Values are checked like process settings, and at most 500 bytes without control
  characters (`outboundAllow` may hold line breaks); an unknown name, a secret that does not exist, or an
  `outboundAllow` entry that is not a host name, IP address or CIDR range, is a 400.
- `GET /api/settings/history` (admin): the newest 200 changes, newest first, as
  `[{changedAt, changedBy, key, oldValue, newValue}]` (`""` = not set). Every change is recorded with its save;
  `changedBy` is `env import` for the one-time import of the old environment variables, see
  [Server](docs/configuration.md#server), and `outbound seed` for the one-time start of the outbound allow-list.

### Users (API)

Admin only; the Users page uses it.

- `GET /api/users`: `[{username, role}]`.
- `POST /api/users` with `{username, password, role}`: 201; the name is 1-64 characters of `A-Z a-z 0-9 _ . -`,
  the password 8 to 72 bytes, the role `admin`, `editor` or `viewer`. 409 when the name is taken.
- `PUT /api/users/{name}` with `{"role"?: ..., "password"?: ...}`: 204; sets the role, the password or both
  (same rules as above) and logs that user out. 409 when it would take the role from the last admin.
- `DELETE /api/users/{name}`: 204, and that user is logged out. 400 for your own account, 409 for the last admin.

Timers and webhook URLs belong to the account, not to the name, see [Roles](#roles): change a role or
password with `PUT` and they keep working; delete the user and create the name again and they stay off.

### Secrets (API)

Admins manage secrets on the Secrets page (`PUT`/`DELETE /api/secrets/{name}`, body `{value,host}`);
editors can list names and hosts (`GET /api/secrets`), never values. Each secret is bound to one host:
`host:port` for SMTP and IMAP (with the default port filled in), the exact base URL for AI, the
request URL's origin `scheme://host[:port]` (lower case) for `http_request`, or the word `webhook` for a
`webhookSecret` (which is only compared, never sent).
Editors can change process settings, so the engine uses a secret only when the process's
host:port, base URL or request origin matches the binding exactly; otherwise the step fails. That the secrets
named in the process settings and in `http_request` steps exist is checked on save, and also that a
`webhookSecret` is bound to `webhook`. Secret values never go into
run logs, errors, data or script env vars: any value used in a run is replaced by `[secret]` in step
inputs, outputs, errors and data writes. In `runner.db` the values are encrypted (AES-256-GCM, stored as
`v1:` + base64 of nonce and ciphertext, the secret's name authenticated with it); the key is `SECRET_KEY` or
`DATA_DIR/secret.key`, see [Secrets](docs/configuration.md#secrets).
