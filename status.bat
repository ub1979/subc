@echo off
REM =============================================================================
REM Created by    : DR_OK
REM Copyright (c) : Turing Logic LTD
REM Created using : LYRA
REM =============================================================================
REM File          : status.bat
REM Purpose       : Report whether subc is running, and show the tail of its log
REM =============================================================================

setlocal EnableDelayedExpansion

REM =============================================================================
REM  Paths - resolved from this script's own location, matching start.bat
REM =============================================================================

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

set "PIDFILE=%ROOT%\run\subc.pid"
set "LOG=%ROOT%\logs\subc.log"
set "CRASH=%ROOT%\logs\subc.crash.log"

REM ===============================
REM the address to probe; override when the config binds somewhere else
REM subc records the address it really bound, which differs from the default
REM whenever it had to pick a free port
set "LISTEN=127.0.0.1:11434"
if exist "%~dp0run\subc.addr" set /p LISTEN=<"%~dp0run\subc.addr"
if defined SUBC_LISTEN set "LISTEN=%SUBC_LISTEN%"

REM =============================================================================
REM  Is it running
REM =============================================================================

REM ===============================
REM a pid file naming a live task is the only proof that it is running; a file
REM naming a dead one is worth calling out, since start.bat will mention it too
if exist "%PIDFILE%" (
  set /p PID=<"%PIDFILE%"
  tasklist /FI "PID eq !PID!" 2>nul | find "!PID!" >nul
  if errorlevel 1 (
    echo subc: not running
    echo        ^(stale pid file: %PIDFILE%^)
  ) else (
    echo subc: running ^(pid !PID!^)
  )
) else (
  echo subc: not running
)

REM =============================================================================
REM  Is it answering
REM =============================================================================

REM ===============================
REM the health body distinguishes "up but nothing signed in" from "up and
REM ready", which the pid alone cannot tell you
echo.
echo health ^(http://%LISTEN%/health^):
powershell -NoProfile -Command ^
  "try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 'http://%LISTEN%/health').Content } catch { '  no answer' }"

REM =============================================================================
REM  What it said
REM =============================================================================

REM ===============================
REM a non-empty crash file is the strongest signal available and so comes first
powershell -NoProfile -Command ^
  "if ((Test-Path '%CRASH%') -and ((Get-Item '%CRASH%').Length -gt 0)) {" ^
  "  ''; '--- last 10 lines of %CRASH% ---'; Get-Content '%CRASH%' -Tail 10 }"

REM ===============================
REM the tail of the normal log covers the ordinary case: what it has been doing
powershell -NoProfile -Command ^
  "if (Test-Path '%LOG%') { ''; '--- last 20 lines of %LOG% ---'; Get-Content '%LOG%' -Tail 20 }" ^
  "else { ''; 'No log yet at %LOG%' }"
