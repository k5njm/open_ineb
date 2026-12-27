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
(
    # Brief settle so dizzy boot eyes play and md_control/md_function_v2 finish init
    sleep 3
    log "Running wake-up & stretch choreography..."
    if "$BIN" >> /tmp/beni_wakeup.log 2>&1; then
        log "Wake-up choreography finished cleanly."
    else
        log "Wake-up choreography exited rc=$? (see /tmp/beni_wakeup.log)"
    fi
) </dev/null >/dev/null 2>&1 &

exit 0
