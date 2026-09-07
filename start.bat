@echo off
REM =============================================================================
REM Created by    : DR_OK
REM Copyright (c) : Turing Logic LTD
REM Created using : LYRA
REM =============================================================================
REM File          : start.bat
REM Purpose       : Start subc in the background on Windows, with its log on disk
REM =============================================================================
REM
REM   start.bat                 build if needed, then start
REM   start.bat --rebuild       force a rebuild first
REM   start.bat --foreground    run in this window instead (Ctrl-C to stop)
REM
REM Environment:
REM   SUBC_LISTEN   address to health-check after starting (default 127.0.0.1:11434)
REM   SUBC_CONFIG   config file to use (default .\config.json if present)
REM
REM =============================================================================

REM ===============================
REM delayed expansion is required because the loops below read variables that
REM are assigned inside the same block
setlocal EnableDelayedExpansion

REM =============================================================================
REM  Paths - resolved from this script's own location, not the caller's cwd
REM =============================================================================

REM ===============================
REM %~dp0 always ends in a backslash; strip it so joins below read cleanly
set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

REM ================================================
REM the built binary
set "BIN=%ROOT%\subc.exe"

REM ================================================
REM where the server log and the crash captures live
set "LOGDIR=%ROOT%\logs"
set "LOG=%LOGDIR%\subc.log"

REM ================================================
REM Start-Process needs separate files for the two streams, and neither can be
REM appended to, so these cover the latest run only
set "CRASH=%LOGDIR%\subc.crash.log"
set "OUTLOG=%LOGDIR%\subc.stdout.log"

REM ================================================
REM the pid file is how stop.bat and status.bat find the running server
set "RUNDIR=%ROOT%\run"
set "PIDFILE=%RUNDIR%\subc.pid"

REM ================================================
REM the address we probe after starting
if not defined SUBC_LISTEN set "SUBC_LISTEN=127.0.0.1:11434"

REM =============================================================================
REM  Arguments
REM =============================================================================

REM ===============================
REM defaults: build only when needed, run in the background
set "REBUILD=0"
set "FOREGROUND=0"

:parseargs
if "%~1"=="" goto doneargs
if /I "%~1"=="--rebuild"    set "REBUILD=1" & shift & goto parseargs
if /I "%~1"=="--foreground" set "FOREGROUND=1" & shift & goto parseargs
if /I "%~1"=="-f"           set "FOREGROUND=1" & shift & goto parseargs
shift
goto parseargs
:doneargs

REM ===============================
REM both directories must exist before anything writes into them
if not exist "%LOGDIR%" mkdir "%LOGDIR%"
if not exist "%RUNDIR%" mkdir "%RUNDIR%"

REM =============================================================================
REM  Refuse to start twice
REM =============================================================================

REM ===============================
REM a pid file may be left behind by a crash, so the process it names has to be
REM checked against the live task list rather than trusted
if exist "%PIDFILE%" (
  set /p OLDPID=<"%PIDFILE%"
  tasklist /FI "PID eq !OLDPID!" 2>nul | find "!OLDPID!" >nul
  if !errorlevel! equ 0 (
    echo subc is already running ^(pid !OLDPID!^).
    echo Stop it first with stop.bat, or run status.bat to check on it.
    exit /b 1
  )

  REM ===============================
  REM the recorded process is gone, so the file is stale and safe to clear
  echo Clearing a stale pid file ^(pid !OLDPID! is not running^).
  del "%PIDFILE%" >nul 2>&1
)

REM =============================================================================
REM  Build if needed
REM =============================================================================

if "%REBUILD%"=="1" goto build
if not exist "%BIN%" goto build
goto built

:build

REM ===============================
REM a missing Go toolchain is only fatal when we actually have to compile; a
REM prebuilt subc.exe copied into place is a legitimate way to run this
where go >nul 2>&1
if errorlevel 1 (
  echo Go is not installed, and %BIN% does not exist.
  echo Install Go, or copy a built subc.exe into this folder.
  exit /b 1
)

echo Building...

REM ===============================
REM pushd so the build runs at the project root whatever the caller's cwd,
REM and popd before reading errorlevel so the directory is always restored
pushd "%ROOT%"
go build -trimpath -o "%BIN%" .\cmd\subc
set "BUILDERR=%errorlevel%"
popd
if not "%BUILDERR%"=="0" exit /b %BUILDERR%

:built

REM =============================================================================
REM  Config
REM =============================================================================

REM ===============================
REM an explicit SUBC_CONFIG wins; otherwise a config.json beside this script is
REM picked up automatically
set "CONFIGFILE="
if defined SUBC_CONFIG (
  set "CONFIGFILE=%SUBC_CONFIG%"
) else (
  if exist "%ROOT%\config.json" set "CONFIGFILE=%ROOT%\config.json"
)

REM =============================================================================
REM  Foreground
REM =============================================================================

REM ===============================
REM no --quiet here: the console is the point when running in the foreground
if "%FOREGROUND%"=="1" (
  echo Running in the foreground. Ctrl-C to stop. Log: %LOG%
  if defined CONFIGFILE (
    "%BIN%" serve --log "%LOG%" --config "%CONFIGFILE%"
  ) else (
    "%BIN%" serve --log "%LOG%"
  )
  exit /b %errorlevel%
)

REM =============================================================================
REM  Background
REM =============================================================================

REM ===============================
REM PowerShell is used because batch cannot start a hidden process and learn its
REM pid; --quiet keeps the console stream out of the crash file, so that file
REM holds only panics and failures that happen before logging is set up
powershell -NoProfile -ExecutionPolicy Bypass -Command ^
  "$a = @('serve','--log','%LOG%','--quiet');" ^
  "if ('%CONFIGFILE%' -ne '') { $a += @('--config','%CONFIGFILE%') };" ^
  "$p = Start-Process -FilePath '%BIN%' -ArgumentList $a -WorkingDirectory '%ROOT%' -WindowStyle Hidden -RedirectStandardError '%CRASH%' -RedirectStandardOutput '%OUTLOG%' -PassThru;" ^
  "Set-Content -Path '%PIDFILE%' -Value $p.Id -Encoding ascii"

if errorlevel 1 (
  echo Failed to start subc.
  exit /b 1
)

REM ===============================
REM read back the pid PowerShell just recorded, so the rest of this script and
REM stop.bat agree on which process they mean
set /p PID=<"%PIDFILE%"
echo Starting subc ^(pid %PID%^)...

REM =============================================================================
REM  Wait for it to answer
REM =============================================================================

REM ===============================
REM three outcomes, distinguished by exit code: 0 answered, 2 died during
REM startup, 3 alive but silent
powershell -NoProfile -ExecutionPolicy Bypass -Command ^
  "$deadline = (Get-Date).AddSeconds(10);" ^
  "while ((Get-Date) -lt $deadline) {" ^
  "  if (-not (Get-Process -Id %PID% -ErrorAction SilentlyContinue)) { exit 2 };" ^
  "  try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 1 'http://%SUBC_LISTEN%/health' ^| Out-Null; exit 0 } catch {};" ^
  "  Start-Sleep -Milliseconds 250 };" ^
  "exit 3"

set "PROBE=%errorlevel%"

REM ===============================
REM answered: report the URLs the user actually needs
if "%PROBE%"=="0" (
  echo subc is running.
  echo   sign in:    http://%SUBC_LISTEN%/auth
  echo   OpenAI URL: http://%SUBC_LISTEN%/v1
  echo   Ollama URL: http://%SUBC_LISTEN%
  echo   log:        %LOG%
  echo   stop with:  stop.bat
  exit /b 0
)

REM ===============================
REM died during startup: the crash file is the only place the reason can be
if "%PROBE%"=="2" (
  echo subc exited during startup. Last lines of %CRASH%:
  powershell -NoProfile -Command "if (Test-Path '%CRASH%') { Get-Content '%CRASH%' -Tail 20 }"
  del "%PIDFILE%" >nul 2>&1
  exit /b 1
)

REM ===============================
REM alive but silent almost always means the config binds an address other than
REM the one we probed, which is the user's to correct rather than an error
echo subc is running ^(pid %PID%^) but did not answer on http://%SUBC_LISTEN%/health.
echo If your config uses a different address, set SUBC_LISTEN to match.
echo Log: %LOG%
exit /b 0
