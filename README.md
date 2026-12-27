# open_ineb

Community reverse-engineering research and open-source companion tooling for the **Mondo Robotics Beni** (`LZ100`) camera robot.

> **Disclaimer:** This repository is an independent, unofficial interoperability and research project by hardware owners. It does not distribute proprietary firmware, APKs, or copyrighted manuals.

> **⚠️ Caution Before Customizing or Accepting Official OTA Updates:**
> - **🚨 `V26.12.22.61+` (`U3过渡包` Transition Bundle) — DO NOT INSTALL `0300` (X5) DIRECTLY:** Offline OP-TEE decryption and audit confirmed that `V26.12.22.61`'s `0300` X5 package sets `sec_antirollback_update=1` & `nosec_antirollback_update=1` (`vbmeta` `rollback_index=1`), **permanently burning hardware anti-rollback eFuses** (`0 → 1`) and moving `/md` under U-Boot `vbmeta` (`dm-verity`) + `auth_only_service` SSH/ADB + SELinux. **Do NOT flash `0300` on a rooted unit.** Instead, rooted `V26.11.19.01` owners can run `V26.12.22.61`'s `/md` userland reversibly from a writable loop image on `/blackbox/overlays/` and flash only the audited peripherals (`0301` A350, `0200`–`023F` ESCs, `0701`/`0702` handheld controller) with `0300` omitted — keeping `Nosecure=0 / Secure=0` and untouched Slot B stock fallback. See [Reversible `/blackbox` Overlay & Peripheral Architecture](docs/custom_overlay_architecture.md) and [Technical Firmware Changelog](docs/firmware_changelog.md).
> - **V26.11+ `mondo.img` `dm-verity` / `shared_blocks`:** Newer `V26.11+` builds ship `mondo.img` with `shared_blocks` (`RO_COMPAT 0x4000`) and `dm-verity` protection (`vbmeta.img` + `/etc/lz100-mondo-avb`). Modifying `mondo.img` in-place on a `dm-verity` slot—or mixing a `shared_blocks` `mondo.img` with a `system.img` that mounts `/md` read-write—will prevent `/md` from mounting at boot. For hardware-verified owner root on `V26.11`, use **[a-bissell/Latchkey](https://github.com/a-bissell/Latchkey)** (formerly `BeniBust`), which targets the unsigned `hbre` partition instead.
> - **V26.10.x unconditional `ota_tool -b`:** Firmware up to `V26.10.x` runs `ota_tool -b` unconditionally in `S99ota_update_check.sh` (without `/run/lz100-mondo-apps-ready` gating), which commits a broken slot and disables U-Boot A/B rollback if `/md` fails to mount.
> - **Future OTAs:** Future official OTA updates from Mondo Robotics **could** close remaining doors (e.g., enforcing RSA signature verification in `md_upgrade`, locking down local HTTP/Zenoh OTA endpoints, or removing debug/autostart hooks).
>
> If you want to keep your Beni customizable, **think twice before accepting automatic OTA updates**, archive a backup of your current firmware first (`tools/fetch_ota.py`), and inspect new releases (`tools/fw_safety.py`) before flashing them.

## Goals

1. Document Beni's local communication protocols (BLE provisioning, local Wi-Fi HTTP APIs, UCP transport, and Zenoh-over-UCP Protobuf topics).
2. Build an open-source companion app / CLI controller for local control, telemetry, media download, and video streaming without cloud lock-in.
3. Investigate firmware packaging, update verification, and hardware interfaces.

## Documentation & Tools

- [Awesome Beni](docs/awesome_beni.md) — Curated links to official Mondo Robotics open-source repos (`open-beni`), r/MondoRobotics, 3D-printable MakerWorld parts, and community projects.
- [Hardware Reference](docs/hardware.md) — SoCs (Horizon X5 + A3), cameras & optics (`OV50H` 1/1.3" 155° f/2.8 main + `SC035HGS` stereo pair), MCUs, buses, and community teardown wish list.
- [System & Protocol Architecture](docs/architecture.md) — Reverse-engineering findings covering BLE `ProtocolV0`, local HTTP endpoints (`192.168.7.1:8010` / `:8080`), UCP + Eclipse Zenoh (`zenoh-pico`), and OTA update architecture.
- [Firmware & Hardware Architecture](docs/firmware_architecture.md) — Complete dual-SoC (`X5` + `A3`) and multi-MCU firmware breakdown from `V26.10.28.04`.
- [X5 Linux OS, Services, AI Models & Hardware Buses](docs/x5_os_and_services.md) — On-robot daemons, Iceoryx2/FastDDS + cross-chip bus, USB-C gadget/SSH/ADB config, RL locomotion policies, and UART/I2C bus map.
- [Technical Firmware Changelog](docs/firmware_changelog.md) — Unofficial, binary-verified release changelog across `V26.09.23.03`, `V26.10.28.04`, `V26.11.19.01`, and `V26.12.22.61` (`U3` transition bundle), including module matrix and X5 security posture.
- [Reversible `/blackbox` Overlay, Boot Hooks & Peripheral Architecture](docs/custom_overlay_architecture.md) — Hardware-verified guide to running `V26.12.22.61`'s `/md` userland + updated `A350`/`ESC`/`UWB RC` peripherals on top of Latchkey-rooted `V26.11.19.01` with zero eFuse burns (`0 / 0`), simultaneous Home Wi-Fi STA + channel-synced SoftAP, and custom Linux apps under `/blackbox/opt/`.
- [On-Device Utilities (`tools/device_opt/`)](tools/device_opt/README.md) — Ready-to-deploy `/blackbox/opt/` utilities (`beni-soc.c`, `desk-mode`, `a350-power`, `v26-12-overlay`, `usb-net-gadget`, `join-wifi`, and detached `hbre_a` `init.d/` boot hooks).
- [Peripheral-Only OTA Packager (`tools/build_peripheral_ota.py`)](tools/build_peripheral_ota.py) & [OP-TEE Streaming Decrypt Helper (`tools/xkm_stream.c`)](tools/xkm_stream.c) — Stream-decrypt SK3 OTA modules offline via OP-TEE with zero flash writes and package safe unsigned peripheral-only ZIPs (`0300` X5 hard-blocked).
- [Boot Verification Audit & Safe Firmware Guide](docs/safe_custom_firmware_guide.md) — `vbmeta.img`, `ota_process`, `md_upgrade`, and `V26.12.22.61` SK3/OP-TEE/`Full7` audit, partition risk matrix, and recommended **[Latchkey](https://github.com/a-bissell/Latchkey)** root workflow.
- [UCP + Zenoh-over-UCP & Local OTA Protocol](docs/ucp_zenoh_protocol.md) — Complete byte-level specification of UCP over UDP (`:9007`), `mdZenohOverUcp` (`0xa4`–`0xa7`), Zenoh 1.x Protobuf OTA control, and TUS 1.0.0 resumable upload (`:8080`).
- [Firmware OTA API Specification](docs/ota_api.md) — Cloud OTA API endpoints and JSON schemas recovered from `libapp.so`.
- [Firmware OTA Archiver (`tools/fetch_ota.py`)](tools/fetch_ota.py) — Standalone `uv`-runnable CLI to log in with your own Mondo account, query firmware metadata (including `transition_bundle_schema: 1`), and archive a verified local backup copy of official firmware packages.
- [Standalone Local OTA Uploader (`tools/ota_client.py`)](tools/ota_client.py) — Standalone UCP + Zenoh-over-UCP + TUS 1.0.0 CLI & library (`tools/ucp_bridge.py`, `tools/ota_proto.py`) to upload and trigger stock or Latchkey OTA ZIPs without the official Mondo app.
- [Firmware Safety Inspector (`tools/fw_safety.py`)](tools/fw_safety.py) — Offline AVB `vbmeta.img`, ext4 `shared_blocks`, `dm-verity`, and `S99ota_update_check.sh` slot-commit gating checker.
- [Native Steam Deck FPV Controller (`deck_controller/`)](docs/steam_deck_controller.md) — Zero-compile 1280×800 Steam Deck / macOS FPV HUD (`pygame-ce` + PyAV + `eclipse-zenoh`) with live H.265/H.264 video, gamepad + back-paddle controls, **Beni Voice (offline TTS + Steam Deck On-Screen Keyboard)**, local `:8084` media gallery, and a built-in `--mock` Beni simulator.
- [Live 3-Camera, Depth & Perception HUD Viewer (`cam_viewer/`)](cam_viewer/README.md) — Zero-interference, read-only SSH live viewer streaming Front Gimbal H.265 (`SC532HS`), Stereo Left/Right raw Y8 (`SC035HGS` via `/dev/mem`), BPU Depth Map, IMU attitude horizon HUD, VIO world pose, person/target bounding boxes, COCO pose skeleton, and hand/gesture landmarks.
- [Beni Studio Self-Hosted Web App (`beni_studio/`)](beni_studio/README.md) — Single static `aarch64` Go binary (`/blackbox/opt/bin/beni-studio`) serving Live 3-Camera + Depth + Perception HUD, Web Remote Control (virtual sticks + WASD + HTML5 Gamepad + 350ms deadman), Blackbox Sortie Replay/Download, and Media Gallery (upload/download/speaker soundboard) directly over LAN without SSH.
- **Owner Root Access → [a-bissell/Latchkey](https://github.com/a-bissell/Latchkey)** *(formerly `BeniBust`)* — Hardware-verified `hbre` root tool for `V26.11.19.01` (`open_ineb` retired its earlier untested `mondo.img` patcher in favor of `Latchkey`).

## Status

- [x] Initial APK & transport stack identification (`LZ100`, Flutter AOT + `libmondo_native.so`)
- [x] Zenoh `/cmd/*` and `/status/*` topic inventory + all 434 `.proto` schemas extracted
- [x] BLE UUIDs (`0000FFF0..FFF3`, `0100FFF0..FFF3`) & local HTTP endpoint inventory
- [x] Full Dart AOT (`libapp.so`) & native (`libmondo_native.so`) protocol schema recovery
- [x] Firmware package container & X5/A3 OS inspection (`V26.09.23.03`, `V26.10.28.04`, `V26.11.19.01`, `V26.12.22.61`, `sisyphus` debug)
- [x] Standalone UCP + Zenoh-over-UCP + TUS 1.0.0 OTA controller (`tools/ucp_bridge.py`, `tools/ota_client.py`, verified via `uv run tests/test_standalone_ota.py`)

## Credits & Acknowledgments

- **[a-bissell/Latchkey](https://github.com/a-bissell/Latchkey)** *(formerly `BeniBust`)* — Special thanks to [@a-bissell](https://github.com/a-bissell) for warning us about bricking hazards in the `mondo.img` patching flow and for pioneering the hardware-verified `hbre` root approach, `dm-verity`/`shared_blocks` detection, and `S99ota_update_check.sh` slot-commit gating analysis on `V26.11` hardware.
