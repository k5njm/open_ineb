#!/bin/sh
# Fast single-boot V26.12 writable /md overlay activator with automatic fallback to stock V26.11.
# Enable:  touch /blackbox/overlays/enable_v26_12
# Disable: rm -f /blackbox/overlays/enable_v26_12
#
# Runs from S90cam-service BEFORE S98usb_host and S99md_app_startup.sh:
#   1. Immediately mounts V26.12 /md + /etc/version (~30 ms) so S98usb_host launches V26.12
#      md_usbd and stock S99md_app_startup.sh cleanly self-skips at lz100-mondo-check
#      (zero double-boot, zero wake-up/sit-down cycle!).
#   2. Launches V26.12 apps in PARALLEL mode (~8 s, matching stock boot speed).
#   3. Automatically falls back to stock V26.11 if mount or health check fails, or skips
#      entirely if an official OTA migration transaction is pending.

FLAG="/blackbox/overlays/enable_v26_12"
IMG="/blackbox/overlays/v26_12_custom_md.img"
MIGRATION_PENDING="/blackbox/upgrade/mondo-avb-migration.pending"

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

if [ -e "$MIGRATION_PENDING" ] || [ -L "$MIGRATION_PENDING" ]; then
    log "OTA migration pending ($MIGRATION_PENDING); deferring overlay and staying on stock V26.11."
    exit 0
fi

# Step 1: Pre-mount V26.12 immediately at S90cam-service (~30 ms) so S99md_app_startup.sh
# sees the loop mount in lz100-mondo-check and skips booting stock V26.11 apps completely.
log "Fast single-boot: pre-mounting V26.12 overlay before S99md_app_startup.sh..."
if ! /blackbox/opt/bin/v26-12-overlay mount-only; then
    log "ERROR: pre-mount failed; staying on stock V26.11."
    exit 1
fi

# Step 2: Let rcS finish S98usb_host + S99md_adb_guard.sh + S99md_app_startup.sh (which self-skips).
# Waiting briefly for md_usbd avoids racing S98usb_host.
i=0
while [ $i -lt 30 ]; do
    if pidof md_usbd >/dev/null 2>&1 && ! pgrep -f S99md_app_startup >/dev/null 2>&1; then
        break
    fi
    i=$((i + 1))
    sleep 0.1
done

# Step 3: Start V26.12 daemons in parallel (~8 s total) and verify health.
log "Launching V26.12 /md stack in parallel..."
if /blackbox/opt/bin/v26-12-overlay start --no-net; then
    sleep 2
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
