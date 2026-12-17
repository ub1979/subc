#!/usr/bin/env bash
# =============================================================================
# Created by    : DR_OK
# Copyright (c) : Turing Logic LTD
# Created using : LYRA
# =============================================================================
# File          : stop.sh
# Purpose       : Stop the subc server that start.sh put in the background
# =============================================================================
#
#   ./stop.sh          ask it to stop, then wait
#   ./stop.sh --force  skip straight to killing it
#
# =============================================================================

# ===============================
# fail on an unset variable or a failed command
set -euo pipefail

# =============================================================================
#  Paths
# =============================================================================

# ===============================
# resolved from the script's own location, so it matches start.sh exactly
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PID_FILE="$ROOT/run/subc.pid"
LOG="$ROOT/logs/subc.log"

# ===============================
# --force skips the polite request entirely
FORCE=0
[ "${1:-}" = "--force" ] && FORCE=1

# =============================================================================
#  Find the process
# =============================================================================

# ===============================
# no pid file means this script has nothing to act on; that is not a failure,
# it is the state the caller wanted
if [ ! -f "$PID_FILE" ]; then
  echo "No pid file at $PID_FILE — subc does not appear to have been started by ./start.sh."
  exit 0
fi

PID="$(cat "$PID_FILE" 2>/dev/null || true)"

# ===============================
# an empty or dead pid means the server is already gone and the file is stale
if [ -z "$PID" ] || ! kill -0 "$PID" 2>/dev/null; then
  echo "subc is not running (stale pid file removed)."
  rm -f "$PID_FILE" "$ROOT/run/subc.addr" || true
  exit 0
fi

# =============================================================================
#  Forced stop
# =============================================================================

# ===============================
# SIGKILL cannot be caught, so nothing is logged and in-flight requests are
# dropped; that is the trade the caller asked for
if [ "$FORCE" -eq 1 ]; then
  kill -KILL "$PID" 2>/dev/null || true
  rm -f "$PID_FILE" "$ROOT/run/subc.addr" || true
  echo "Killed subc (pid $PID)."
  exit 0
fi

# =============================================================================
#  Graceful stop
# =============================================================================

# ===============================
# SIGTERM lets the server finish in-flight requests and log a clean exit, so a
# deliberate stop is distinguishable from a crash when reading the log later
kill -TERM "$PID" 2>/dev/null || true
printf 'Stopping subc (pid %s)' "$PID"

# ===============================
# fifteen seconds is longer than the server's own shutdown deadline, so a
# process still alive after this is genuinely stuck rather than just busy
for _ in $(seq 1 60); do
  if ! kill -0 "$PID" 2>/dev/null; then
    echo
    echo "Stopped. Log: $LOG"
    rm -f "$PID_FILE" "$ROOT/run/subc.addr" || true
    exit 0
  fi
  printf '.'
  sleep 0.25
done

echo

# =============================================================================
#  It would not go
# =============================================================================

# ===============================
# a stuck process still holds the port, so leaving it running would break the
# next start; killing it is the lesser harm
echo "Still running after 15s; killing it."
kill -KILL "$PID" 2>/dev/null || true
rm -f "$PID_FILE" "$ROOT/run/subc.addr" || true
echo "Killed subc (pid $PID)."
