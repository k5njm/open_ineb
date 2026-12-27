# Awesome Beni

A curated community list of official open-source projects, 3D-printable accessories, research, and discussion hubs for the **Mondo Robotics Beni** (`LZ110` / `LZ100`) robot. PRs welcome!

---

## Official Mondo Robotics Open Source
- **[Mondo-Robotics/open-beni](https://github.com/Mondo-Robotics/open-beni)** *(MIT)* — Official Beni URDF/MJCF robot models, 3D visual meshes (`assets/beni_base/meshes/*.obj`), RL locomotion/recovery/jump training pipeline (`mjlab` + MuJoCo Warp), exported `.pt`/`.onnx`/`.mnn` policies, and a MuJoCo WebAssembly browser racing sim.
- **[OpenBeni Playable Browser Sim (Hugging Face Spaces)](https://huggingface.co/spaces/mondo-robotics/open-beni)** — Live web deployment of `open-beni` running MuJoCo WASM + ONNX policies in the browser.

## Community & Discussion
- **[Unofficial Beni Hackers Discord](https://discord.gg/k6CRde6sSF)** — Active hacking, firmware, and `#hardware-mods` community for Beni owners.
- **[r/MondoRobotics (Reddit)](https://old.reddit.com/r/MondoRobotics/)** — Community subreddit for Beni owners, tips, mods, and discussion.

## 3D Printing & Physical Accessories
- **[MakerWorld — Beni Parts Collection](https://makerworld.com/en/collections/37985353-beni-parts)** — Community-designed 3D-printable parts, head/lens bumpers, mounts, and accessories for Beni.

## Community Research & Tooling
- **[Beni Teardown, Part 1 (beni.saphid.app)](https://beni.saphid.app/)** — Owner teardown photos and notes covering the torso PMU/power hub, battery bay (`2BXIE-LZA5211`), underside stereo camera bar, potted `PP00003.03` chassis IMU, and head disassembly notes.
- **[Latchkey (a-bissell/Latchkey)](https://github.com/a-bissell/Latchkey)** *(Apache-2.0, formerly `BeniBust`)* — Hardware-verified owner root jailbreak for Beni (`LZ110`) running `V26.11` firmware via the unsigned `hbre` partition, with built-in `dm-verity` / `shared_blocks` / `S99ota_update_check.sh` anti-brick verification, `md_upgrade` artifact retrieval, `freewheel` SDK, and key-only root SSH.
- **[open_ineb](https://github.com/k5njm/open_ineb)** — Reverse-engineering documentation (hardware, firmware, unofficial technical firmware changelog, BLE, UCP + Zenoh-over-UCP, 434 `.proto` schemas), firmware OTA archiver (`tools/fetch_ota.py`), AVB/verity safety inspector (`tools/fw_safety.py`), standalone local OTA uploader (`tools/ota_client.py`), on-device utilities (`tools/device_opt/`), web telemetry/FPV studio (`beni_studio/`), and native Steam Deck FPV controller (`deck_controller/`).
