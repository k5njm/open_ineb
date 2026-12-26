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

### Reversible Writable-Image Approach
1. **Why not overwrite `mondo_a` directly?** `V26.11.19.01`'s verified `system_a` enforces `dm-verity` on `/dev/block/by-name/mondo_a` via `/etc/lz100-mondo-verity.conf`; modifying `mondo_a` fails boot and triggers U-Boot rollback to Slot B.
2. **Instead, build a writable ext4 image on `/blackbox/overlays/`:**
   - Create a 1.5 GB ext4 image (`/blackbox/overlays/v26_12_custom_md.img`) populated from the decrypted `V26.12.22.61` `mondo.img` (1.0 GB).
   - Because it is a **writable ext4 image**, custom models, configs, scripts, or patched binaries can be layered directly inside it on top of `V26.12.22.61`.
3. **Mount & toggle safely:**
   - Let stock `V26.11.19.01` boot and pass `dm-verity` normally.
   - Gate activation behind an explicit flag file (e.g., `/blackbox/overlays/enable_v26_12`). When enabled, loop-mount `v26_12_custom_md.img` over `/md` (`mount -o loop /blackbox/overlays/v26_12_custom_md.img /md`) and launch/restart the `/md` stack.
   - **Instant recovery:** Because `Latchkey` SSH (`:2222`) runs from `hbre` independently of `/md`, deleting the toggle file and rebooting always restores pure rooted `V26.11.19.01`.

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

### Category A: Bare-Metal MCU Blobs (Low Risk, Reversible)
- **`0200`–`023F`** (ESCs, 34 KB each: `V26.09.12.77` → `V26.12.07.01`)
- **`0503`** (Control Board `CB_UWB`, 150 KB: `V26.11.09.49` → `V26.12.16.57`)
- **`0701`/`0711`/`0721`/`0731`** (Motion Tracker UWB, 151 KB: `V26.10.19.52` → `V26.12.11.75`)
- **`0900`** (Treat Launcher, 148 KB: `V26.11.18.68` → `V26.12.16.57`)

**Key properties:**
- These are plain raw ARM Cortex-M binary blobs (vector table at offset `0x00`). They are **only encrypted in transit** inside `normal.user_ota.zip` (SK3); once decrypted through OP-TEE, they are identical in format to `V26.11` blobs.
- They do not introduce bootloader locks or anti-rollback traps on X5, and can be downgraded back to `V26.11`'s `.plain.unsign` blobs.

### Category B: `0301` A350 Vision SoC (278 MB — Audit Before Flashing!)
- **`0301`** (`V26.10.27.92` → `V26.12.22.54`) is **not** an MCU blob — it is a **full second embedded Linux SoC** (`preboot_sign.itb`, `spl_im_signed_nand.img.pro.enc`, `u-boot.bin`, `boot.itb`, `dsp_idram_sram_fw_0.bin`, `system.ubi`, `rootfs.ubi`, `md.ubi`), flashed from X5 over internal USB/ADB.
- **Rule:** Always stream-decrypt `0301` and inspect its UBI/boot images offline *before* flashing to verify it does not lock down internal ADB or bump A350 anti-rollback.

### How to Install Selected Peripheral Updates (No Custom Flasher Needed)
- You do **not** need to build a custom UART/I2C/ADB DFU flasher.
- Stock `V26.11.19.01`'s `md_upgrade` already ships flashers for every peripheral (`ESC`, `CB_UWB`, `Motion Tracker`, `Treat Launcher`, `A350`) and still accepts unsigned `.plain.unsign` ZIPs.
- To update specific peripherals without touching X5 (`0300`):
  1. Test `V26.12` `/md` against stock `V26.11` peripherals first (avoid unnecessary flashes).
  2. If a peripheral update is needed, decrypt only those blobs from `normal.user_ota.zip`, package them with a minimal `0000` config (**omitting `0300` completely**), and feed the unsigned ZIP to `V26.11`'s `md_upgrade`.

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
