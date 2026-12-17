@echo off
REM =============================================================================
REM Created by    : DR_OK
REM Copyright (c) : Turing Logic LTD
REM Created using : LYRA
REM =============================================================================
REM File          : stop.bat
REM Purpose       : Stop the subc server that start.bat put in the background
REM =============================================================================
REM
REM   stop.bat           ask it to stop, then force it if it lingers
REM   stop.bat --force   go straight to forcing it
REM
REM =============================================================================

setlocal EnableDelayedExpansion

REM =============================================================================
REM  Paths - resolved from this script's own location, matching start.bat
REM =============================================================================

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

set "PIDFILE=%ROOT%\run\subc.pid"
set "LOG=%ROOT%\logs\subc.log"

REM ===============================
REM --force skips the polite request entirely
set "FORCE=0"
if /I "%~1"=="--force" set "FORCE=1"

REM =============================================================================
REM  Find the process
REM =============================================================================

REM ===============================
REM no pid file means this script has nothing to act on; that is not a failure,
REM it is the state the caller wanted
if not exist "%PIDFILE%" (
  echo No pid file at %PIDFILE% - subc does not appear to have been started by start.bat.
  exit /b 0
)

set /p PID=<"%PIDFILE%"

REM ===============================
REM the pid file may name a process that has already exited, so check the live
REM task list rather than trusting the file
tasklist /FI "PID eq %PID%" 2>nul | find "%PID%" >nul
if errorlevel 1 (
  echo subc is not running ^(stale pid file removed^).
  del "%PIDFILE%" >nul 2>&1
  exit /b 0
)

if "%FORCE%"=="1" goto force

REM =============================================================================
REM  Graceful stop
REM =============================================================================

REM ===============================
REM taskkill without /F sends a close request, which a hidden console process
REM often ignores; we try it anyway because when it works the server logs a
REM clean exit, and fall through to forcing rather than waiting indefinitely
taskkill /PID %PID% >nul 2>&1
echo Stopping subc ^(pid %PID%^)...

powershell -NoProfile -Command ^
  "$deadline = (Get-Date).AddSeconds(8);" ^
  "while ((Get-Date) -lt $deadline) {" ^
  "  if (-not (Get-Process -Id %PID% -ErrorAction SilentlyContinue)) { exit 0 };" ^
  "  Start-Sleep -Milliseconds 250 };" ^
  "exit 1"

REM ===============================
REM it went quietly, so the log carries its own record of the shutdown
if not errorlevel 1 (
  echo Stopped. Log: %LOG%
  del "%PIDFILE%" >nul 2>&1
  del "%ROOT%\run\subc.addr" >nul 2>&1
  exit /b 0
)

echo Still running; forcing it.

REM =============================================================================
REM  Forced stop
REM =============================================================================

:force

REM ===============================
REM /T takes any child processes with it, /F cannot be refused; nothing is
REM logged and in-flight requests are dropped, which is the trade being made
taskkill /PID %PID% /T /F >nul 2>&1
del "%PIDFILE%" >nul 2>&1
del "%ROOT%\run\subc.addr" >nul 2>&1
echo Killed subc ^(pid %PID%^).
exit /b 0
