# Beni `.mba` Motion Choreography Format (`MBA1`) & Local Simulation Notes

Binary specification for **Mondo Robotics Beni** (`LZ110`) choreographed motion files (`/md/etc/motions/<id>/*.mba`), verified directly against `V26.12` `md_function_v2` (`services/motion_playback/codec/decoder.rs`) and stock motion assets.

---

## 1. File Container (`MBA1` Header + Payload)

Every `.mba` file begins with a 16-byte little-endian header followed by either raw or gzip-compressed payload bytes:

| Offset | Size | Type | Field | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `0x00` | 4 | `char[4]` | `magic` | Always `"MBA1"` (`0x3141424D` LE) |
| `0x04` | 1 | `u8` | `version` | Supported versions `1..=4` (stock `V26.12` uses `2`) |
| `0x05` | 1 | `u8` | `flags` | Bit `0` (`0x01`): `1` = gzip-compressed payload, `0` = raw payload |
| `0x06` | 2 | `u16` | `reserved` | `0x0000` |
| `0x08` | 4 | `u32` | `uncompressed_len` | Exact byte length of decompressed payload |
| `0x0C` | 4 | `u32` | `compressed_len` | Byte length of payload following the 16-byte header (`len(file) - 16`) |
| `0x10` | `clen` | `bytes` | `payload` | Gzip stream (if `flags & 1`) or raw payload |

### Loader Limits (`md_function_v2`)
The `MotionPlayback` loader enforces upper bounds on decoded assets:
- **`max_uncompressed_len`:** `2,097,152` bytes (`2 MiB`) for standard motion playback (`64 MiB` in bulk/test paths)
- **`max_frames`:** `20,000` frames (`400 s` at `50 Hz`)
- **`max_name_len`:** `128` bytes UTF-8

---

## 2. Uncompressed Payload Layout

The decompressed payload contains four sequential sections with **zero trailing bytes**:

```text
[Payload Header] → [Motion Channels] → [14-Pixel RLE LED Track] → [Audio Trigger Tail]
```

### 2.1 Payload Header

| Offset | Size | Type | Field | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `0x00` | 2 | `u16` | `fps` | Playback rate in Hz (`50` = `20 ms`/frame) |
| `0x02` | 4 | `u32` | `frame_count` | Total number of motion frames |
| `0x06` | 4 | `u32` | `flags2` | Typically `0` (non-zero requires at least one non-zero LED frame duration) |
| `0x0A` | 2 | `u16` | `name_len` | UTF-8 byte length of motion name (`<= 128`) |
| `0x0C` | `name_len` | `utf8` | `name` | Human-readable choreography name |
| `0x0C + name_len` | 2 | `u16` | `channel_mask` | Bitmask of present motion channels (`bits 0..8`; `u8` in `version == 1`) |

*(Note: `version >= 3` adds a small extension field after `channel_mask`; `version == 2` goes straight into the motion channel streams.)*

---

## 3. Motion Channels (`channel_mask` Bits `0..8`)

Channels are encoded **channel-major** in ascending bit order (`0, 1, 2, 3, 4, 5, 6, 7, 8`) for every bit set in `channel_mask`. Any omitted channel retains its default frame value (`0.0`, except `height` which defaults to `16.0`).

| Bit | Mask | Axis / Meaning | Encoding | Default Scale | Typical Stock Range | Counter-Safe? |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `0` | `0x0001` | `vel_x` (forward/back linear velocity) | Float (delta-varint) | `10000` | `0.0` (omitted in dances) | **NO — keep OFF (`0`)** |
| `1` | `0x0002` | `body_yaw_rate` (in-place body spin) | Float (delta-varint) | `10000` | `-0.33 .. +0.33` | Yes if zero-net-integral |
| `2` | `0x0004` | `gimbal_yaw` (head turn left/right) | Float (delta-varint) | `10000` | `-0.25 .. +0.25` | Yes |
| `3` | `0x0008` | `gimbal_pitch` (head nod up/down) | Float (delta-varint) | `10000` | `-0.80 .. +0.80` | Yes |
| `4` | `0x0010` | `roll` (body side-to-side lean/sway) | Float (delta-varint) | `10000` | `-0.80 .. +0.80` | Yes |
| `5` | `0x0020` | `height` (`0..31` scale, neutral `16.0`) | Float (delta-varint) | `1000` | `10.0 .. 28.5` | Yes |
| `6` | `0x0040` | `jump` (trigger boolean) | Bit-packed `u8` | — | `0` or `1` | **NO — keep OFF on counters** |
| `7` | `0x0080` | `jump_height_m` (jump height in meters) | Float (delta-varint) | `10000` | `0.00 .. 0.15` | Only used with bit `6` |
| `8` | `0x0100` | `flip` / discrete action byte | Raw `u8[frame_count]` | — | `0` | **NO — keep OFF on counters** |

### Channel Encodings
1. **Float channels (`bits 0, 1, 2, 3, 4, 5, 7`):**
   - `u32 scale` (if `0`, falls back to `1000` for bit `5` and `10000` for all others)
   - `i32 first_val` — frame `0` quantized value (`frame[0] = first_val / scale`)
   - `frame_count - 1` unsigned LEB128 varints, each **zigzag-decoded** into a signed delta:
     ```python
     # Encode signed delta d -> unsigned u
     u = (d << 1) if d >= 0 else ((-d << 1) - 1)
     # Decode unsigned u -> signed delta d
     d = (u >> 1) ^ -(u & 1)
     acc += d
     value = acc / scale
     ```
2. **Bit-packed boolean channel (`bit 6`):**
   - `ceil(frame_count / 8)` bytes, LSB-first (`(buf[i >> 3] >> (i & 7)) & 1`).
3. **Raw byte channel (`bit 8`):**
   - `frame_count` raw `u8` bytes.

### Counter-Safety Guidelines
- Keep **`bit 0` (`vel_x`) OFF** and **`bit 6` (`jump`) OFF** for tabletop / counter-safe routines (e.g., `channel_mask = 0x003e` for `bits 1..5`, or `0x003c` for `bits 2..5`).
- Avoid sustained body pitch offsets (Beni is an inverted pendulum; pitch shifts center-of-mass over the wheel axle and causes wheel creep).
- Start and end every choreography cleanly at neutral (`height = 16.0`, all angles/rates `0.0`), and keep `sum(body_yaw_rate) == 0` so Beni finishes facing forward.

---

## 4. 14-Pixel RLE RGBW LED Track

Immediately following the last motion channel is the 14-pixel SK6812 RGBW eye animation track:

| Offset | Size | Type | Field | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `+0` | 4 | `u32` | `total_frames` | Must equal sum of all entry `repeat` counts (and `frame_count`) |
| `+4` | 4 | `u32` | `rle_count` | Number of 59-byte RLE entries |
| `+8` | `rle_count × 59` | `Entry[]` | `entries` | Each entry: `u8 repeat` (`1..255`), `u16 dur_ms` (e.g. `20`), `14 × [u8 R, u8 G, u8 B, u8 W]` |

### Eye Geometry Reference (Looking at Beni From the Front)
```text
  Viewer's Left Eye (0..6)        Viewer's Right Eye (7..13)
       [6]     [5]                     [13]     [12]
    [2]    [3]    [4]               [9]     [10]    [11]
       [1]     [0]                     [8]      [7]
```
- **Clockwise outer rings:** `[6, 5, 4, 0, 1, 2]` (left) and `[13, 12, 11, 7, 8, 9]` (right)
- **Center pupils:** `3` (left) and `10` (right)
- **Warm-white default:** `0x180600D0` (`R=0x18, G=0x06, B=0x00, W=0xD0`) — see [`tools/device_opt/beni-led`](../tools/device_opt/beni-led) for retinting existing `.mba` files.

---

## 5. Audio Trigger Tail & WAV Specs

Following the LED track is the audio trigger table:

| Offset | Size | Type | Field | Notes |
| :--- | :--- | :--- | :--- | :--- |
| `+0` | 2 | `u16` | `audio_count` | Number of audio entries (`0` or `1`) |
| per entry | 2 | `u16` | `path_len` | UTF-8 byte length of on-device WAV path |
| per entry | `path_len` | `utf8` | `audio_path` | e.g. `/md/etc/motion_audio_resource/<name>.wav` |
| per entry | 9 | `u8[9]` | `audio_flags` | Stock dances use `01 00 00 00 00 00 00 00 00` |

### On-Device WAV Format
- **Container / Codec:** RIFF WAVE, Microsoft PCM 16-bit signed little-endian (`S16_LE`)
- **Sample Rate / Channels:** **`48,000 Hz` mono** (matches stock `V26.12` assets like `beni_203_coin_rock_v4.wav`; `md_audio` also resamples stereo/other rates, but `48 kHz mono S16_LE` keeps file size compact and avoids resampling overhead)
- **Loudness:** Match RMS around `~0.15–0.17` (`-16 dBFS`, peak `<= 0.95`) so playback sits comfortably on Beni's 1 W AW88166 smart PA without clipping.

---

## 6. Tooling & Wiring on Device

Use [`tools/mba_tool.py`](../tools/mba_tool.py) to inspect, decode, encode, and round-trip verify `.mba` files locally:

```bash
python3 tools/mba_tool.py inspect path/to/dance.mba
python3 tools/mba_tool.py verify  path/to/dance.mba
python3 tools/mba_tool.py decode  path/to/dance.mba -o dance.json
python3 tools/mba_tool.py encode  dance.json -o custom_dance.mba
```

To wire a custom `.mba` on a writable `/md` overlay:
1. Copy the `.mba` into `/md/etc/motions/<motion_id>/` and its WAV into `/md/etc/motion_audio_resource/`.
2. Register it under the target `id` (e.g. `203` for head-press) in `/md/etc/motion_config.json` (keep a backup like `motion_config_stock.json`).
3. Restart `md_function_v2` (`/usr/bin/mdctl.sh restart md_function_v2`) and test in Ego Mode by publishing a 64-byte `/cmd/motion/play_cmd` packet.

---

## 7. Local Simulation & Software-in-the-Loop (SIL) Architecture Notes

Because Beni's primary compute SoC is **ARM64 Linux (`aarch64`)** and `md_function_v2` communicates over shared-memory topics (`/dev/shm/md_bus_v2__*`), local simulation on an `aarch64` Linux host (or cross-arch container) can be layered cleanly in three tiers:

1. **Tier 1 — 3D Kinematic Dance & Eye-LED Previewer (`tools/dance_sim/`):**
   - Run locally with zero external Python dependencies:
     ```bash
     python3 tools/dance_sim/server.py --mba path/to/dance.mba --wav path/to/audio.wav --open
     ```
   - Articulated 3D Beni (2-wheeled legs with dynamic height/roll IK, spinning wheels, gimbal pan/tilt head, and all 14 RGBW hex eye LEDs in exact 2-3-2 serpentine layout) synced to WAV audio at `50 Hz`, with counter-safety checks, a floor heading compass, ideal vs. yaw-lag heading drift modeling, manual pose sliders, and drag-and-drop `.mba`/`.wav` loading.
   - Exposes `POST /api/live` (polled at `50 Hz` in **SIL Live** mode) so external Python scripts or Tier 2 `md_bus_v2` bridges can drive the 3D robot in real time.
2. **Tier 2 — Native `md_function_v2` + `md_bus_v2` Software-in-the-Loop (SIL):**
   - Run the real `md_function_v2` binary inside an isolated rootfs (`bwrap`/container) backed by `/md/lib` and `/md/etc` (note `md_function_v2`'s built-in `RuntimeKind` `arm64`/`x86_sil` and `motion_viz_enabled` config hooks).
   - A lightweight mock hardware bridge injects synthetic `/status/control/status`, `/data/target/person_keypoints`, `/data/key/event`, and `/cmd/motion/play_cmd` onto `/dev/shm/md_bus_v2__*`, and forwards real `/cmd/control/ctrl_cmd`, `/cmd/led/ctrl_oneway`, and `/cmd/audio/play_file_req` outputs to the Tier 1 3D viewport and host audio.
   - Enables full offline testing of `motion_config.json`, `.mba` decoding/preemption, `EgoMode` transitions, and custom `open_ineb` daemons (`beni-gesture-follow`, `beni-btn-daemon`, `beni-wakeup`).
3. **Tier 3 — Physics-in-the-Loop Wheeled-Biped Simulation (MuJoCo):**
   - Model Beni's wheeled-biped kinematics and inertia from `/md/etc/pnc_config_p0.json` in MuJoCo to close the loop between `ctrl_cmd` and simulated IMU/wheel/leg dynamics — catching inverted-pendulum pitch creep, tip-over margins, and jump/landing stability before running on real hardware.
