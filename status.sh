#!/usr/bin/env bash
# Show whether subc is running, and the tail of its log.

set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PID_FILE="$ROOT/run/subc.pid"
LOG="$ROOT/logs/subc.log"
CRASH="$ROOT/logs/subc.crash.log"
LISTEN="${SUBC_LISTEN:-127.0.0.1:11434}"

PID="$(cat "$PID_FILE" 2>/dev/null || true)"
if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
  echo "subc: running (pid $PID)"
else
  echo "subc: not running"
  [ -n "$PID" ] && echo "      (stale pid file: $PID_FILE)"
fi

if command -v curl >/dev/null 2>&1; then
  echo
  echo "health (http://$LISTEN/health):"
  curl -fsS --max-time 2 "http://$LISTEN/health" 2>/dev/null || echo "  no answer"
  echo
fi

if [ -s "$CRASH" ]; then
  echo
  echo "--- last 10 lines of $CRASH ---"
  tail -n 10 "$CRASH"
fi

if [ -f "$LOG" ]; then
  echo
  echo "--- last 20 lines of $LOG ---"
  tail -n 20 "$LOG"
else
  echo
  echo "No log yet at $LOG"
fi
