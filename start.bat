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
REM   start.bat --open          also open the help page in your browser
REM   start.bat --port 8080     use this port; fails if it is taken
REM   start.bat --listen ADDR   use this host:port; fails if it is taken
REM
REM With no port given, subc uses 11434 (or the config file's address) and, if
REM that is busy, the next free port. The address it ends up on is printed.
REM
REM Environment:
REM   SUBC_PORT     same as --port
REM   SUBC_LISTEN   same as --listen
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
REM subc writes the address it really bound here, which is how this script (and
REM status.bat) learn the port when subc had to choose one
set "ADDRFILE=%RUNDIR%\subc.addr"

REM ================================================
REM an address named by the user is binding: if it is busy we fail rather than
REM quietly serve somewhere else. Unnamed means subc may pick a free port.
set "EXPLICIT="
if defined SUBC_PORT set "EXPLICIT=127.0.0.1:%SUBC_PORT%"
if defined SUBC_LISTEN set "EXPLICIT=%SUBC_LISTEN%"

REM =============================================================================
REM  Arguments
REM =============================================================================

REM ===============================
REM defaults: build only when needed, run in the background
set "REBUILD=0"
set "FOREGROUND=0"
set "OPENHELP=0"

:parseargs
if "%~1"=="" goto doneargs
if /I "%~1"=="--rebuild"    set "REBUILD=1" & shift & goto parseargs
if /I "%~1"=="--foreground" set "FOREGROUND=1" & shift & goto parseargs
if /I "%~1"=="-f"           set "FOREGROUND=1" & shift & goto parseargs
if /I "%~1"=="--open"       set "OPENHELP=1" & shift & goto parseargs
if /I "%~1"=="--port"       set "EXPLICIT=127.0.0.1:%~2" & shift & shift & goto parseargs
if /I "%~1"=="--listen"     set "EXPLICIT=%~2" & shift & shift & goto parseargs
shift
goto parseargs
:doneargs

REM ===============================
REM both directories must exist before anything writes into them
if not exist "%LOGDIR%" mkdir "%LOGDIR%"
if not exist "%RUNDIR%" mkdir "%RUNDIR%"

REM ===============================
REM the address the health probe uses until subc reports where it really bound
set "LISTEN=127.0.0.1:11434"
if defined EXPLICIT set "LISTEN=%EXPLICIT%"
if exist "%ADDRFILE%" del "%ADDRFILE%" >nul 2>&1

REM ===============================
REM a named address is used as given; otherwise subc walks to a free port
set "PORTARG=--auto-port"
if defined EXPLICIT set "PORTARG=--listen %EXPLICIT%"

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
    "%BIN%" serve --log "%LOG%" --addr-file "%ADDRFILE%" %PORTARG% --config "%CONFIGFILE%"
  ) else (
    "%BIN%" serve --log "%LOG%" --addr-file "%ADDRFILE%" %PORTARG%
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
  "$a = @('serve','--log','%LOG%','--quiet','--addr-file','%ADDRFILE%');" ^
  "if ('%EXPLICIT%' -ne '') { $a += @('--listen','%EXPLICIT%') } else { $a += '--auto-port' };" ^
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
  "$addr = '%LISTEN%';" ^
  "while ((Get-Date) -lt $deadline) {" ^
  "  if (-not (Get-Process -Id %PID% -ErrorAction SilentlyContinue)) { exit 2 };" ^
  "  if (Test-Path '%ADDRFILE%') { $addr = (Get-Content '%ADDRFILE%' -TotalCount 1).Trim() };" ^
  "  try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 1 ('http://' + $addr + '/health') ^| Out-Null; exit 0 } catch {};" ^
  "  Start-Sleep -Milliseconds 250 };" ^
  "exit 3"

set "PROBE=%errorlevel%"

REM ===============================
REM learn the address subc really bound, which may not be the one we asked for
if exist "%ADDRFILE%" set /p LISTEN=<"%ADDRFILE%"

REM ===============================
REM answered: report the URLs the user actually needs
if "%PROBE%"=="0" (
  echo subc is running on http://%LISTEN%
  if not defined EXPLICIT if not "%LISTEN%"=="127.0.0.1:11434" echo   ^(port 11434 was taken, so subc chose a free one^)
  echo   sign in:    http://%LISTEN%/auth
  echo   OpenAI URL: http://%LISTEN%/v1
  echo   Ollama URL: http://%LISTEN%
  echo   help page:  http://%LISTEN%/help   ^(models, copy-paste URLs, test the API^)
  echo   models:     subc.exe models        ^(or: curl http://%LISTEN%/v1/models^)
  echo   log:        %LOG%
  echo   stop with:  stop.bat

  REM ===============================
  REM --open does it outright; otherwise ask, defaulting to no after 8 seconds
  if "%OPENHELP%"=="1" ( start "" "http://%LISTEN%/help" & exit /b 0 )
  choice /C YN /N /T 8 /D N /M "Open the help page in your browser? [y/N] "
  if not errorlevel 2 start "" "http://%LISTEN%/help"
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
echo subc is running ^(pid %PID%^) but did not answer on http://%LISTEN%/health.
echo If your config uses a different address, pass it with --listen.
echo Log: %LOG%
exit /b 0
