#!/bin/sh
# Detached boot hook runner invoked from /usr/hobot/bin/cam-service (hbre_a).
# Runs executable scripts in /blackbox/opt/init.d/[0-9][0-9]-*.sh in lexical order.
# Never exits fatally; all errors are logged to /tmp/opt_init.log.

PATH="/blackbox/opt/bin:/usr/hobot/bin:/md/bin:/sbin:/usr/sbin:/bin:/usr/bin"
export PATH

log() {
    echo "[$(date '+%F %T')] [runner] $*"
}

# Prevent double invocation if cam-service is restarted
LOCK="/tmp/opt_init_runner.lock"
if [ -f "$LOCK" ]; then
    log "Already ran this boot ($LOCK exists); skipping."
    exit 0
fi
date > "$LOCK" 2>/dev/null || true

log "Starting /blackbox/opt/init.d/ scripts..."
for script in /blackbox/opt/init.d/[0-9][0-9]-*.sh; do
    [ -x "$script" ] || continue
    log "Running $script ..."
    if "$script"; then
        log "Finished $script (rc=0)"
    else
        log "WARNING: $script exited with rc=$?"
    fi
done
log "All init.d scripts completed."
