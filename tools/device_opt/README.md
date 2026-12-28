# On-Device Utilities (`/blackbox/opt/`)

Hardware-verified, reversible utilities for a [Latchkey](https://github.com/a-bissell/Latchkey)-rooted `V26.11.19.01` Beni (`LZ110`). Everything installs into `/blackbox/opt/` (the persistent RW ext4 partition) with zero changes to `boot`, `system`, `vbmeta`, `mondo`, or Slot B.

## Contents

| File | Install Path on Beni | Purpose |
| :--- | :--- | :--- |
| [`beni-soc.c`](beni-soc.c) | `/blackbox/opt/bin/beni-soc` | Zero-dep C battery telemetry reader (`/dev/shm/md_bus_v2__data_pmu_data`), auto-detects both `V26.11` (`hdr=0x180`) and `V26.12` (`hdr=0x2c0`). |
| [`beni-led`](beni-led) | `/blackbox/opt/bin/beni-led` | Direct 14-pixel SK6812 RGBW eye LED controller (2-3-2 hex flower eyes: `solid`, `eyes`, `pulse`, `spin`, `scan`, `csv`, `retint`, `scale`, global `--brightness`, and `md_sys` `/cmd/led/effect_ctrl` with `DAILY` hot-reload kick). |
| [`beni-droid-voice`](beni-droid-voice) | `/blackbox/opt/bin/beni-droid-voice` | Zero-dep pure-Python Star Wars astromech voice synthesizer (24 styles incl. `wakeup`/`stretch`/`settle` × 3 personas; adapted from [saphid/beni-lab](https://github.com/saphid/beni-lab), MIT `Copyright (c) 2026 saphid and beni-lab contributors`). Plays directly through live `md_audio` via `test_audio_file_player` or exports WAV (`--out`). |
| [`beni-wakeup`](beni-wakeup) | `/blackbox/opt/bin/beni-wakeup` | Choreographed 50 Hz morning wake-up, tall stretch, and left/right side-lean routine over arbitrated `/cmd/rc/joystick` (`vel_x=0`, `pitch=0`) paired with `wakeup`/`stretch`/`settle` audio cues and battery SOC safety gate. |
| [`beni-btn-daemon`](beni-btn-daemon) | `/blackbox/opt/bin/beni-btn-daemon` | Power-button multi-tap mode switcher watching `/dev/shm/md_bus_v2__data_key_event` (`source_id=0x05`, `rc_index=0xFF`) with instant ascending C-major tap tones, optional custom voice announcements (`/blackbox/opt/share/voice/`), controlled sit on Desk Mode entry, and full wake-up stretch on exit: 2 taps toggle `beni-studio`, 3 taps toggle `desk-mode`, 1 tap untouched. |
| [`beni-gesture-follow`](beni-gesture-follow) | `/blackbox/opt/bin/beni-gesture-follow` | Ego-Mode full-body COCO-17 pose & interaction daemon (`/data/target/person__keypoints`): X-Arms → indoor Follow (`132`, `nav_level=2`, `max_speed <= 1.2 m/s`), Both-Hands-Up → Stop (`134`), Chest/Overhead Hand-Heart → stationary voice greeting with temporary KWS self-wake mute, and Head-Press-to-Stop (`203` → `action=0`) when a dance is playing. |
| [`beni-dance`](beni-dance) | `/blackbox/opt/bin/beni-dance` | Persistent custom `.mba` dance bundle manager (`/blackbox/opt/share/dances/<slug>/dance.json`), deterministic `9000–9999` motion registry, countertop safety guard for Head Press (`203`), Open Palm (`101`) pool cycling, and `list\|install\|remove\|sync\|pin\|play\|stop` CLI. |
| [`beni-eye-viz`](beni-eye-viz) | `/blackbox/opt/bin/beni-eye-viz` | Live 30 Hz music visualizer on Beni's 14 SK6812 RGBW eye LEDs driven by `md_audio`'s 50 Hz LSTM+DBN beat tracker (`/status/audio/rhythm`), smoothly cross-fading between Radial Beat Bloom, 3-Row Dual-Eye VU Meter, and BPM-Locked Comet Spinner. |
| [`a350-power`](a350-power) | `/blackbox/opt/bin/a350-power` | Standalone A350 camera SoC power control (`off\|on\|status`) via Mondo's exact `libmd_peripheral` GPIO sequence (`gpio498/362/467/466`). |
| [`desk-mode`](desk-mode) | `/blackbox/opt/bin/desk-mode` | Low-power SSH-accessible standby (`on [--deep]\|off\|status`). Drops heavy `/md` daemons, switches CPU/BPU/GPU/DDR to `powersave`, optionally powers off A350 (`--deep`). |
| [`join-wifi`](join-wifi) | `/blackbox/opt/bin/join-wifi` | Joins configured Wi-Fi STA on `wlan0` using `/blackbox/opt/etc/wifi.conf` (`0600`), with priority-ordered multi-SSID support (`WIFI_SSID` + optional `WIFI_SSID_2..5`). |
| [`usb-net-gadget`](usb-net-gadget) | `/blackbox/opt/bin/usb-net-gadget` | Opt-in USB-C CDC-ECM Ethernet (`10.66.0.1/24` + non-default-route DHCP via `dnsmasq`) on external USB-C (`35300000.usb`). Verifies sysfs UDC ownership so internal links are never touched. |
| [`boot-profile`](boot-profile) | `/blackbox/opt/bin/boot-profile` | Zero-dep boot timeline waterfall profiler (`/run/md_startup_timeline`, `/proc/<pid>/stat` start times, Wi-Fi `dmesg` milestones, and `/tmp/opt_init.log`). |
| [`v26-12-overlay`](v26-12-overlay) | `/blackbox/opt/bin/v26-12-overlay` | Fast single-boot parallel writable `/blackbox/overlays/v26_12_custom_md.img` + `/etc/version` manager (`mount-only\|start\|stop\|status [--no-net]`). |
| [`init.d/runner.sh`](init.d/runner.sh) | `/blackbox/opt/init.d/runner.sh` | Detached boot-hook dispatcher invoked from `hbre_a`. |
| [`init.d/10-v26-12-overlay.sh`](init.d/10-v26-12-overlay.sh) | `/blackbox/opt/init.d/10-v26-12-overlay.sh` | Fast single-boot `V26.12` overlay activator (gated by `/blackbox/overlays/enable_v26_12`). Pre-mounts `V26.12` at `S90cam-service` before `S98usb_host`/`S99md_app_startup.sh`, fans out all 20 autostart apps in parallel (`~9.3 s` uptime, SSH ready in `~15 s` uptime), defers if an OTA migration is pending, and auto-falls back to stock `V26.11` on error. |
| [`init.d/15-wakeup-stretch.sh`](init.d/15-wakeup-stretch.sh) | `/blackbox/opt/init.d/15-wakeup-stretch.sh` | Opt-in non-blocking auto-stand & morning stretch hook on boot (gated by `/blackbox/opt/etc/enable_auto_wakeup`). |
| [`init.d/20-net-sta-softap.sh`](init.d/20-net-sta-softap.sh) | `/blackbox/opt/init.d/20-net-sta-softap.sh` | Auto-joins configured Wi-Fi (`wlan0`) + launches channel-synced SoftAP (`wlan1` `192.168.7.1`) simultaneously, with post-settle guard and automatic fallback to standalone SoftAP when away from home. |
| [`init.d/25-usb-net-gadget.sh`](init.d/25-usb-net-gadget.sh) | `/blackbox/opt/init.d/25-usb-net-gadget.sh` | Opt-in non-blocking autostart for USB-C CDC-ECM Ethernet (`10.66.0.1/24`) on boot (gated by `/blackbox/opt/etc/enable_usb_net`). |
| [`init.d/30-btn-daemon.sh`](init.d/30-btn-daemon.sh) | `/blackbox/opt/init.d/30-btn-daemon.sh` | Autostarts `beni-btn-daemon` on boot for power-button double-tap (`beni-studio`) and triple-tap (`desk-mode`) control. |
| [`init.d/35-gesture-follow.sh`](init.d/35-gesture-follow.sh) | `/blackbox/opt/init.d/35-gesture-follow.sh` | Opt-in autostart for `beni-gesture-follow` (gated by `/blackbox/opt/etc/enable_gesture_follow`). |
| [`init.d/40-eye-viz.sh`](init.d/40-eye-viz.sh) | `/blackbox/opt/init.d/40-eye-viz.sh` | Opt-in autostart for `beni-eye-viz` auto-music eye visualizer (gated by `/blackbox/opt/etc/enable_eye_viz`). |

## Quick Install

1. **Compile `beni-soc` for `aarch64` Linux** (glibc `<= 2.35` or static):
   ```bash
   # On an aarch64 Linux host (or using aarch64-linux-gnu-gcc -static):
   gcc -O2 -static -o beni-soc tools/device_opt/beni-soc.c
   ```

2. **Copy utilities to Beni:**
   ```bash
   ssh beni 'mkdir -p /blackbox/opt/bin /blackbox/opt/etc /blackbox/opt/init.d /blackbox/overlays /blackbox/backups'
   scp beni-soc tools/device_opt/beni-led tools/device_opt/beni-droid-voice \
       tools/device_opt/a350-power tools/device_opt/desk-mode \
       tools/device_opt/join-wifi tools/device_opt/usb-net-gadget \
       tools/device_opt/v26-12-overlay beni:/blackbox/opt/bin/
   scp tools/device_opt/init.d/*.sh beni:/blackbox/opt/init.d/
   ssh beni 'chmod 755 /blackbox/opt/bin/* /blackbox/opt/init.d/*.sh'
   ```

3. **Create `/blackbox/opt/etc/wifi.conf` (`0600`) for auto-STA (with optional travel/backup SSIDs):**
   ```sh
   WIFI_SSID="YourHomeWiFi"
   WIFI_PSK="YourWiFiPassword"
   # Optional secondary/travel Wi-Fi (lower priority):
   WIFI_SSID_2="YourTravelWiFi"
   WIFI_PSK_2="YourTravelPassword"
   WIFI_COUNTRY="US"
   ```

4. **(Optional) Wire the 4-line non-blocking boot hook into `hbre_a`:**
   Back up Latchkey's `/usr/hobot/bin/cam-service` first, then add these 4 lines right before `exec /usr/hobot/bin/cam-service.real "$@"` (and remount `/usr/hobot` read-only immediately afterward!):
   ```sh
   if [ -x /blackbox/opt/init.d/runner.sh ]; then
     /blackbox/opt/init.d/runner.sh </dev/null >/tmp/opt_init.log 2>&1 &
   fi
   ```
   See [Custom Overlay & App Architecture](../../docs/custom_overlay_architecture.md) for the full slot strategy and recovery guarantees.
