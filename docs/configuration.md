# How to configure ProcessRunner

[Back to README](../README.md)

- [Server](#server)
- [Secrets](#secrets)
- [Email: sending (SMTP)](#email-sending-smtp)
- [Email: receiving (IMAP)](#email-receiving-imap)
- [AI](#ai)
- [HTTP requests](#http-requests)
- [Timers / schedules](#timers--schedules)
- [Logging](#logging)

Most configuration is per process, in the editor's **Process settings**. To see them, click the empty canvas so
nothing is selected. Each section (SMTP, IMAP, AI, Logging, Timer) is a card that opens on click.
Passwords and API keys are never typed into a process. An admin stores them on the **Secrets** page, and
the process settings only pick a secret by name.

## Server

Environment variables, read at startup:

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` (`./start.sh` and Docker: `0.0.0.0:8080`) | listen address |
| `DATA_DIR` | `./data` (Docker: `/data`) | where processes, runs, data, logs, users and secrets are stored, see [Data directory and backup](#data-directory-and-backup) |
| `STATIC_DIR` | `../frontend/dist/frontend/browser` | the built UI |
| `LOG_LEVEL` | `info` | server log level: `debug`, `info`, `warn`, `error` |
| `SMTP_HOST`, `SMTP_PORT` (25), `SMTP_FROM`, `SMTP_USER`, `SMTP_PASS` | | fallback mail server for processes without their own SMTP settings |

The server speaks plain HTTP. Passwords and session cookies are not encrypted on the network, so put a TLS
reverse proxy (nginx, Caddy, Traefik) in front of it when it is reachable from other machines.

### Data directory and backup

- `DATA_DIR/runner.db` (SQLite, mode 0600) holds processes with all their versions, their data, runs, users and
  secrets. The files `runner.db-wal` and `runner.db-shm` next to it belong to it while the server runs.
- `DATA_DIR/logs/` holds the process logs as plain files, see [Logging](#logging).
- **Backup:** while the server runs, use `sqlite3 runner.db ".backup backup.db"` or
  `sqlite3 runner.db "VACUUM INTO 'backup.db'"`. Do not copy `runner.db` itself while the server runs: a copy
  taken during a write can be broken or miss the newest changes. Copy `logs/` as it is.
- **Import from older versions:** older versions stored JSON files (`processes/`, `pdata/`, `runs/`,
  `users.json`, `secrets.json`; a global `data.json` goes to every process without its own data). The first
  start imports all of them into `runner.db` in one step, logs the counts, and renames them to `*.migrated`.
  They are not read again, so delete them once you have checked the result. A file that cannot be read stops
  the start with an error naming it, and nothing is imported. An older server version does not read
  `runner.db`.

## Secrets

Admin only. Open **Secrets** in the sidebar and add an entry with these fields:

- **Name:** what process settings refer to, for example `gmail-app-password` or `anthropic`.
- **Host:** where the secret may be sent:
  - SMTP and IMAP: `host:port`, for example `smtp.gmail.com:587` or `imap.gmail.com:993`.
  - AI: the exact base URL, for example `https://api.anthropic.com`.
  - HTTP requests: `scheme://host[:port]` of the request URL, see [HTTP requests](#http-requests).

  The engine refuses to send the secret anywhere else. Editors can change process settings, so this binding
  keeps them from sending an admin's password to their own server.
- **Value:** the password or API key. It is never shown again, and only its name and host are listed.

## Email: sending (SMTP)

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

## Email: receiving (IMAP)

Used by `receive_mail` steps. In **Process settings → IMAP**: host (e.g. `imap.gmail.com`), port (default 993 for
`tls`, 143 for `starttls`/`none`), TLS (`tls` default, `starttls`, `none` only for localhost), user, and the
password secret bound to `imap.gmail.com:993`.

On the `receive_mail` element you set:

- inputs `from` and `subject`: optional "contains" filters;
- settings `timeoutSec` (default 300, max 3600) and `pollSec` (default 10);
- outputs `from`, `subject`, `body` and `date`: map them to data keys.

The step checks the INBOX for **unread** mail that matches, takes the oldest, marks it read, and fails if nothing
arrives before the timeout.

## AI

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

## HTTP requests

Used by `http_request` steps. Requests without credentials need no configuration: set the `url` input (and
`method`, `headers`, `body` if needed) on the element, and map the outputs.

For an API that needs a key, an admin stores the key on the **Secrets** page with the host set to the
request URL's **origin**: `scheme://host[:port]` in lower case, the port only when the URL has one, no path
and no trailing `/`. Examples:

| Request URL | Secret host |
|---|---|
| `https://api.github.com/repos/golang/go` | `https://api.github.com` |
| `http://localhost:11434/api/generate` | `http://localhost:11434` |
| `https://api.example.com:8443/v2/items` | `https://api.example.com:8443` |

`https://api.example.com:443/...` is bound to `https://api.example.com:443`, not to `https://api.example.com`: the
match is exact, like the AI base URL. A secret bound to an AI base URL without a path (`https://api.anthropic.com`)
also works for HTTP requests to that host.

On the element, pick the secret in **Auth secret** and set how it is sent:

| Setting | Default | Meaning |
|---|---|---|
| Auth header (`authHeader`) | `Authorization` | the request header that carries the key, e.g. `X-Api-Key` |
| Auth value prefix (`authPrefix`) | `Bearer ` for `Authorization`, none for another header | written before the key, e.g. `token ` |

The step fails, and sends nothing, when the URL's origin is not the secret's host. With an auth secret, a
redirect to another origin (another host, port or scheme) is not followed and fails the step. The key never
appears in the run log, the process log, errors or data; a response that echoes it shows `[secret]`.

Editors can send requests to any URL the server can reach, including services on the server's own network
(like the AI base URL). Run the server where that is acceptable.

## Timers / schedules

A process starts on a schedule when its start element is a **Timer start** (a `bpmn:StartEvent` with a
`bpmn:timerEventDefinition`, drawn with a clock) and its schedule is switched on. A process still has exactly one
start element, and **Run** starts a timer process by hand as before.

**Schedule:** select the timer start and fill in **Schedule** (stored as the text of `bpmn:timeCycle`):

| Schedule | Meaning |
|---|---|
| `30s`, `10m`, `1h`, `2h30m` | an interval in Go duration syntax, at least `30s`; the first run is one interval after the schedule is switched on (or the server starts) |
| `*/5 * * * *` | cron: minute, hour, day of month, month, day of week, in the server's local time |

Cron fields take `*`, a number, a list `1,15,30`, a range `9-17` and a step `*/15`, `9-17/2` or `5/10` (from 5 to
the end). Minute 0-59, hour 0-23, day of month 1-31, month 1-12, day of week 0-7 (0 and 7 are Sunday). When both day
fields are set (neither starts with `*`), a day that matches either one fires, as in cron: `0 0 13 * 5` runs on the
13th and on every Friday. Examples: `0 8 * * 1-5` (8:00 on weekdays), `*/15 * * * *` (every quarter hour),
`30 6 1 * *` (6:30 on the 1st). Names (`MON`, `JAN`) and `@daily` are not supported. A schedule that does not
parse, an interval under 30 s and a date that never comes (`0 0 30 2 *`) are rejected on save.

**Switching it on:** **Process settings → Timer → Enable schedule** (`timerEnabled`, `false` by default, so a new
or imported timer process does not start by itself). The Processes page and the dashboard show the **Next run**
(`nextRun` in `GET /api/processes`, `null` when the process has no enabled timer).

**How runs start:** the server checks once a second. A process is read again within a second after it is saved
or deleted; when it changed, its next run counts from then. A firing is skipped (warning in the server log) while
the previous scheduled run of the same process is still running. Firings missed while the server was down are
not made up. A scheduled run runs in the background with `startedBy` = `scheduler:<username>`, is listed
under Running processes and in the runs like any other run, and is stopped after 1 hour or when the server shuts
down.

**Permissions:** every save records the user who saved the process (`savedBy`, shown in `GET
/api/processes/{id}`). A scheduled run runs with that user's **current** role, read when it fires:

- if the user no longer exists, or is a viewer, the run is skipped;
- if the user is not an admin and the process reaches a `run_bash_ps` step (also through `call_process` or
  `for_each`), the run is skipped;
- it never runs as admin on behalf of someone else. An admin who re-saves the process makes it run as that admin.

Skipped runs are logged at warn in the server log, with the reason.

## Logging

- **Server log:** `LOG_LEVEL` (see [Server](#server)). With `./start.sh` it goes to `backend/data/server.log`; in Docker, see
  `docker logs`.
- **Process log:** **Process settings → Logging** has **Enable process log** (on by default) and **Level** (`info`
  by default; `debug` adds every step's inputs and outputs). View it in the editor's **Log** tab. The files are
  `DATA_DIR/logs/<processId>.log`, rotated at 5 MiB.
