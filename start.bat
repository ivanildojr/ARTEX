@echo off
rem Switch the console to UTF-8, otherwise non-ASCII text in this file is garbled under a GBK terminal.
chcp 65001 >nul 2>&1
rem ARTEX daemon startup script (Windows)
rem
rem Usage:
rem   start.bat                  run in foreground (Ctrl-C to stop)
rem   start.bat -addr :9000      extra arguments are passed through to artex
rem
rem It does only one thing: run artex.exe and, after the process exits, decide by exit code whether to start it again.
rem
rem   0      normal stop by user     -> leave the loop
rem   75     program requests restart     -> rerun immediately (the page's "one-click update" or "rollback" was clicked)
rem   other   crash             -> rerun after backoff (1->2->4... up to 60s)
rem
rem Download, SHA256 check and swap are not here; artex does them all itself at startup
rem (selfupdate package). The script stays dumb, see the notes at the top of start.sh.

setlocal enabledelayedexpansion
cd /d "%~dp0"

set "BIN=artex.exe"
if not exist "%BIN%" (
	echo [artex] executable not found: %BIN% 1>&2
	exit /b 1
)

set "RESTART_CODE=75"
set "MAX_DELAY=60"
set /a delay=1

:loop
"%BIN%" %*
set "code=!ERRORLEVEL!"

if "!code!"=="0" (
	echo [artex] exited normally
	exit /b 0
)

if "!code!"=="%RESTART_CODE%" (
	rem Update/rollback ready: after rerun artex completes the swap at startup.
	echo [artex] restart requested to apply the new version...
	set /a delay=1
	goto loop
)

echo [artex] exited abnormally ^(code=!code!^), restarting after !delay!s 1>&2
rem timeout fails in a redirected console, use ping as fallback (N seconds of delay needs N+1 pings).
set /a pings=!delay!+1
ping -n !pings! 127.0.0.1 >nul 2>&1
set /a delay=!delay!*2
if !delay! gtr %MAX_DELAY% set /a delay=%MAX_DELAY%
goto loop
