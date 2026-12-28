# Beni (`LZ110` / `LZ100`) Hardware Reference

Community hardware reference compiled from official firmware analysis (`V26.10.28.04` – `V26.12.22.61`), live hardware inspection, calibration files, user manual specifications, and the [Part 1 physical teardown on beni.saphid.app](https://beni.saphid.app/). Items marked **TBD (Head Teardown Needed)** require opening the head enclosure once a unit's head PCB is photographed.

---

## 1. Identification, Regulatory & Physical Architecture

| Attribute | Value / Observation |
| :--- | :--- |
| **Manufacturer (Label)** | Shenzhen Archband Technology Co., Ltd. (`深圳市阿奇班德科技有限公司`, Nanshan, Shenzhen — matches the ALSA `archband-pdm-dai` codec string) |
| **FCC ID / ISED IC** | `2BXIE-LZA5211` / `34312-LZA5211` (`CAN ICES-003(B)/NMB-003(B)`); FCC internal photos confidential until `2027-03-20` |
| **Battery Pack (4S Li-ion)** | `14.4 V`, `2210 mAh`, `31.8 Wh` via 9-pin gold-plated blade connector in the rear torso bay; BMS `NB401` (`0x0A00`) |
| **Charge Input Rating** | `Max. 20 V === Max. 3 A` (60 W max) via USB-C port in battery bay (real-world `IP2369` PD draw ~45 W @ `20 V / 2.2 A`) or 2 spring-loaded chrome belly dock contacts |
| **Compute / Power Split** | **Head:** Main compute SoC (Horizon X5 + eMMC), A350 camera SoC, OV50H main camera, fan/cooling vents, side microSD slot (behind rubber flap), 4 top pogo pins, eye LEDs, mics & speaker.<br>**Torso (behind battery bay):** PMU / power & bus distribution hub (`L-HIP`, `L-KNEE`, `R-HIP`, `R-KNEE`, `GIM`, 9-pin battery blades, USB-C, metal-shielded high-speed neck link).<br>**Underside (Belly):** Front stereo camera bar (`SC035HGS` ×2), potted chassis IMU board (`PP00003.03`), and 2 chrome dock charging contacts. |

### Physical Teardown Notes (Part 1 — Body, PMU & Belly, via [beni.saphid.app](https://beni.saphid.app/))
- **Torso PMU Board:** Conformal-coated black PCB sitting directly behind the battery cradle, with **grey RTV silicone** locking every harness and FFC connector.
  - **Actuator headers:** `L-HIP`, `L-KNEE` (left edge) and `R-KNEE`, `R-HIP`, `GIM` (right edge), using 4-wire harnesses (red/black power + blue/green twisted 3 Mbps UART data). Wheel ESCs (`0x0202`) daisy-chain down each leg via the hip/knee bus (`/dev/ttyS3` left, `/dev/ttyS2` right). Heavy red/black dock/power wires solder at the bottom corners.
  - **Neck interconnect:** Metal-shielded high-speed connector at top-right (next to `GIM`) carrying power, USB 2.0 (to the battery-bay USB-C port), PMU/ESC UARTs, stereo camera link, and chassis IMU up through the neck to the head.
  - **Power passives & pads:** Two `R005` (`5 mΩ`) current-sense shunts, a 5-MLCC bulk capacitor bank, unpopulated 2×3 (center, under black cloth tape) and 3×3 (beside battery blades) solder footprints, and 4 exposed copper/gold thermal contact squares. No `TX/RX`, `SWD`, or eMMC test pads are labelled on the visible top side of the PMU.
- **Underside Belly (`04`–`06`):** Held by 6 perimeter Torx screws and 4 rubber feet, with 2 screws securing the chrome dock contacts (**`40.0 mm` center-to-center pitch**, per [`saphid/beni-lab`](https://github.com/saphid/beni-lab)) and a central recessed dock-alignment pocket.
  - **Front stereo camera bar (`-V2` PCB, silkscreen `...66435`):** Connects `L-CAM` / `CAM` (`SC035HGS` flexes marked `PF00...` / `LT26...`), a `YL240` 24 MHz SMD crystal, and an unpopulated QFN footprint; routes to the PMU via a wide black ribbed FFC (`PWR` marked at connector) on slotted/RTV-locked alignment mounts.
  - **Chassis IMU board (`PP00003.03`, date code `2633`):** Small 3-screw PCB with 2 precision locating pins (preserving Kalibr camera-to-IMU extrinsics), housing a single QFN IMU IC under clear potting, connected to the PMU via a narrower black ribbed FFC. No optical window exists in the belly shell beneath it.
- **Head Exterior & Disassembly Gotchas:**
  - **Side rubber flap:** Covers the **microSD card slot only** (adjacent to the head side cooling vents).
  - **Ears:** Unscrew from standard metal threaded inserts on both sides of the head (reusable mounting points for custom accessories).
  - **Rear head Torx screws:** Two Torx screws on the underside/rear of the head point straight at the torso and cannot be reached with a straight driver (requires an L-shaped T5/T6 key or tilting the unpowered neck).
  - **Battery-bay reassembly gotcha:** Two hidden screws beside the 9-pin battery blade connector (plus corner-ledge screws at the top of the bay) are concealed once the battery is inserted — check before closing the shell.

---

## 2. Compute, Storage, Power & Thermals

| Subsystem | Chip / Part | Details |
| :--- | :--- | :--- |
| **Primary Compute SoC (`0300`)** | **Horizon / D-Robotics Sunrise X5** | Octa-core ARM Cortex-A55 (`300–1800 MHz`) + 10 TOPS BPU (`500–1200 MHz`) + GC8000 GPU (`200–996 MHz`), ARM64 embedded Linux `6.1.83` (same SoC family as the [RDK-X5](https://www.waveshare.com/wiki/RDK-X5)) |
| **Primary Storage** | eMMC (~32 GB class) | Full A/B OTA layout (`boot`, `system`, `hbre`, `mondo` 1 GB × 2, plus ~17 GB `internal` media partition + `blackbox`) |
| **Secondary / Camera SoC (`0301`)** | **`lz110_a350` (A3 / `im,argosv3`)** | ARM64 Linux `6.6.17-rt23` (systemd) + Vision DSP + LPDDR5 + **ICM42670** camera IMU; 256 MB / 512 MB SPI-NAND (UBIFS, signature-authenticated SPL/OP-TEE boot); connected internally to X5 over **USB 3.0 (`35100000.usb3`)** as `usb0` (`192.168.123.1 ↔ .2`) + ADB (`3902:781b`) + NFS (`/mnt/internal` rw, `/private` ro). Power-controlled from X5 via GPIOs `498` (`vsys`), `362` (`power_key`), `467` (`ext_reset`), `466` (`boot_mode`). |
| **External USB-C Port** | **USB 2.0 HS (`35300000.usb2`)** | 480 Mbps dual-role (`device`/`host`), routed from X5 down through the neck to the battery bay. Stock gadget (`g_usb2`) exposes locked authorized-debug (`2e3c:1000`); rooted units can bind standard Linux ConfigFS gadgets (e.g. CDC-ECM Ethernet via `tools/device_opt/usb-net-gadget`). **USB-C PD charging quirk (`IP2369`):** `0500` PMU configures `IP2369` (`0x0504`) in `DRP` mode (reg `0x22`, exposing an `[i2cpt]` I²C passthrough). Plugging a USB-C PD charger in while Beni is **powered OFF** negotiates `20 V / ~2.2 A` (~41–45 W) and **holds 45 W even after powering ON**; plugging in while already ON falls back to `5 V` (~3–4 W) and stays at 3–4 W even after powering OFF until physically unplugged and re-plugged to trigger a fresh PD attach handshake. |
| **4 Head Pogo Pins** | **Switched-Power I2C (`/dev/i2c-0`)** | **Not USB.** Exposed as `payload_bus` (`payload_mcu` `0x66`, e.g. `TreatLauncher` `0x0900`), with `gpio399` (detect), `gpio401` (power enable), and `gpio402` (current limit). |
| **Power, Clocks & Cooling (X5 sysfs)** | Linux `cpufreq` / `devfreq` / `pwm` | CPU: `/sys/devices/system/cpu/cpufreq/policy0/` (`300–1800 MHz`) · BPU: `3a000000.bpu` (`500–1200 MHz`) · GPU: `3c000000.gc8000` (`200–996 MHz`) · DDR: `soc:ddrc-freq` (`266–4266 MHz`) · Thermals: `thermal_zone0` (DDR), `thermal_zone1` (CPU) · Head fan PWM: `/sys/class/pwm/pwmchip6/pwm2` (`period=50000`). See `tools/device_opt/desk-mode` and `tools/device_opt/beni-soc`. |

---

## 3. Cameras, Optics & Video Streams

### Main Camera (Head)
- **Image Sensor:** **OmniVision OV50H** — **1/1.3-inch 50 MP CMOS** (driven by the A3 camera SoC `0301`; same optical format class as DJI Osmo Action 4 / Action 5 Pro / O4 Air Unit Pro).
  - *Note:* X5 `mondo.img` also contains legacy/secondary **SmartSens SC532HS** (`mipi_rx: 0`, `i2c_bus: 4`) profiles for 4K60 / 4K30 DCG-HDR (`v2_sc532hs_*.json`).
- **Lens Specifications:** **155° FOV**, **f/2.8**, fixed-focus ultra-wide, shutter speed `1/8000 s` to frame-rate limit.
- **Live SHM H.265 Video Streams (`960×720`):**
  - `/dev/shm/md_bus_v2__data_image_head__front__encoded`: always-on **`10.0 fps`** preview ring (`cap=8`, full VPS/SPS/PPS/IDR `[32,33,34,19]` every 10 frames = 1.0 s GOP).
  - `/dev/shm/md_bus_v2__data_main_image__stream`: **`60 fps`** FPV stream (`cap=16`, active during FPV streaming; `u32` payload size at offset `82`, raw HEVC Annex-B bitstream starts at exact offset `mlen - s82 = 338`, MRF1 seq @ `+0x0c`, hardware `pts_ns` @ `+0x2a`).
  - *Ring header note (`V26.11` vs. `V26.12`):* `V26.11` `md_bus_v2` SHM rings use a fixed `0x180` header; `V26.12` (`fmt=6`) stores a dynamic header offset (`0x2c0`) as a `u32` at ring offset `0x38`.
- **Physical Construction & Repair Notes:**
  - The curved front optical element sits **exposed** inside a recessed rectangular black bezel (there is **no flat protective cover glass** in front of it).
  - **Lens Thread / Mount:** **TBD (Head Teardown Needed)** — Not stored in firmware. Needs caliper measurement to confirm whether the barrel is threaded (**M12×0.5**, **M14**, or **M16**) or UV-glued Active Alignment (AA), plus front-element OD, total barrel height, and 650 nm IR-cut filter placement.
  - **Likely Replacement Candidates (if threaded):** 1/1.3"-image-circle, 155° FOV, f/2.8 (~2.7–2.9 mm EFL) action-cam/FPV lenses (e.g. DJI O4 Air Unit Pro / Osmo Action 4/5 replacement lens barrels). Avoid standard 1/2.8" or 1/1.8" M12 lenses, which will heavily vignette on a 1/1.3" sensor.
  - **EIS / GDC Calibration:** Hardware distortion correction and EIS (`eis_config.json`, `distortion_mode: 3`) are tuned to the stock lens curve.

### Front Obstacle-Avoidance Stereo Cameras (Lower Front Belly, ×2)
- **Image Sensors:** **2× SmartSens SC035HGS** — `640×480` global-shutter stereo pair (`1/6"` format) mounted on the underside `-V2` stereo camera bar PCB with a `YL240` 24 MHz crystal.
- **Optics & Baseline:** Wide-angle fisheye (`equidistant` distortion model in `camchain-imucam.yaml`), **~60 mm** stereo baseline (`T_cn_cnm1` tx = `-0.06007 m`), factory-calibrated against the potted chassis IMU (`PP00003.03`) via Kalibr (`timeshift_cam_imu ≈ 4.45 ms`).
- **Repair Note:** Because stereo depth and visual-inertial odometry depend on factory intrinsics/extrinsics, replacing a stereo lens barrel or disturbing the slotted bar mounts requires refocusing and recalibration.

---

## 4. Microcontrollers, Actuators, Buses & Motion Control

| Module | Part ID | Bus / Interface | Notes |
| :--- | :--- | :--- | :--- |
| **PMU (Power Management Unit)** | `0x0500` | UART `/dev/ttyS6` (`460800`) | Onboard power & chassis PMU behind battery bay (`cms32c030` MCU running FreeRTOS `10.3.1`, per `saphid/beni-lab` firmware analysis) |
| **Charging Base UWB (`CB_UWB`)** | `0x0503` | UWB (external dock accessory) | Optional auto-docking charging base UWB module (`charging_base`) |
| **Left Leg ESCs (Hip / Knee / Wheel)** | `0x0200` / `0x0201` / `0x0202` | UART `/dev/ttyS3` (`3000000`) | 3× ARM Cortex-M motor ESCs (PMU headers `L-HIP`, `L-KNEE`) |
| **Right Leg ESCs (Hip / Knee / Wheel)** | `0x0200` / `0x0201` / `0x0202` | UART `/dev/ttyS2` (`3000000`) | 3× ARM Cortex-M motor ESCs (PMU headers `R-HIP`, `R-KNEE`) |
| **Gimbal ESC** | `0x023F` | UART `/dev/ttyS4` (`3000000`) | ARM Cortex-M camera tilt/gimbal ESC (PMU header `GIM`) |
| **Battery BMS (`NB401`)** | `0x0A00` | UART→I2C `0x16` via `/dev/ttyS6` | STM32 (`0x08000000`), 4S smart battery (`14.4 V / 2210 mAh / 31.8 Wh`) |
| **USB-C PD Charger Controller** | `0x0504` | I2C/PMU | **Injoinic IP2369** 4S 45 W USB-C PD controller (negotiates 20 V PD cleanly when plugged in while powered off) |
| **Motion Tracker RC (×4)** | `0x0701..0x0732` | UWB, relayed via Beni's UWB module on UART `/dev/ttyS7` (`921600`) | MKSemi UWB SoC (`07x1`) + small Cortex-M0 helper MCU (`07x2`); see [§5.1](#51-motion-tracker-uwb-link) |
| **Robot UWB Module** | — | UART `/dev/ttyS7` (`115200` link test) | MKSemi UWB SoC running `/md/etc/uwb_robot.bin`; reset via GPIO `422` |
| **UWB Treat Launcher** | `0x0900` | UWB + head pogo `payload_bus` | MKSemi UWB SoC (`UWB Treat Launcher run!`); first shipped in `V26.11.19.01` |
| **"Wireless Dongle" (LTE Modem)** | `0x0800` | External | **SIMCom SIM7600G-M11** global LTE modem firmware (RAR5 of `LE20B01V07SIM7600G-M11_OTA_CUS_MDJQR/`, 85 MB) |

### 4.1 Locomotion, RC Control & Choreographed Motion Wire Interfaces (Live-Verified)
- **Arbitrated Joystick Control — `/cmd/rc/joystick` (`56 B`, recommended):** Consumed by `md_function_v2`, which remains the single arbitrated ~50 Hz producer of `/cmd/control/ctrl_cmd` (preserving UWB 500 ms arbitration and safety without multi-producer twitching). Packed `u64` bitfield at offset `+0x30` (combining live disassembly with official `Mondo-Robotics/Beni-SDK` / `saphid/beni-lab` bit definitions):
  - `ch0[0..10]` forward (`0..2000`, ctr `1000`), `ch1[11..21]` yaw (`0..2000`, ctr `1000`, `<1000` = left), `ch2[22..32]` gimbal yaw, `ch3[33..38]` pitch (`0..62`, ctr `31`), `ch4[39..44]` roll (`0..62`, ctr `31`), `ch5[45..49]` height (`0..31`, ctr `16`), `b50` jump (`10`-frame hold, `0.42 s` cooldown; flips `9`-frame hold, `2.50 s` cooldown; firmware disables stunts below `25%` SOC), `b54..55` `max_speed` gear (`0`=soft, `1`=standard, `2`=sport), `b56..57` `nav_flag` (`0`=off, `1`=obstacle avoidance, `2`=auto-jump), `b58` `ispause`, `b59` `islock` (`0` = Stand / Active, `1` = Sit), `b60` `pitch_input_is_stick`, `b61` `third_person_mode`, `b62` `jump_mode` (`1` = standing long jump at `< 0.1 m/s`), `b63` `no_liveview`.
- **Low-Level Control Target — `/cmd/control/ctrl_cmd` (`144 B`):** `0x04` `source_id` (`0x309`), `0x08` `seq`, `0x10` & `0x78` `CLOCK_MONOTONIC` ns, `0x18` & `0x20` `CLOCK_REALTIME` ns, `0x2d` `horizontal_frame` (`0`), `0x68` `loco_profile` (`0` standing/manual), `0x6a` `target_state` (`0` = Released/Sit, `3` = Active/Stand).
  - *Inverted-pendulum balance note:* Commanding body `pitch_angle != 0` shifts the center of mass over the wheel axle and causes forward/backward wheel creep; in-place animations or dances should modulate `height`, `roll_angle`, `yaw_rate`, and `gimbal_pitch` while keeping body pitch near zero.
- **Choreographed Motions (`.mba`):** `/md/etc/motion_config.json` maps motion IDs (e.g. `0` idle, `101` wave/dance pool, `111` subject tracking/gaze, `203` head press, `1322`–`1327` `V26.12` holiday routines, and custom `9000`–`9999` via `tools/device_opt/beni-dance`) to `/md/etc/motions/<id>/*.mba`, triggered via `/cmd/motion/play_cmd` (`64 B`, `action=1` play / `action=0` global stop). Binary format: 16-byte header (`"MBA1"`, `u16 ver`, `u16 flags`, `u32 ulen`, `u32 clen`) + gzip payload containing motion keyframes and an RLE-encoded 14-pixel RGBW LED track (`[u32 total_frames][u32 rle_count][rle_count × 59 B]` where each entry is `[u8 repeat][u16 dur_ms][14 × 4 B RGBW]`) played over `/cmd/led/ctrl_oneway` by `md_function_v2`. See `beni-led retint-mba` and `tools/device_opt/beni-dance`.
- **Startup `MotorReset` & Neck Gimbal (`joint_gimy`) Diagnostic Note:** On `Disabled → MotorReset`, `md_control` runs `dual_force_reset` on both hip motors (`L1`/`R1`, normally `0.63–0.85 s`) while `ExecuteMotorReset` holds `joint_gimy` at `0.0 rad` using a raw hardcoded `JointPosVel_P_Controller` velocity gain (`kp_vel = 0.05f` at `V26.12` `md_control` offset `0x614c4`, separate from normal runtime `GimbalCtrl` / `gimbal_pid`). If a hard head knock introduces slight up/down mechanical play in the neck collar, that raw `0.05f` startup gain can excite a `~130 Hz` startup-only buzz that shakes the hip stall detectors and stretches `MotorReset` to `2.5–2.7 s` (while standing/walking remains normal). Inspect neck collar tightness first; softening `ExecuteMotorReset`'s gain (`0.05f → 0.015f`) restores clean `~0.7 s` homing without affecting runtime `GimbalCtrl`.
- **Chassis Power Button (`/data/key/event`):** Wired to the torso PMU (`0x0500`, `cms32c030`), which handles hard power/shutdown (`CMD#0507`) in hardware and publishes short-click events to `/dev/shm/md_bus_v2__data_key_event` (`source_id=0x05`, `key_id=1`, `rc_index=0xFF` distinguishing chassis presses from external UWB RC `0..3`, with ~0.85 s PMU click debounce and `u32` millisecond PMU timestamp). Long holds do not emit short-click events. See `tools/device_opt/beni-btn-daemon`.

---

## 5. Radios, Audio, Eye LEDs & Connectivity

- **Wi-Fi:** Dual-mode AP (`wlan1`, `192.168.7.1`, `dnsmasq`) and Station (`wlan0`) mode. Radio supports **simultaneous STA + SoftAP on the same channel** (`managed <= 1, AP <= 1, #channels <= 1`) using `/md/deps/hostapd/bin/hostapd` (note: strip `ht_capab=` when dynamically matching HT40- channels). Measured Wi-Fi 6 SSH throughput ~14 MB/s (`573.5 Mbps` PHY).
- **BLE & `MD-TS` E2E Transport Security:** Provisioning & status GATT service (`0000FFF0..FFF3`, `0100FFF0..FFF3`, framing `0x55 | len | flags | cmd | payload | crc8(poly=0x2F, init=0x99)`). App↔robot Zenoh sessions use `MD-TS` static-static **X25519 + SHA-256 transcript (`MD-TS-HS\0`) + HKDF-SHA256 (`MD-TS-KEY\0`) + AES-256-GCM (`MD-TS-AAD\0`)**; see [`saphid/beni-lab`](https://github.com/saphid/beni-lab/tree/main/firmware) for pure-Python BLE pairing & read-only E2E clients.
- **UWB:** Ultra-wideband localization paired with the Motion Tracker remote (`uwb_robot.bin`, `md_uwb_loc_config.json`).
- **Audio (`card 1: duplexaudio`):**
  - **Mic array (`hw:1,0` `archband-pdm-dai`, 6-ch 48 kHz `S24_3LE`):** 3 active PDM mics on channels `[0, 2, 4]` arranged in a 43 mm triangle for DOA sound-source localization (`ssl`), fed through **hardware-loopback WebRTC AEC3** (using `hw:1,1` capture `pcmC1D1c` AW88166 post-SKTune feedback) + Speex denoise. `md_audio` publishes continuous **16 kHz AEC-cancelled mono Opus** (20 ms / 128 kbps frames) into `/dev/shm/md_bus_v2__data_audio_capture__opus` (offset `128`, `u16` length at offset `96`).
  - **Speaker (`hw:1,1` **Awinic AW88166** smart PA, 48 kHz 2-ch `S32_LE`, 1 W 8 Ω MD20N):** Held directly by `md_audio` at runtime; play WAV files through live `md_audio` (keeping AEC3 intact) via `/cmd/audio/play_file_req` (`176 B`, `<5 ms` trigger via persistent `md_busmon`, or `/md/bin/test_audio_file_player play -p /tmp/<file>.wav` which sleeps ~1 s for DDS discovery — note `md_audio` enforces a path allowlist accepting `/tmp/` and `/md/` and rejecting `/blackbox/`!) or stream live 20 ms Opus via `/data/audio/playback_data` (`1032 B` C struct, auto-detects 8/16/24/48 kHz). In Desk Mode (`md_audio` stopped), direct ALSA playback requires **`S32_LE` 48 kHz stereo** (`aplay -q -D hw:1,1 -t raw -f S32_LE -r 48000 -c 2 <file.s32>`) with ~95 ms lead-in silence from a ready file (`S16_LE` or stalling a pipe before bytes arrive causes `aw883xx_device_start: pll check failed`).
- **Eye LEDs (14× SK6812 RGBW on `/dev/spidev5.0` @ 6.4 MHz, owned by `md_sys`):**
  - Two **2-3-2 hexagonal flower eyes** wired in a serpentine reverse-S (looking at Beni from the front):
    - **Viewer's Left Eye (`0..6`):** top `[6, 5]`, middle `[2, 3, 4]` (`3` = center), bottom `[1, 0]` (`0` = bottom-right).
    - **Viewer's Right Eye (`7..13`):** top `[13, 12]`, middle `[9, 10, 11]` (`10` = center), bottom `[8, 7]` (`7` = bottom-right).
    - True clockwise outer ring: `[6, 5, 4, 0, 1, 2]` and `[13, 12, 11, 7, 8, 9]`.
  - Pixel format: `uint32 = 0xRRGGBBWW` (`W` = warm white diode). Live per-pixel control via `/cmd/led/ctrl_oneway` (`112 B`), and native CSV animation playback (`/md/etc/led_*.csv`, 20 ms/frame) via `/cmd/led/effect_ctrl` (`176 B`, actions `0=play_csv`, `1=stop`, `2=pause`, `3=resume`, `4=heartbeat`). See `tools/device_opt/beni-led`.
- **LTE:** SIMCom SIM7600G-M11 modem firmware ships as module `0x0800`. It's unconfirmed whether the modem is internal or an optional accessory.

### 5.1 Motion Tracker UWB Link

The Motion Tracker talks to Beni **only over UWB, directly**. Neither the phone nor BLE is in the path. Both tracker images (`07x1`, `07x2`, release and `sisyphus` debug builds) contain no BLE/HCI/GATT strings.

```
buttons/power/vibration ─ M0 MCU (07x2) ─UART─┐
joystick (ADC) ───────────────────────────────┤
IMU (SPI) ────────────────────────────────────┤
                                     MKSemi UWB SoC (07x1)
                                              │  UWB: ranging + PDoA AoA + data frames
                                     Beni UWB module (uwb_robot.bin)
                                              │  UART /dev/ttyS7
                                     X5: md_uwb_loc, md_pose_estimate, md_* services
```

- **Tracker UWB SoC (`07x1`):** MKSemi SDK (`components/kernel/src/mk_*.c`, `drivers/mk_uart.c`).
  - Reads the joystick through its ADC (`[JOYSTICK] X=%lumV Y=%lumV`).
  - Owns the IMU over SPI (`IMU WHO_AM_I read failed`, `[IMU-Euler] Roll/Pitch/Yaw`).
  - Measures range and angle (`Peer %x, Distance %dcm, AoA Azimuth %d Elevation %d`).
  - Carries command frames (`RECV uwb V0 pkt cmd:%02X`, `UWB recv V1 ... cmd=%02X.%02X`).
  - Stores the paired robot in NVM and receives **wireless DFU over UWB** (`[OTA] DFU_ENTER`) — hardware-verified via `md_upgrade` flashing `0702` (`RC_MCU`, `order=1`, white/green LED) followed by `0701` (`RC_UWB`, `order=2`, yellow/green LED).
  - Bridges to the helper MCU over UART (`UART bridge mode ON (UART0`).
- **Helper MCU (`07x2`):** stripped Cortex-M0-class image (~15 KB) with initial SP `0x20000C00` (~3 KB SRAM, flash at `0x08000000`). Too small for a radio stack. It probably handles buttons, power, vibration and LEDs. The exact part is **TBD (Teardown Needed)**: PY32 / STM32G0-class.
- **Robot UWB module (`uwb_robot.bin`):**
  - Runs FiRa / custom ranging with PDoA (`PDoA ant space`, 4× delays/gains).
  - Uses slotted sessions for up to 4 bound trackers (`slots_per_round`, `bind table full`, `release slot dev_id:%u rc:%04X`).
  - Passes tracker data through to the X5 (`passthrough V1 no slot for dev_id`).
  - Link test: send `0x7A` on `/dev/ttyS7` @ `115200` and expect `A2 01 00 00 2E 30` (`test_uwb_link.sh`).
- **Pairing & Stowed Gating:**
  - Pairing is done between tracker and robot only: hold the tracker power button ~5 s, then Beni's battery button ~5 s (`[PAIR-RC] Offer OK: ROBOT=0x%04X`). Works before app activation.
  - Stock `rc_state_machine.c` drops handheld RC button actions while the robot is stowed (`FSM DISABLED: waiting for control_status chassis enable`), though raw key presses still publish on `/data/key/event`.
- **X5 processing:**
  - `md_uwb_loc` fuses raw UWB (`/data/uwb/data`: distance, azimuth, elevation, RSSI, antenna IQ, plus the tracker's accelerometer/gyro) with the camera IMU (`/data/camera/imu_data`) in a square-root fixed-lag factor graph (`lag_seconds = 0.12`).
  - It publishes `/data/target/pose_gimbalframe` at 50 Hz. Calibration comes from `/private/uwb/cali_result.json`.
  - Follow-me tracking (`eskf_debug_data.proto`) fuses this with YOLO detections, pose-based depth and re-ID recovery.
- **App-visible topics:** `/status/uwb/rc_status_list` (battery, charging, RSSI, SN suffix), `/status/rc/joystick_raw`, `/cmd/rc/joystick_calib_req`, `/cmd/rc/vibration_{get,set}_*`. Related protos: `rc_joystick_uwb`, `key_event`, `uwb_pair_status`, `uwb_conn_event`.

---

## 6. Community Teardown Status & Wish List (PRs Welcome!)

- [x] **Torso PMU & belly layout** — Documented in [Part 1 on beni.saphid.app](https://beni.saphid.app/) (`L-HIP`/`L-KNEE`/`R-HIP`/`R-KNEE`/`GIM` headers, 9-pin battery blades, shielded neck link, `-V2` stereo camera bar, potted `PP00003.03` chassis IMU, `2BXIE-LZA5211` label).
- [ ] **Head PCB teardown (Part 2):** Horizon X5 + eMMC + A350 mainboard photos, UART console / JTAG / SWD test-pad locations, and eye-bezel attachment method (screws vs. adhesive)
- [ ] **Underside of torso PMU PCB:** Confirm PMU MCU (`0x0500`) and `IP2369` (`0x0504`) part markings + any debug pads on the inner face
- [ ] Main camera (`OV50H`) lens mount type (threaded M12/M14/M16 vs. UV-glued AA), thread pitch, front-element OD, and barrel height
- [ ] Main camera FPC connector pinout & PCB markings
- [ ] Stereo camera (`SC035HGS`) lens thread & holder dimensions
- [ ] Exact Wi-Fi / BLE / UWB chipset part numbers from head PCB silkscreen (UWB is MKSemi per firmware SDK paths; confirm exact part)
- [ ] Motion Tracker helper MCU (`07x2`) part number and IMU part
- [ ] Whether the SIM7600G-M11 LTE modem (`0x0800`) is internal or an external accessory
