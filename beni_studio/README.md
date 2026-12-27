# Beni Studio (`beni_studio/`)

Self-hosted, zero-dependency static `aarch64` web application designed to run directly on Beni from **`/blackbox/opt/bin/beni-studio`** over your local Wi-Fi LAN (or Beni's AP) — accessible from any laptop, tablet, phone, or Steam Deck browser without SSH.

## Features

1. **Live HUD (3 Cameras + Depth + Perception Overlays)**
   - **Front Gimbal (`960×720` zero-transcode WebCodecs HEVC over WebSocket `/ws/front/hevc` at up to 60 fps with 0% X5 decode CPU + automatic low-latency `-threads 1` MJPEG fallback), Stereo Left & Right (`640×480` Y8 via `/dev/mem`), Stereo Depth (`80×60` Turbo colormap).**
   - Camera decoders and encoders run **strictly on-demand** while a browser tab is watching — 0% idle camera CPU when on other tabs, paused, in Standby UI, or disconnected.
   - Supports both **`V26.11`** (`hdr=0x180`) and **`V26.12+`** (`hdr=0x2c0`, read dynamically from ring header offset `0x38`) `md_bus_v2` shared-memory rings, opened strictly `O_RDONLY / PROT_READ`.
   - Toggleable live HTML5 Canvas HUD: IMU artificial horizon & compass heading tape, Body vs. Gimbal R/P/Y, 6-DoF VIO world pose, live person/target bounding boxes, 17-point COCO skeleton, and gesture/hand21 landmarks.

2. **Web Remote Control**
   - Dual virtual joysticks (touch/mouse) + keyboard (`WASD` + `Q/E`/Arrows) + **HTML5 Gamepad API**.
   - Routes at 50 Hz through `md_function_v2`'s native `/cmd/rc/joystick` input with official Beni-SDK upper bits (`b54..55` `max_speed`: `0=Soft/1=Standard/2=Sport`, `b56..57` `nav_flag`: `0=Off/1=Obstacle Avoid/2=Auto-Jump`, `b62` `jump_mode` standing long jump `<0.1 m/s`, and 10-frame jump hold / 0.42 s cooldown) so `md_function_v2` remains the single arbitrated producer of `/cmd/control/ctrl_cmd`.
   - Explicit **ARM / DISARM**, big red **E-STOP / RELEASE**, posture (`Stand`/`Sit`/`Crouch Low`/`Jump`/`Long Jump`), speed & nav mode toggles, height & body-lean sliders, and a **350 ms server-side deadman watchdog**.

3. **Blackbox Replay & Sortie Manager**
   - Browse all `/blackbox/log/sortie_*` sessions with metadata, size, HMS fault counts, and gesture frame counts.
   - Stream `.tar.gz` downloads on-the-fly, browse/download individual logs, delete old sorties, or clear stale `/blackbox/firmware` OTA cache.
   - **In-browser Sortie Replay:** Fast native scanner builds a seekable timeline from varint-delimited `topic_*.log` files with a 2D top-down VIO trajectory map, synchronized rectified left-eye JPEG thumbnails (`debug_rect_small_l`), 80×60 depth maps (`vae_data`), attitude/speed/target readouts, and HMS fault log.

4. **Media, Star Wars Droid Synth & Speaker Soundboard**
   - **Star Wars Astromech Synth Soundboard:** Pure-Go 24 kHz mono WAV synthesizer (adapted from `saphid/beni-lab`, MIT) with 3 personas (`Astromech / R2`, `BD-1`, `Chopper`), 21 expressive styles (`affirmative`, `happy`, `excited`, `curious`, `playful`, `giggle`, `alert`, `sad`, `sleepy`, `smug`, `indignant`, `grumble`, `purr`, `greet`, `negative`, `fanfare`, etc.), volume control, browser preview, and direct playback on Beni via `/md/bin/test_audio_file_player`.
   - Gallery of `/mnt/internal/DCIM/100MONDO` (with instant `.thm` thumbnails and inline `.lrv` preview / full `.mp4` Range streaming), `/mnt/internal/audio`, and `/mnt/internal/uploads`.
   - Drag-and-drop multi-file upload directly to `/mnt/internal/`, delete (including companion `.lrv`/`.thm`/`.origin.json`), and click-to-play speaker soundboard for uploaded `.wav` files and built-in `EN-US` voice prompts.

5. **Eye LED Animation Studio & Auto Room-Light Dimming**
   - Visual 14-LED SK6812 RGBW **2-3-2 hexagonal flower** faceplate (Viewer's Left `0..6`: top `[6,5]`, middle `[2,3,4]`, bottom `[1,0]`; Right `7..13` in lockstep; CW ring `[6,5,4,0,1,2]`) with click/drag live painting, L↔R mirroring, RGB + Warm White (`W`) sliders, and whole-animation Re-Tint.
   - **Auto Room-Light Eye Dimming + Manual Brightness Slider:** Samples trimmed-mean room luminance (10–90th percentile) from live front camera frames and smoothly maps `0..255` → `10%..95%` eye brightness (or live manual `0%..100%` override, including dimmed `led_daily.csv` idle eyes).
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
ssh beni '/blackbox/opt/bin/beni-studio --addr :8090 --tls-addr :8443'
```
Then open **`https://<beni-ip>:8443`** for zero-transcode hardware WebCodecs (self-signed local cert) or **`http://<beni-ip>:8090`** for low-latency MJPEG in any browser on your local network (e.g., `192.168.7.1` on Beni's AP or your robot's LAN IP).

## Attribution & Third-Party Notices

- **Star Wars Astromech Synth (`droid_voice.go`) & Auto Room-Light Eye Dimming (`eye_lighting.go`)** are ported to pure Go from [`saphid/beni-lab`](https://github.com/saphid/beni-lab) (`beni-droid/src/beni_droid/{droid_voice,eye_lighting}.py`), licensed under the MIT License:
  > **MIT License — Copyright (c) 2026 saphid and beni-lab contributors**
  >
  > Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions: The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
- **Web RC `RcJoystick` upper bits & stunt hold/cooldown semantics** follow the official [`Mondo-Robotics/Beni-SDK`](https://github.com/Mondo-Robotics/Beni-SDK) protocol specification.
