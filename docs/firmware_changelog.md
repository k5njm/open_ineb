# Beni (`LZ110` / `LZ100`) Unofficial Technical Firmware Changelog

Mondo Robotics publishes high-level feature release notes in the companion app, but does not publish a technical changelog covering partition layouts, boot verification, OTA security, or MCU/subsystem revisions.

This changelog is compiled from direct offline inspection of archived retail `lz110` (`board_id=0x3001`, `batch_id=lz100-PRE-20260601-001`, `1GB`) firmware packages (`V26.09.23.03`, `V26.10.28.04`, `V26.11.19.01`, and the `V26.12.22.61` transition bundle).

---

## 1. Release Security & Partition Matrix

| Release | Internal Cohort | Package Format & Signing | X5 (`0300`) Partitions Updated | `mondo.img` Ext4 / Verity | `S99ota_update_check.sh` Slot Commit | `ab_sync` / Anti-Rollback eFuse | Root / Rollback Notes |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| **`V26.09.23.03`** | `U1` | Single ZIP, `.plain.unsign` (14 modules, 1.075 GB) | Full 7: `miniboot`, `uboot`, `vbmeta`, `boot`, `system`, `hbre`, `mondo` | Standard RW (`ro_compat=0x7b`, no `shared_blocks`, no `dm-verity`) | **Ungated** (`ota_tool -b` unconditional) | None | BLE `ProtocolV0` (6-byte MAC XOR cipher); no Home Wi-Fi STA provisioning; `vbmeta` covers `boot` + `system` only |
| **`V26.10.28.04`** | `U2` / `U2.1` | Single ZIP, `.plain.unsign` (20 modules, 1.036 GB) | Full 7: `miniboot`, `uboot`, `vbmeta`, `boot`, `system`, `hbre`, `mondo` | Standard RW (`ro_compat=0x7b`, no `shared_blocks`, no `dm-verity`) | **Ungated** (`ota_tool -b` unconditional) | None | Adds multi-tracker UWB slots (`0711`–`0732`); supplies the `U2.1` `hbre.img` (`157,286,400` B) expected by `V26.11.19.01` |
| **`V26.11.19.01`** | `U2.6` | Single ZIP, `.plain.unsign` (21 modules, 1.002 GB) | 4-part delta: `vbmeta`, `boot`, `system`, `mondo` (reuses `U2.1` `hbre`) | **`shared_blocks` (`0x407b`) + `dm-verity`** (`/etc/lz100-mondo-avb`, `/etc/lz100-mondo-verity.conf`, `S65mountall` mounts `ro,noload`) | **Gated** (waits for `/run/lz100-mondo-apps-ready` + `/usr/sbin/lz100-mondo-check`) | `ab_sync=0`, `sec_antirollback_update=0`, `nosec_antirollback_update=0` | **Sweet spot for owners:** A/B auto-rollback works, unsigned `hbre` works with [Latchkey](https://github.com/a-bissell/Latchkey), adds `0900` Treat Launcher, `MD-TS` BLE/UCP + Home Wi-Fi STA |
| **`V26.12.22.61`** | `U3过渡包` | **2-stage Transition Bundle** (`schema=1`, 1.116 GB): `bootstrap` (`.plain.unsign`) → `normal` (**`.secure.sign` SK3**, 21 modules) | Encrypted (`0300` cannot be unpacked offline); `md_upgrade.new` implements **`Full7`** (`miniboot`..`mondo`) + `x5_bsp` schema 2 | `lz100_mondo_avb_v1` + **SELinux** (`/run/lz100-selinux-ready`) | Migration journal (`mondo-avb-migration.pending` → `ota_tool --full7-confirm`) | **`ab_sync` + `sec_antirollback_update` / `full7-efuse`** support in `md_upgrade.new` | **🚨 DO NOT INSTALL BLINDLY:** SK3 64 KiB AES-256-GCM + RSA-4096 signing, OP-TEE KeyManager TA, `x5_bsp` pinned BSP key, potential one-way hardware anti-rollback eFuse bump & dual-slot sync |

---

## 2. Module Version Matrix (`0200`–`0A00`)

| Part ID | Subsystem | `V26.09.23.03` (`U1`) | `V26.10.28.04` (`U2`) | `V26.11.19.01` (`U2.6`) | `V26.12.22.61` (`U3`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `0300` | **X5 Core SoC** (Linux 6.1.83) | `V26.09.21.12` | `V26.10.27.45` | `V26.10.27.92` | `V26.12.22.61` *(SK3 encrypted)* |
| `0301` | **A3 Vision SoC** (`lz110_a350`) | `V26.09.21.12` | `V26.10.27.45` | `V26.10.27.92` | `V26.12.22.54` *(SK3 encrypted)* |
| `0200`–`0202`, `023F` | **ESC** (Motors & Gimbal) | `V26.09.12.77` | `V26.09.12.77` | `V26.09.12.77` | **`V26.12.07.01`** |
| `0500` | **PMU / Charger Hub** | `V26.09.22.95` | **`V26.10.26.01`** | `V26.10.26.01` | `V26.10.26.01` |
| `0503` | **Control Board (CB_UWB)** | `V26.09.22.95` | **`V26.10.26.99`** | **`V26.11.09.49`** | **`V26.12.16.57`** |
| `0504` | **IP2369** (USB-C PD 45 W) | `V26.08.19.01` | `V26.08.19.01` | `V26.08.19.01` | `V26.08.19.01` |
| `0701` (`0711`/`0721`/`0731`) | **Motion Tracker UWB SoC** | `V26.09.18.52` *(0701 only)* | **`V26.10.19.52`** *(4 slots)* | `V26.10.19.52` *(4 slots)* | **`V26.12.11.75`** *(4 slots)* |
| `0702` (`0712`/`0722`/`0732`) | **Motion Tracker Button MCU** | `V26.09.18.52` *(0702 only)* | **`V26.10.19.52`** *(4 slots)* | `V26.10.19.52` *(4 slots)* | `V26.10.19.52` *(4 slots)* |
| `0800` | **SIM7600G-M11 LTE Dongle** | `V25.12.01.01` | `V25.12.01.01` | `V25.12.01.01` | `V25.12.01.01` |
| `0900` | **UWB Treat Launcher** | — | — | **`V26.11.18.68`** *(new)* | **`V26.12.16.57`** |
| `0A00` | **Smart 4S Battery BMS** | `V00.00.00.19` | `V00.00.00.19` | `V00.00.00.19` | `V00.00.00.19` |

---

## 3. Onboard AI, Vision, Audio & RL Model Evolution (`V26.09` → `V26.11`)

Direct SHA-256 diffing of all neural network models (`.onnx`, `.mnn`, Horizon BPU `.bin`/`.hbm`, Kaldi/Vosk ASR) across `mondo.img` in `V26.09.23.03`, `V26.10.28.04`, and `V26.11.19.01`:

| Domain | Path(s) in `/md` | `V26.09.23.03` → `V26.10.28.04` | `V26.10.28.04` → `V26.11.19.01` |
| :--- | :--- | :--- | :--- |
| **Following / Tracking RL** | `/etc/onnx/p0/tracking/` → `/etc/onnx/p0/history_tracking/` | Updated `policy_tk_v2.onnx` (`8b27b623` → `312364da`) & `fusion_vae_encoder.onnx`; added `history_follow_jump.onnx`; dropped legacy `autojump_*tracking.onnx` & `history_tracking_frozen_policy.onnx` | **Major MoE overhaul:** Refactored into `/etc/onnx/p0/history_tracking/` with a dedicated MoE router (`follow_history_moe_gate_{encoder.mnn,policy.onnx}`), jump-while-following (`follow_history_jump_*`), obstacle-aware following (`follow_history_obstacle_*`), plus `follow_history_policy.onnx` & `follow_history_pose_policy.onnx`. Kept `tracking/policy_tk_v3*` + `policy_tk_v5` + `vae_encoder_v5` |
| **PointNav & Depth Nav RL** | `/etc/onnx/p0/pointnav/`, `/etc/onnx/p0/nav_diff/` | **Added `LZ PointNav`** (`depth_encoder.onnx` + `policy.onnx`, `job_id=51732`, `iter=7500`); **retrained `nav_diff`** (`depth_encoder.mnn` + `policy.mnn`) | Unchanged |
| **FPV Skill Gate Router** | `/etc/onnx/p0/skill_gate/` | **Added `fpv-skill-gate-router-v1`** (`gate_encoder.mnn` + `gate_policy.mnn`, `job_57263_model_9998`) routing dynamically between `nav (0)` and `autojump (1)` | Unchanged |
| **MoE Recover Gate Tuning** | `/etc/onnx/p0/moe/policy_property.json` | Added `moe_state_threshold` (pitch/roll error + signed leg support-force gate) and switched hysteresis to require consecutive threshold crossings instead of latched requests | Unchanged |
| **Stereo Depth & Camera Fault BPU** | `/etc/stereo_resunet_480x640.bin`, `/etc/models/stereo_cam_fault/` | **Retrained `stereo_resunet_480x640.bin`** (`95969b51` → `34b1ad99`); **added camera fault classifier** (`mobilenetv4_conv_small_camera_fault_v2_640x480.bin`) | **Upgraded camera fault model** to pure-BPU mixed INT8/INT16 v12 (`mobilenetv4_v12_best38_x5_pure_bpu_mixed_int8_int16.bin`) |
| **Person Pose Estimation** | `/ai_models/md-pose-estimate/` | Replaced `/etc/yolopose_epoch100_nv12_int16clsfix_calibfix0624.bin` with **new 11.3 MB `lz_pose_estimator.person.bin/model.bin`** (MLflow-packaged) | Unchanged |
| **Offline Voice Commands (ASR)** | `/ai_models/md-audio/` | **Added offline Vosk/Kaldi grammar ASR** for both English (`vosk_en_us_015_grammar`, ~50 MB) and Mandarin (`vosk_cn_022_grammar`, ~42 MB) | Unchanged |
| **Wake-Word & Audio Frontend** | `/etc/models/` | Pruned experimental `benibeni_*`, `benifocus_thr045_c1.*`, `nsnet2*.onnx`, and `silero_vad.onnx`; standardized on `BeniFocus275.{mnn,onnx}` + `v333`/`v873` router/suppressor | Unchanged (updated `ARM_DEPLOY_SHA256SUMS` for BPU fault model) |
| **Music Beat & Dance** | `/etc/music_dance_models/` | **Added** `music_beat_small.bin`, `music_beat_small_dsp.bin`, and `yamnet_music_demo.onnx` | Unchanged |
| **Prototype Cleanup** | `/etc/onnx/prot3/`, `rnn_loco_nav_diff/` | Removed legacy `/etc/onnx/prot3/*` prototype policies & `rnn_loco_nav_diff/` | Removed redundant `.onnx` copies in `jump_left` / `jump_right_big_wheel` (kept `.mnn`) |
| **Core Locomotion, Gestures, SLAM & Highlights** | `rnn_3in1`, `rnn_flat`, `rnn_jump_stair`, `rnn_recover`, `rnn_standing`, `edge_protection`, `jump_*`, `YOLOv10n/11n` hands, `SuperPoint+LightGlue`, `/etc/highlight/models/*` | **Byte-for-byte identical** across `V26.09.23.03`, `V26.10.28.04`, and `V26.11.19.01` | **Byte-for-byte identical** |

> **What about `V26.12.22.61` (`U3`)?** Its release notes advertise **Front Tracking** and **improved Tail Tracking**, which almost certainly add or retrain models in `/etc/onnx/p0/history_tracking/` and/or `/ai_models/`. We will diff the exact `V26.12.22.61` model set once we decrypt `0300` offline on a rooted `V26.11.19.01` robot.

---

## 4. Detailed Release Notes (Technical)

### `V26.09.23.03` (`U1`, build `20260923-2109`)
- **Initial factory retail baseline** (`LZ110_v26.09.21.12_26092320_RC_X5_lz100_secure_auth_signed`).
- Full 7-partition X5 flash (`miniboot`, `uboot`, `vbmeta`, `boot`, `system`, `hbre`, `mondo`), standard read-write ext4 `/md` (`ro_compat=0x7b`).
- **BLE & Wi-Fi:** Speaks legacy BLE `ProtocolV0` (`0x50` + 6-byte client MAC → repeating 6-byte MAC XOR cipher with CRC-8/AUTOSAR → `0x52` button auth → `0x51` SoftAP SSID/PSK). SoftAP only (`192.168.7.1`); does not support `V26.11`'s `nm/wifi_provision_*` Home Wi-Fi STA flow.
- **USB-C:** Locked stock gadget (`2e3c:1000`, `Mondo LZ100 Authorized Debug`, vendor class `0xFF/0x44/0x01`, stalls `SET_CONFIGURATION` without authorized debug).
- **OTA daemon (`:8085`):** Plaintext HTTP with fixed retail bearer token (`sha256=5500fdb0...`); retains full uploaded archive + unpacked workdir under `/blackbox/firmware/`.
- **Bricking caveat:** `S99ota_update_check.sh` calls `/usr/hobot/bin/ota_tool -b` unconditionally (no `/run/lz100-mondo-apps-ready` gate).

### `V26.10.28.04` (`U2` / `U2.1`, build `20261028-1939`)
- Full 7-partition X5 update (`LZ110_v26.10.27.45_26102819_RC_X5_lz100_secure_auth_signed`), still read-write ext4 `/md` (`ro_compat=0x7b`) and ungated `S99ota_update_check.sh`.
- **Peripheral updates:** PMU (`0500`) bumped to `V26.10.26.01`, CB_UWB (`0503`) to `V26.10.26.99`, and Motion Tracker (`0701`/`0702`) expanded to 4 paired slots (`0701`–`0732`, `V26.10.19.52`).
- **Critical `hbre.img` baseline:** Ships the `U2.1` `hbre.img` (`157,286,400` bytes, `sha256=5f510716...`, containing `libalog.so.1.0.1`, `libefuse.so.1.0.1`, `libota_common.so.1.0.1`, `libupdate.so.1.0.1`) that `V26.11.19.01` (`U2.6`) expects underneath its 4-partition delta.

### `V26.11.19.01` (`U2.6`, build `20261118-0158`)
- **First `/md` `dm-verity` + `shared_blocks` release** (`target_profile = "lz100_mondo_system_verity_v1"`):
  - `mondo.img` built as read-only deduplicated ext4 (`RO_COMPAT 0x407b`, `shared_blocks`).
  - `system.img` ships `/etc/lz100-mondo-avb` + `/etc/lz100-mondo-verity.conf` (root hash + salt). Although `/etc/hb-fstab` still carries the static `defaults` line for `/md`, `/etc/init.d/S65mountall` strips `/md` from `/etc/hb-fstab` whenever `/etc/lz100-mondo-avb` exists and mounts `/dev/dm-* /md ext4 ro,noload 0 0` via `/run/lz100-mondo-fstab`.
  - `vbmeta.img` still covers only `boot` (hash) and `system` (hashtree); **`hbre` remains unsigned and unverified**.
- **Gated A/B slot commit:** `S99ota_update_check.sh` now runs `/usr/sbin/lz100-mondo-check` and waits up to 180s for `/run/lz100-mondo-apps-ready` to match the current `boot_id` before running `ota_tool -b`, making U-Boot A/B auto-rollback reliable.
- **4-partition X5 delta:** Updates only `vbmeta`, `boot`, `system`, `mondo` (`ab_sync=0`, `sec_antirollback_update=0`, `nosec_antirollback_update=0`); does **not** ship `hbre.img` (copies active slot's `U2.1` `hbre`).
- **Networking & accessories:** Adds `MD-TS` X25519 BLE/UCP transport security, 3-stage Home Wi-Fi STA provisioning (`nm/wifi_provision_*` sealed in OP-TEE), Bluetooth HFP mic (`bluealsa`), and `0900` UWB Treat Launcher (`V26.11.18.68`).
- **Owner root compatibility:** Hardware-verified target for [a-bissell/Latchkey](https://github.com/a-bissell/Latchkey) (patches `ota_process` at `0x8a24` `2a020054` to admit `hbre`).

### `V26.12.22.61` (`U3过渡包`, released `2026-12-22`, requires Mondo App `v1.0.200`)
- **User-facing highlights:** Front Tracking mode, 1080p 120fps + Slow Motion recording, customizable tracking speed limit, improved Tail Tracking, Stop & Go / Tail Snap Tag games, Christmas Easter eggs.
- **Cloud API gating:** `POST /app/v1/files/package/latest` now requires `transition_bundle_schema: 1` (otherwise returns `code: 20008`, `"firmware bundle requires a supported client"`).
- **Stage 1 (`bootstrap.user_ota.zip`, `V26.12.22.98`, `.plain.unsign`, 63.4 MB):**
  - Shell-script `ota_process` (`handoff.sh`, `follow-on.sh`) validates live stock cohort hashes (`U1`–`U2.6`, including `hbre` SDK `.so` libraries) and launches `md_upgrade.new` live in a private mount namespace (`ro-runtime` on read-only `/md`) with `libkeymanager_ca.so.0`, `/md/etc/ota-k1-public.pem` (RSA-4096), and `/md/etc/ota-legacy.json`.
- **Stage 2 (`normal.user_ota.zip`, `V26.12.22.61`, `.secure.sign`, 1.053 GB):**
  - **SK3 encryption & signing:** Every module (`0200`–`0A00`) is encrypted in 64 KiB AES-256-GCM chunks (+16-byte GCM tag/chunk), described by `ota-security.bin` (`OTAD` v3) + 512-byte RSA-4096 `ota-security.bin.signature` + `[extensions.x5_bsp] schema=2` 512-byte `signature_hex`.
  - **Hardware key unwrap (ARM TrustZone / OP-TEE):** Unwrapping requires a 675-byte per-device `ota-device-envelope.bin` fetched from `/app/v1/user-device/{sn}/security/ota-key-envelope` after signing a challenge via OP-TEE (`xkm_identity_sign_challenge`). On `V26.09`–`V26.11` (`xkm_legacy_ota_open`), `libkeymanager_ca.so.0` uses `xkm_ecdh_ble` in OP-TEE + HKDF-SHA256 + AES-256-GCM to unwrap the firmware key; on newer TAs (`xkm_open_ota_package`/`xkm_decrypt_ota_chunk`), decryption stays inside OP-TEE.
  - **`md_upgrade.new` lockdown capabilities (audited from binary):**
    - Real `RSA_verify` (`libcrypto.so.1.1`) + `authenticated_launcher.rs` verifying `x5_bsp` against `/usr/hobot/share/ota/public_key.pem` (pinned SHA-256 `b7ff2a27...470e4a`) with `memfd` seals.
    - `require_scheme_a_signature` toggle (`false` in `bootstrap`, potentially `true` inside `V26.12.22.61`'s encrypted `mondo.img`).
    - `Full7` migration (`LZ110-FULL7-PROD-STOCK-V0`) with `lz100_mondo_avb_v1`, **SELinux** (`/run/lz100-selinux-ready`), **`ab_sync`** (syncing both A/B slots), and post-reboot `ota_tool --full7-confirm` / `sec_antirollback_update` / `full7-efuse-*.json` (`drobot_efuse_sec_anti_write`).
  - **Peripheral updates:** First ESC bump since `V26.09` (`0200`–`023F` → `V26.12.07.01`), CB_UWB (`0503`) + Treat Launcher (`0900`) → `V26.12.16.57`, Motion Tracker UWB (`07x1`) → `V26.12.11.75`.
  - **Pending offline decryption audit:** Exact contents of `V26.12.22.61`'s encrypted `0300` (`data.json` flags, `vbmeta.img`, `md_upgrade_config.LZ110.toml`, SELinux policy, `hbre` inclusion) will be appended once decrypted safely on a rooted `V26.11.19.01` unit without flashing or touching eFuses.
