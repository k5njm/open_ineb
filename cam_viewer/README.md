# Beni Live 3-Camera, Depth & Perception HUD Viewer (`cam_viewer/`)

Zero-interference, read-only live viewer for all 3 onboard cameras, stereo BPU depth map, IMU attitude HUD, person/target bounding boxes, COCO pose skeleton, and hand/gesture landmarks over a single SSH connection.

## Architecture

1. **On Beni (`/tmp/beni_cam_stream`, statically linked `aarch64` C binary):**
   - Opens `/dev/shm/md_bus_v2__*` shared-memory rings and `/dev/mem` strictly **`O_RDONLY` / `PROT_READ`**.
   - Never consumes a message-bus subscriber slot, never takes locks, and touches zero persistent partitions (uploaded to `/tmp` RAM tmpfs on demand).
   - Streams framed binary packets over stdout through SSH:
     - **Front Gimbal Camera** (`/data/image/head_front_encoded`, A350 `SC532HS` 960×720 H.265 Annex-B)
     - **Stereo Left & Right Eyes** (`/data/percept/image_l` & `image_r`, X5 `SC035HGS` 640×480 global-shutter Y8 read via physical address in `/dev/mem`)
     - **Stereo Depth Map** (`/data/log/vae_depth_data`, 80×60 16-bit normalized depth)
     - **Live HUD Overlays (~20 Hz):**
       - Body & gimbal attitude (`/status/control/status`, `/data/camera/imu_data`)
       - Worldframe 6-DoF VIO/ESKF pose (`/data/robot/pose_worldframe`)
       - Person/target bounding boxes (`/data/tracking/target_data`)
       - 17-point COCO person skeleton (`/data/target/person_keypoints`)
       - Gesture labels, hand ROI boxes & 21-point hand landmarks (`/data/target/gesture`)
     - **System Telemetry (1 Hz):** Battery voltage/current/SOC/temp (`/data/pmu/data`), camera lux/EIS (`/status/camera/status`), and X5 CPU/DDR thermals.

2. **On Workstation (`server.py`):**
   - Decodes Front H.265 via local `ffmpeg` into low-latency MJPEG.
   - Encodes Left/Right Y8 and colorized Turbo Depth Map with `numpy` + `Pillow`.
   - Serves a live dark-mode web dashboard (`http://127.0.0.1:8765`) with toggleable HTML5 Canvas HUD overlays (artificial horizon pitch/roll ladder, heading tape, target bounding boxes, COCO pose skeleton, gesture badges & hand landmarks), per-camera snapshot endpoints (`/snap/<cam>.jpg`), and live JSON APIs (`/api/stats`, `/api/overlay`).

## Quick Start

### Prerequisites
- SSH root access to Beni (e.g. `ssh beni` via [Latchkey](https://github.com/a-bissell/Latchkey))
- Local `ffmpeg`, `python3`, `numpy`, `Pillow`
- `aarch64` static compiler (`gcc` on ARM64 Linux or `aarch64-linux-gnu-gcc` on x86_64)

### Build & Run
```bash
cd cam_viewer
make                                     # or: make CC=aarch64-linux-gnu-gcc on x86_64
python3 server.py --host beni --port 8765
```

Then open **http://127.0.0.1:8765**.

### Options
- `--host <ssh-host>` — SSH alias or `root@<ip>` (default: `beni`)
- `--port <port>` — Local HTTP port (default: `8765`)
- `--stereo-fps <0..30>` — Stereo L/R target FPS; set `0` to disable raw stereo over slow Wi-Fi (default: `10`)
- `--depth-fps <0..15>` — Stereo depth map target FPS (default: `5`)
- `--overlay-hz <1..60>` — IMU / bbox / pose / gesture overlay refresh rate (default: `20`)

> **Tip:** If X5 `md_camera` entered `[IDLE] no sensor` on a first-boot SSH keygen race, run `ssh beni 'mdctl.sh restart md_camera'` to bring both stereo eyes back to 30 fps.
