@echo off
REM Show whether subc is running, and the tail of its log.

setlocal EnableDelayedExpansion

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

set "PIDFILE=%ROOT%\run\subc.pid"
set "LOG=%ROOT%\logs\subc.log"
set "CRASH=%ROOT%\logs\subc.crash.log"
if not defined SUBC_LISTEN set "SUBC_LISTEN=127.0.0.1:11434"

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

echo.
echo health ^(http://%SUBC_LISTEN%/health^):
powershell -NoProfile -Command ^
  "try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 2 'http://%SUBC_LISTEN%/health').Content } catch { '  no answer' }"

powershell -NoProfile -Command ^
  "if ((Test-Path '%CRASH%') -and ((Get-Item '%CRASH%').Length -gt 0)) {" ^
  "  ''; '--- last 10 lines of %CRASH% ---'; Get-Content '%CRASH%' -Tail 10 }"

powershell -NoProfile -Command ^
  "if (Test-Path '%LOG%') { ''; '--- last 20 lines of %LOG% ---'; Get-Content '%LOG%' -Tail 20 }" ^
  "else { ''; 'No log yet at %LOG%' }"
