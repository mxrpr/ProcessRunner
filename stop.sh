#!/usr/bin/env bash
# Stops the Process Runner server started by start.sh.
set -euo pipefail
cd "$(dirname "$0")"
PID=backend/data/server.pid
[[ -f $PID ]] || { echo "not running"; exit 0; }
p=$(cat "$PID")
if kill -0 "$p" 2>/dev/null; then
  kill "$p"
  for _ in $(seq 1 50); do kill -0 "$p" 2>/dev/null || break; sleep 0.1; done
  kill -0 "$p" 2>/dev/null && kill -9 "$p"
  echo "stopped (pid $p)"
else
  echo "not running (stale pid file)"
fi
rm -f "$PID"
