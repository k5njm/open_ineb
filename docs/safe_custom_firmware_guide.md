# Boot Verification Audit & Brick-Resistant Custom Firmware Guide

This guide documents the verified boot chain (`uboot.img`, `vbmeta.img`, `ota_process`, and `md_upgrade`) across `V26.10.28.04` and `V26.11.19.01`, and defines the safest path for customizing Beni without bricking the robot.

---

## 1. Verified Boot & OTA Audit (`vbmeta.img`, `ota_process`, `md_upgrade`)

### 1.1 What `vbmeta.img` Actually Verifies
Parsing `vbmeta.img` (AVB 1.0, RSA-2048 `algo=1`, `flags=0x0`, `rollback_index=0`) reveals **only 3 descriptors**:
1. **Hash descriptor (Tag 2):** `boot` (`sha256`, 13.5 MB)
2. **Hashtree descriptor (Tag 1):** `system` (`sha1`)
3. **Kernel cmdline descriptor (Tag 3):** `dm-mod.create="dm-verity,,,ro,... $(SYSTEM_PART) ... restart_on_corruption"`

**Critical finding (`V26.10.28.04` vs `V26.11+`):**
- On `V26.10.28.04`, `mondo_a` / `mondo_b` (1.0 GB ext4 mounted RW at `/md`) is not covered by `vbmeta.img` or `dm-verity`.
- **However, on `V26.11+` builds (`dm-verity` / `shared_blocks`):** `mondo.img` may be built with `shared_blocks` (`RO_COMPAT 0x4000`, read-only deduplicated ext4) and/or covered by `dm-verity` (`/etc/lz100-mondo-verity.conf`, `/etc/lz100-mondo-avb`, `vbmeta.img`). Modifying `mondo.img` in-place when `dm-verity` or `shared_blocks` is active—or pairing a `shared_blocks` `mondo.img` with a `system.img` whose `/etc/hb-fstab` mounts `/md` `rw`—causes `/md` to fail to mount at boot. For `V26.11+`, use the unsigned `hbre` partition approach (see [a-bissell/BeniBust](https://github.com/a-bissell/BeniBust)). `tools/customize_fw.py` automatically checks for and refuses `dm-verity` / `shared_blocks` `mondo.img` targets.

### 1.2 What `ota_process` (`/usr/hobot/bin/ota_tool`) Checks
Analysis of `ota_process` (unstripped AArch64 ELF with DWARF debug info) via `rea` shows:
- **A/B Slot Management (`ota_boot_control.c`):** Uses the `misc` partition (`ab_select` in U-Boot) with `tries_remaining` and `bootctrl_mark_boot_successful` (invoked by `S99ota_update_check.sh` via `/usr/hobot/bin/ota_tool -b`).
- **Partial A/B Updates (`up_partition.c`):** `copy_unupgraded_ab_parts` automatically copies any A/B partition *not* listed in `data.json`'s `update_partition` array from the active slot to the inactive slot before switching slots.
- **Anti-Rollback (`ota_antirollback.c`):** Enforces consistency across `miniboot`, `uboot`, and `vbmeta`, and validates `boot` + `vbmeta` + `system` match (`partition boot vbmeta and system not match!`).
- **Integrity:** Validates each partition image against its MD5 sum in `data.json`.

### 1.3 What `md_upgrade` (On-Robot OTA Daemon) Checks
Inspecting `/md/bin/md_upgrade` (Rust binary) in **both `V26.10.28.04` and `V26.11.19.01`** shows:
- `md_upgrade_config.LZ110.toml` sets `enable_signature_check = true` and `signature_public_key = "/etc/md_upgrade/signing_key.pub"`, **but `/etc/md_upgrade/signing_key.pub` does not exist in `system.img`**.
- The binary itself explicitly contains unimplemented stubs:
  - `"RSA decryption not yet implemented"`
  - `"AES-GCM decryption not yet implemented"`
  - `"RSA signature verification not yet implemented"`
  - `"Plain package processed successfully"`
- Official production builds (`V26.10.28.04`, `V26.11.19.01`) ship as `*.plain.unsign` with `enable_security: false`.

### 1.4 `V26.12.22.61` ("U3 Transition Package" / SK3 + `Full7` + Anti-Rollback eFuse Lockdown)

Auditing the `V26.12.22.61` (`U3过渡包`) transition bundle (`bootstrap.user_ota.zip` + `normal.user_ota.zip`, queried with `transition_bundle_schema: 1`) reveals a major security transition from earlier `.plain.unsign` releases:

1. **Two-Stage Transition Bundle:**
   - **Stage 1 (`bootstrap.user_ota.zip`, `V26.12.22.98`, `.plain.unsign`, 63.4 MB):** Accepted by stock `V26.09`–`V26.11` `md_upgrade`. Its `ota_process` is a bash launcher (`handoff.sh`, `follow-on.sh`) that verifies stock cohort hashes (`U1`–`U2.6`) and runs `md_upgrade.new` live in a private mount namespace (`ro-runtime` on read-only `/md`) alongside `libkeymanager_ca.so.0`, `/md/etc/ota-k1-public.pem`, and `/md/etc/ota-legacy.json`.
   - **Stage 2 (`normal.user_ota.zip`, `V26.12.22.61`, `.secure.sign`, 1053 MB):** Every module (`0300` X5, `0301` A3, all MCUs) is **SK3 encrypted** (64 KiB chunked AES-256-GCM; 16-byte GCM tag per chunk) with `ota-security.bin` (`OTAD` v3) + 512-byte RSA-4096 `ota-security.bin.signature` and `[extensions.x5_bsp] schema = 2` (`signature_hex`).
2. **Real Cryptographic Verification & Hardware Key Storage (ARM TrustZone / OP-TEE):**
   - `md_upgrade.new` replaces the old `"not yet implemented"` stubs with real `libcrypto.so.1.1` (`RSA_verify`) and `libkeymanager_ca.so.0` (OP-TEE `TEEC_InvokeCommand` + `libefuse.so.1`) calls.
   - The Horizon X5 uses **ARM TrustZone (OP-TEE OS)** with eFuse-backed HUK and eMMC RPMB (`xkm_read_rpmb_rollback`/`xkm_write_rpmb_rollback`). The robot's factory P-256 device private key stays sealed inside OP-TEE Secure World.
   - For SK3 decryption on `V26.09`–`V26.11` (`xkm_legacy_ota_open`), `libkeymanager_ca.so.0` verifies `ota-security.bin.signature` and the 675-byte cloud-fetched `ota-device-envelope.bin` against `ota-k1-public.pem`, asks the OP-TEE TA (`xkm_ecdh_ble`) to compute the ECDH shared secret using the sealed device key, derives the unwrap key via HKDF-SHA256 (`HMAC`), unwraps the firmware AES-256-GCM key (`gcm_open`), and decrypts 64 KiB chunks in userspace. Newer TA-backed firmware (`xkm_open_ota_package` / `xkm_decrypt_ota_chunk`) performs unwrap + chunk decryption inside OP-TEE.
3. **`Full7` Migration, `ab_sync`, SELinux & Hardware Anti-Rollback eFuse:**
   - `md_upgrade.new`'s `x5_ota_tool/authenticated_launcher.rs` and `migration.rs` orchestrate a `Full7` migration (`LZ110-FULL7-PROD-STOCK-V0`) that verifies `[extensions.x5_bsp].signature_hex` against `/usr/hobot/share/ota/public_key.pem` (pinned SHA-256 `b7ff2a2758bf1a3d6756ad2175cdc5d0d36fb0e65beb86317f80199497470e4a`), migrates `/md` to `lz100_mondo_avb_v1` + SELinux (`/run/lz100-selinux-ready`), supports `ab_sync` (overwriting **both** A/B slots), and runs post-reboot `ota_tool --full7-confirm` with `sec_antirollback_update` / `full7-efuse-*.json` (`drobot_efuse_sec_anti_write`).
   - `md_upgrade.new` also adds `require_scheme_a_signature` (`false` in `bootstrap`, configurable to `true` in `V26.12.22.61`'s encrypted `mondo.img`), which blocks unsigned `ota_process` patches (including `BeniBust`).

> [!CAUTION]
> **Do NOT install `V26.12.22.61` (`U3过渡包`) on a robot you want to keep rootable or rollback-capable.** Because `0300` is SK3-encrypted, `ab_sync` overwrites the fallback A/B slot, and `Full7` boot confirmation (`--full7-confirm` / `sec_antirollback_update`) can increment hardware anti-rollback eFuses, installing it blind risks **irreversibly blocking downgrades to `V26.09`/`V26.10`/`V26.11` and breaking `BeniBust`**.

> [!WARNING]
> **Do NOT blindly install future official Mondo OTA updates** once you unbox Beni. Always archive and audit new releases with `tools/fetch_ota.py` before installing them.

---

## 2. Partition Risk Matrix

| Partition(s) | Risk Level | Why |
| :--- | :--- | :--- |
| **`mondo_a` / `mondo_b`** (`/md`) | **Lowest** | Not covered by `vbmeta`/`dm-verity`; A/B slotted; contains all Mondo daemons, configs, RL policies, and `/md/etc/authorized_debug_profile` |
| `hbre_a` / `hbre_b` | Low | Not covered by `vbmeta`, A/B slotted, rarely needs changes |
| `boot_a/b`, `system_a/b`, `vbmeta_a/b` | **High** | Covered by AVB (`vbmeta` RSA-2048 signature) and `dm-verity` (`restart_on_corruption`); modifying without valid signing breaks boot on that slot (though U-Boot A/B should fall back to the other slot) |
| `miniboot`, `uboot_a/b`, `gpt` | **Critical (Hard-Brick Risk)** | Anti-rollback protected; corrupting early bootloader prevents recovery without UART/USB-boot hardware teardown |
| `private` | **Critical (Data-Loss Risk)** | Unique per-robot SN tree, factory IMU/stereo/motor calibration, and certs — **never format or overwrite** |
| MCU firmwares (`ESC`, `PMU`, `BAT`, `RC`, `A350`) | **High** | Not A/B slotted; failed flash can require physical SWD/UART/fastboot recovery |

---

## 3. Safest Custom Firmware Install Process (Step-by-Step)

### Phase 0: Pre-Flight After Unboxing (Zero Flash Risk)
1. **Stay offline initially** (do not let the official Mondo app auto-upgrade firmware before checking what version shipped from the factory).
2. Connect to Beni over Wi-Fi (`192.168.7.1`) and/or USB-C to record:
   - Exact factory firmware version, `board_id`, `batch_id`, and `mondo_partition_size`.
   - Confirm whether `md_upgrade` on the factory build matches our `V26.10.28.04` / `V26.11.19.01` findings.

### Phase 1: Minimal `mondo.img`-Only Unlock (Enabling SSH & ADB Safely)
Instead of building a full custom OS on day one, make the **smallest possible, reversible modification** to `mondo.img`:
1. Start from the exact stock `mondo.img` matching your robot's current version (or `V26.10.28.04` / `V26.11.19.01`).
2. Inside `mondo.img`:
   - **Remove `/etc/authorized_debug_profile`** — unlocks USB-C ADB (`VID=0x3a29, PID=0x0010`, root `adb shell` with no password required) and allows `S50sshd` to start.
   - **Add key-only SSH using your own public key** (since `/etc/shadow` in read-only `system.img` has a hashed `root` password and no `/root/.ssh/authorized_keys`): place your public key at `/md/etc/user_authorized_keys` and add a lightweight autostart entry in `/md/bin/` (started by `mdctl.sh`) that runs:
     ```sh
     /usr/sbin/sshd -p 2222 -o AuthorizedKeysFile=/md/etc/user_authorized_keys -o PasswordAuthentication=no -o PermitRootLogin=prohibit-password
     ```
     This gives passwordless, key-authenticated root SSH over both Wi-Fi (`192.168.7.1:2222`) and USB-C RNDIS (`192.168.123.1:2222`) without modifying `system.img`.
   - **Leave every other daemon—especially `md_upgrade` and `md_netmanager`—100% untouched** so OTA recovery and Wi-Fi AP stay fully functional.
3. Package a **minimal `0300` (`X5`) OTA ZIP** whose `data.json` sets:
   - `"update_partition": ["mondo"]` (ONLY `mondo` — do NOT include `miniboot`, `uboot`, `vbmeta`, `boot`, `system`, or any MCU modules!).
   - Updated MD5 sum for your modified `mondo.img`.
4. Upload via `http://192.168.7.1:8080/v2/upgrades/{uuid}/upload` and trigger via `/cmd/ota/upgrade_control_req`.
   - `ota_process` copies the untouched, signed `uboot`/`vbmeta`/`boot`/`system`/`hbre` to the inactive slot, flashes only your modified `mondo.img` to the inactive slot, and switches slots.
   - Your original stock slot remains **100% intact** on eMMC.

> [!WARNING]
> **Critical Bricking Hazard on `V26.10.x` (`S99ota_update_check.sh`):** `S99ota_update_check.sh` lives in `system.img`, not `mondo.img`. On firmware up to `V26.10.x`, it runs `/usr/hobot/bin/ota_tool -b` **unconditionally** (without checking `/run/lz100-mondo-apps-ready`, which was added in `V26.11.19.01`). That means if a custom `mondo.img` fails to mount `/md` or start `md_netmanager`/`md_upgrade`/`sshd`, `system.img` still boots and **permanently commits the broken slot as `successful_boot=1`**, disabling U-Boot A/B auto-rollback. `tools/customize_fw.py` checks `S99ota_update_check.sh` and blocks ungated builds unless `--allow-ungated-slot-commit` is explicitly passed.

### Phase 2: Full Backup & Iterative Open-Source Development
Once SSH/ADB is live:
1. **Back up `/private`** (factory calibration, SN tree, certs) and dump the active partition table + `ubootenv`/`misc` to your Mac before changing anything else.
2. Develop and test custom open-source services (e.g., custom Zenoh/ROS 2 bridge, custom RL policies in `/md/etc/onnx/p0/`, or replacing `md_control`/`md_gateway`) live over SSH/ADB or by toggling entries in `/md/etc/.config/md_app_autostart.conf`—no reflashing required for day-to-day iteration!
3. If anything ever goes wrong, you can either revert your changes over SSH/ADB, switch back to the untouched stock A/B slot, or re-flash the archived stock `V26.10.28.04` / `V26.11.19.01` ZIP.
