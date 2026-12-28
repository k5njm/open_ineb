#!/bin/sh
# 35-gesture-follow.sh — Start beni-gesture-follow (Indoor X-Arms -> Follow Me).
# Opt-in: only runs when /blackbox/opt/etc/enable_gesture_follow exists.
# Strictly gated on Ego Mode (ego_active == 1) and enforces nav_level=2 (OA+Stairs)
# + indoor max_speed <= 1.2 m/s before sending /cmd/motion/play_cmd (132).

FLAG="/blackbox/opt/etc/enable_gesture_follow"
BIN="/blackbox/opt/bin/beni-gesture-follow"
PIDFILE="/run/beni_gesture_follow.pid"
LOG="/tmp/beni_gesture_follow.log"

log() { echo "[35-gesture-follow] $(date '+%H:%M:%S') $*"; }

if [ ! -f "$FLAG" ]; then
    log "Disabled (touch $FLAG to enable indoor X-arms -> Follow Me)."
    exit 0
fi

if [ ! -x "$BIN" ]; then
    log "Binary not found at $BIN; skipping."
    exit 0
fi

if [ -f "$PIDFILE" ]; then
    OLD_PID="$(cat "$PIDFILE" 2>/dev/null || true)"
    if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
        log "beni-gesture-follow already running (pid=$OLD_PID)."
        exit 0
    fi
fi

export LD_LIBRARY_PATH="/md/lib:/usr/hobot/lib:${LD_LIBRARY_PATH:-}"
"$BIN" --mode tail --nav-level 2 --max-speed 1.2 >> "$LOG" 2>&1 &
NEW_PID="$!"
echo "$NEW_PID" > "$PIDFILE"
log "Started beni-gesture-follow (pid=$NEW_PID, log=$LOG)."
