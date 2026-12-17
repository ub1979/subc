#!/usr/bin/env bash
# =============================================================================
# Created by    : DR_OK
# Copyright (c) : Turing Logic LTD
# Created using : LYRA
# =============================================================================
# File          : start.sh
# Purpose       : Start subc in the background with its log kept on disk
# =============================================================================
#
#   ./start.sh                 build if needed, then start
#   ./start.sh --rebuild       force a rebuild first
#   ./start.sh --foreground    run in this terminal instead (Ctrl-C to stop)
#   ./start.sh --port 8080     use this port; fails if it is taken
#   ./start.sh --listen ADDR   use this host:port; fails if it is taken
#   ./start.sh --open          also open the help page in your browser
#   ./start.sh -- --debug      pass anything after -- straight to `subc serve`
#
# With no port given, subc uses 11434 (or the config file's address) and, if
# that is busy, the next free port. The address it ends up on is printed.
#
# Environment:
#   SUBC_PORT     same as --port
#   SUBC_LISTEN   same as --listen
#   SUBC_CONFIG   config file to use (default ./config.json if present)
#
# =============================================================================

# ===============================
# fail on an unset variable, a failed command, or a broken pipe, so a partial
# start never looks like a successful one
set -euo pipefail

# =============================================================================
#  Paths - everything is resolved relative to this script, not to the caller's
#  working directory, so the script works from anywhere
# =============================================================================

# ===============================
# the directory holding this script is the project root
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$ROOT"

# ================================================
# the built binary
BIN="$ROOT/subc"

# ================================================
# where the server log and the crash capture live
LOG_DIR="$ROOT/logs"
LOG="$LOG_DIR/subc.log"

# ================================================
# the crash file holds only what the process wrote before logging was set up,
# plus panics; --quiet below is what keeps the normal log out of it
CRASH="$LOG_DIR/subc.crash.log"

# ================================================
# the pid file is how stop.sh and status.sh find the running server
RUN_DIR="$ROOT/run"
PID_FILE="$RUN_DIR/subc.pid"

# ================================================
# subc writes the address it really bound here, which is how this script (and
# status.sh) learn the port when subc had to choose one
ADDR_FILE="$RUN_DIR/subc.addr"

# ================================================
# an address named by the user is binding: if it is busy we fail rather than
# quietly serve somewhere else. Unnamed means subc may pick a free port.
EXPLICIT=""
if [ -n "${SUBC_LISTEN:-}" ]; then
  EXPLICIT="$SUBC_LISTEN"
elif [ -n "${SUBC_PORT:-}" ]; then
  EXPLICIT="127.0.0.1:$SUBC_PORT"
fi

# =============================================================================
#  Arguments
# =============================================================================

# ===============================
# defaults: build only when needed, run in the background
REBUILD=0
FOREGROUND=0
OPEN_HELP=0
EXTRA=()

# ===============================
# walk the arguments; anything after -- is forwarded to `subc serve` untouched
while [ $# -gt 0 ]; do
  case "$1" in
    --rebuild)       REBUILD=1; shift ;;
    --port)          [ $# -ge 2 ] || { echo "--port needs a number" >&2; exit 2; }
                     EXPLICIT="127.0.0.1:$2"; shift 2 ;;
    --port=*)        EXPLICIT="127.0.0.1:${1#--port=}"; shift ;;
    --listen)        [ $# -ge 2 ] || { echo "--listen needs host:port" >&2; exit 2; }
                     EXPLICIT="$2"; shift 2 ;;
    --listen=*)      EXPLICIT="${1#--listen=}"; shift ;;
    --foreground|-f) FOREGROUND=1; shift ;;
    --open)          OPEN_HELP=1; shift ;;
    --)              shift; EXTRA=("$@"); break ;;
    -h|--help)       sed -n '11,25p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *)               EXTRA+=("$1"); shift ;;
  esac
done

# ===============================
# both directories must exist before anything writes into them
mkdir -p "$LOG_DIR" "$RUN_DIR"

# ===============================
# a port number must be a number, caught here rather than as a bind error
if [ -n "$EXPLICIT" ]; then
  case "${EXPLICIT##*:}" in
    ''|*[!0-9]*) echo "Not a valid port in '$EXPLICIT'." >&2; exit 2 ;;
  esac
fi

# =============================================================================
#  Refuse to start twice
# =============================================================================

# ===============================
# a pid file may be left behind by a crash, so its presence alone proves
# nothing; the process it names has to actually exist
if [ -f "$PID_FILE" ]; then
  OLD_PID="$(cat "$PID_FILE" 2>/dev/null || true)"

  # ===============================
  # signal 0 tests whether we may signal the process, without sending anything
  if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
    echo "subc is already running (pid $OLD_PID)."
    echo "Stop it first with ./stop.sh, or use ./status.sh to check on it."
    exit 1
  fi

  # ===============================
  # the recorded process is gone, so the file is stale and safe to clear
  echo "Clearing a stale pid file (pid $OLD_PID is not running)."
  rm -f "$PID_FILE" || true
fi

# =============================================================================
#  Build if needed
# =============================================================================

# ===============================
# rebuild when asked, when there is no binary, or when a source file is newer
# than the one we have
need_build=$REBUILD
if [ ! -x "$BIN" ]; then
  need_build=1
elif [ -n "$(find "$ROOT/cmd" "$ROOT/internal" -name '*.go' -newer "$BIN" -print -quit 2>/dev/null)" ]; then
  echo "Sources changed since the last build."
  need_build=1
fi

# ===============================
# a missing Go toolchain is only fatal when we actually have to compile; a
# prebuilt binary copied into place is a legitimate way to run this
if [ "$need_build" -eq 1 ]; then
  command -v go >/dev/null 2>&1 || {
    echo "Go is not installed, and $BIN does not exist." >&2
    echo "Install Go, or copy a built binary here." >&2
    exit 1
  }
  echo "Building..."
  go build -trimpath -o "$BIN" ./cmd/subc
fi

# =============================================================================
#  Assemble the command line
# =============================================================================

# ===============================
# --log is always passed, so a backgrounded server always leaves a trail
ARGS=(serve --log "$LOG" --addr-file "$ADDR_FILE")

# ===============================
# a named address is used as given; otherwise subc walks to a free port
if [ -n "$EXPLICIT" ]; then
  ARGS+=(--listen "$EXPLICIT")
else
  ARGS+=(--auto-port)
fi

# ===============================
# until subc reports where it bound, probe the address we asked for
LISTEN="${EXPLICIT:-127.0.0.1:11434}"
rm -f "$ADDR_FILE"

# ===============================
# an explicit SUBC_CONFIG wins; otherwise a config.json beside this script is
# picked up automatically
if [ -n "${SUBC_CONFIG:-}" ]; then
  ARGS+=(--config "$SUBC_CONFIG")
elif [ -f "$ROOT/config.json" ]; then
  ARGS+=(--config "$ROOT/config.json")
fi

# ===============================
# forward the caller's own flags last, so they override anything above
if [ ${#EXTRA[@]} -gt 0 ]; then
  ARGS+=("${EXTRA[@]}")
fi

# =============================================================================
#  Foreground
# =============================================================================

# ===============================
# exec replaces this shell, so Ctrl-C reaches the server directly rather than
# killing the wrapper and orphaning it
if [ "$FOREGROUND" -eq 1 ]; then
  echo "Running in the foreground. Ctrl-C to stop. Log: $LOG"
  echo "The address it binds is printed in the log lines below."
  exec "$BIN" "${ARGS[@]}"
fi

# =============================================================================
#  Background
# =============================================================================

# ===============================
# --quiet keeps the console stream out of the crash file, so that file holds
# only panics and failures that happen before logging is set up
nohup "$BIN" "${ARGS[@]}" --quiet >>"$CRASH" 2>&1 &

# ===============================
# record the pid immediately, so a stop works even if the health probe below
# never succeeds
PID=$!
echo "$PID" > "$PID_FILE"

# =============================================================================
#  open_url - hands a URL to whatever this system uses to open links
# =============================================================================

open_url() {
  if command -v open >/dev/null 2>&1; then open "$1" >/dev/null 2>&1
  elif command -v xdg-open >/dev/null 2>&1; then xdg-open "$1" >/dev/null 2>&1
  else echo "  (no way to open a browser from here; open $1 yourself)"
  fi
}

# =============================================================================
#  Wait for it to answer
# =============================================================================

printf 'Starting subc (pid %s)' "$PID"

# ===============================
# poll for up to ten seconds; a server that binds a port and reads a config is
# ready in well under that
for _ in $(seq 1 40); do

  # ===============================
  # a process that has already exited will never answer, so stop waiting and
  # show what it said on the way out
  if ! kill -0 "$PID" 2>/dev/null; then
    echo
    echo "subc exited during startup. Last lines of $CRASH:" >&2
    tail -n 20 "$CRASH" >&2 || true
    rm -f "$PID_FILE" || true
    exit 1
  fi

  # ===============================
  # subc writes its real address once the port is bound, which may differ from
  # the one we started out probing
  if [ -s "$ADDR_FILE" ]; then
    LISTEN="$(head -n 1 "$ADDR_FILE")"
  fi

  # ===============================
  # curl is not guaranteed to be installed; without it we simply skip the probe
  # and report on the process alone
  if command -v curl >/dev/null 2>&1; then
    HEALTH="$(curl -fsS --max-time 1 "http://$LISTEN/health" 2>/dev/null || true)"

    # ===============================
    # any answer at all means the server is up; the body then says whether a
    # provider is actually usable yet
    if [ -n "$HEALTH" ]; then
      echo
      echo "subc is running on http://$LISTEN"
      if [ -z "$EXPLICIT" ] && [ "$LISTEN" != "127.0.0.1:11434" ]; then
        echo "  (port 11434 was taken, so subc chose a free one)"
      fi

      # ===============================
      # signing in happens after startup, so an idle server is a normal state
      # worth naming rather than an error
      case "$HEALTH" in
        *'"status":"no_credentials"'*|*'"status":"no_providers"'*)
          echo "  no provider is signed in yet — open http://$LISTEN/auth or run: ./subc login codex" ;;
        *'"status":"degraded"'*)
          echo "  some providers are not signed in — see ./subc auth" ;;
      esac

      echo "  sign in:    http://$LISTEN/auth"
      echo "  OpenAI URL: http://$LISTEN/v1"
      echo "  Ollama URL: http://$LISTEN"
      echo "  help page:  http://$LISTEN/help   (models, copy-paste URLs, test the API)"
      echo "  models:     ./subc models        (or: curl http://$LISTEN/v1/models)"
      echo "  log:        $LOG"
      echo "  stop with:  ./stop.sh"

      # ===============================
      # --open does it outright; otherwise ask, but only when a person is there
      # to answer, so a script or cron job never waits on a prompt
      if [ "$OPEN_HELP" -eq 1 ]; then
        open_url "http://$LISTEN/help"
      elif [ -t 0 ] && [ -t 1 ]; then
        printf 'Open the help page in your browser? [y/N] (continuing in 8s) '
        ANSWER=""
        read -r -t 8 ANSWER || true
        echo
        case "$ANSWER" in [yY]*) open_url "http://$LISTEN/help" ;; esac
      fi
      exit 0
    fi
  fi

  # ===============================
  # one dot per attempt, so a slow start looks like progress rather than a hang
  printf '.'
  sleep 0.25
done

echo

# =============================================================================
#  Ran out of patience
# =============================================================================

# ===============================
# alive but silent almost always means the config binds an address other than
# the one we probed, which is the user's to correct rather than an error
if kill -0 "$PID" 2>/dev/null; then
  echo "subc is running (pid $PID) but did not answer on http://$LISTEN/health."
  echo "If your config uses a different address, pass it with --listen."
  echo "Log: $LOG"
  exit 0
fi

# ===============================
# dead and silent: the crash file is the only place the reason can be
echo "subc failed to start. See $CRASH" >&2
rm -f "$PID_FILE" || true
exit 1
