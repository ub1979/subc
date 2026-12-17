#!/usr/bin/env bash
# =============================================================================
# Created by    : DR_OK
# Copyright (c) : Turing Logic LTD
# Created using : LYRA
# =============================================================================
# File          : status.sh
# Purpose       : Report whether subc is running, and show the tail of its log
# =============================================================================

# ===============================
# no -e here: every section is a best-effort report, and a missing log or a
# server that will not answer are exactly the cases this script exists for
set -uo pipefail

# =============================================================================
#  Paths
# =============================================================================

# ===============================
# resolved from the script's own location, so it matches start.sh exactly
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PID_FILE="$ROOT/run/subc.pid"
LOG="$ROOT/logs/subc.log"
CRASH="$ROOT/logs/subc.crash.log"

# ===============================
# the address to probe; override when the config binds somewhere else
# subc records the address it really bound, which differs from the default
# whenever it had to pick a free port
ADDR_FILE="$ROOT/run/subc.addr"
if [ -n "${SUBC_LISTEN:-}" ]; then
  LISTEN="$SUBC_LISTEN"
elif [ -s "$ADDR_FILE" ]; then
  LISTEN="$(head -n 1 "$ADDR_FILE")"
else
  LISTEN="127.0.0.1:11434"
fi

# =============================================================================
#  Is it running
# =============================================================================

PID="$(cat "$PID_FILE" 2>/dev/null || true)"

# ===============================
# a pid file naming a live process is the only proof that it is running
if [ -n "$PID" ] && kill -0 "$PID" 2>/dev/null; then
  echo "subc: running (pid $PID)"
else
  echo "subc: not running"

  # ===============================
  # naming the stale file tells the reader why start.sh will mention it too
  [ -n "$PID" ] && echo "      (stale pid file: $PID_FILE)"
fi

# =============================================================================
#  Is it answering
# =============================================================================

# ===============================
# the health body distinguishes "up but nothing signed in" from "up and ready",
# which the pid alone cannot tell you
if command -v curl >/dev/null 2>&1; then
  echo
  echo "health (http://$LISTEN/health):"
  curl -fsS --max-time 2 "http://$LISTEN/health" 2>/dev/null || echo "  no answer"
  echo
fi

# =============================================================================
#  What it said
# =============================================================================

# ===============================
# a non-empty crash file is the strongest signal available and so comes first
if [ -s "$CRASH" ]; then
  echo
  echo "--- last 10 lines of $CRASH ---"
  tail -n 10 "$CRASH"
fi

# ===============================
# the tail of the normal log covers the ordinary case: what it has been doing
if [ -f "$LOG" ]; then
  echo
  echo "--- last 20 lines of $LOG ---"
  tail -n 20 "$LOG"
else
  echo
  echo "No log yet at $LOG"
fi
