# How to configure ProcessRunner

[Back to README](../README.md)

- [Server](#server)
- [Secrets](#secrets)
- [Email: sending (SMTP)](#email-sending-smtp)
- [Email: receiving (IMAP)](#email-receiving-imap)
- [AI](#ai)
- [Logging](#logging)

Most configuration is per process, in the editor's **Process settings**. To see them, click the empty canvas so
nothing is selected. Each section (SMTP, IMAP, AI, Logging) is a card that opens on click.
Passwords and API keys are never typed into a process. An admin stores them on the **Secrets** page, and
the process settings only pick a secret by name.

## Server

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

## Secrets

Admin only. Open **Secrets** in the sidebar and add an entry with these fields:

- **Name:** what process settings refer to, for example `gmail-app-password` or `anthropic`.
- **Host:** where the secret may be sent:
  - SMTP and IMAP: `host:port`, for example `smtp.gmail.com:587` or `imap.gmail.com:993`.
  - AI: the exact base URL, for example `https://api.anthropic.com`.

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

## Logging

- **Server log:** `LOG_LEVEL` (see [Server](#server)). With `./start.sh` it goes to `backend/data/server.log`; in Docker, see
  `docker logs`.
- **Process log:** **Process settings → Logging** has **Enable process log** (on by default) and **Level** (`info`
  by default; `debug` adds every step's inputs and outputs). View it in the editor's **Log** tab. The files are
  `DATA_DIR/logs/<processId>.log`, rotated at 5 MiB.
