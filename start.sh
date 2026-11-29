#!/usr/bin/env bash
# Builds and starts the Process Runner server in the background.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p backend/data
PID=backend/data/server.pid LOG=backend/data/server.log PW=backend/data/initial-admin-password
# Listen on all interfaces (LAN reachable); override with ADDR=127.0.0.1:8080 ./start.sh
export ADDR=${ADDR:-0.0.0.0:8080}

if [[ -f $PID ]] && kill -0 "$(cat "$PID")" 2>/dev/null; then
  echo "already running (pid $(cat "$PID"))"; exit 0
fi

# Build the UI when it is missing or older than its sources (after a git pull).
ui=frontend/dist/frontend/browser/index.html
if [[ ! -f $ui || -n $(find frontend/src frontend/angular.json frontend/package-lock.json -newer "$ui" -print -quit) ]]; then
  (cd frontend && npx ng build)
fi
(cd backend && go build -o bpmn-runner .)

# Rotate the log at 10 MB, keeping server.log.1 (newest) to .3. It may hold secrets of runs: owner only.
if [[ -f $LOG ]] && (( $(stat -c %s "$LOG") > 10 * 1024 * 1024 )); then
  for i in 2 1; do [[ -f $LOG.$i ]] && mv -f "$LOG.$i" "$LOG.$((i + 1))"; done
  mv -f "$LOG" "$LOG.1"
fi
(umask 077; : >>"$LOG")  # create it 0600; only this file, the server keeps the normal umask
chmod 600 "$LOG"*        # logs (and old ones) created by an older start.sh were readable by all

had_pw=$([[ -e $PW ]] && echo 1 || true)
cd backend
nohup ./bpmn-runner >>data/server.log 2>&1 &
echo $! >data/server.pid
cd ..
sleep 1
kill -0 "$(cat "$PID")" 2>/dev/null || { echo "failed to start:"; tail -20 "$LOG"; exit 1; }
echo "started (pid $(cat "$PID")) on http://$ADDR, log: $LOG"
# Show the first admin password only when this start created it; the server deletes the file once the
# password of "admin" is changed.
if [[ -f $PW && -z $had_pw ]]; then
  echo "created user \"admin\" with the password: $(cat "$PW")"
  echo "(also in $PW until you change the password of admin on the Users page)"
elif [[ -f $PW ]]; then
  echo "the first admin password is still in $PW: change it on the Users page"
fi
