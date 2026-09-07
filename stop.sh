#!/usr/bin/env bash
# Stop the subc server started by ./start.sh.
#
#   ./stop.sh          ask it to stop, then wait
#   ./stop.sh --force   skip straight to killing it

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PID_FILE="$ROOT/run/subc.pid"
LOG="$ROOT/logs/subc.log"

FORCE=0
[ "${1:-}" = "--force" ] && FORCE=1

if [ ! -f "$PID_FILE" ]; then
  echo "No pid file at $PID_FILE — subc does not appear to have been started by ./start.sh."
  exit 0
fi

PID="$(cat "$PID_FILE" 2>/dev/null || true)"
if [ -z "$PID" ] || ! kill -0 "$PID" 2>/dev/null; then
  echo "subc is not running (stale pid file removed)."
  rm -f "$PID_FILE" || true
  exit 0
fi

if [ "$FORCE" -eq 1 ]; then
  kill -KILL "$PID" 2>/dev/null || true
  rm -f "$PID_FILE" || true
  echo "Killed subc (pid $PID)."
  exit 0
fi

# SIGTERM lets the server finish in-flight requests and log a clean exit, so a
# deliberate stop is distinguishable from a crash when reading the log later.
kill -TERM "$PID" 2>/dev/null || true
printf 'Stopping subc (pid %s)' "$PID"
for _ in $(seq 1 60); do
  if ! kill -0 "$PID" 2>/dev/null; then
    echo
    echo "Stopped. Log: $LOG"
    rm -f "$PID_FILE" || true
    exit 0
  fi
  printf '.'
  sleep 0.25
done

echo
echo "Still running after 15s; killing it."
kill -KILL "$PID" 2>/dev/null || true
rm -f "$PID_FILE" || true
echo "Killed subc (pid $PID)."
