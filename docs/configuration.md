# How to configure Process Runner

[Back to README](../README.md)

- [Server](#server)
- [Running in production](#running-in-production)
- [Authentication and sessions](#authentication-and-sessions)
- [Security model](#security-model)
- [Settings](#settings)
- [Secrets](#secrets)
- [Email: sending (SMTP)](#email-sending-smtp)
- [Email: receiving (IMAP)](#email-receiving-imap)
- [AI](#ai)
- [HTTP requests](#http-requests)
- [Timers / schedules](#timers--schedules)
- [Webhooks](#webhooks)
- [Logging](#logging)

Mail, AI and logging are configured in two places with the same fields: for all processes on the admin page
[**Settings**](#settings), and per process in the editor's **Process settings**, which override them. To see the
process settings, click the empty canvas so nothing is selected. Each section (SMTP, IMAP, AI, Process log,
Timer, Webhook) is a card that opens on click; an empty field shows the global value as `default: ...`.
Passwords and API keys are never typed into either. An admin stores them on the **Secrets** page, and
the settings only pick a secret by name.

## Server

Environment variables, read at startup:

| Variable | Default | Meaning |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` (`./start.sh` and Docker: `0.0.0.0:8080`) | listen address |
| `DATA_DIR` | `./data` (Docker: `/data`) | where processes, runs, data, logs, users and secrets are stored, see [Data directory and backup](#data-directory-and-backup) |
| `STATIC_DIR` | `../frontend/dist/frontend/browser` | the built UI |
| `COOKIE_SECURE` | `false` | `true` marks the session cookie `Secure`, so the browser sends it over HTTPS only: set it behind a TLS proxy. Another value than `true` or `false` stops the start |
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
reverse proxy (nginx, Caddy, Traefik) in front of it when it is reachable from other machines, and set
`COOKIE_SECURE=true`. When `ADDR` is not a loopback address (`127.0.0.1`, `[::1]`, `localhost`) and
`COOKIE_SECURE` is not `true`, the start logs one warning that says so. `./start.sh` and Docker listen on
`0.0.0.0:8080`, so they show it until `COOKIE_SECURE=true` is set (or `ADDR=127.0.0.1:8080`).

**Health check:** `GET /healthz` (no login) answers 200 `{"status":"ok"}` when the database answers, else 503.
The Docker image checks it every 30 s (`HEALTHCHECK`); a load balancer or monitor can use it too.

The API also refuses cross-origin and non-JSON requests, and a reverse proxy must pass `Host` on unchanged, see
[Authentication and sessions](#authentication-and-sessions). The routes are in the [API reference](api.md).

### Data directory and backup

- `DATA_DIR/runner.db` (SQLite, mode 0600) holds processes with all their versions, their data, runs, users,
  settings and secrets (values encrypted). The files `runner.db-wal` and `runner.db-shm` next to it belong to
  it while the server runs.
- `DATA_DIR/secret.key` (mode 0600) is the key of the secret values, unless `SECRET_KEY` is set, see
  [Secrets](#secrets).
- `DATA_DIR/logs/` holds the process logs as plain files, see [Logging](#logging).
- `DATA_DIR/initial-admin-password` (mode 0600) holds the password of the first admin until it is changed, see
  [Authentication and sessions](#authentication-and-sessions).
- `DATA_DIR/runner.db.pre-v<N>` (mode 0600) is a copy of the database as it was at schema version N, written
  before a newer server changes the schema. It is what a rollback to the older server needs, see
  [CHANGELOG.md](../CHANGELOG.md#upgrade-and-rollback). An existing copy is kept; delete it once the new version
  works. It holds the secret values (encrypted, as `runner.db`) and the runs of that time.
- **Backup:** `scripts/backup.sh <backup dir> [days to keep]` copies `runner.db` while the server runs
  (SQLite online backup, so the copy is consistent), checks the copy with `PRAGMA integrity_check`, packs
  `logs/`, and deletes backups older than 14 days (or the given number). It needs `python3` and reads
  `DATA_DIR` (default `backend/data`). Run it from cron, for example
  `0 3 * * * cd /path/to/bpmn-runner && scripts/backup.sh /backups/runner`. With the `sqlite3` tool,
  `sqlite3 runner.db ".backup backup.db"` does the same for the database. Do not copy `runner.db` itself while
  the server runs: a copy taken during a write can be broken or miss the newest changes.
- **Restore:** stop the server (`./stop.sh`), move `runner.db`, `runner.db-wal` and `runner.db-shm` aside (an
  old `-wal` file next to a restored database would be applied to it), copy the backup to `DATA_DIR/runner.db`
  with mode 0600, put back the `secret.key` that belongs to it (or set the same `SECRET_KEY`), unpack the logs
  if wanted (`tar -xzf logs-<time>.tar.gz -C DATA_DIR`), and start the server. A backup made by a newer server
  version needs that version: an older one refuses a database with a newer schema.
- **Back up `secret.key` too, and keep it apart from the database backup.** A backup of `runner.db` alone no
  longer reveals the secret values, and cannot restore them either: without the key they are lost and must be
  entered again.
- **Import from older versions:** older versions stored JSON files (`processes/`, `pdata/`, `runs/`,
  `users.json`, `secrets.json`; a global `data.json` goes to every process without its own data). The first
  start imports all of them into `runner.db` in one step, logs the counts, and renames them to `*.migrated`.
  They are not read again, so delete them once you have checked the result. A file that cannot be read stops
  the start with an error naming it, and nothing is imported. An older server version does not read
  `runner.db`.

## Running in production

The server speaks plain HTTP and keeps all state in one `DATA_DIR`. For anything beyond your own machine:

| Do | Why |
|---|---|
| Put a TLS reverse proxy in front, set `COOKIE_SECURE=true` | passwords and the session cookie are not encrypted otherwise, see [Server](#server) |
| Listen on loopback: `ADDR=127.0.0.1:8080` (Docker: `-p 127.0.0.1:8080:8080`) | only the proxy can reach the server; a plain `-p 8080:8080` publishes it on every interface |
| Pass `Host` on unchanged | the cross-origin check compares `Origin` with `Host`, see [Authentication and sessions](#authentication-and-sessions) |
| Run one server per `DATA_DIR` | the server takes no lock on `DATA_DIR`: a second one would not be refused, and both would fire every timer, and both would write to the same files |
| Check `GET /healthz` | 200 when the database answers, else 503; no login. Point the proxy or an uptime monitor at it |
| Give `SECRET_KEY` through the environment | the key stays out of `DATA_DIR` and its backups, see [Secrets](#secrets) |
| Set up [backups](#data-directory-and-backup) and, if runs pile up, [Retention](#retention) | see [Growth](#growth) |

**nginx** (TLS terminated here; `proxy_read_timeout` is long because a manual run finishes inside its request):

```nginx
server {
    listen 443 ssl;
    server_name runner.example.com;
    ssl_certificate     /etc/ssl/runner.example.com.pem;
    ssl_certificate_key /etc/ssl/runner.example.com.key;

    client_max_body_size 4m;          # the API takes up to 4 MiB, a webhook up to 1 MiB

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;  # unchanged; use $http_host when the public port is not 443
        proxy_read_timeout 1h;        # a run in a request may take minutes
    }
}
```

**Caddy** (gets the certificate itself, passes `Host` and the other request headers on unchanged):

```
runner.example.com {
    reverse_proxy 127.0.0.1:8080
}
```

`proxy_cookie_flags` is not needed: with `COOKIE_SECURE=true` the server sets `Secure` on the cookie itself.
Do not hide `Origin` or `Sec-Fetch-Site` from the server.

**Docker behind the proxy:**

```sh
docker run -d --name process-runner -p 127.0.0.1:8080:8080 -v process-runner-data:/data \
  --env-file /etc/process-runner.env --log-opt max-size=10m --log-opt max-file=3 process-runner
```

`/etc/process-runner.env` (mode 0600) holds `COOKIE_SECURE=true` and `SECRET_KEY=<key>`. Use `--env-file`, not `-e`
for the key: `docker inspect` and `ps` show `-e` values. Without `--log-opt` the server log grows without
limit, see [Logging](#logging). The image's `HEALTHCHECK` already calls `/healthz`.

**systemd** (without Docker; build the server first with `cd backend && go build -o bpmn-runner .` and the UI with
`cd frontend && npx ng build`):

```ini
[Unit]
Description=Process Runner
After=network.target

[Service]
User=processrunner
WorkingDirectory=/opt/process-runner/backend
ExecStart=/opt/process-runner/backend/bpmn-runner
Environment=ADDR=127.0.0.1:8080 COOKIE_SECURE=true DATA_DIR=/var/lib/process-runner
EnvironmentFile=/etc/process-runner.env
StateDirectory=process-runner
Restart=on-failure
TimeoutStopSec=10

[Install]
WantedBy=multi-user.target
```

- `WorkingDirectory` is `backend/`, so the default `STATIC_DIR` (`../frontend/dist/frontend/browser`) finds the UI.
- `/etc/process-runner.env` (owner root, mode 0600) holds the line `SECRET_KEY=<key>`.
- `StateDirectory` creates `/var/lib/process-runner` for `User`. Scripts run as that user too, see
  [Security model](#security-model).
- On SIGTERM the server cancels its runs and stops within about 3 s, so `TimeoutStopSec=10` is plenty.
  A run that was cut off is marked `failed` at the next start.
- The log goes to the journal: `journalctl -u process-runner`.

**Things behind a proxy:**

- **Login limit:** all clients share the proxy's address, see [Authentication and sessions](#authentication-and-sessions).
- **Webhook URL:** the editor builds the URL it shows from the address of the browser page (`location.origin` plus
  `/api/hooks/<token>`). Open the editor under the public name, or the URL names an internal host: then replace
  the host by hand. A sub-path (`https://example.com/runner/`) is not supported: the UI and the API sit at the root of
  the host (`<base href="/">`, `/api/...`), so give the server its own host name.
- **Webhooks and the proxy:** the sender's `POST` goes through the same proxy, so it needs the same TLS name. Do not
  put a login or IP filter in front of `/api/hooks/` unless the sender can pass it.

### Growth

Nothing is deleted by itself, except the log files that rotate. Where `DATA_DIR` grows:

| What | Grows with | Limit |
|---|---|---|
| `runs` in `runner.db` | every run, with every step's inputs and outputs (large for loops and `for_each`) | none until [Retention](#retention) is set |
| process versions | every save that changes the name or XML | none: kept forever, also of deleted processes |
| settings history | every change on the Settings page | none: kept forever (the page shows the newest 200) |
| process logs, `DATA_DIR/logs/` | every run, at the process's log level | 5 MiB per process plus one rotated `.log.1`; the number of files grows with the number of processes. [Retention](#retention) deletes files not written to within the window; a deleted process keeps its files until then |
| `runner.db-wal` | writes between checkpoints | SQLite shrinks it by itself |
| `runner.db.pre-v<N>` | one per schema upgrade | kept until you delete it, see [Data directory and backup](#data-directory-and-backup) |
| backups | one full copy of `runner.db` per [`scripts/backup.sh`](#data-directory-and-backup) run | the copies of the last 14 days (or the days you give): about 14 times the database size, plus the logs archives |
| the server log | every request and run | `start.sh` rotates at 10 MB at a start; Docker and systemd need their own limit |

**Look at it:**

```sh
ls -lh "$DATA_DIR"/runner.db*      # the database and its WAL
du -sh "$DATA_DIR"/logs            # the process logs
sqlite3 "$DATA_DIR"/runner.db "SELECT count(*) FROM runs"   # number of runs
```

The dashboard shows the free space of the `DATA_DIR` disk. In Docker: `docker exec process-runner du -sh /data`.

To bound the growth, set **Settings → Retention** (`runRetentionDays`), see [Retention](#retention). It deletes
runs and old log files; the database file itself does not get smaller, as SQLite reuses the freed pages for new
runs. To give the space back, stop the server, back up, and run `sqlite3 runner.db VACUUM` (it needs free disk
space of about the size of the database).

## Authentication and sessions

- **Login:** `POST /api/login` with a user name and password. The server answers with the cookie `session`: a
  random token (256 bits), `HttpOnly`, `SameSite=Strict`, path `/`, valid for 12 hours from the login (it is
  not extended while you work). Log in again after that.
- **`Secure` only with `COOKIE_SECURE=true`:** the server speaks plain HTTP, so by default the cookie is not
  `Secure`. Behind a TLS proxy set `COOKIE_SECURE=true` (see [Server](#server)): the login and logout cookies
  then carry `Secure`. Without it the cookie works over HTTPS too, but a browser would also send it over plain
  HTTP to the same host. Do not set it when users open the server over plain HTTP on another host than
  `localhost`: their browsers would drop the cookie, and nobody could log in.
- **Logout:** `POST /api/logout` ends that session on the server and clears the cookie.
- **Sessions live in memory:** a server restart logs everyone out.
- **Sessions end at once** for a user who is deleted, and for a user whose role or password is changed
  (`PUT /api/users/{name}`), on every browser. A deleted user's cookie is refused even before that. The role
  is read from the user list on every request, so a demotion applies at once.
- **Passwords:** 8 to 72 bytes (bcrypt reads at most 72), stored as bcrypt hashes. A login for an unknown user
  costs as much time as one with a wrong password. Wrong logins are logged at warn with the remote address.
- **User names:** 1 to 64 characters of `A-Z a-z 0-9 _ . -`.
- **Login limit:** 10 failed logins per 15 minutes are allowed for a user name, and 10 for a client address
  (the IPv4 address or IPv6 /64 of the connection). After that every login for that name, or from that
  address, gets 429 with a `Retry-After` header (seconds) until the 15 minutes that began with the first
  failure are over; the password is not looked at. A successful login resets the user's count. Throttled
  attempts are logged at warn as `login throttled` with the user name and the remote address.
  - The counts are in memory (a restart clears them) for at most 10,000 names and addresses; when that table is
    full, logins for new names and addresses get 429 until entries expire.
  - **Behind a reverse proxy all clients share the proxy's address**, as the server does not trust
    `X-Forwarded-For`: ten failures by anyone then stop all logins for up to 15 minutes, and only the limit per
    user name tells clients apart. Limit `/api/login` per client in the proxy as well (nginx `limit_req`).
  - Whoever knows a user name can lock that user out by failing logins on purpose. The limit slows guessing
    down; it does not replace long passwords.
  - The server checks only a few passwords at the same time (half the CPUs), so a flood of logins cannot use
    all of them.
- **First admin:** when there are no users, the first start creates `admin` with a random password and writes
  it to `DATA_DIR/initial-admin-password` (mode 0600, readable only by the server's user). The server log has only
  the file name. `./start.sh` shows the password when its start created the file; in Docker use
  `docker exec <container> cat /data/initial-admin-password`. Log in, change the password of `admin` on the Users
  page (`PUT /api/users/admin`): that deletes the file. Then add your own users there.
- **Last admin:** the last admin cannot be deleted or given another role (409). You cannot delete your own account.
- **Cross-origin requests:** a `POST`, `PUT` or `DELETE` that a browser sends from another origin gets 403, as
  `SameSite=Strict` still sends the cookie from another port or a sibling subdomain. The server reads
  `Sec-Fetch-Site`, or when the browser sends none compares `Origin` with `Host`. Requests without `Origin`
  (curl, scripts) pass, but still need the cookie. Webhook URLs are exempt: their token is the credential.
  A request body must be `Content-Type: application/json` (415), which a cross-origin HTML form cannot send.
- **Reverse proxy:** it must pass the `Host` header on unchanged (nginx: `proxy_set_header Host $host;`) or set
  it to the public host the browser uses, else a browser that sends no `Sec-Fetch-Site` gets 403 on every
  change. It should also pass `Sec-Fetch-Site` and `Origin` on (nginx does by default).

## Security model

**Roles.**

| Role | May |
|---|---|
| `viewer` | read: processes, versions, data, runs, logs, stats |
| `editor` | also create, edit, delete and run processes without a script step; edit their data; create and remove webhook URLs; list secret names and hosts; read the settings |
| `admin` | also save, run and give a webhook URL to processes with `run_bash_ps` (also reached through `call_process` or `for_each`); edit the data of such a process; manage users, secrets and settings; undelete processes |

The full route-by-route list is in the [API reference](api.md#routes).

**Scripts are not sandboxed.** A `run_bash_ps` step runs as the OS user of the server, with that user's files,
network and environment (only `SECRET_KEY` and `SMTP_PASS` are taken out). It can read `DATA_DIR`, including
`runner.db` and `secret.key`. That is why only admins may write them: treat an admin as a user of the machine.
Run the server as an unprivileged user, or in Docker (see the README).

**Whose rights a run has.**

- A run started by hand has the rights of the logged-in user.
- A timer run and a webhook run have the **current** role of the user who last saved the process
  (`savedBy`), read at each run; a webhook also needs the same of the user who created the URL. If that user
  is gone, is a viewer, or is not an admin while the process reaches a script, the run does not start. See
  [Timers](#timers--schedules) and [Webhooks](#webhooks).
- Admin rights do not pass through a called process that a non-admin saved last: the step that calls it
  fails if it reaches a script, so an editor cannot point a call at an admin's script process.
- Only admins may change the data of a process that reaches a script, because data reaches scripts. The same holds for a
  process that no longer parses.
- A user name that is deleted and created again is a new account (the server compares the creation time of the
  account with the time of the save or of the URL). It does not get the old account's timers and URLs: they
  stay off until someone saves the process, or creates the URL, again.

**Data is untrusted input for scripts.** Process data, webhook values (body, headers, URL parameters, JSON
values), mail from `receive_mail`, `http_request` responses and AI replies can all be written by someone else.
A script gets them only as environment variables `RUNNER_<NAME>`, never inside the script text, so they cannot
add commands by themselves. Write scripts that keep it that way:

```sh
# good: quoted
echo "ticket: $RUNNER_TITLE"
curl -s -- "https://example.com/items/$RUNNER_ID"
# bad: the value becomes code
eval "$RUNNER_TITLE"
bash -c "$RUNNER_TITLE"
```

Always quote `"$RUNNER_X"`, never `eval` or `source` a value, never pass one to `sh -c`, and check it before
you use it as a file name or as an option (a value that starts with `-`).

**Outgoing connections to internal addresses are refused.** Editors choose the `http_request` URL, the AI base
URL and the SMTP and IMAP hosts of a process, so without a filter they could probe and call `localhost`, the
cloud metadata address and your internal network from the server. The server refuses to connect to such an
address unless an admin has put the target on the [outbound allow-list](#outbound-allow-list). The check is
made on the IP address that is dialled, so a redirect and a name that resolves to an internal address are
covered. Public addresses are not filtered: an editor can still send requests to any server on the internet.
With `HTTP_PROXY`/`HTTPS_PROXY` set, the server connects to the proxy only, and filtering the targets is the
proxy's job.

**Secrets are bound to hosts.** An editor cannot send a secret anywhere but the host it was stored with, see
[Secrets](#secrets). Values are replaced by `[secret]` in run logs, errors and data, but a script runs as the
server user and could read the key file, as noted there.

**Webhook URLs are passwords.** See [Webhooks](#webhooks).

## Settings

Admin only. **Settings** in the sidebar holds the defaults of all processes, in the same fields as the process
settings: **SMTP**, **IMAP**, **AI** and **Process log**, plus the **Server log** level, the
[Outbound allow-list](#outbound-allow-list) and the [Retention](#retention) of runs. **Save** stores all
of them; the **History** below lists every change (when, who, setting, old → new).

A process overrides them per group, and a group is never mixed:

- a process that sets its own SMTP **Host** uses only its own SMTP settings, and one without a host uses only
  the global ones (the same for IMAP);
- a process that sets an AI **Provider**, **Base URL** or **API key** uses only its own AI settings;
- **Process log** fields fall back one by one.

So an editor cannot point a process at another mail server and still get the global user and password. The
editor shows a hint for this on each card, and `default: ...` in the fields that the global settings fill.
Changes need no restart: they apply to the next mail or AI step, and for the process log to the next run.

### Outbound allow-list

`http_request`, `ai_prompt`, `send_mail` and `receive_mail` do not connect to internal addresses:

- loopback (`127.0.0.0/8`, `::1`) and the unspecified address (`0.0.0.0/8`, `::`),
- private networks (`10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7`) and carrier-grade NAT
  (`100.64.0.0/10`),
- link-local (`169.254.0.0/16` with the cloud metadata address `169.254.169.254`, `fe80::/10`) and multicast,
- the same written as IPv4-mapped IPv6 (`::ffff:10.0.0.1`).

The global setting **Outbound allow-list** (`outboundAllow`) holds the exceptions: host names, IP addresses and
CIDR ranges, separated by commas, spaces or line breaks, at most 500 bytes in all. For example:

```
mail.corp.lan, localhost
10.20.0.0/16
```

- A **host name** allows the connection when it is the host written in the URL or setting (any case), whatever
  address it resolves to. No wildcards.
- An **IP address or range** allows every connection to an address inside it, by whatever name.
- `0.0.0.0/0, ::/0` allows everything, which turns the filter off.
- Only admins can change it, and only here: it is not a process setting. An entry that is not a host name,
  address or range is refused on save (400). A change applies to the next connection; an open HTTP connection
  to a removed entry may be reused for up to 90 seconds.

A refused step fails without sending anything, and its error names what to add, for example
`127.0.0.1 is an internal address: an admin can add localhost to Settings → Outbound allow-list`.

**Upgrading:** the first start of a version with this filter adds the SMTP host, the IMAP host and the host of
the AI base URL of the global settings to the list when they are, or resolve to, internal addresses, and logs
which ones (the history shows `outbound seed`). A host that cannot be resolved at that start is not added and
is named in a warning. Hosts in **process settings** and `http_request` URLs are not added: such a run fails
with the error above until an admin adds the host. This happens once; an entry you remove stays removed.

### Retention

**Settings → Retention → Delete runs and process logs older than** (`runRetentionDays`, 0 to 36500 days) is
empty by default, which keeps everything forever: nothing is deleted until an admin sets it. With a value, the
server deletes about once an hour (and once soon after each start) the runs that started more than that many
days ago, 500 per database statement so that other requests are served in between. Runs still `running` are
never deleted. It also deletes the process log files (`DATA_DIR/logs/<id>.log` and `.log.1`) that have not been
written to within the window. Deleted runs are gone for good (`secure_delete` overwrites them in the file);
backups keep theirs. The count is in the server log (`retention: deleted old runs and process logs`). Process
versions and the settings history are kept forever.

## Secrets

Admin only. Open **Secrets** in the sidebar and add an entry with these fields:

- **Name:** what process settings refer to, for example `gmail-app-password` or `anthropic`.
- **Host:** where the secret may be sent:
  - SMTP and IMAP: `host:port`, for example `smtp.gmail.com:587` or `imap.gmail.com:993`.
  - AI: the exact base URL, for example `https://api.anthropic.com`.
  - HTTP requests: `scheme://host[:port]` of the request URL, see [HTTP requests](#http-requests).
  - Webhook signatures: the word `webhook`, see [Webhooks](#webhooks).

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
`method`, `headers`, `body` if needed) on the element, and map the outputs. A URL on an internal address
(`localhost`, a private network) needs an entry in the [outbound allow-list](#outbound-allow-list).

`headers` as a text holds one `Name: value` per line; `${key}` is filled in line by line, once, and a value
with a line break fails the step. `headers` from a data key must be exactly one `Name: value` line: an empty
value or one with a line break fails the step. So data (say from a webhook) can never add a header line.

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
the previous scheduled run of the same process is still running, and while 32 timer and webhook runs of all
processes are in progress. Firings missed while the server was down are
not made up. A scheduled run runs in the background with `startedBy` = `scheduler:<username>`, is listed
under Running processes and in the runs like any other run, and is stopped after 1 hour or when the server shuts
down.

**Permissions:** every save records the user who saved the process (`savedBy`, shown in `GET
/api/processes/{id}`). A scheduled run runs with that user's **current** role, read when it fires:

- if the user no longer exists, or is a viewer, the run is skipped. A user who was deleted and created again
  under the same name is a new account and does not count: the timer stays off until someone saves the process again;
- if the user is not an admin and the process reaches a `run_bash_ps` step (also through `call_process` or
  `for_each`), the run is skipped;
- it never runs as admin on behalf of someone else. An admin who re-saves the process makes it run as that admin;
- a process it calls keeps the admin rights only if that process was also last saved by an admin, see
  [Roles](../README.md#roles).

Skipped runs are logged at warn in the server log, with the reason.

## Webhooks

Another system starts a process with an HTTP `POST` when the process's start element is a **Webhook start** (a
`bpmn:StartEvent` with a `bpmn:messageEventDefinition`, drawn with an envelope). A process still has exactly one
start element, and **Run** starts a webhook process by hand as before (the webhook outputs are then not written).

**Outputs:** select the webhook start and map what the process needs in its **Outputs** card:

| Output | Value |
|---|---|
| `body` | the request body as text (the first 64 KiB) |
| `json:<path>` | a value of a JSON body, e.g. `json:ticket.title` or `json:items.0.id` (path as for `http_request`) |
| `header:<Name>` | a request header, e.g. `header:X-GitHub-Event` |
| `query:<name>` | a URL parameter, e.g. `query:source` for `...?source=shop` |
| `method` | `POST` |

An output that the request does not have is not written: the data key keeps the value it had.

**Switching it on:**

1. **Process settings → Webhook → Accept requests** = `true` (`webhookEnabled`, `false` by default, so a new or
   imported webhook process does not start by itself), and save.
2. In the same card, **Create URL**. The URL is shown once, with a **Copy** button: the server keeps only a hash of
   it. **New URL** replaces it (the old one stops working at once), **Remove URL** deletes it. Editors can do
   this; for a process that reaches a `run_bash_ps` step only admins.
3. Send a request:

   ```sh
   curl -X POST -H 'Content-Type: application/json' \
     -d '{"title":"Printer on fire","priority":"high"}' http://127.0.0.1:8080/api/hooks/<token>
   ```

   The answer is `202 {"runId": "..."}` at once; the run goes on in the background and shows under Running
   processes and in the runs, with `startedBy` = `webhook:<username>`. The body may be anything, up to 1 MiB.
   The other answers are listed in the README, [Webhook API](../README.md#webhook-api).

**Signed requests (GitHub):** with **Signature secret** (`webhookSecret`) set, a request is only accepted with
the header `X-Hub-Signature-256: sha256=<HMAC-SHA256 of the body, hex>`, else it gets 401.

1. As admin, add a secret on the **Secrets** page: any name, **Host** `webhook`, and a long random **Value**
   (`openssl rand -hex 32`). Only a secret with the host `webhook` can be picked here: it is compared, never
   sent, and other secrets (a mail password) must not be testable through a webhook.
2. Pick it as **Signature secret** in the process settings, and save. Saving a process whose signature secret
   is not bound to the host `webhook` is refused (400), so the mistake shows in the editor and not as a 401 for
   the sender.
3. In GitHub: repository **Settings → Webhooks → Add webhook**; **Payload URL** = the webhook URL (through your
   TLS proxy), **Content type** `application/json`, **Secret** = the same value. Map for example
   `header:X-GitHub-Event` and `json:repository.full_name`.

To try a signature by hand:

```sh
body='{"title":"signed"}'
sig=$(printf %s "$body" | openssl dgst -sha256 -hmac "$SECRET" | sed 's/^.* //')
curl -X POST -H "X-Hub-Signature-256: sha256=$sig" -d "$body" http://127.0.0.1:8080/api/hooks/<token>
```

**Permissions:** as for a scheduled run, a webhook run runs with the **current** role of the user who last saved
the process (`savedBy`). If that user no longer exists or is a viewer, or is not an admin while the process
reaches a `run_bash_ps` step, the request gets 403 and the server log has the reason. The same holds for the
user who created the URL. A user name that was deleted and created again is a new account: the URLs the old
account created, and those of processes it saved last, answer 403 until an admin or editor saves the process
or clicks **New URL** again.

**Limits:** at most 4 webhook runs of one process at a time, and at most 32 timer and webhook runs of all
processes together (a timer firing beyond that is skipped). A request beyond either limit gets 429 (the
`error` says which) and is not queued: nothing runs, so the sender has to send it again. A run is stopped after
1 hour or when the server shuts down.

**What a sender must do on 429** (and on 503 during a restart): send the same request again later, with a
growing wait (for example 10 s, 30 s, 1 min, 5 min), and give up or alert after a few tries. A sender that only
fires once loses the event. **GitHub does not retry a failed delivery by itself**: find it under the repository's
**Settings → Webhooks → Recent Deliveries** and click **Redeliver** (or use the REST API's redelivery endpoint
from a job). Keep in mind that a delivery sent again starts a run again: make the process safe to run twice for
the same event if the sender may repeat one that was accepted (202). Runs that
overlap work on the same process data: each sees its own request's values, but the stored data ends up with
the last value written per key.

**Security:**

- The URL is a password: anyone who has it can start the process, with the rights of the user who last saved
  it. It is shown once; when it may have leaked, click **New URL**. The user who created the URL must also be
  allowed to run the process at each call: a URL an editor created gets 403 once the process, or one it calls,
  reaches a `run_bash_ps` step, until an admin clicks **New URL**.
- Use a signature secret whenever the sender can sign.
- The server speaks plain HTTP: put it behind a TLS proxy when the URL is used from other machines, see
  [Server](#server).
- The values of a request are untrusted. Scripts get data only as environment variables `RUNNER_<NAME>`, never
  in the script text, so a request cannot add shell commands (do not `eval` them in your script). A process
  that puts them into an `http_request` URL or body, a mail or an AI prompt passes them on as they are. In the
  `headers` text each line is filled in on its own, and a value with a line break fails the step; `headers`
  from a data key must be one line. So a value cannot add a header.
- The server log has every webhook call with the process and the status, never the token or the body.

## Logging

- **Server log:** **Settings → Server log → Level** (`info` by default); a change applies at once. With
  `./start.sh` it goes to `backend/data/server.log`, mode 0600; when it is over 10 MB at a start, `start.sh` moves it
  to `server.log.1` (and `.1` to `.2`, `.2` to `.3`; the oldest is dropped). In Docker, see `docker logs`, and cap it
  with `--log-opt max-size=10m --log-opt max-file=3`.
- **Process log:** **Process log** on the **Settings** page (for all processes) and in the **Process settings**
  (for one) has **Write the process log** (`true` by default) and **Level** (`info` by default; `debug` adds
  every step's inputs and outputs). View it in the editor's **Log** tab. The files are
  `DATA_DIR/logs/<processId>.log`, rotated at 5 MiB; with [Retention](#retention) set, a file not written to
  within the window is deleted.
