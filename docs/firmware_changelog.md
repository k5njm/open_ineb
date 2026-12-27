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
| **`V26.12.22.61`** | `U3过渡包` | **2-stage Transition Bundle** (`schema=1`, 1.116 GB): `bootstrap` (`.plain.unsign`) → `normal` (**`.secure.sign` SK3**, 21 modules) | **Full 7** (`miniboot`, `uboot`, `vbmeta`, `boot`, `system`, `hbre`, `mondo`); `vbmeta` now covers `boot` + `system` + **`mondo`** (`rollback_index=1`; `hbre` still excluded) | **U-Boot AVB `dm-verity`** (`mondo-verity` `/dev/dm-1`, `ro,noload`; `lz100_mondo_avb_v1`) + **SELinux** (`lz100-policy-v1`, currently `permissive`) | Migration journal (`mondo-avb-migration.pending` → `ota_tool --full7-confirm`) + SELinux readiness gate | **`ab_sync=0`**, **`sec_antirollback_update=1`**, **`nosec_antirollback_update=1`** (`miniboot`/`uboot`/`vbmeta` `have_anti_ver=1`) | **🚨 PERMANENT ONE-WAY LOCKDOWN:** Blows hardware anti-rollback eFuses (`0 → 1`), permanently blocking rollback to `V26.11.19.01`; locks `mondo` in U-Boot `vbmeta` + `auth_only_service` SSH/ADB. **Do NOT flash on a rooted unit** |

---

## 2. Module Version Matrix (`0200`–`0A00`)

| Part ID | Subsystem | `V26.09.23.03` (`U1`) | `V26.10.28.04` (`U2`) | `V26.11.19.01` (`U2.6`) | `V26.12.22.61` (`U3`) |
| :--- | :--- | :--- | :--- | :--- | :--- |
| `0300` | **X5 Core SoC** (Linux 6.1.83) | `V26.09.21.12` | `V26.10.27.45` | `V26.10.27.92` | `V26.12.22.61` *(SK3 encrypted; decrypted & audited)* |
| `0301` | **A3 Vision SoC** (`lz110_a350`) | `V26.09.21.12` | `V26.10.27.45` | `V26.10.27.92` | **`V26.12.22.54`** *(SK3 encrypted; decrypted & audited clean — zero new bootloader/rollback locks)* |
| `0200`–`0202`, `023F` | **ESC** (Motors & Gimbal) | `V26.09.12.77` | `V26.09.12.77` | `V26.09.12.77` | **`V26.12.07.01`** |
| `0500` | **PMU** (Onboard Power MCU) | `V26.09.22.95` | **`V26.10.26.01`** | `V26.10.26.01` | `V26.10.26.01` |
| `0503` | **Charging Base (`CB_UWB`)** | `V26.09.22.95` | **`V26.10.26.99`** | **`V26.11.09.49`** | **`V26.12.16.57`** |
| `0504` | **IP2369** (USB-C PD 45 W) | `V26.08.19.01` | `V26.08.19.01` | `V26.08.19.01` | `V26.08.19.01` |
| `0701` (`0711`/`0721`/`0731`) | **Handheld Controller UWB (`RC_UWB`)** | `V26.09.18.52` *(0701 only)* | **`V26.10.19.52`** *(4 slots)* | `V26.10.19.52` *(4 slots)* | **`V26.12.11.75`** *(4 slots; flashed over UWB)* |
| `0702` (`0712`/`0722`/`0732`) | **Handheld Controller MCU (`RC_MCU`)** | `V26.09.18.52` *(0702 only)* | **`V26.10.19.52`** *(4 slots)* | `V26.10.19.52` *(4 slots)* | `V26.10.19.52` *(4 slots; flashed over UWB)* |
| `0800` | **SIM7600G-M11 LTE Dongle** | `V25.12.01.01` | `V25.12.01.01` | `V25.12.01.01` | `V25.12.01.01` |
| `0900` | **UWB Treat Launcher** | — | — | **`V26.11.18.68`** *(new)* | **`V26.12.16.57`** |
| `0A00` | **Smart 4S Battery BMS** | `V00.00.00.19` | `V00.00.00.19` | `V00.00.00.19` | `V00.00.00.19` |

---

## 3. Onboard AI, Vision, Audio & RL Model Evolution (`V26.09` → `V26.12`)

Direct SHA-256 diffing of all neural network models (`.onnx`, `.mnn`, Horizon BPU `.bin`/`.hbm`, Kaldi/Vosk ASR) across `mondo.img` in `V26.09.23.03`, `V26.10.28.04`, `V26.11.19.01`, and decrypted `V26.12.22.61`:

| Domain | Path(s) in `/md` | `V26.09.23.03` → `V26.10.28.04` | `V26.10.28.04` → `V26.11.19.01` | `V26.11.19.01` → `V26.12.22.61` *(decrypted)* |
| :--- | :--- | :--- | :--- | :--- |
| **Front / Omni & Parallel Tracking RL** | `/etc/onnx/p0/tracking/` | Updated `policy_tk_v2.onnx` & `fusion_vae_encoder.onnx`; added `history_follow_jump.onnx` | Kept `policy_tk_v3*`, `policy_tk_v5`, `vae_encoder_v5` | **Major Front-Tracking overhaul (`omni_front_geom61_fused_v1`):** Dropped legacy `policy_tk_v3*`/`v5`/`vae_encoder_v5`. Added `omni_geometry_{encoder,tracker,decoder}` (ONNX + `base_156885` MNN), two distilled DAgger3 depth-aware actors (`omni_164566_m1400_d3_*` & `omni_172383_m900_d3_*`, `5m` depth profile, up to `6.5 m/s` configurable via `/etc/md_motion_limits.json`), plus `follow_parallel_policy.onnx` |
| **Tail Follow & History Tracking RL** | `/etc/onnx/p0/history_tracking/`, `/etc/onnx/p0/rnn_tail_follow/` | — | **Added MoE router** (`follow_history_moe_gate_*`), `follow_history_jump_*`, `follow_history_obstacle_*`, `follow_history_{policy,pose_policy}.onnx` | **Added dedicated `rnn_tail_follow/policy.mnn`** (`2.58 MB`); converted `follow_history_{jump,obstacle}_policy` from `5.8 MB` ONNX → **`1.7 MB` MNN** with updated encoders (`1.18 MB` / `2.19 MB`) |
| **Auto-Jump / Curb-Hop & Skill Gate** | `/etc/onnx/p0/skill_gate/`, `/etc/onnx/p0/jump_auto/`, `/etc/onnx/p0/rnn_jump_stair/` | **Added `fpv-skill-gate-router-v1`** (`nav`/`autojump`) | Unchanged | **Upgraded to `fpv-skill-gate-router-v3-tcn`** (`tcn_window_v1`, `stair_coord_lite`, stateless 32-frame proprio + 4-frame depth ring @ 50 Hz); rebuilt `jump_auto/{policy,vae_encoder}.mnn` (`157240_dagger3_lite_hardened`, FP16 MNN) + `rnn_jump_stair/policy.mnn` (`2.13 → 2.58 MB`); updated `rnn_standing/policy.mnn`; dropped standalone `rnn_loco_for_edge_protection/` |
| **Auto-Docking & Base Detection** | `/etc/onnx/p0/docking/`, `/etc/beni_base/` | — | — | **Brand-new charging dock stack:** YOLO26s dock detector (`beni_base`, `97.8%` mAP50, `led_v8_384x672.bin`) + RL docking policy (`docking/depth_encoder.mnn` `1.45 MB` + `docking/policy.mnn` `2.95 MB`) |
| **PointNav & CES Racing Nav** | `/etc/onnx/p0/pointnav/`, `/etc/onnx/p0/ces_nav/`, `/etc/onnx/p0/nav_diff/` | **Added `LZ PointNav`**; retrained `nav_diff` | Unchanged | **Retrained `pointnav/{depth_encoder,policy}.onnx`**; **added `ces_nav/`** (`89145_iter3500`, `policy.mnn` + `vae_encoder.mnn` + `store_*` variants) |
| **Stereo Depth & Camera Fault BPU** | `/etc/stereo_resunet_480x640.bin`, `/etc/models/stereo_cam_fault/` | **Retrained `stereo_resunet_480x640.bin`**; added camera fault v2 | Upgraded camera fault to pure-BPU mixed INT8/INT16 **v12** | Upgraded camera fault to pure-BPU mixed INT8/INT16 **v14** (`mobilenetv4_v14_best20_x5_pure_bpu_mixed_int8_int16.bin`); `stereo_resunet` unchanged |
| **Person / Dog Pose & Gesture BPU** | `/ai_models/md-pose-estimate/`, `/ai_models/md-pnl/`, `/etc/dogpose_*` | Added 11.3 MB `lz_pose_estimator.person.bin` | Unchanged | Updated `lz_pose_estimator.person.bin`; **added** `md-pnl/lz_pose_estimator.yolo26n_personpose_gray1_640x480_int32.bin` (3.8 MB), **added** 7-landmark RGB gesture classifier (`lz_gesture_rgb_classifier.business7lmk.bin`, 5.4 MB), upgraded Dog Pose to `640×480` QAT v2 (`dogpose_640x480_v2_qat_x5_nv12_int8_1cls.bin`), updated battery detector QAT (`beni_battery_sixpoint26`), updated SuperPoint (`superpoint_x5_l1_240x320_logsoftmax.bin`), dropped `lightfc_*` & `lightglue_x5_l5_direct` |
| **Voice / Audio / ASR** | `/ai_models/md-audio/`, `/etc/benni_v54/`, `/etc/models/` | Added offline Vosk EN + CN grammar ASR; standardized `BeniFocus275` | Unchanged | **Dropped 42 MB Vosk CN grammar** (`vosk_cn_022_grammar.weights`); kept Vosk EN; **added `/etc/benni_v54/`** (`encoded.onnx`, `fused.onnx`, `pcm.onnx`, `rows.bin` 35.5 MB) |
| **Music Beat & Games** | `/etc/music_dance_models/`, `/etc/game_audio_resource/` | Added `music_beat_small*` + `yamnet_music_demo.onnx` | Unchanged | Added **"Wooden Man"** (Stop & Go / Red Light Green Light) game assets (`/etc/game_audio_resource/wooden_man/`, 22 WAVs); music dance models unchanged |
| **Other Core Locomotion & Highlights** | `rnn_3in1`, `rnn_flat`, `rnn_recover`, `jump_*`, `/etc/highlight/models/*` | Byte-for-byte identical | Byte-for-byte identical | Byte-for-byte identical |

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
  - **Hardware key unwrap (ARM TrustZone / OP-TEE):** Unwrapping requires a 675-byte per-device `ota-device-envelope.bin` (`OTAE\x00\x03`) fetched from `POST /app/v1/user-device/{sn}/security/ota-key-envelope` using `{challenge_id, attestation_cert_der_b64, device_signature_b64}` from OP-TEE `xkm_security_device_attest` (TA cmd `0x1e`, 64-byte raw `R||S` signature). On `V26.11.19.01`, the OP-TEE TA already supports the native OTA TA path (`xkm_probe_ota_key_status` → `xkm_import_ota_key_envelope` → `xkm_open_ota_package` → sequential `xkm_decrypt_ota_chunk` starting from `file_idx=1` with 8-byte BE `chunk_idx` prefix); `xkm_legacy_ota_open` (`xkm_ecdh_ble`) is already denied (`rc=2`) on `V26.11.19.01` and only applies to older `U1`/`U2` TAs.
  - **Decrypted `0300` (`LNX6.1.83_PL5.1_V1.1.1_20261222-1152`) Security Audit Results (offline, zero-flash):**
    - **🚨 PERMANENT Hardware Anti-Rollback eFuse Burn:** `data.json` explicitly sets `"nosec_antirollback_update": 1` and `"sec_antirollback_update": 1` (`ab_sync: 0`), with `"have_anti_ver": 1` on `miniboot`, `uboot`, and `vbmeta`. `vbmeta.img` bumps `rollback_index` from `0` → **`1`** (`uboot.img` enforces `"Image rollback index is less than the stored rollback index"` against the eFuse). **Once installed and confirmed healthy, rolling back to `V26.11.19.01` (`rollback_index=0`) is permanently impossible in hardware.**
    - **U-Boot `mondo` AVB + `dm-verity` (`lz100_mondo_avb_v1`):** `vbmeta.img` now covers **`boot` (hash) + `system` (hashtree) + `mondo` (hashtree)**. `uboot.img` injects `mondo-verity` (`/dev/dm-1`) into kernel bootargs directly (`"LZ100 mondo AVB requires secure boot"`), and `S65mountall` mounts `/dev/dm-1` at `/md` `ro,noload` (refusing alternate mounts).
    - **`hbre` status:** `hbre.img` (`157 MB`, ext4, `/usr/hobot`) is **still excluded from `vbmeta.img`** and still mounted `ext4 defaults,noatime,ro` via `/etc/hb-fstab`, though `miniboot`/`uboot`/`vbmeta` rollback protection + `md_upgrade` SK3 verification mean flashing `V26.12.22.61` still permanently forfeits stock `V26.11` rollback.
    - **Debug / SELinux / OP-TEE hardening:** `mondo.img` sets `/etc/authorized_debug_profile = auth_only_service` (so `S50sshd`/`S66sshd` and `S99md_adb_guard.sh` fail closed without signed OP-TEE debug grants). `system.img` ships `/etc/selinux/lz100-policy-version = lz100-policy-v1` (currently `SELINUX=permissive` in `/etc/selinux/config`, with `S66selinux-relabel` + `S67auditd` + `S98selinux-finalize` gating `S99ota_update_check.sh` finalization). OP-TEE TA `12340001-5b4d-4e58-419c-b1d2e3f4a5b6.ta` grew from `204,400 B` → `208,656 B`.
    - **New `md_open` ("Open Access") service:** Adds `/bin/md_open` + `/etc/md_open_dds_topic_config.json` (`/cmd/open_access/set_enabled`, `/status/open_access`, `/cmd/open_access/credentials_{req,rsp}` storing keys under `/private/md_open/transport-security`), alongside `md_admin`, `md_media_trim`, and `md_peripheral_*` guards.
    - **Decrypted `0301` (`LZ110_v26.12.22.54_26122211_DB_A3_NAND`) Audit Results:** All 3 SPL binaries, `uboot_env.img`, `lpddr5_fw.bin`, `spinand-profile.conf`, and `flashall_spinand_over_x5.sh` are byte-for-byte identical to `V26.11`; `u-boot.bin` / `preboot_sign.itb` add zero new security/rollback locks (only 3 SPI-NAND bad-block fixes); `SECURITY_CONTRACT_VERSION=1` unchanged. Safe to flash standalone alongside `0200`–`023F` ESCs (`V26.12.07.01`) and `0701`/`0702` handheld controller (`V26.12.11.75` / `V26.10.19.52`) using `tools/build_peripheral_ota.py` with `0300` omitted.
    - **`md_bus_v2` SHM ring format change:** `V26.12` bumps `/dev/shm/md_bus_v2__*` ring headers from `0x180` (`V26.11`) to `fmt=6, hdr=0x2c0` (offset stored at u32 `0x38`); `/cmd/control/ctrl_cmd` payload remains 144 B.
    - **`md_upgrade_config.LZ110.toml`:** `require_scheme_a_signature` is still `false` in `V26.12.22.61` (though `md_upgrade` enforces `x5_bsp` + SK3 verification on signed bundles).
  - **Peripheral updates:** First ESC bump since `V26.09` (`0200`–`023F` → `V26.12.07.01`), Charging Base `CB_UWB` (`0503`) + Treat Launcher (`0900`) → `V26.12.16.57`, Handheld Controller `RC_UWB` (`07x1`) → `V26.12.11.75` (flashed wirelessly over UWB).
