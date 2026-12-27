#!/bin/sh
# Auto-join home Wi-Fi STA on wlan0 + channel-synced Beni SoftAP on wlan1 (192.168.7.1).
# Runs AFTER final md_sys startup (e.g. 10-v26-12-overlay.sh) so md_sys Wi-Fi init
# never clobbers wlan0. Away-from-home safe: restores standalone SoftAP on wlan1 if
# home Wi-Fi DHCP does not succeed within 18s.

log() {
    echo "[$(date '+%F %T')] [20-net] $*"
}

sync_softap_to_sta() {
    CH=$(iw dev wlan0 info 2>/dev/null | awk '/channel/{print $2; exit}')
    [ -n "$CH" ] || return 1
    SRC="/tmp/hostapd.orig.conf"
    [ -f "$SRC" ] || SRC="/tmp/hostapd.conf"
    [ -f "$SRC" ] || return 1

    if [ "$CH" -gt 14 ] 2>/dev/null; then
        HW_MODE="a"
    else
        HW_MODE="g"
    fi

    # Strip ht_capab so hostapd never fails on HT40- channels (e.g. 40, 48, 153, 161)
    (
        umask 077
        rm -f /tmp/hostapd_sync.conf
        grep -v '^ht_capab=' "$SRC" \
            | sed -e "s/^channel=.*/channel=${CH}/" -e "s/^hw_mode=.*/hw_mode=${HW_MODE}/" \
            > /tmp/hostapd_sync.conf
    )
    chmod 600 /tmp/hostapd_sync.conf

    killall hostapd 2>/dev/null || true
    sleep 0.2
    ip addr add 192.168.7.1/24 dev wlan1 2>/dev/null || true
    ip link set wlan1 up 2>/dev/null || true
    if [ -x /md/deps/hostapd/bin/hostapd ]; then
        /md/deps/hostapd/bin/hostapd -B /tmp/hostapd_sync.conf >/tmp/hostapd_sync.log 2>&1 || true
    fi
    log "Synced wlan1 SoftAP to channel ${CH} (hw_mode=${HW_MODE})"
}

restore_standalone_softap() {
    log "Home Wi-Fi unreachable — falling back to standalone SoftAP on wlan1"
    killall wpa_supplicant udhcpc 2>/dev/null || true
    ip link set wlan0 down 2>/dev/null || true
    SRC="/tmp/hostapd.orig.conf"
    [ -f "$SRC" ] || SRC="/tmp/hostapd.conf"
    ip addr add 192.168.7.1/24 dev wlan1 2>/dev/null || true
    ip link set wlan1 up 2>/dev/null || true
    if [ -f "$SRC" ] && [ -x /md/deps/hostapd/bin/hostapd ]; then
        killall hostapd 2>/dev/null || true
        sleep 1
        /md/deps/hostapd/bin/hostapd -B "$SRC" >/dev/null 2>&1 || true
    fi
}

connect_home_wifi() {
    if [ ! -x /blackbox/opt/bin/join-wifi ] || [ ! -f /blackbox/opt/etc/wifi.conf ]; then
        log "No /blackbox/opt/etc/wifi.conf configured; leaving stock SoftAP untouched."
        return 2
    fi
    log "Joining configured home Wi-Fi on wlan0..."
    /blackbox/opt/bin/join-wifi >/tmp/join_wifi_boot.log 2>&1 || true
    j=0
    GOT_IP=""
    while [ $j -lt 90 ]; do
        GOT_IP=$(ip -4 addr show wlan0 2>/dev/null | awk '/inet /{print $2; exit}')
        [ -n "$GOT_IP" ] && break
        j=$((j + 1))
        sleep 0.2
    done
    if [ -n "$GOT_IP" ]; then
        log "Connected to home Wi-Fi: wlan0=${GOT_IP}"
        sync_softap_to_sta || true
        return 0
    fi
    return 1
}

# Wait for md_sys to finish its Wi-Fi/SoftAP init (up to 30s, 0.2s poll)
i=0
while [ $i -lt 150 ]; do
    if [ -s /tmp/hostapd.conf ] && pidof hostapd >/dev/null 2>&1 && pidof md_sys >/dev/null 2>&1; then
        sleep 0.3
        break
    fi
    i=$((i + 1))
    sleep 0.2
done

if [ -f /tmp/hostapd.conf ]; then
    (
        umask 077
        rm -f /tmp/hostapd.orig.conf
        cp /tmp/hostapd.conf /tmp/hostapd.orig.conf
    )
    chmod 600 /tmp/hostapd.orig.conf
fi

connect_home_wifi
RC=$?
if [ "$RC" -eq 0 ]; then
    # Guard against a late md_sys Wi-Fi reset within the next 8s
    sleep 8
    if ! ip -4 addr show wlan0 2>/dev/null | grep -q "inet "; then
        log "Detected late wlan0 bounce by md_sys — re-joining home Wi-Fi once..."
        connect_home_wifi || restore_standalone_softap
    elif ! pidof hostapd >/dev/null 2>&1; then
        log "hostapd not running after settle — re-syncing wlan1 SoftAP..."
        sync_softap_to_sta || true
    else
        log "Home Wi-Fi + SoftAP stable after settle check."
    fi
elif [ "$RC" -eq 1 ]; then
    restore_standalone_softap
fi
exit 0
