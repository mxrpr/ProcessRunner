# ProcessRunner

Draw a process in the browser with BPMN shapes, and the server runs it step by step.

- [General overview](#general-overview)
- [Installation from source](#installation-from-source)
- [Installation from Docker](#installation-from-docker)
- [How to configure](#how-to-configure): server, sending email (SMTP), receiving email (IMAP), AI, HTTP requests, timers,
  logging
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

![The editor with example 18: a timer start every 15 minutes, a disk usage script, a switch on the usage level, an if on the webhook setting and an HTTP POST](docs/images/editor.png)

| Element | What it does |
|---|---|
| start / stop | where a process begins and ends |
| timer start | start the process on a schedule: every `10m`, or cron such as `*/15 * * * *` |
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
(start, timer start), stop, decisions (if, else, switch), data & logic (set_data, transform, wait), integration
(http_request, send_mail, receive_mail), AI, processes (call_process, for_each) and scripts (run_bash_ps, admin only).
The **Legend** in the bottom-left corner of the canvas lists the colours. A colour set on a shape in the diagram
overrides its category colour.

What else is included:

- **Dashboard:** host CPU, memory, load and disk; the server's own memory; run counts; running processes;
  recent runs.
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
started it; a scheduled run (timer start) runs in the background.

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

**Upgrading from a version that stored JSON files:** back up `backend/data` first (`cp -r backend/data
backend/data.bak`), then restart with `./stop.sh && ./start.sh`. The first start imports everything into
`backend/data/runner.db` and renames the old files to `*.migrated`; every process becomes version 1. It also creates
`backend/data/secret.key`: back it up separately, as the secret values cannot be read without it. `SMTP_*` and
`LOG_LEVEL` are imported into the Settings page once and then ignored, so remove them when the log says so.
`secrets.json.migrated` and older backups still hold the secrets in plain text; delete them once all works.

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

Then open `http://<host>:8080`. The mail server, the AI provider and the log levels are set on the **Settings**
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

## How to configure

The full guide is in [docs/configuration.md](docs/configuration.md):

- [Server](docs/configuration.md#server): environment variables (`ADDR`, `DATA_DIR`, `SECRET_KEY`), TLS proxy,
  backup
- [Settings](docs/configuration.md#settings): global defaults for all processes, and the server log level
- [Secrets](docs/configuration.md#secrets): storing passwords and API keys, bound to a host; encryption and its key
- [Email: sending (SMTP)](docs/configuration.md#email-sending-smtp): settings for `send_mail`
- [Email: receiving (IMAP)](docs/configuration.md#email-receiving-imap): settings for `receive_mail`
- [AI](docs/configuration.md#ai): Claude, OpenAI and local models (Ollama, LM Studio) for `ai_prompt`
- [HTTP requests](docs/configuration.md#http-requests): API keys for `http_request`, bound to the URL's origin
- [Timers / schedules](docs/configuration.md#timers--schedules): schedule syntax, `timerEnabled`, and whose role a
  scheduled run has (`savedBy`)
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

Examples 01–05, 09, 16 and 18 contain script steps (16 calls 05a), so only an admin can run them; 10–15 and 17
can be run by editors. 17 and 18 are seeded with the schedule off. To experiment, change the data on the
editor's **Data** tab, for example `score=95` in 03 or `threshold=50` in 02, then run again.

## How to add new elements to the UI

See [docs/adding-elements.md](docs/adding-elements.md). It covers when no code is needed (`call_process`),
the backend and frontend steps for a new element, and the security rules.

## Reference

### Roles

- `viewer`: read only.
- `editor`: edit processes and their data, run processes without a `run_bash_ps` step (also none in a process
  called through `call_process` or `for_each`).
- `admin`: everything, including saving and running processes with `run_bash_ps`, and managing users, secrets and settings.

`send_mail`, `receive_mail`, `ai_prompt`, `http_request`, `set_data`, `transform`, `wait` and `switch` have no role
restriction beyond `editor`. A scheduled run has the current role of the user who last saved the process, see
[Timers / schedules](docs/configuration.md#timers--schedules).

### Data

Each process has its own data: a flat map of string keys (1-64 characters of `A-Z a-z 0-9 _ . -`) to string
values. A run reads and writes the data of the process it runs; a deleted process keeps its data until it is
undeleted, see [Versions and delete](#versions-and-delete). Edit it on the process page (`GET`/`PUT /api/processes/{id}/data`).

Older versions stored JSON files, the oldest one global `data.json`. They are imported once, see
[Data directory and backup](docs/configuration.md#data-directory-and-backup).

### Elements

Settings that are not data are attributes in the namespace `http://bpmn-runner/schema/1.0` (prefix `runner`).
What an element reads from and writes to the process data is its parameter mapping (see "Parameters").

| Type | BPMN element | Settings |
|---|---|---|
| start | `bpmn:StartEvent` | |
| timer start | `bpmn:StartEvent` with a `bpmn:timerEventDefinition` | the schedule in `bpmn:timeCycle`; process setting `timerEnabled` |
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
- `receive_mail` logs in to IMAP on every poll, searches INBOX for UNSEEN mail (plus the From and Subject
  "contains" filters), takes the oldest match and marks it `\Seen`. `from` is the address, `body` the text/plain
  part (or the raw mail when there is none; first 64 KiB), `date` RFC 3339 in UTC.
  No match before `timeoutSec` fails the step. Only UTF-8 and US-ASCII bodies are decoded.
- `ai_prompt`'s `reply` is the first 64 KiB of the model's answer.
- `http_request` sends `method` (default `GET`; `GET POST PUT PATCH DELETE HEAD`, any case) to `url` (http or
  https) with `headers` (one `Name: value` per line) and `body`. A non-2xx status is a result, not an error:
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

Each element has inputs and outputs, mapped per element in the editor's Inputs and Outputs cards. Set data has one
Values to set card instead, where the sources `text`, `data` and `calc` are called value, copy of data key and
calculation.

| Element | Inputs | Outputs |
|---|---|---|
| if, else | `condition` (text only) | none (the result is in the step log) |
| switch | none: the conditions are on the outgoing flows | none (the step log has each condition and result, and the flow taken) |
| send_mail | `to`, `subject`, `body` | `status` (`sent`) |
| run_bash_ps | `script` (text only, required), plus any user-named inputs → `RUNNER_<NAME>` | `stdout` (trailing newlines cut), `stderr`, `exitCode`, `kv:<name>`, `kv:*` |
| receive_mail | `from`, `subject` (filters) | `from`, `subject`, `body`, `date` |
| ai_prompt | `system`, `prompt` (required) | `reply`, `kv:<name>`, `kv:*` |
| call_process | user-named: callee data keys | user-named: callee data keys, each copied to a caller key |
| for_each | `items` (required), plus user-named: callee data keys | `count`, `collect:<calleeKey>` (a JSON array), user-named: callee data keys |
| http_request | `url` (required), `method`, `headers`, `body` | `status`, `body`, `json:<path>`, `header:<Name>` |
| set_data | user-named: each one a data key to set, source `data`, `text` or `calc` | none: each input is written to the data key of its name |
| transform | `value` (required) | `result` |
| wait | `seconds` or `until` (exactly one) | `waitedSec` |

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
status, duration, user; 403 at warn; static files only at debug), logins (failures at warn; never the password),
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
  `savedBy`, the user who last saved the process, and `currentVersion`.
- `/api/runs`: the newest 50 runs of all processes (each with `processId`); `?process=<id>` gives the newest
  100 runs of one process.
- `/api/runs/active`: runs in progress, oldest first:
  `[{id, processId, processName, startedBy, startedAt, currentNodeId, currentNodeName, stepCount}]`.
  Runs execute inside the `POST /api/processes/{id}/run` request; the run record has `startedBy` (username, or
  `scheduler:<username>` for a scheduled run, which runs in the background) and `version`, the process version
  that ran (missing on runs from before versions existed).
- `/api/stats`:
  `{host: {cpuPercent, memTotalBytes, memUsedBytes, load1, load5, load15, uptimeSec, diskTotalBytes, diskFreeBytes, numCPU},
  server: {pid, uptimeSec, rssBytes, heapBytes, goroutines, goVersion},
  runs: {total, today, failedToday, active, avgDurationMsToday}, processes}`.
  Host values come from `/proc` (Linux; a value that cannot be read is 0) and the disk of `DATA_DIR`;
  CPU is sampled every 5 s (0 until the second sample). "Today" starts at local midnight. A run's duration is
  the sum of its top-level steps. Run counts are cached for 10 s and refreshed after every new run.

### Versions and delete

Every save (`PUT /api/processes/{id}`, optional `note` of at most 200 characters) adds a version; a save of the
same name and XML by the same user adds none. Versions are kept forever.

- `GET /api/processes/{id}/versions` (any logged-in user): `[{version, name, savedBy, savedAt, note}]`, newest first.
- `GET /api/processes/{id}/versions/{v}`: one version with its `xml`; 404 for an unknown process or version.

There is no restore route: the editor loads the old version and saves it as a new one (note
`restored from version N`), so the usual save checks apply, such as the admin-only `run_bash_ps`.

`DELETE /api/processes/{id}` (editor) is a soft delete: the process is then not found anywhere (list, editor,
runs, schedule, `call_process`/`for_each`, data, log), but its versions, data, log files and runs are kept.
Admins see deleted processes on the Processes page: `GET /api/processes/deleted` gives `[{id, name, deletedAt}]`,
`POST /api/processes/{id}/undelete` brings one back with everything it had.

### Settings (API)

The global settings are a flat JSON object of setting name to value; a setting that is not set is missing.
The names are those of the [process settings](#process-settings) without `timerEnabled`, plus `serverLogLevel`
(`debug`, `info` (default), `warn`, `error`). Secrets are named, never stored here.

- `GET /api/settings` (editor): the settings; the editor shows them as the defaults of empty process settings.
- `PUT /api/settings` (admin): replaces all of them with the body (a missing or empty setting is unset) and
  returns them as stored. Values are checked like process settings, and at most 500 bytes without control
  characters; an unknown name, or a secret that does not exist, is a 400.
- `GET /api/settings/history` (admin): the newest 200 changes, newest first, as
  `[{changedAt, changedBy, key, oldValue, newValue}]` (`""` = not set). Every change is recorded with its save;
  `changedBy` is `env import` for the one-time import of the old environment variables, see
  [Server](docs/configuration.md#server).

### Secrets (API)

Admins manage secrets on the Secrets page (`PUT`/`DELETE /api/secrets/{name}`, body `{value,host}`);
editors can list names and hosts (`GET /api/secrets`), never values. Each secret is bound to one host:
`host:port` for SMTP and IMAP (with the default port filled in), the exact base URL for AI, or the
request URL's origin `scheme://host[:port]` (lower case) for `http_request`.
Editors can change process settings, so the engine uses a secret only when the process's
host:port, base URL or request origin matches the binding exactly; otherwise the step fails. That the secrets
named in the process settings and in `http_request` steps exist is checked on save. Secret values never go into
run logs, errors, data or script env vars: any value used in a run is replaced by `[secret]` in step
inputs, outputs, errors and data writes. In `runner.db` the values are encrypted (AES-256-GCM, stored as
`v1:` + base64 of nonce and ciphertext, the secret's name authenticated with it); the key is `SECRET_KEY` or
`DATA_DIR/secret.key`, see [Secrets](docs/configuration.md#secrets).
