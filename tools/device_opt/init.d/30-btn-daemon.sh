#!/bin/sh
# Start the power-button multi-tap mode switcher daemon (double-tap Studio, triple-tap Desk Mode).

BIN="/blackbox/opt/bin/beni-btn-daemon"
PIDFILE="/run/beni_btn_daemon.pid"

log() {
    echo "[$(date '+%F %T')] [30-btn] $*"
}

if [ ! -x "$BIN" ]; then
    log "Missing $BIN; skipping."
    exit 0
fi

if [ -f "$PIDFILE" ]; then
    OLD_PID=$(cat "$PIDFILE" 2>/dev/null || true)
    if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
        log "beni-btn-daemon already running (pid=$OLD_PID)."
        exit 0
    fi
fi

nohup "$BIN" >> /tmp/beni_btn_daemon.log 2>&1 </dev/null &
NEW_PID=$!
echo "$NEW_PID" > "$PIDFILE"
log "Started beni-btn-daemon (pid=$NEW_PID)."
exit 0
