# Beni Studio (`beni_studio/`)

Self-hosted, zero-dependency static `aarch64` web application designed to run directly on Beni from **`/blackbox/opt/bin/beni-studio`** over your local Wi-Fi LAN (or Beni's AP) — accessible from any laptop, tablet, phone, or Steam Deck browser without SSH.

## Features

1. **Live HUD (3 Cameras + Depth + Perception Overlays)**
   - **Front Gimbal (`960×720` H.265 → MJPEG via on-demand `ffmpeg`), Stereo Left & Right (`640×480` Y8 via `/dev/mem`), Stereo Depth (`80×60` Turbo colormap).**
   - Camera decoders and encoders run **strictly on-demand** while a browser tab is watching — 0% idle camera CPU when on other tabs or disconnected.
   - Supports both **`V26.11`** (`hdr=0x180`) and **`V26.12+`** (`hdr=0x2c0`, read dynamically from ring header offset `0x38`) `md_bus_v2` shared-memory rings, opened strictly `O_RDONLY / PROT_READ`.
   - Toggleable live HTML5 Canvas HUD: IMU artificial horizon & compass heading tape, Body vs. Gimbal R/P/Y, 6-DoF VIO world pose, live person/target bounding boxes, 17-point COCO skeleton, and gesture/hand21 landmarks.

2. **Web Remote Control**
   - Dual virtual joysticks (touch/mouse) + keyboard (`WASD` + `Q/E`) + **HTML5 Gamepad API**.
   - Explicit **ARM / DISARM**, big red **E-STOP / RELEASE**, posture (`Release`/`Stand`/`Crouch`/`Jump`), profile (`Chill`/`Normal`/`Sport`), height & body-lean sliders, and a **350 ms server-side deadman watchdog**.

3. **Blackbox Replay & Sortie Manager**
   - Browse all `/blackbox/log/sortie_*` sessions with metadata, size, HMS fault counts, and gesture frame counts.
   - Stream `.tar.gz` downloads on-the-fly, browse/download individual logs, delete old sorties, or clear stale `/blackbox/firmware` OTA cache.
   - **In-browser Sortie Replay:** Fast native scanner builds a seekable timeline from varint-delimited `topic_*.log` files with a 2D top-down VIO trajectory map, synchronized rectified left-eye JPEG thumbnails (`debug_rect_small_l`), 80×60 depth maps (`vae_data`), attitude/speed/target readouts, and HMS fault log.

4. **Media & Speaker Soundboard**
   - Gallery of `/mnt/internal/DCIM/100MONDO` (with instant `.thm` thumbnails and inline `.lrv` preview / full `.mp4` Range streaming), `/mnt/internal/audio`, and `/mnt/internal/uploads`.
   - Drag-and-drop multi-file upload directly to `/mnt/internal/`, delete (including companion `.lrv`/`.thm`/`.origin.json`), and click-to-play speaker soundboard for uploaded `.wav` files and built-in `EN-US` voice prompts.

5. **Eye LED Animation Studio**
   - Visual 14-LED SK6812 RGBW **2-3-2 hexagonal flower** faceplate (Viewer's Left `0..6`: top `[6,5]`, middle `[2,3,4]`, bottom `[1,0]`; Right `7..13` in lockstep; CW ring `[6,5,4,0,1,2]`) with click/drag live painting, L↔R mirroring, RGB + Warm White (`W`) sliders, and whole-animation Re-Tint.
   - Live hardware preview & playback via `/cmd/led/ctrl_oneway` (112-byte hex frames) and native `md_sys` CSV hot-reload via `/cmd/led/effect_ctrl` (176-byte frames + 1-frame `led_daily.csv` reload kick + `action=4` custom-CSV heartbeat).
   - Safe `/md/etc/led_*.csv` library with automatic `*_stock.csv` backup on first overwrite, write/delete protection on `*_stock.csv`, 1-click **Restore Stock**, timeline editor with RGBW tweening, and 9 hex-aware procedural animation generators (including Clockwise Spinner & Eyelid Blink).

## Build, Deploy & Run (On-Demand)

```bash
cd beni_studio
make test
make deploy            # cross-compiles static arm64 binary -> beni:/blackbox/opt/bin/beni-studio
```

Launch on-demand on Beni:
```bash
ssh beni '/blackbox/opt/bin/beni-studio --addr :8090'
```
Then open **`http://<beni-ip>:8090`** in any browser on your local network (e.g., `http://192.168.7.1:8090` on Beni's AP or your robot's LAN IP).
