#!/bin/sh
# Opt-in V26.12 writable /md overlay activator with automatic fallback to stock V26.11.
# Enable:  touch /blackbox/overlays/enable_v26_12
# Disable: rm -f /blackbox/overlays/enable_v26_12

FLAG="/blackbox/overlays/enable_v26_12"
IMG="/blackbox/overlays/v26_12_custom_md.img"

log() {
    echo "[$(date '+%F %T')] [10-overlay] $*"
}

if [ ! -f "$FLAG" ]; then
    log "Toggle $FLAG not present; staying on stock rooted V26.11."
    exit 0
fi

if [ ! -f "$IMG" ]; then
    log "ERROR: $IMG missing; staying on stock rooted V26.11."
    exit 1
fi

# CRITICAL: Wait for S99ota_update_check.sh / lz100-mondo-check to pass on stock /dev/dm-1 first!
log "Waiting for /run/lz100-mondo-apps-ready before mounting V26.12 overlay..."
i=0
while [ $i -lt 45 ]; do
    if [ -f /run/lz100-mondo-apps-ready ]; then
        sleep 2
        break
    fi
    i=$((i + 1))
    sleep 1
done
if [ ! -f /run/lz100-mondo-apps-ready ]; then
    log "ERROR: timed out waiting for /run/lz100-mondo-apps-ready; staying on stock rooted V26.11."
    exit 1
fi

log "Activating V26.12 overlay..."
if /blackbox/opt/bin/v26-12-overlay start --no-net; then
    sleep 5
    RUNNING=$(/usr/bin/mdctl.sh status 2>/dev/null | grep -c "RUNNING" || true)
    if pidof md_sys >/dev/null 2>&1 && mount | grep -q "^/dev/loop.* on /md " && [ "${RUNNING:-0}" -ge 10 ]; then
        log "V26.12 overlay healthy (md_sys up, ${RUNNING} /md apps running)."
        exit 0
    fi
    log "ERROR: V26.12 health check failed (running=${RUNNING:-0}); auto-falling back to stock V26.11!"
else
    log "ERROR: v26-12-overlay start failed; auto-falling back to stock V26.11!"
fi

/blackbox/opt/bin/v26-12-overlay stop --no-net || true
exit 1
