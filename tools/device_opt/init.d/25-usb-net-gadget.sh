#!/bin/sh
# Opt-in USB-C CDC-ECM Ethernet autostart on boot (10.66.0.1/24, no default route).
# Enable with: touch /blackbox/opt/etc/enable_usb_net
# Runs detached so it adds 0 ms to the main boot sequence.

FLAG="/blackbox/opt/etc/enable_usb_net"
BIN="/blackbox/opt/bin/usb-net-gadget"
LOG="/tmp/usb_net_boot.log"

log() {
    echo "[$(date '+%F %T')] [25-usb-net] $*"
}

if [ ! -f "$FLAG" ]; then
    log "Disabled ($FLAG absent); leaving stock USB gadget untouched."
    exit 0
fi

if [ ! -x "$BIN" ]; then
    log "Missing $BIN; skipping."
    exit 0
fi

(
    i=0
    while [ ! -d /sys/kernel/config/usb_gadget ] && [ $i -lt 50 ]; do
        sleep 0.2
        i=$((i + 1))
    done
    "$BIN" start
) </dev/null >"$LOG" 2>&1 &

log "Dispatched $BIN start in background (log: $LOG)."
exit 0
