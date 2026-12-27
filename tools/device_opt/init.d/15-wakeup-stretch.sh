#!/bin/sh
# Opt-in auto-stand & morning stretch choreography on boot (non-blocking).
# Enable:  touch /blackbox/opt/etc/enable_auto_wakeup
# Disable: rm -f /blackbox/opt/etc/enable_auto_wakeup

FLAG="/blackbox/opt/etc/enable_auto_wakeup"
BIN="/blackbox/opt/bin/beni-wakeup"

log() {
    echo "[$(date '+%F %T')] [15-wakeup] $*"
}

if [ ! -f "$FLAG" ]; then
    log "Toggle $FLAG not present; skipping auto-wakeup."
    exit 0
fi

if [ ! -x "$BIN" ]; then
    log "Missing $BIN; skipping auto-wakeup."
    exit 0
fi

# Run asynchronously so Wi-Fi/SoftAP (20-net) and SSH come up immediately with zero delay.
# beni-wakeup waits deterministically for md_function_v2's 50 Hz ctrl_cmd loop (seq >= 35)
# after all ONNX/MNN policies finish loading.
(
    sleep 1
    log "Waiting for control loop & running wake-up stretch choreography..."
    if "$BIN" --wait 25 >> /tmp/beni_wakeup.log 2>&1; then
        log "Wake-up choreography finished cleanly."
    else
        log "Wake-up choreography exited rc=$? (see /tmp/beni_wakeup.log)"
    fi
) </dev/null >/dev/null 2>&1 &

exit 0
