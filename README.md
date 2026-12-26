# open_ineb

Community reverse-engineering research and open-source companion tooling for the **Mondo Robotics Beni** (`LZ100`) camera robot.

> **Disclaimer:** This repository is an independent, unofficial interoperability and research project by hardware owners. It does not distribute proprietary firmware, APKs, or copyrighted manuals.

> **⚠️ Caution Before Customizing or Accepting Official OTA Updates:**
> - **🚨 `V26.12.22.61+` (`U3过渡包` Transition Bundle) — DO NOT INSTALL BLINDLY:** Starting with `V26.12.22.61`, Mondo ships a two-stage transition bundle (`bootstrap.user_ota.zip` → `normal.user_ota.zip`) that live-replaces `md_upgrade` with a new binary implementing **SK3 64 KiB AES-256-GCM encryption + RSA-4096 signature verification** (`ota-security.bin.signature`, `x5_bsp` pinned BSP key, OP-TEE KeyManager TA), **SELinux** (`/run/lz100-selinux-ready`), **`Full7` + `ab_sync`** (syncing both A/B slots), and **hardware anti-rollback eFuse confirmation** (`--full7-confirm` / `sec_antirollback_update`). Installing it before inspecting the decrypted `0300` payload risks **permanently blocking downgrade to `V26.09`–`V26.11` and closing `BeniBust` / unsigned OTA paths**. See [Boot Verification Audit](docs/safe_custom_firmware_guide.md#14-v26122261-u3-transition-package--sk3--full7--anti-rollback-efuse-lockdown).
> - **V26.11+ `mondo.img` `dm-verity` / `shared_blocks`:** Newer `V26.11+` builds can ship `mondo.img` with `shared_blocks` (`RO_COMPAT 0x4000`) and/or `dm-verity` protection (`vbmeta.img`). Modifying `mondo.img` in-place on a `dm-verity` slot—or mixing a `shared_blocks` `mondo.img` with a `system.img` that mounts `/md` read-write—will prevent `/md` from mounting at boot. `tools/customize_fw.py` now refuses to patch `mondo.img` when `dm-verity` or `shared_blocks` is detected (for `V26.11+` root access, see [BeniBust](https://github.com/a-bissell/BeniBust) which targets the unsigned `hbre` partition instead).
> - **V26.10.x unconditional `ota_tool -b`:** Firmware up to `V26.10.x` runs `ota_tool -b` unconditionally in `S99ota_update_check.sh` (without `/run/lz100-mondo-apps-ready` gating), which commits a broken slot and disables U-Boot A/B rollback if `/md` fails to mount.
> - **Future OTAs:** Future official OTA updates from Mondo Robotics **could** close remaining doors (e.g., enabling RSA signature verification in `md_upgrade`, locking down local HTTP/Zenoh OTA endpoints, or removing debug/autostart hooks).
>
> If you want to keep your Beni customizable, **think twice before accepting automatic OTA updates**, archive a backup of your current firmware first (`tools/fetch_ota.py`), and inspect new releases before flashing them. Also note that `customize_fw.py` has been verified offline and via loopback tests, and has not yet been tested on live hardware—use at your own risk!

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
- [Boot Verification Audit & Brick-Resistant Custom Firmware Guide](docs/safe_custom_firmware_guide.md) — `vbmeta.img`, `ota_process`, and `md_upgrade` audit plus step-by-step safe A/B `mondo.img` customization plan.
- [UCP + Zenoh-over-UCP & Local OTA Protocol](docs/ucp_zenoh_protocol.md) — Complete byte-level specification of UCP over UDP (`:9007`), `mdZenohOverUcp` (`0xa4`–`0xa7`), Zenoh 1.x Protobuf OTA control, and TUS 1.0.0 resumable upload (`:8080`).
- [Firmware OTA API Specification](docs/ota_api.md) — Cloud OTA API endpoints and JSON schemas recovered from `libapp.so`.
- [Firmware OTA Archiver (`tools/fetch_ota.py`)](tools/fetch_ota.py) — Standalone `uv`-runnable CLI to log in with your own Mondo account, query firmware metadata, and archive a verified local backup copy of official firmware packages.
- [Native Steam Deck FPV Controller (`deck_controller/`)](docs/steam_deck_controller.md) — Zero-compile 1280×800 Steam Deck / macOS FPV HUD (`pygame-ce` + PyAV + `eclipse-zenoh`) with live H.265/H.264 video, gamepad + back-paddle controls, **Beni Voice (offline TTS + Steam Deck On-Screen Keyboard)**, local `:8084` media gallery, and a built-in `--mock` Beni simulator.
- [Custom Firmware TUI Builder & Standalone OTA Uploader (`tools/customize_fw.py`)](tools/customize_fw.py) — Interactive TUI (`rich` + `questionary`) to build a brick-resistant, `mondo.img`-only A/B OTA package (optional root password, SSH authorized key, generated Beni Ed25519 host/client keys, USB-C ADB unlock) and upload/install it **100% standalone** over UCP + Zenoh + TUS 1.0.0 without the official Mondo app.

## Status

- [x] Initial APK & transport stack identification (`LZ100`, Flutter AOT + `libmondo_native.so`)
- [x] Zenoh `/cmd/*` and `/status/*` topic inventory + all 434 `.proto` schemas extracted
- [x] BLE UUIDs (`0000FFF0..FFF3`, `0100FFF0..FFF3`) & local HTTP endpoint inventory
- [x] Full Dart AOT (`libapp.so`) & native (`libmondo_native.so`) protocol schema recovery
- [x] Firmware package container & X5/A3 OS inspection (`V26.10.28.04`, `V26.11.19.01`, `sisyphus` debug)
- [x] Standalone UCP + Zenoh-over-UCP + TUS 1.0.0 OTA controller (`tools/ucp_bridge.py`, `tools/ota_client.py`, verified via `uv run tests/test_standalone_ota.py`)

## Credits & Acknowledgments

- **[a-bissell/BeniBust](https://github.com/a-bissell/BeniBust)** — Special thanks to [@a-bissell](https://github.com/a-bissell) for warning us about bricking hazards in the `mondo.img` patching flow and for pioneering the hardware-verified `hbre` root approach, `dm-verity`/`shared_blocks` detection, and `S99ota_update_check.sh` slot-commit gating analysis on `V26.11` hardware.
