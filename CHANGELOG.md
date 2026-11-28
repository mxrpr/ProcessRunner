# Changelog

[Back to README](README.md)

There are no release tags yet: "Unreleased" is everything since commit `992a73c` (docs: upgrade notes, fix
SECRET_KEY example, new screenshots).

## Unreleased

### Added

- **Webhook start:** a process can start from `POST /api/hooks/<token>` (202 `{runId}`, run in the background),
  with an optional `X-Hub-Signature-256` HMAC check against a secret bound to the host `webhook`. Outputs `body`,
  `method`, `json:<path>`, `header:<Name>`, `query:<name>`. See [Webhooks](docs/configuration.md#webhooks).
- **`PUT /api/users/{name}`:** change a user's role or password (Users page); the user is logged out everywhere.
- **Outbound allow-list:** `http_request`, `ai_prompt`, `send_mail` and `receive_mail` no longer connect to
  internal addresses (loopback, private networks, link-local, the cloud metadata address) unless the admin
  setting **Settings → Outbound allow-list** names them. See [Outbound allow-list](docs/configuration.md#outbound-allow-list).
- **Login throttle:** 10 failed logins per 15 minutes per user name and per client address, then 429 with
  `Retry-After`.
- **`COOKIE_SECURE=true`** marks the session cookie `Secure` (behind a TLS proxy); the start warns when the server
  listens beyond loopback without it.
- **`GET /healthz`** (no login): 200 `{"status":"ok"}` when the database answers, else 503. The Docker image has a
  `HEALTHCHECK` on it.
- **Runs survive restarts:** a run is stored with status `running` when it starts and replaced by its result when it
  ends. A run cut off by a stop or a crash is marked `failed` (`the server stopped during the run`) at the next
  start. The run status in the API can now be `running`; the stats count finished runs only.
- **Copy before a schema change:** before it changes the schema of an existing database, the server writes
  `DATA_DIR/runner.db.pre-v<old version>` (mode 0600).
- **CI** (GitHub Actions: gofmt, vet, race tests, govulncheck, frontend tests and build, npm audit, docker build)
  and Dependabot.
- **`scripts/backup.sh`:** online SQLite backup with an integrity check, a logs archive and retention.
- **Run retention:** the admin setting **Settings → Retention** (`runRetentionDays`) deletes runs and process log
  files older than that many days, about once an hour, 500 runs per statement; runs still running are kept.
  Unset by default: nothing is deleted until it is set. See [Retention](docs/configuration.md#retention).
- **Background run limit:** at most 32 timer and webhook runs of all processes at a time; a webhook beyond it gets
  429, a timer firing is skipped with a warning. The [Webhooks](docs/configuration.md#webhooks) section says what a
  sender must do on 429 (GitHub does not retry by itself).

### Changed

- **Authorization:** one rule (`canRun`) for manual, timer, webhook, `call_process` and `for_each` runs. Admin
  rights do not pass into a called process that a non-admin saved last. Only admins may change the data of a
  process that reaches a `run_bash_ps` step. A user name that is deleted and created again is a new account: the
  old account's timers and webhook URLs stay off until the process is saved, or the URL created, again. The last
  admin cannot be deleted or demoted.
- **Requests:** a `POST`, `PUT` or `DELETE` that a browser sends from another origin (also another port) gets 403;
  a request with a body must send `Content-Type: application/json` (else 415). Webhook URLs are exempt.
- **Headers:** a `headers` value from data must be exactly one header line; text headers are filled in once.
  Saving a process whose `webhookSecret` is not bound to the host `webhook` is refused.
- **First admin password:** no longer printed to the log. It is written to `DATA_DIR/initial-admin-password`
  (mode 0600), which is deleted when the password of `admin` is changed. `./start.sh` shows it once; in Docker
  use `docker exec <container> cat /data/initial-admin-password`.
- **`start.sh`:** rebuilds the UI when a file in `frontend/src`, `frontend/angular.json` or
  `frontend/package-lock.json` is newer than the build; keeps `server.log` at mode 0600 (also the old ones) and
  moves it to `server.log.1` (keeping `.1` to `.3`) when it is over 10 MB at a start.
- **`GET /api/runs`:** returns a summary of each run (`id`, `processId`, `status`, `error`, `startedAt`,
  `startedBy`, `stepCount`, `durationMs`) instead of the whole run with its steps; `GET /api/runs/{id}` still
  has the steps. A client that read `steps` from the list must read the run.
- **Process log:** a run writes its log lines without a database query per line; a run that was running when its
  process was deleted keeps writing to the (kept) log until it ends. The log view reads only the end of the file.
- **Timer schedules:** a cron step larger than the field (such as `1/9223372036854775807`) no longer crashes the
  parser; it matches only the first value, as `*/60` does.
- **Go 1.27** (go.mod `go 1.27.0`, toolchain `go1.27.4`; Docker `golang:1.27`); `golang.org/x/crypto` v0.59.0,
  `modernc.org/sqlite` v1.63.0.

## Upgrade and rollback

Schema steps (`PRAGMA user_version`) in this release:

| Step | Change |
|---|---|
| 4 | table `webhooks` (the SHA-256 of each webhook token) |
| 5 | column `users.created_at` (old accounts get `''` and count as older than everything saved under their name) |

### Documentation

- [Running in production](docs/configuration.md#running-in-production) (nginx, Caddy, Docker, systemd, health check,
  [growth of the data](docs/configuration.md#growth)), [docs/development.md](docs/development.md), and recipes for start
  events and the outbound filter in [adding elements](docs/adding-elements.md).

### Upgrade

1. Back up: `scripts/backup.sh <backup dir>` (or stop the server and copy `DATA_DIR`), and keep `secret.key`
   apart from it, see [Data directory and backup](docs/configuration.md#data-directory-and-backup).
2. Stop the old server (`./stop.sh`), update the code, start the new one (`./start.sh`). On the first start the
   server copies the database to `DATA_DIR/runner.db.pre-v<N>` (N is the old schema version, for example
   `runner.db.pre-v3`) and logs it, then applies the steps.
3. After the start:
   - **Outbound allow-list:** the first start puts the internal SMTP, IMAP and AI hosts of the global settings on
     the list and logs them. Add the other internal hosts your processes use (process settings, `http_request`
     URLs, an internal `HTTP(S)_PROXY`); until then those steps fail with `... is an internal address`.
   - **`COOKIE_SECURE`:** behind a TLS proxy, set `COOKIE_SECURE=true`. Without a TLS proxy and with
     `ADDR=0.0.0.0:...` (the `./start.sh` and Docker default), passwords and cookies go over plain HTTP.
   - **Server log:** a `server.log` written by an older version may hold the first admin password (line
     `Created user "admin" with password ...`). If that password is still in use, change it on the Users page,
     and delete that line or the old log. `./start.sh` now makes the log files mode 0600.
   - **First admin on a new install:** read `DATA_DIR/initial-admin-password`, log in and change the password.
   - **Docker:** run the container with `--log-opt max-size=10m --log-opt max-file=3`, as the default log driver
     keeps all output.
   - Once all works, delete `runner.db.pre-v<N>`: it is a full copy of the database of that time.

### Rollback

The schema steps only go forward, and an older server refuses a database with a newer schema. To go back:

1. Stop the server (`./stop.sh`, or `docker stop`).
2. Move `runner.db`, `runner.db-wal` and `runner.db-shm` aside (an old `-wal` file must not be applied to the
   restored database).
3. Copy `runner.db.pre-v<N>` to `runner.db`, mode 0600, with the `secret.key` (or `SECRET_KEY`) of that time.
4. Start the old binary (check out the old commit and `./start.sh`, or the old image).

Everything changed after the upgrade (runs, saves, data, users, settings) is lost with the rollback.
