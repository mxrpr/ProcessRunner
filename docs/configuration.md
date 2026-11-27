# How to configure ProcessRunner

[Back to README](../README.md)

- [Server](#server)
- [Settings](#settings)
- [Secrets](#secrets)
- [Email: sending (SMTP)](#email-sending-smtp)
- [Email: receiving (IMAP)](#email-receiving-imap)
- [AI](#ai)
- [HTTP requests](#http-requests)
- [Timers / schedules](#timers--schedules)
- [Logging](#logging)

Mail, AI and logging are configured in two places with the same fields: for all processes on the admin page
[**Settings**](#settings), and per process in the editor's **Process settings**, which override them. To see the
process settings, click the empty canvas so nothing is selected. Each section (SMTP, IMAP, AI, Process log,
Timer) is a card that opens on click; an empty field shows the global value as `default: ...`.
Passwords and API keys are never typed into either. An admin stores them on the **Secrets** page, and
the settings only pick a secret by name.

## Server

Environment variables, read at startup:

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` (`./start.sh` and Docker: `0.0.0.0:8080`) | listen address |
| `DATA_DIR` | `./data` (Docker: `/data`) | where processes, runs, data, logs, users and secrets are stored, see [Data directory and backup](#data-directory-and-backup) |
| `STATIC_DIR` | `../frontend/dist/frontend/browser` | the built UI |
| `SECRET_KEY` | the file `DATA_DIR/secret.key` | key that encrypts the secret values: the base64 text of 32 bytes (`openssl rand -base64 32`), see [Secrets](#secrets) |

Everything else is in the database, on the [Settings](#settings) page.

**`SMTP_*` and `LOG_LEVEL` of older versions** are imported once, on the first start of this version:
`SMTP_HOST`, `SMTP_PORT`, `SMTP_USER` and `SMTP_FROM` become the global SMTP settings (with TLS `auto` and port
25 by default, as before), `SMTP_PASS` becomes a secret named `smtp` (`smtp-2`... when the name is taken) bound
to that host and port, and `LOG_LEVEL` becomes the server log level. The settings history shows the import as
`env import`. A value the Settings page would refuse stops that start with an error, and nothing is imported.
After the import these variables are not read any more: a start with one of them still set logs a warning
naming it, so remove them.

The server speaks plain HTTP. Passwords and session cookies are not encrypted on the network, so put a TLS
reverse proxy (nginx, Caddy, Traefik) in front of it when it is reachable from other machines.

### Data directory and backup

- `DATA_DIR/runner.db` (SQLite, mode 0600) holds processes with all their versions, their data, runs, users,
  settings and secrets (values encrypted). The files `runner.db-wal` and `runner.db-shm` next to it belong to
  it while the server runs.
- `DATA_DIR/secret.key` (mode 0600) is the key of the secret values, unless `SECRET_KEY` is set, see
  [Secrets](#secrets).
- `DATA_DIR/logs/` holds the process logs as plain files, see [Logging](#logging).
- **Backup:** while the server runs, use `sqlite3 runner.db ".backup backup.db"` or
  `sqlite3 runner.db "VACUUM INTO 'backup.db'"`. Do not copy `runner.db` itself while the server runs: a copy
  taken during a write can be broken or miss the newest changes. Copy `logs/` as it is.
- **Back up `secret.key` too, and keep it apart from the database backup.** A backup of `runner.db` alone no
  longer reveals the secret values, and cannot restore them either: without the key they are lost and must be
  entered again.
- **Import from older versions:** older versions stored JSON files (`processes/`, `pdata/`, `runs/`,
  `users.json`, `secrets.json`; a global `data.json` goes to every process without its own data). The first
  start imports all of them into `runner.db` in one step, logs the counts, and renames them to `*.migrated`.
  They are not read again, so delete them once you have checked the result. A file that cannot be read stops
  the start with an error naming it, and nothing is imported. An older server version does not read
  `runner.db`.

## Settings

Admin only. **Settings** in the sidebar holds the defaults of all processes, in the same fields as the process
settings: **SMTP**, **IMAP**, **AI** and **Process log**, plus the **Server log** level. **Save** stores all
of them; the **History** below lists every change (when, who, setting, old → new).

A process overrides them per group, and a group is never mixed:

- a process that sets its own SMTP **Host** uses only its own SMTP settings, and one without a host uses only
  the global ones (the same for IMAP);
- a process that sets an AI **Provider**, **Base URL** or **API key** uses only its own AI settings;
- **Process log** fields fall back one by one.

So an editor cannot point a process at another mail server and still get the global user and password. The
editor shows a hint for this on each card, and `default: ...` in the fields that the global settings fill.
Changes need no restart: they apply to the next mail or AI step, and for the process log to the next run.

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

**Encryption.** The values are stored encrypted in `runner.db` (AES-256-GCM). The key is not in the database:

- By default it is the file `DATA_DIR/secret.key` (mode 0600), created on the first start. **Back it up, apart
  from the database**: whoever has both can read the secrets, and without the key the values are lost.
- Or set the environment variable `SECRET_KEY` to the base64 text of 32 bytes (`openssl rand -base64 32`); then
  no key file is written or read. Use this in Docker to keep the key outside the `/data` volume, and pass the
  same value on every start. To move from the key file to `SECRET_KEY`, use the file's content as the value.
- The server refuses to start when the database holds secrets and the key is missing or is not the one they
  were encrypted with (it never makes a new key over existing secrets), and when `SECRET_KEY` or the key file is
  not the base64 text of 32 bytes. Restore the key, or, if it is lost, delete the rows of the `secrets` table
  (`sqlite3 runner.db "DELETE FROM secrets"`) and enter the secrets again.
- The first start of this version encrypts the secrets stored by older versions. Older backups of `runner.db`,
  and `secrets.json.migrated` of the JSON import, still hold them in plain text: delete or protect them.
- Scripts (`run_bash_ps`, admins only) run as the server's user and could read the key file; `SECRET_KEY` is
  removed from their environment.

## Email: sending (SMTP)

Used by `send_mail` steps. On the **Settings** page for all processes, or in **Process settings → SMTP** for one
(see [Settings](#settings)):

| Field | Example | Notes |
|---|---|---|
| Host | `smtp.gmail.com` | in a process: empty means all global SMTP settings are used |
| Port | `587` | default 587 (starttls), 465 (tls), 25 (none, auto) |
| TLS | `starttls` | `starttls` (required, default), `tls` (implicit TLS, port 465), `none`, `auto` (STARTTLS when the server offers it, else plain: for a local relay; a password is still only sent over TLS or to localhost) |
| User | `me@gmail.com` | |
| Password | secret `gmail-app-password` | a secret bound to `smtp.gmail.com:587` |
| From address | `me@gmail.com` | |

Then set the `send_mail` element's inputs `to`, `subject` and `body`. Each one is either a data key or a text, and text may
contain `${key}`. Its `status` output (`sent`) can be saved to a data key.
Gmail and Outlook need an *app password* when 2-step verification is on.

## Email: receiving (IMAP)

Used by `receive_mail` steps. On the **Settings** page for all processes, or in **Process settings → IMAP** for
one: host (e.g. `imap.gmail.com`), port (default 993 for
`tls`, 143 for `starttls`/`none`), TLS (`tls` default, `starttls`, `none` only for localhost), user, and the
password secret bound to `imap.gmail.com:993`.

On the `receive_mail` element you set:

- inputs `from` and `subject`: optional "contains" filters;
- settings `timeoutSec` (default 300, max 3600) and `pollSec` (default 10);
- outputs `from`, `subject`, `body` and `date`: map them to data keys.

The step checks the INBOX for **unread** mail that matches, takes the oldest, marks it read, and fails if nothing
arrives before the timeout.

## AI

Used by `ai_prompt` steps. On the **Settings** page for all processes, or in **Process settings → AI** for one:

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

- **Server log:** **Settings → Server log → Level** (`info` by default); a change applies at once. With
  `./start.sh` it goes to `backend/data/server.log`; in Docker, see `docker logs`.
- **Process log:** **Process log** on the **Settings** page (for all processes) and in the **Process settings**
  (for one) has **Write the process log** (`true` by default) and **Level** (`info` by default; `debug` adds
  every step's inputs and outputs). View it in the editor's **Log** tab. The files are
  `DATA_DIR/logs/<processId>.log`, rotated at 5 MiB.
