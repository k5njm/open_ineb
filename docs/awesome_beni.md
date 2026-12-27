# Awesome Beni

A curated community list of official open-source projects, 3D-printable accessories, research, and discussion hubs for the **Mondo Robotics Beni** (`LZ110` / `LZ100`) robot. PRs welcome!

---

## Official Mondo Robotics Open Source
- **[Mondo-Robotics/Beni-SDK](https://github.com/Mondo-Robotics/Beni-SDK)** — Official Mondo Robotics SDK documentation, wire protocol reference, and HMS fault code tables for Beni.
- **[Mondo-Robotics/open-beni](https://github.com/Mondo-Robotics/open-beni)** *(MIT)* — Official Beni URDF/MJCF robot models, 3D visual meshes (`assets/beni_base/meshes/*.obj`), RL locomotion/recovery/jump training pipeline (`mjlab` + MuJoCo Warp), exported `.pt`/`.onnx`/`.mnn` policies, and a MuJoCo WebAssembly browser racing sim.
- **[OpenBeni Playable Browser Sim (Hugging Face Spaces)](https://huggingface.co/spaces/mondo-robotics/open-beni)** — Live web deployment of `open-beni` running MuJoCo WASM + ONNX policies in the browser.

## Community & Discussion
- **[Unofficial Beni Hackers Discord](https://discord.gg/k6CRde6sSF)** — Active hacking, firmware, and `#hardware-mods` community for Beni owners.
- **[r/MondoRobotics (Reddit)](https://old.reddit.com/r/MondoRobotics/)** — Community subreddit for Beni owners, tips, mods, and discussion.

## 3D Printing & Physical Accessories
- **[MakerWorld — Beni Parts Collection](https://makerworld.com/en/collections/37985353-beni-parts)** — Community-designed 3D-printable parts, head/lens bumpers, mounts, and accessories for Beni.
- **[BeniDock (`saphid/beni-lab/dock-design`)](https://github.com/saphid/beni-lab/tree/main/dock-design)** *(MIT)* — Open-source parametric 3D-printable charging dock (Bambu P1S/X1C ready, road + off-road wheel chocks) with full JLCPCB-ready fail-dead eFuse PCBs, Gerbers/BOM/CPL, and ESP32-C3 interlock firmware.

## Community Research & Tooling
- **[saphid/beni-lab](https://github.com/saphid/beni-lab)** *(MIT)* — Comprehensive Beni (`LZ110`) hardware, autonomy, and research monorepo: `beni-droid` (dual-process System-1/System-2 companion runtime with 20 Hz MPPI nav, ArUco/VLoc localization, wake-free voice & astromech synth), `beni-scanner` (autonomous room scanner), `dock-design` (open-source charging dock CAD + PCBs), and `firmware/` (pure-Python `MD-TS` E2E Zenoh client, BLE pairing CLI, telemetry/HMS decoder, virtual robot, and 62-build firmware catalog/security audits).
- **[Beni Teardown, Part 1 (beni.saphid.app)](https://beni.saphid.app/)** — Owner teardown photos and notes covering the torso PMU/power hub, battery bay (`2BXIE-LZA5211`), underside stereo camera bar, potted `PP00003.03` chassis IMU, and head disassembly notes.
- **[lukaville/nebi](https://github.com/lukaville/nebi)** — Unofficial Python SDK (`nebi-lib`), web cockpit, agent CLI, and robot voice tooling for Beni.
- **[Latchkey (a-bissell/Latchkey)](https://github.com/a-bissell/Latchkey)** *(Apache-2.0, formerly `BeniBust`)* — Hardware-verified owner root jailbreak for Beni (`LZ110`) running `V26.11` firmware via the unsigned `hbre` partition, with built-in `dm-verity` / `shared_blocks` / `S99ota_update_check.sh` anti-brick verification, `md_upgrade` artifact retrieval, `freewheel` SDK, and key-only root SSH.
- **[Samge0/motrixlab-beni](https://github.com/Samge0/motrixlab-beni)** *(MIT)* — Beni wheel-legged robot velocity-tracking RL task ported from `open-beni` to MotrixLab.
- **[open_ineb](https://github.com/k5njm/open_ineb)** — Reverse-engineering documentation (hardware, firmware, unofficial technical firmware changelog, BLE, UCP + Zenoh-over-UCP, 434 `.proto` schemas), firmware OTA archiver (`tools/fetch_ota.py`), AVB/verity safety inspector (`tools/fw_safety.py`), standalone local OTA uploader (`tools/ota_client.py`), on-device utilities (`tools/device_opt/`), web telemetry/FPV studio (`beni_studio/`), and native Steam Deck FPV controller (`deck_controller/`).
