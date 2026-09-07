@echo off
REM Stop the subc server started by start.bat.
REM
REM   stop.bat           ask it to stop, then force it if it lingers
REM   stop.bat --force   go straight to forcing it

setlocal EnableDelayedExpansion

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

set "PIDFILE=%ROOT%\run\subc.pid"
set "LOG=%ROOT%\logs\subc.log"

set "FORCE=0"
if /I "%~1"=="--force" set "FORCE=1"

if not exist "%PIDFILE%" (
  echo No pid file at %PIDFILE% - subc does not appear to have been started by start.bat.
  exit /b 0
)

set /p PID=<"%PIDFILE%"
tasklist /FI "PID eq %PID%" 2>nul | find "%PID%" >nul
if errorlevel 1 (
  echo subc is not running ^(stale pid file removed^).
  del "%PIDFILE%" >nul 2>&1
  exit /b 0
)

if "%FORCE%"=="1" goto force

REM Ask politely first. A hidden console process often ignores this, so we
REM fall through to a forced stop rather than waiting indefinitely.
taskkill /PID %PID% >nul 2>&1
echo Stopping subc ^(pid %PID%^)...

powershell -NoProfile -Command ^
  "$deadline = (Get-Date).AddSeconds(8);" ^
  "while ((Get-Date) -lt $deadline) {" ^
  "  if (-not (Get-Process -Id %PID% -ErrorAction SilentlyContinue)) { exit 0 };" ^
  "  Start-Sleep -Milliseconds 250 };" ^
  "exit 1"

if not errorlevel 1 (
  echo Stopped. Log: %LOG%
  del "%PIDFILE%" >nul 2>&1
  exit /b 0
)

echo Still running; forcing it.

:force
taskkill /PID %PID% /T /F >nul 2>&1
del "%PIDFILE%" >nul 2>&1
echo Killed subc ^(pid %PID%^).
exit /b 0
