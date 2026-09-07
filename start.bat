@echo off
REM Start subc in the background on Windows, with its log kept on disk.
REM
REM   start.bat                 build if needed, then start
REM   start.bat --rebuild       force a rebuild first
REM   start.bat --foreground    run in this window instead (Ctrl-C to stop)
REM
REM Environment:
REM   SUBC_LISTEN   address to health-check after starting (default 127.0.0.1:11434)
REM   SUBC_CONFIG   config file to use (default .\config.json if present)

setlocal EnableDelayedExpansion

set "ROOT=%~dp0"
if "%ROOT:~-1%"=="\" set "ROOT=%ROOT:~0,-1%"

set "BIN=%ROOT%\subc.exe"
set "LOGDIR=%ROOT%\logs"
set "RUNDIR=%ROOT%\run"
set "LOG=%LOGDIR%\subc.log"
set "CRASH=%LOGDIR%\subc.crash.log"
set "OUTLOG=%LOGDIR%\subc.stdout.log"
set "PIDFILE=%RUNDIR%\subc.pid"

if not defined SUBC_LISTEN set "SUBC_LISTEN=127.0.0.1:11434"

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

if not exist "%LOGDIR%" mkdir "%LOGDIR%"
if not exist "%RUNDIR%" mkdir "%RUNDIR%"

REM --- refuse to start twice ------------------------------------------------
if exist "%PIDFILE%" (
  set /p OLDPID=<"%PIDFILE%"
  tasklist /FI "PID eq !OLDPID!" 2>nul | find "!OLDPID!" >nul
  if !errorlevel! equ 0 (
    echo subc is already running ^(pid !OLDPID!^).
    echo Stop it first with stop.bat, or run status.bat to check on it.
    exit /b 1
  )
  echo Clearing a stale pid file ^(pid !OLDPID! is not running^).
  del "%PIDFILE%" >nul 2>&1
)

REM --- build if needed ------------------------------------------------------
if "%REBUILD%"=="1" goto build
if not exist "%BIN%" goto build
goto built

:build
where go >nul 2>&1
if errorlevel 1 (
  echo Go is not installed, and %BIN% does not exist.
  echo Install Go, or copy a built subc.exe into this folder.
  exit /b 1
)
echo Building...
pushd "%ROOT%"
go build -trimpath -o "%BIN%" .\cmd\subc
set "BUILDERR=%errorlevel%"
popd
if not "%BUILDERR%"=="0" exit /b %BUILDERR%

:built

REM --- config ---------------------------------------------------------------
set "CONFIGFILE="
if defined SUBC_CONFIG (
  set "CONFIGFILE=%SUBC_CONFIG%"
) else (
  if exist "%ROOT%\config.json" set "CONFIGFILE=%ROOT%\config.json"
)

REM --- foreground -----------------------------------------------------------
if "%FOREGROUND%"=="1" (
  echo Running in the foreground. Ctrl-C to stop. Log: %LOG%
  if defined CONFIGFILE (
    "%BIN%" serve --log "%LOG%" --config "%CONFIGFILE%"
  ) else (
    "%BIN%" serve --log "%LOG%"
  )
  exit /b %errorlevel%
)

REM --- background -----------------------------------------------------------
REM --quiet keeps the console stream out of the crash file, so that file holds
REM only panics and failures that happen before logging is set up.
REM Note: Start-Process cannot append, so the crash file covers the latest run.
powershell -NoProfile -ExecutionPolicy Bypass -Command ^
  "$a = @('serve','--log','%LOG%','--quiet');" ^
  "if ('%CONFIGFILE%' -ne '') { $a += @('--config','%CONFIGFILE%') };" ^
  "$p = Start-Process -FilePath '%BIN%' -ArgumentList $a -WorkingDirectory '%ROOT%' -WindowStyle Hidden -RedirectStandardError '%CRASH%' -RedirectStandardOutput '%OUTLOG%' -PassThru;" ^
  "Set-Content -Path '%PIDFILE%' -Value $p.Id -Encoding ascii"

if errorlevel 1 (
  echo Failed to start subc.
  exit /b 1
)

set /p PID=<"%PIDFILE%"
echo Starting subc ^(pid %PID%^)...

REM --- wait for it to answer ------------------------------------------------
powershell -NoProfile -ExecutionPolicy Bypass -Command ^
  "$deadline = (Get-Date).AddSeconds(10);" ^
  "while ((Get-Date) -lt $deadline) {" ^
  "  if (-not (Get-Process -Id %PID% -ErrorAction SilentlyContinue)) { exit 2 };" ^
  "  try { Invoke-WebRequest -UseBasicParsing -TimeoutSec 1 'http://%SUBC_LISTEN%/health' ^| Out-Null; exit 0 } catch {};" ^
  "  Start-Sleep -Milliseconds 250 };" ^
  "exit 3"

set "PROBE=%errorlevel%"

if "%PROBE%"=="0" (
  echo subc is running.
  echo   sign in:    http://%SUBC_LISTEN%/auth
  echo   OpenAI URL: http://%SUBC_LISTEN%/v1
  echo   Ollama URL: http://%SUBC_LISTEN%
  echo   log:        %LOG%
  echo   stop with:  stop.bat
  exit /b 0
)

if "%PROBE%"=="2" (
  echo subc exited during startup. Last lines of %CRASH%:
  powershell -NoProfile -Command "if (Test-Path '%CRASH%') { Get-Content '%CRASH%' -Tail 20 }"
  del "%PIDFILE%" >nul 2>&1
  exit /b 1
)

echo subc is running ^(pid %PID%^) but did not answer on http://%SUBC_LISTEN%/health.
echo If your config uses a different address, set SUBC_LISTEN to match.
echo Log: %LOG%
exit /b 0
