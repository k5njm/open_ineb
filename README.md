# open_ineb

Open-source companion apps, on-device tools, and community research for the **Mondo Robotics Beni** (`LZ100` / `LZ110`) camera robot — built by hardware owners who want local control, transparency, and customizability without cloud lock-in.

> **Disclaimer:** Independent, unofficial community project. This repository does not distribute proprietary firmware, APKs, or copyrighted manuals.

---

## ⚠️ STOP — Firmware Warning (Read Before Updating!)

**Do NOT accept official firmware update `V26.12.22.61` or newer** if you want to root or customize your Beni:

- **`V26.12.22.61+` is a permanent one-way lockdown.** Flashing its main X5 update (`0300`) **permanently blows hardware anti-rollback fuses** (`0 → 1`), locks `/md` behind U-Boot `dm-verity`, and locks down SSH/ADB. Once installed, you cannot downgrade back to `V26.11`.
- **The sweet spot is `V26.11.19.01`.** It keeps your fuses unblown (`0 / 0`), has reliable A/B slot auto-rollback if anything goes wrong, and supports safe owner root via **[Latchkey](https://github.com/a-bissell/Latchkey)**.
- **Want `V26.12`'s new features without locking your robot?** Rooted `V26.11.19.01` owners can run `V26.12`'s userland reversibly from a writable overlay on `/blackbox` and update peripherals safely—zero fuses burned and an untouched stock Slot B fallback. See [Reversible `/blackbox` Overlay Architecture](docs/custom_overlay_architecture.md) and [Technical Firmware Changelog](docs/firmware_changelog.md).

Before accepting *any* official OTA, back up your firmware with [`tools/fetch_ota.py`](tools/fetch_ota.py) and inspect new releases with [`tools/fw_safety.py`](tools/fw_safety.py).

---

## What's Inside Beni (Hardware Overview)

Beni packs a surprisingly capable robotics computer into a compact body:

- **Dual-SoC Compute:** Horizon **X5** (`aarch64` Linux + BPU neural accelerator for vision, SLAM/VIO, and locomotion) paired with an **A350 / A3** companion chip and dedicated motor ESCs.
- **Vision & Perception:** Front gimbal main camera (`SC532HS` / `OV50H`), forward stereo camera pair (`SC035HGS`) feeding a real-time BPU depth map, plus an onboard 6-axis IMU.
- **Expressive I/O:** **14× SK6812 RGBW** eye LEDs (7 per eye in a 2-3-2 hex layout), onboard speaker & acoustic-echo-canceling mic array, and UWB radio (for the handheld controller, motion tracker, and treat launcher).
- **Connectivity & Power:** Dual-band Wi-Fi (can run Home Wi-Fi STA + SoftAP simultaneously) and a dual-role USB-C port (supports 45 W USB-C PD charging when plugged in while powered off, plus plug-and-play USB-C Ethernet on rooted units).

For full chipsets, buses, partitions, and sensor details, see the [Hardware Reference](docs/hardware.md) and [X5 Linux OS & Services](docs/x5_os_and_services.md).

---

## Features & Tools We've Built

- **[Beni Studio (`beni_studio/`)](beni_studio/README.md)** — Self-hosted web app running directly on Beni (`:8090`) as a single static Go binary. Open a browser on your LAN for:
  - **Live 3-Camera + Depth + AI Perception HUD** (zero-transcode WebCodecs HEVC + low-latency MJPEG, IMU attitude horizon, VIO pose, person/pose/hand overlays)
  - **Web Remote Control** (virtual touch sticks, WASD, HTML5 gamepads, 350 ms safety deadman)
  - **Eye LED Animation Studio** (live 20 Hz RGBW eye painting, procedural animation presets, stock-safe CSV save/restore)
  - **Blackbox Sortie Replay** & **Media Gallery** (browse/download captures + speaker soundboard)
- **[Native Steam Deck FPV Controller (`deck_controller/`)](docs/steam_deck_controller.md)** — 1280×800 FPV cockpit for Steam Deck / desktop with live video, gamepad + back-paddle driving, offline **Beni Voice TTS** + on-screen keyboard, local media gallery, and a built-in `--mock` simulator.
- **[Community Custom Dances (`dances/`)](dances/README.md)** — 8 ready-to-install `MBA1` dance choreographies (`9001–9008`: Mexican Hat Dance, Disco, Robot Pop & Lock, Cantina Band, Irish Jig, Let's Twist Again, We Will Rock You, and Tequila Fiesta) with 14-pixel RGBW eye animations and `dance.json` manifests (BYO 48 kHz WAV audio; zero copyrighted audio distributed).
- **[On-Device Toolkit, Custom Dances & Reversible Overlays (`tools/device_opt/`)](tools/device_opt/README.md)** — Drop-in utilities for `/blackbox/opt/` including `v26-12-overlay` (fast single-boot reversible `V26.12` userland on `V26.11`), `beni-dance` (custom `.mba` dance bundle manager, `9000–9999` registry, counter-safe Head Press & Open Palm pools), `beni-gesture-follow` (indoor X-Arms Follow, Hand-Heart greeting, and Head-Press-to-Stop), `beni-eye-viz` (30 Hz beat-reactive RGBW eye visualizer), `beni-btn-daemon` (multi-tap power-button switcher), `beni-wakeup` (morning stretch), `beni-led`, `beni-droid-voice`, `desk-mode`, `join-wifi`, `usb-net-gadget`, `beni-soc`, and `a350-power`.
- **[Firmware Backup, Safety & Local OTA Tools (`tools/`)](docs/safe_custom_firmware_guide.md)** — Archive official firmware ([`fetch_ota.py`](tools/fetch_ota.py)), check AVB/anti-rollback safety before flashing ([`fw_safety.py`](tools/fw_safety.py)), build safe peripheral-only OTA packages ([`build_peripheral_ota.py`](tools/build_peripheral_ota.py)), and push local OTAs without the mobile app ([`ota_client.py`](tools/ota_client.py)).

---

## Rooting & Getting Started

For hardware-verified owner root on **`V26.11.19.01`**, use **[a-bissell/Latchkey](https://github.com/a-bissell/Latchkey)** *(formerly `BeniBust`)*, which installs SSH via the unsigned `hbre` partition while keeping your stock Slot B untouched as an automatic rollback safety net.

> **💡 Tip — Use an AI Agent as Your Co-Pilot (Gemini Neon+ Recommended):**
> Rooting embedded A/B Linux hardware involves partition slots, checksums, and anti-rollback flags where a single typo can be costly. We strongly recommend pointing a capable AI coding agent (**Gemini Neon or newer recommended**) at this repo and `docs/` while you work—let it verify your current firmware version, inspect packages with `tools/fw_safety.py`, confirm your A/B slot state, and double-check every command before anything writes to flash.

Start with these three guides under [`docs/`](docs/):
1. **[Boot Verification Audit & Safe Firmware Guide](docs/safe_custom_firmware_guide.md)** — What's safe to touch, partition risk matrix, and the Latchkey root workflow.
2. **[Reversible `/blackbox` Overlay & Peripheral Architecture](docs/custom_overlay_architecture.md)** — How to layer `V26.12` features, custom apps, and boot hooks cleanly without burning eFuses.
3. **[Technical Firmware Changelog](docs/firmware_changelog.md)** — Binary-verified breakdown of `V26.09` through `V26.12` (what changed and what locks down).

---

## Deep-Dive Documentation (`docs/`)

| Guide | What It Covers |
|---|---|
| [Hardware Reference](docs/hardware.md) | SoCs, optics/cameras, MCUs, USB-C PD quirk, RGBW LEDs, AEC audio, and buses |
| [Behaviors & Interactions](docs/behaviors.md) | Stock Ego Mode, physical detectors, HaGRID BPU gestures, wake word (`"Beni"`) & Vosk voice commands, Follow safety (`nav_level`), custom dances (`beni-dance`), and `open_ineb` behaviors |
| [`.mba` Motion Format (`MBA1`) & Local Sim](docs/mba_format.md) | Binary `MBA1` choreography spec, channel mask bits, RLE RGBW LED track, WAV specs, and SIL architecture notes |
| [X5 Linux OS & Services](docs/x5_os_and_services.md) | On-robot daemons, Iceoryx2/FastDDS topics, AI models, and USB gadget setup |
| [System & Protocol Architecture](docs/architecture.md) | BLE `ProtocolV0`, local HTTP APIs, UCP + Zenoh transport, and OTA overview |
| [UCP + Zenoh-over-UCP Protocol](docs/ucp_zenoh_protocol.md) | Byte-level UCP (`:9007`), `mdZenohOverUcp`, Zenoh Protobufs, and TUS upload |
| [Firmware & Hardware Architecture](docs/firmware_architecture.md) | Dual-SoC (`X5` + `A3`) and multi-MCU firmware breakdown |
| [Firmware OTA API Spec](docs/ota_api.md) | Cloud OTA endpoints and JSON schemas |
| [Awesome Beni](docs/awesome_beni.md) | Official Mondo open-source repos, community links, and 3D-printable parts |

---

## Credits & Acknowledgments

- **[saphid/beni-lab](https://github.com/saphid/beni-lab)** & **[beni.saphid.app](https://beni.saphid.app/)** *(MIT — `Copyright (c) 2026 saphid and beni-lab contributors`)* — Huge thanks to [@saphid](https://github.com/saphid) for the Part 1 physical teardown photos, 62-build firmware & `MD-TS` transport-security research, the **Star Wars astromech procedural voice synthesizer** (`droid_voice.py`, adapted into `beni_studio/droid_voice.go` and `tools/device_opt/beni-droid-voice`), and the **trimmed-mean room-light eye brightness adaptation** (`eye_lighting.py`, adapted into `beni_studio/eye_lighting.go`).
- **[a-bissell/Latchkey](https://github.com/a-bissell/Latchkey)** *(formerly `BeniBust`)* — Huge thanks to [@a-bissell](https://github.com/a-bissell) for pioneering the hardware-verified `hbre` root approach on `V26.11` and catching critical `dm-verity` / `shared_blocks` / slot-commit bricking hazards early.
