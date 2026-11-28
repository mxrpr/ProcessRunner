# Development

[Back to README](../README.md)

- [Run it](#run-it)
- [Tests](#tests)
- [Example processes](#example-processes)
- [A scratch data directory](#a-scratch-data-directory)
- [run_tests.sh and CI](#run_testssh-and-ci)

## Run it

Two terminals, see also the README [Installation from source](../README.md#installation-from-source):

```sh
cd backend && DATA_DIR=/tmp/pr-dev go run .   # API on http://127.0.0.1:8080 (the default ADDR)
cd frontend && npx ng serve                   # UI on http://localhost:4200
```

`ng serve` proxies `/api` to `http://127.0.0.1:8080` (`frontend/proxy.conf.json`) and reloads on a change. The
first admin password is in `$DATA_DIR/initial-admin-password`. Without `DATA_DIR` the server uses `backend/data`:
use a scratch directory for experiments, see [below](#a-scratch-data-directory). After a change in `backend/`, stop
the server and run it again; `./start.sh` does the same with a build.

## Tests

| What | Command |
|---|---|
| all Go tests | `cd backend && go test -count=1 ./...` (add `-race` as the CI does) |
| one Go test | `cd backend && go test -count=1 -run TestName ./...`; `-run` takes a regular expression, `-v` shows the output |
| the `io-specs.json` file | `cd backend && go test -run TestIoSpecsGolden -update .` writes it, see [adding elements](adding-elements.md) |
| one fuzz target | `cd backend && go test -run '^$' -fuzz '^FuzzParseBPMN$' -fuzztime 30s .` |
| all frontend tests | `cd frontend && npx ng test --watch=false` |
| one frontend spec | `cd frontend && npx ng test --watch=false --include='**/runner-types.spec.ts'` |
| the UI build | `cd frontend && npx ng build` |

Go tests make their own temporary data directory; they never touch `backend/data`. Fuzz targets are in
`backend/fuzz_test.go` (`FuzzParseBPMN`, `FuzzEvalCond`, `FuzzParseKV`, `FuzzTransform`, `FuzzParseMapping`); one
`-fuzz` run takes one target. A failing input is saved under `backend/testdata/fuzz/` and then runs as a normal test:
commit it with the fix. Fuzzing is not part of CI.

## Example processes

`scripts/seed.py` creates or updates the example processes of the README [Examples](../README.md#examples) on a
running server. It needs Python 3 (standard library only) and the address, the name and the password of an
**admin** (some examples have script steps):

```sh
python3 scripts/seed.py http://127.0.0.1:8080 admin '<password>'
```

The three arguments are positional. Processes are matched by name, so a second run updates them and resets their
data. A new element gets an example there, see [adding elements](adding-elements.md).

## A scratch data directory

`DATA_DIR` selects where everything is stored, so a throwaway directory gives a clean server (a new database and a
new first admin) without touching a real one:

```sh
export DATA_DIR=$(mktemp -d)
cd backend && go run .          # first start: creates the admin, password in $DATA_DIR/initial-admin-password
# stop it, then:
rm -rf "$DATA_DIR"              # reset: the next start is a first start again
```

Do not point it at, or delete, `backend/data` unless you want to lose that server's processes, runs and users. To
test an upgrade, copy a backup into the scratch directory (with the matching `secret.key` or `SECRET_KEY`).
`./start.sh` always uses `backend/data`.

## run_tests.sh and CI

- `./run_tests.sh` runs `go vet` and `go test -race` in `backend/`, then the frontend tests and `ng build`;
  `./run_tests.sh backend` or `frontend` runs one side.
- `.github/workflows/ci.yml` runs on every push and pull request: `gofmt -l`, the same checks as `run_tests.sh`,
  `govulncheck`, `npm audit --omit=dev --audit-level=high` and a Docker build. Run `gofmt -l backend` yourself
  before you push: `run_tests.sh` does not check formatting.
