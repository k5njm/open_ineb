#!/bin/sh
# 40-eye-viz.sh — Start beni-eye-viz (auto 30 Hz music visualizer on Beni's 14 RGBW eye LEDs).
# Opt-in: only runs when /blackbox/opt/etc/enable_eye_viz exists.
# Activates automatically when md_audio detects room music in Ego Mode and smoothly
# cross-fades between Radial Beat Bloom, 3-Row Dual-Eye VU Meter, and BPM Comet Spinner.

FLAG="/blackbox/opt/etc/enable_eye_viz"
BIN="/blackbox/opt/bin/beni-eye-viz"
PIDFILE="/run/beni_eye_viz.pid"
LOG="/tmp/beni_eye_viz.log"

log() { echo "[40-eye-viz] $(date '+%H:%M:%S') $*"; }

if [ ! -f "$FLAG" ]; then
    log "Disabled (touch $FLAG to enable auto eye music visualizer)."
    exit 0
fi

if [ ! -x "$BIN" ]; then
    log "Binary not found at $BIN; skipping."
    exit 0
fi

if [ -f "$PIDFILE" ]; then
    OLD_PID="$(cat "$PIDFILE" 2>/dev/null || true)"
    if [ -n "$OLD_PID" ] && kill -0 "$OLD_PID" 2>/dev/null; then
        log "beni-eye-viz already running (pid=$OLD_PID)."
        exit 0
    fi
fi

"$BIN" --style auto --brightness 0.85 >> "$LOG" 2>&1 &
NEW_PID="$!"
echo "$NEW_PID" > "$PIDFILE"
log "Started beni-eye-viz (pid=$NEW_PID, log=$LOG)."
