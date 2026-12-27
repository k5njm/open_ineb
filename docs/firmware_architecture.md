# Beni (`LZ110` / `LZ100`) Firmware & Hardware Architecture

Documented from inspecting official `lz110` firmware archives (`V26.10.28.04` – `V26.12.22.61`, `board_id=0x3001`, `batch_id=lz100-PRE-20260601-001`, `1GB`), cross-checked with the 62-build catalog audit in [`saphid/beni-lab`](https://github.com/saphid/beni-lab).

## 1. Firmware Package Layout

Through `V26.12.04.01`, OTA ZIPs ship a TOML manifest (`lz110_0000_*.mass.cfg.plain.unsign`) and unencrypted, unsigned module payloads (`*.mass.fw.plain.unsign`); `V26.12.22.61` introduces AES-encrypted outer payloads decrypted on-device by `md_upgrade` via OP-TEE `xkm`. `V26.11.19.01` adds a 20th module (`0900`, Treat Launcher):

| Part ID | `device_type` | Size | Format | Role |
| :--- | :--- | ---: | :--- | :--- |
| `0000` | Manifest | 3.5 KB | TOML | Package version, module SHA-256 checksums, concurrency strategy (`max_concurrent=2`) |
| `0300` | **`X5`** | ~440–624 MB | ZIP | **Primary Compute SoC** — Horizon/D-Robotics X5 (ARM64 Linux `6.1.83-rt28`, eMMC A/B; update-only, no GPT/`private`). `V26.10.28.04` is the final `lz110` build shipping `miniboot`/`uboot`/`hbre` (10 files); `V26.11.11.01+` drops them (7 files). |
| `0301` | **`A3`** | ~328 MB | ZIP | **Secondary / Camera SoC** — `lz110_a350` (`im,argosv3`, ARM64 Linux `6.6.17-rt23` + Vision DSP + `ICM42670` IMU, SPI-NAND UBI). **Complete blank-chip factory kit** flashed over X5. |
| `0800` | **`DONGLE`** | 85 MB | RAR5 | **SIMCom SIM7600G-M11** / Qualcomm MDM9607 LTE modem firmware (`LE20B01V07SIM7600G-M11_OTA_CUS_MDJQR/`: QFIL-complete except per-device `0:EFS2`). |
| `0200`–`0202`, `023F` | **`ESC`** | 33 KB × 4 | Raw ARM Cortex-M | Motor / joint ESC app images (`+0x3000` above separate MCU bootloader) |
| `0500` | **`CHARGER` / PMU** | 43 KB | Raw ARM Cortex-M | Onboard torso PMU (`cms32c030` running FreeRTOS `10.3.1`, `+0x4000` above bootloader) |
| `0503` | **`CB`** | 149 KB | Raw MKSemi MK8000 | Optional **Charging Base UWB** dock module (`CB_UWB`, UWB SDK V3.0.5 + SK6805 status LEDs) |
| `0504` | **`IP2369`** | 27 KB | Opaque blob | Injoinic IP2369 4S USB-C PD 45 W charger controller firmware |
| `0701`–`0731` | **`RC-UWB`** | 151 KB × 4 | Raw MKSemi MK8000 | Motion Tracker UWB SoC (ranging/AoA, joystick ADC, IMU, wireless UWB DFU) — see [hardware §5.1](hardware.md#51-motion-tracker-uwb-link) |
| `0702`–`0732` | **`RC-BTN`** | 16 KB × 4 | Raw Cortex-M0 (`0x08003000`, ~3 KB SRAM) | Motion Tracker helper MCU (`mBRC-MCU`, buttons/power/vibration), UART-bridged to `07x1` |
| `0900` | **`TL`** | 142 KB | Raw MKSemi MK8000 | UWB Treat Launcher accessory (`UWB Treat Launcher run!`); **new in `V26.11.19.01`** |
| `0A00` | **`BAT`** | 38 KB | Raw STM32 (`0x08002000`) | Smart 4S battery BMS MCU (`NB401`) |

---

## 2. Primary Compute SoC (`0300` — Horizon X5)

- **OS:** Linux `6.1.83-rt28` PREEMPT_RT (`LNX6.1.83_PL5.1_V1.1.1`)
- **AVB & Signing Timeline:**
  - Every archived X5 `vbmeta.img` is signed with **AVB 1.0 `SHA256_RSA2048`** (`rollback_index = 0`, `flags = 0`) against a 520-byte RSA-2048 key embedded in `uboot.img`: **Key A** (`f1b00f9e...`) on early/unfused `sisyphus` dev boards and **Key B** (`5e2bf979...`) on all `lz100`/`lz110` production units (`batch="lz100-PRE-20260601-001"`).
  - **`V26.11.11.01` Hardening Inflection:** Drops `miniboot`/`uboot`/`hbre` from `0300`, converts `mondo.img` (`/md`) from writable ext4 to read-only `shared_blocks` `dm-verity` (`lz100_mondo_system_verity_v1`) pinned inside AVB-signed `system.img:/etc/lz100-mondo-verity.conf`, adds `bootverify` to `vbmeta`, gates `S99ota_update_check.sh` on `lz100-mondo-check`, and adds RSA-SHA256 ZIP signature hooks in `ota_process` referencing `/usr/hobot/share/ota/public_key.pem` (775 B RSA-4096 PKCS#1 present in `hbre.img`).
- **Storage:** eMMC with full **A/B seamless OTA partitioning** (`gpt.conf`):
  - `miniboot` / `miniboot_bak1` (2.3 MB)
  - `uboot_a` / `uboot_b` (2.0 MB) + `ubootenv` (256 KB) + `misc` (4 KB)
  - `vbmeta_a` / `vbmeta_b` (16 KB, Android Verified Boot metadata)
  - `boot_a` / `boot_b` (15 MB, kernel + DTB)
  - `system_a` / `system_b` (250 MB, base Linux rootfs, `dm-verity`)
  - `hbre_a` / `hbre_b` (150 MB, Horizon BPU runtime — unsigned, not covered by `vbmeta`)
  - **`mondo_a` / `mondo_b` (1.0 GB)** — Mondo robotics application stack (`rw` on `V26.10.28.04`, `ro` `dm-verity` on `V26.11.11.01+`)
  - `private` (20 MB, **irreplaceable per-device SN/UWB calibration**), `internal` (~16 GiB exFAT user media), `blackbox` (50 MiB ext4 logs)
- **On-device Updater:** Includes `ota_process` (274 KB on `V26.10` / 370 KB on `V26.11+`) and `data.json` with MD5 sums and anti-rollback flags (`sec_antirollback_update = 0`, `nosec_antirollback_update = 0` on all archived `.plain` builds).

---

## 3. Secondary / Vision SoC (`0301` — `lz110_a350`)

- **OS & Hardware:** `im,argosv3`, ARM64 Linux `6.6.17-rt23` (systemd), Vision DSP, LPDDR5, **ICM42670** camera IMU.
- **Layout:** `common-plus-images-nand-v4` supporting both 256 MB and 512 MB SPI-NAND flash (`nand-256`, `nand-512`) — complete blank-chip factory recovery kit.
- **Boot Chain:** Signature-authenticated SPL (`*.pro.enc`) → `preboot_sign.itb` (ATF, U-Boot, OP-TEE, SCP) → `boot.itb` + `lpddr5_fw.bin` + `dsp_idram_sram_fw_0.bin`
- **UBI Volumes:** `rootfs.ubi`, `system.ubi`, `md.ubi`, `userdata.ubi`
- **Flashing:** Managed from the X5 host via `flashall_spinand_over_x5.sh` (drives X5 GPIO `466` `A3_BOOT_MODE` → BootROM `696d:7633` → fastboot `3902:7634` → `oem gen_spinand_header`).
