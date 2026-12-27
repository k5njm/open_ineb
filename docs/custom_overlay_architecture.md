# Rooted `V26.11` Base + Reversible `/blackbox` Overlay & Custom App Architecture

This guide documents a brick-resistant, zero-eFuse-burn strategy for running newer `/md` firmware userlands (such as `V26.12.22.61`'s Front Tracking, Tail Follow, and Auto-Jump v3 models) and custom Linux software on a rooted `V26.11.19.01` Beni (`LZ110`), while preserving both core modding tenets:

1. **Retain root / ability to root** (`V26.11.19.01` + [Latchkey](https://github.com/a-bissell/Latchkey), `Nosecure = 0`, `Secure = 0`).
2. **Retain stock rollback & recovery** (never burn hardware anti-rollback eFuses; keep an untouched stock fallback slot).

---

## 1. A/B Partition & Storage Layout

| Partition / Mount | Slot / Role | State & Verification | Recommended Strategy |
| :--- | :--- | :--- | :--- |
| **Slot B** (`*_b`) | Fallback | Pristine stock `V26.11.19.01` (`rollback_index = 0`) | **Keep 100% untouched** as U-Boot automatic rollback safety net |
| **Slot A** (`boot_a`, `system_a`, `vbmeta_a`, `mondo_a`) | Primary OS | Stock `V26.11.19.01` (`dm-verity` on `/` and `/md`) | **Keep untouched** so `dm-verity` and `S99ota_update_check.sh` always pass cleanly |
| **`hbre_a`** (`/usr/hobot`, 125 MB, `ro`, ~16 MB free) | Root anchor | Plain ext4 (excluded from `vbmeta`) | Hosts minimal [Latchkey](https://github.com/a-bissell/Latchkey) hook (`md_sshd` on `:2222` + optional boot launcher into `/blackbox/opt/init.d/`) |
| **`/private`** (`rw`) | Factory calibration | IMU/stereo/UWB/motor calibration, SN tree, identity | **Read-only backup only — never modify** |
| **`/blackbox`** (23 GB, ~12 GB free) | **Custom & Overlay storage** | Plain ext4 (`rw,relatime`, **executable**, no `noexec`, survives slot switches & OTAs) | Hosts `/blackbox/overlays/` (newer `/md` images) and `/blackbox/opt/` (all custom apps, tools, Python, chroots) |

---

## 2. Layering `V26.12.22.61` `/md` Without Flashing `V26.12` Bootloaders

Flashing `V26.12.22.61` (`0300`) directly is a **permanent one-way trap** (`sec_antirollback_update=1`, `nosec_antirollback_update=1`, `vbmeta` `rollback_index=1` + U-Boot `mondo-verity`). However, once `V26.12.22.61` is decrypted offline using a rooted robot's OP-TEE TA, its `/md` userland (`mondo.img`) can be layered non-destructively on top of rooted `V26.11.19.01`:

### Verified Compatibility (`V26.11.19.01` host ↔ `V26.12.22.61` `/md`)
- **Kernel & libc:** Identical Linux `6.1.83-rt28-DR-PL5.1_V1.1.1` (`aarch64`) and `glibc 2.35`.
- **Shared library ABI:** All **52** `V26.12.22.61` `aarch64` `/md/bin/md_*` binaries have **0 missing shared libraries** against `V26.11.19.01`'s `/lib` + `/usr/lib` + `/usr/hobot/lib` + `V26.12`'s own `/md/{lib,deps,etc}`.
- **Loop device support:** `/dev/loop0..3` is present in the stock kernel (`overlayfs` is not compiled in).

### Reversible Writable-Image Approach (Hardware-Verified)
1. **Why not overwrite `mondo_a` directly?** `V26.11.19.01`'s verified `system_a` enforces `dm-verity` on `/dev/block/by-name/mondo_a` via `/etc/lz100-mondo-verity.conf`; modifying `mondo_a` fails boot and triggers U-Boot rollback to Slot B.
2. **Instead, build a writable ext4 image on `/blackbox/overlays/`:**
   - Create a 1.5 GB ext4 image (`/blackbox/overlays/v26_12_custom_md.img`) populated from the decrypted `V26.12.22.61` `mondo.img` (1.0 GB), plus a 2-line `/blackbox/overlays/v26_12_etc_version` file matching `V26.12.22.61`'s `/etc/version`.
   - Because it is a **writable ext4 image**, custom models, configs, scripts, or patched binaries can be layered directly inside it on top of `V26.12.22.61`.
3. **Critical Boot-Order & AVB Verification Detail (`S90` → `S99` → Overlay → Wi-Fi):**
   - `S99ota_update_check.sh` runs `/usr/sbin/lz100-mondo-check`, which verifies that `/md` has **exactly one** mount entry from `/dev/dm-1` mounted `ro` before confirming the slot once `/run/lz100-mondo-apps-ready` appears.
   - Therefore, the detached boot hook launched from `hbre_a` (`/usr/hobot/bin/cam-service`, see [`tools/device_opt/init.d/`](../tools/device_opt/init.d/)) **must wait for `/run/lz100-mondo-apps-ready` first**, then run in strict order:
     1. **`10-v26-12-overlay.sh`** *(opt-in via `/blackbox/overlays/enable_v26_12`)*: Stops the `V26.11` `/md` stack, bind-mounts `/blackbox/overlays/v26_12_etc_version` over `/etc/version`, loop-mounts `/blackbox/overlays/v26_12_custom_md.img` (`rw`) over `/md`, removes the cached `/blackbox/upgrade/.boot_id` (so `V26.12` `md_upgrade` refreshes `[X5Core] = 26.12.22.61` instead of reporting `V 00.00.00.00` in the companion app), starts all 25 `V26.12` daemons (including `md_admin` & `md_open`), and verifies health — automatically reverting to stock rooted `V26.11` if any check fails.
     2. **`20-net-sta-softap.sh`**: Runs *after* the final `md_sys` finishes Wi-Fi init (otherwise `md_sys` startup resets `wlan0`), joins home Wi-Fi STA on `wlan0`, and brings up channel-synced SoftAP (`192.168.7.1`) on `wlan1` using `/md/deps/hostapd/bin/hostapd` (stripping `ht_capab=` so HT40- channels like 40/48/153/161 never fail `hostapd`). Includes a 12s post-settle guard and automatic fallback to standalone SoftAP if away from home Wi-Fi.
   - **Instant recovery:** Because `Latchkey` SSH (`:2222`) runs from `hbre` independently of `/md`, removing `/blackbox/overlays/enable_v26_12` and rebooting always restores pure rooted `V26.11.19.01`.

### Simultaneous STA + SoftAP & Power Management Utilities
- **Simultaneous Wi-Fi STA + SoftAP:** Beni's Wi-Fi radio supports `managed <= 1, AP <= 1, #channels <= 1`. Syncing `wlan1`'s `hostapd` channel to `wlan0`'s STA channel allows LAN SSH/Web UI **and** the stock companion app over `192.168.7.1` at the same time (stock `/usr/sbin/hostapd` rejects WPA3-SAE/802.11ax — use `/md/deps/hostapd/bin/hostapd`).
- **Low-Power Desk Mode (`tools/device_opt/desk-mode` & `a350-power`):** Suspends heavy perception/RL daemons, switches CPU/BPU/GPU/DDR governors to `powersave` (CPU `1800 → 300 MHz`, DDR `4266 → 266 MHz`), and optionally powers off the A350 camera SoC (`--deep`) via `gpio498/362/467/466` while keeping SSH (`:2222`), `wlan0`, and `md_sys` live.
- **Tethered USB-C Ethernet (`tools/device_opt/usb-net-gadget`):** Opt-in CDC-ECM gadget (`10.66.0.1/24` + non-default-route `dnsmasq` DHCP) on external USB-C (`35300000.usb`) for field debugging without touching internal A350 `usb0`.
- **PMU SHM Ring (`tools/device_opt/beni-soc.c`):** `V26.12` changed `/dev/shm/md_bus_v2__*` ring headers from `0x180` (`V26.11`) to `fmt=6, hdr=0x2c0` (stored as u32 at offset `0x38`); `beni-soc` auto-detects both.

### Non-`/md` Differences in `V26.12.22.61` (`system.img` & `hbre.img`)
Offline diffing of `V26.11.19.01` vs decrypted `V26.12.22.61` shows that almost all changes in `system.img` are SELinux/auditd/SSH lockdown (`S66selinux-relabel`, `S67auditd`, `S98selinux-finalize`, `S66sshd`, `70-lz100-selinux.rules`) that we intentionally exclude. The only non-security items outside `/md` are:

| Path in `V26.12.22.61` | What Changed | How to Handle on `V26.11` Base |
| :--- | :--- | :--- |
| `system:/etc/init.d/md_app_autostart.conf` | Adds **`md_admin`** and **`md_open`** (Open Access credential service) | Start `md_admin` & `md_open` from `/blackbox/opt/` wrapper after mounting `/md` |
| `system:/etc/init.d/S15md_rt_pools` + `mdctl.sh` | Optional cgroup v2 3-pool CPU isolation (`rt`, `algo`, `sys`) | Explicitly coded as non-blocking/optional; can be copied to `/blackbox/opt/` and invoked optionally |
| `system:/etc/sysctl.d/90-x5-adb-socket-buf.conf` | Raises `net.core.{r,w}mem_max = 1048576` (1 MiB) for X5↔A350 ADB | Apply via `sysctl -w` in boot script |
| `hbre:/usr/hobot/lib/` | 0 added/removed libs; minor size updates in 4 camera libs (`libaectrl`, `libcam_device`, `libcam_engine`, `libcamdev_manager`) + 2 OTA libs | Test stock `V26.11` `hbre` first; if `md_camera` needs them, bind-mount those 4 `.so`s from `/blackbox` |
| `system:/lib/optee_armtz/12340001-*.ta` | Grew 204 KB → 208 KB (vendor-signed TA) | Leave stock `V26.11` TA unless a specific `V26.12` feature fails a TA call (signed TA can also be tested via bind-mount over `/lib/optee_armtz` if ever needed) |

---

## 3. Peripheral Firmware Updates (`0200`–`0A00`)

The non-X5 modules in `V26.12.22.61` fall into **two very different categories**:

### Category A: Bare-Metal MCU Blobs (Low Risk, Reversible, Hardware-Verified)
- **`0200`–`023F`** (all 7 ESCs, 34 KB each: `V26.09.12.77` → `V26.12.07.01`) — **hardware-verified live flash**
- **`0702`** (Handheld Controller `RC_MCU`, 15.8 KB: `V26.09.18.52` → `V26.10.19.52`) + **`0701`** (Handheld Controller `RC_UWB`, 151 KB: `V26.09.18.52` → `V26.12.11.75`) — **hardware-verified live wireless flash over UWB**
- **`0503`** (Charging Base `CB_UWB`, 150 KB: `V26.11.09.49` → `V26.12.16.57`, only needed if using the optional dock)
- **`0900`** (Treat Launcher, 148 KB: `V26.11.18.68` → `V26.12.16.57`, only needed if using the optional payload)

**Key properties:**
- Plain raw ARM Cortex-M binary blobs (vector table at offset `0x00`). They are **only encrypted in transit** inside `normal.user_ota.zip` (SK3); once stream-decrypted via OP-TEE (`tools/xkm_stream.c`), they are identical in format to `V26.11` blobs and downgradeable.
- **Handheld UWB Controller note:** `md_upgrade` flashes `RC_MCU` (`order=1`) then `RC_UWB` (`order=2`) wirelessly through `md_sys`'s onboard UWB bridge while the controller is powered on in range. Note that `md_upgrade` also attempts unpaired slot `rc1` (`0711`/`0712`), so the outer task may report `PERIPHERAL_STEP_FAILED` at the very end even though `rc0` (`0702` + `0701`) completed with `error=0` and full confirmed byte counts — verify live versions in `/private/version.toml`.

### Category B: `0301` A350 Vision SoC (278 MB — Audited Clean & Hardware-Verified)
- **`0301`** (`V26.10.27.92` → `V26.12.22.54`) is a **full second embedded Linux SoC** (`preboot_sign.itb`, `spl_im_signed_nand.img.pro.enc`, `u-boot.bin`, `boot.itb`, `dsp_idram_sram_fw_0.bin`, `system.ubi`, `rootfs.ubi`, `md.ubi`), flashed from X5 over internal USB/fastboot.
- **Offline `V26.12.22.54` Audit Verdict (Green Light):** All 3 SPL images, `uboot_env.img`, `lpddr5_fw.bin`, `spinand-profile.conf`, and `flashall_spinand_over_x5.sh` are byte-for-byte identical to `V26.11`; `u-boot.bin` / `preboot_sign.itb` add zero new security/rollback strings (only 3 SPI-NAND bad-block fixes); `SECURITY_CONTRACT_VERSION=1` is unchanged and 100% downgradeable back to `V26.11`. **Hardware-verified live flash** (`26.10.27.92` → `26.12.22.54`) with X5 eFuses untouched (`0 / 0`).

### How to Install Selected Peripheral Updates (No Custom Flasher Needed)
- Both `V26.11.19.01` and `V26.12.22.61` `md_upgrade` ship with `require_scheme_a_signature = false` and accept unsigned `.plain.unsign` peripheral-only ZIPs.
- Use [`tools/build_peripheral_ota.py`](../tools/build_peripheral_ota.py) (which **hard-blocks `0300` X5**) to package only the decrypted peripherals you want, then push via `tools/ota_client.py` (or over an SSH-tunneled UCP `:9007` + HTTPS `:8085` relay if your laptop firewall drops LAN UDP replies).

---

## 4. Installing Linux Programs & Custom Apps on Beni

Because `/`, `/md`, and `/usr/hobot` are mounted read-only (and `/` + `/md` are `dm-verity` verified), all custom software should live under **`/blackbox/opt/`** (12 GB free, RW, executable ext4):

```text
/blackbox/
├── overlays/
│   ├── v26_12_custom_md.img   # Writable 1.5 GB ext4 copy of decrypted V26.12 /md + custom mods
│   └── enable_v26_12          # Toggle file (remove + reboot for instant recovery to V26.11)
└── opt/
    ├── bin/                   # Static / standalone aarch64 binaries (Go, Rust musl, C/C++, Tailscale, tmux, socat)
    ├── init.d/                # Boot scripts invoked from Latchkey's hbre hook
    ├── py/                    # Relocatable aarch64 CPython + venv (zenoh, numpy, fastapi, etc.)
    └── ubuntu/                # Optional Ubuntu 22.04 (jammy, glibc 2.35) arm64 chroot for full apt
```

### Three Clean Tiers for Running Linux Software
1. **Standalone / Static `aarch64` Binaries (`/blackbox/opt/bin/`):**
   - Best for low-overhead daemons, custom controllers, Tailscale, `tmux`, `htop`, `socat`.
   - Build natively on an `aarch64` Linux host (`nm1o`) with `CGO_ENABLED=0` (Go), `aarch64-unknown-linux-musl` (Rust), or C/C++ targeting `glibc <= 2.35` (or static).
2. **Relocatable Python 3 (`/blackbox/opt/py/`):**
   - Stock Beni ships `busybox` without `python3`. Unpacking a relocatable `aarch64-unknown-linux-gnu` build (e.g., `python-build-standalone`, ~40 MB) into `/blackbox/opt/py/` gives full Python 3.12 + `eclipse-zenoh` directly against Beni's live network, `/dev`, and Zenoh/DDS stack.
3. **Ubuntu 22.04 `arm64` `chroot` (`/blackbox/opt/ubuntu/`):**
   - Beni ships `/usr/sbin/chroot` and uses **`glibc 2.35`** — the exact glibc version in **Ubuntu 22.04 (`jammy`)**.
   - Unpack `ubuntu-base-22.04-arm64` (~30 MB) into `/blackbox/opt/ubuntu/`, bind-mount `/dev`, `/proc`, `/sys`, `/run`, `/blackbox`, `/md`, and use standard `apt install` for heavy tooling (`ffmpeg`, `tcpdump`, `strace`, `gdb`, `git`, `ros2`) with zero modifications to `/`.
