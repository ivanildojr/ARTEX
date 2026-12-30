#!/bin/sh
# ARTEX daemon startup script (Linux / macOS / Docker ENTRYPOINT)
#
# Usage:
#   ./start.sh                       run in foreground (Ctrl-C to stop)
#   nohup ./start.sh >artex.log 2>&1 &   run in background
#   ./start.sh -addr :9000           extra arguments are passed through to artex
#
# It does only one thing: run artex and, after the process exits, decide by exit code whether to start it again.
#
#   0      normal stop by user        → leave the loop
#   75     program requests restart        → rerun immediately (the page's "one-click update" or "rollback" was clicked)
#   other   crash                → rerun after backoff (1→2→4... up to 60s)
#
# Download, SHA256 check and swap are deliberately not done here: that logic would have to be written twice, in sh and bat,
# and it is precisely the part that must not fail: once a binary that cannot run is swapped in, this script would faithfully
# keep starting it and the user would have to log into the machine to fix it by hand. So verification/swap stay in Go (selfupdate package),
# done by artex itself at startup, and the script stays dumb.
set -u

cd "$(dirname "$0")" || exit 1

BIN=./artex
[ -x "$BIN" ] || { echo "[artex] executable not found: $BIN" >&2; exit 1; }

RESTART_CODE=75
MAX_DELAY=60

child=0
stopping=0

# Forward stop signals to artex itself.
#
# Docker This is required under Docker: docker stop sends SIGTERM only to PID 1 (this script),
# not to child processes. Without forwarding, artex gets no signal, cannot shut down gracefully and is SIGKILL
# killed hard after 10s, cutting running tasks off midway.
forward() {
	stopping=1
	if [ "$child" -ne 0 ]; then
		kill -TERM "$child" 2>/dev/null || true
	fi
}
trap forward INT TERM

delay=1
while :; do
	"$BIN" "$@" &
	child=$!

	# A signal interrupts wait and makes it return >128. The child is still shutting down gracefully then,
	# so wait once more to get its real exit code.
	wait "$child"
	code=$?
	if [ "$code" -gt 128 ]; then
		wait "$child"
		code=$?
	fi
	child=0

	if [ "$stopping" -eq 1 ]; then
		echo "[artex] stopped"
		exit 0
	fi

	case "$code" in
		0)
			echo "[artex] exited normally"
			exit 0
			;;
		"$RESTART_CODE")
			# Update/rollback ready: after rerun artex completes the swap at startup (see selfupdate.Bootstrap).
			echo "[artex] restart requested to apply the new version..."
			delay=1
			;;
		*)
			echo "[artex] exited abnormally (code=$code), restarting in ${delay}s" >&2
			sleep "$delay"
			delay=$((delay * 2))
			[ "$delay" -gt "$MAX_DELAY" ] && delay=$MAX_DELAY
			;;
	esac
done
