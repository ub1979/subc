#!/usr/bin/env bash
# Start subc in the background, with its log kept on disk.
#
#   ./start.sh                 build if needed, then start
#   ./start.sh --rebuild       force a rebuild first
#   ./start.sh --foreground    run in this terminal instead (Ctrl-C to stop)
#   ./start.sh -- --debug      pass anything after -- straight to `subc serve`
#
# Environment:
#   SUBC_LISTEN   address to health-check after starting (default 127.0.0.1:11434)
#   SUBC_CONFIG   config file to use (default ./config.json if present)

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

BIN="$ROOT/subc"
LOG_DIR="$ROOT/logs"
RUN_DIR="$ROOT/run"
LOG="$LOG_DIR/subc.log"
CRASH="$LOG_DIR/subc.crash.log"
PID_FILE="$RUN_DIR/subc.pid"

LISTEN="${SUBC_LISTEN:-127.0.0.1:11434}"

REBUILD=0
FOREGROUND=0
EXTRA=()
while [ $# -gt 0 ]; do
  case "$1" in
    --rebuild)    REBUILD=1; shift ;;
    --foreground|-f) FOREGROUND=1; shift ;;
    --)           shift; EXTRA=("$@"); break ;;
    -h|--help)    sed -n '2,14p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *)            EXTRA+=("$1"); shift ;;
  esac
done

mkdir -p "$LOG_DIR" "$RUN_DIR"

# --- refuse to start twice -------------------------------------------------
if [ -f "$PID_FILE" ]; then
  OLD_PID="$(cat "$PID_FILE" 2>/dev/null || true)"
  if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
    echo "subc is already running (pid $OLD_PID)."
    echo "Stop it first with ./stop.sh, or use ./status.sh to check on it."
    exit 1
  fi
  # The recorded process is gone; the file is stale.
  echo "Clearing a stale pid file (pid $OLD_PID is not running)."
  rm -f "$PID_FILE" || true
fi

# --- build if needed -------------------------------------------------------
need_build=$REBUILD
if [ ! -x "$BIN" ]; then
  need_build=1
elif [ -n "$(find "$ROOT/cmd" "$ROOT/internal" -name '*.go' -newer "$BIN" -print -quit 2>/dev/null)" ]; then
  echo "Sources changed since the last build."
  need_build=1
fi

if [ "$need_build" -eq 1 ]; then
  command -v go >/dev/null 2>&1 || { echo "Go is not installed, and $BIN does not exist. Install Go, or copy a built binary here." >&2; exit 1; }
  echo "Building..."
  go build -trimpath -o "$BIN" ./cmd/subc
fi

# --- config ----------------------------------------------------------------
ARGS=(serve --log "$LOG")
if [ -n "${SUBC_CONFIG:-}" ]; then
  ARGS+=(--config "$SUBC_CONFIG")
elif [ -f "$ROOT/config.json" ]; then
  ARGS+=(--config "$ROOT/config.json")
fi
if [ ${#EXTRA[@]} -gt 0 ]; then
  ARGS+=("${EXTRA[@]}")
fi

# --- foreground ------------------------------------------------------------
if [ "$FOREGROUND" -eq 1 ]; then
  echo "Running in the foreground. Ctrl-C to stop. Log: $LOG"
  exec "$BIN" "${ARGS[@]}"
fi

# --- background ------------------------------------------------------------
# --quiet keeps the console stream out of the crash file, so that file holds
# only panics and failures that happen before logging is set up.
nohup "$BIN" "${ARGS[@]}" --quiet >>"$CRASH" 2>&1 &
PID=$!
echo "$PID" > "$PID_FILE"

# --- wait for it to answer -------------------------------------------------
printf 'Starting subc (pid %s)' "$PID"
for _ in $(seq 1 40); do
  if ! kill -0 "$PID" 2>/dev/null; then
    echo
    echo "subc exited during startup. Last lines of $CRASH:" >&2
    tail -n 20 "$CRASH" >&2 || true
    rm -f "$PID_FILE" || true
    exit 1
  fi
  if command -v curl >/dev/null 2>&1; then
    HEALTH="$(curl -fsS --max-time 1 "http://$LISTEN/health" 2>/dev/null || true)"
    if [ -n "$HEALTH" ]; then
      echo
      echo "subc is running."
      case "$HEALTH" in
        *'"status":"no_credentials"'*|*'"status":"no_providers"'*)
          echo "  no provider is signed in yet — open http://$LISTEN/auth or run: ./subc login codex" ;;
        *'"status":"degraded"'*)
          echo "  some providers are not signed in — see ./subc auth" ;;
      esac
      echo "  sign in:    http://$LISTEN/auth"
      echo "  OpenAI URL: http://$LISTEN/v1"
      echo "  Ollama URL: http://$LISTEN"
      echo "  log:        $LOG"
      echo "  stop with:  ./stop.sh"
      exit 0
    fi
  fi
  printf '.'
  sleep 0.25
done

echo
if kill -0 "$PID" 2>/dev/null; then
  # It is alive but not answering on the address we probed, which usually
  # means the config binds somewhere else.
  echo "subc is running (pid $PID) but did not answer on http://$LISTEN/health."
  echo "If your config uses a different address, set SUBC_LISTEN to match."
  echo "Log: $LOG"
  exit 0
fi
echo "subc failed to start. See $CRASH" >&2
rm -f "$PID_FILE" || true
exit 1
