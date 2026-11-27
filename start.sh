#!/usr/bin/env bash
# Builds and starts the BPMN runner server in the background.
set -euo pipefail
cd "$(dirname "$0")"
mkdir -p backend/data
PID=backend/data/server.pid LOG=backend/data/server.log
# Listen on all interfaces (LAN reachable); override with ADDR=127.0.0.1:8080 ./start.sh
export ADDR=${ADDR:-0.0.0.0:8080}

if [[ -f $PID ]] && kill -0 "$(cat "$PID")" 2>/dev/null; then
  echo "already running (pid $(cat "$PID"))"; exit 0
fi

[[ -d frontend/dist/frontend/browser ]] || (cd frontend && npx ng build)
(cd backend && GOTOOLCHAIN=local go build -o bpmn-runner .)

start_line=$(( $(wc -l <"$LOG" 2>/dev/null || echo 0) + 1 ))
cd backend
nohup ./bpmn-runner >>data/server.log 2>&1 &
echo $! >data/server.pid
cd ..
sleep 1
kill -0 "$(cat "$PID")" 2>/dev/null || { echo "failed to start:"; tail -20 "$LOG"; exit 1; }
echo "started (pid $(cat "$PID")) on http://$ADDR, log: $LOG"
# show the bootstrap admin password only if this start created it
tail -n +"$start_line" "$LOG" | grep -m1 'Created user' || true
