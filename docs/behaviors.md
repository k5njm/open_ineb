# Beni Behaviors & Interactions (Stock + Custom `open_ineb`)

This guide documents how **Mondo Robotics Beni** (`LZ110`) detects and reacts to physical touch, visual hand gestures, full-body pose, and audio cues in stock firmware (`V26.11` / `V26.12`), how Follow/Tracking mode safety controls work (`nav_level`, speed limits, stair climbing), and all custom behaviors added by `open_ineb`.

---

## 1. The Core Architecture: Ego Mode & `/cmd/motion/play_cmd`

Almost every interactive behavior on Beni flows through a single unified pipeline:

```text
  Proprioceptive Sensors (md_control) ─┐
  BPU Vision / Gestures (md_pose_est) ─┼─► /cmd/motion/play_cmd (64 B, motion_id)
  Audio / Rhythm / Wake Word (md_aud) ─┘            │
                                                    ▼
                                          md_function_v2 (EgoMode)
                                        ├── follow_triggers (132 / 133) ──► FollowState (driving)
                                        └── mappings (/md/etc/motion_config.json) ──► .mba pool
```

### What Is **Ego Mode** (`CameraEgoMode`)?
When Beni finishes standing up and has no active RC/App driving input (linear speed `< 0.2 m/s`, angular speed `< 0.2 rad/s`), `md_function_v2` transitions into **Ego Mode** — the fixed-position "hanging out" mode where Beni stays planted on the floor, turns his head/gimbal to lock gaze onto nearby people (`EgoTargetAssist`), and listens for physical, visual, and voice interactions.

`md_function_v2` broadcasts this state live on **`/status/scheduler/status`** (`/dev/shm/md_bus_v2__status_scheduler_status`, 40-byte wire header + body):

| Byte Offset (wire payload) | Field | Ego Mode Ready Value |
| :--- | :--- | :--- |
| `+0x2c` (`44`) | `u8 current_mode` | `1` (`Camera`) |
| `+0x2d` (`45`) | `u8 sub_mode` | `0` (`Manual / Ego Idle`) |
| `+0x2f` (`47`) | `u8 locked` | `0` (standing / unlocked) |
| `+0x30` (`48`) | `u8 paused` | `0` (not paused) |
| `+0x4e` (`78`) | `u8 ego_active` | `1` (active in Ego Mode) |

Both stock `md_pose_estimate` and custom `open_ineb` daemons gate gestures on `ego_active == 1` so interactions **never** fire while driving manually, stowed, or actively following at speed outdoors.

---

## 2. Stock Physical Interactions (Zero Touch Sensors — 100% Proprioceptive)

Beni has **no capacitive touch sensors** on his body or head. Instead, `md_control` runs **5 real-time proprioceptive detectors** on leg motor ground-reaction force (`fr_sum` in Newtons), wheel velocity (`vel_lpf`), gimbal yaw motor torque/error (`Nm` / `rad`), and IMU tilt (`detector_motion_dispatch.cc`), emitting `motion_id` **`201`–`206`** onto `/cmd/motion/play_cmd`:

| `motion_id` | Detector (`md_control`) | Physical Signal | Default Stock Reaction |
| :--- | :--- | :--- | :--- |
| **`201`** (`shake`) | `gimbal_interaction_detector` | Head twisted back and forth (gimbal yaw error + torque + direction reversals) | Playful head-shake / dizzy reaction pool (`201/*.mba`) |
| **`202`** (`turn`) | `gimbal_interaction_detector` | Head gently turned to one side (sustained yaw torque without reversals) | Curious look / turn reaction pool (`202/*.mba`) |
| **`203`** (`press`) | `press_detector` | Pressing down on Beni's head/body — spike (`delta N`) in leg support force `fr_sum` | `V26.11`: 6 spring-charge / crouch-bounce `.mba`s; `V26.12`: adds `X00001121.mba`, `X00001122.mba`, and `X00001321.mba` (holiday / Christmas jingles) |
| **`204`** (`liftup`) | `off_ground` / `pickup` | Picking Beni up off the ground (`fr_sum_lpf < threshold`) | Dangling / whine reaction (`204/*.mba`) + wheels lock for safety |
| **`205`** (`push`) | `push_detector` | Nudging/pushing Beni while stationary (`vel_lpf`) | Disabled by default (`push_205_enabled: false` in `pnc_config_p0.json`) |
| **`206`** (`recover`) | `recover` | Tipping or falling over (IMU pitch/roll threshold) | Self-righting recovery (`206/*.mba`) |

---

## 3. Stock Visual Gestures & Full-Body Pose (Horizon X5 BPU)

`md_pose_estimate` runs two parallel vision pipelines on the Horizon X5's **BPU** (*Brain Processing Unit*, 10 TOPS INT8 NPU):

### A. Single-Hand Gesture Pipeline (~7–10 fps on the gazed person)
1. **Hand Detector:** `/md/etc/YOLOv11n_hands_v2_1_x5_nv12.bin` (quantized INT8 on BPU, trained on ~642k HaGRID + ±90°-rotated thumb crops) finds left/right hand bounding boxes.
2. **Hand Classifier (`V26.11` vs. `V26.12`):**
   - **`V26.11`:** `/md/etc/gesture_hmv2b_ds9alhm_B_ds7_max.bin` classifies each 128×128 RGB hand crop into **29 raw single-hand HaGRID/custom classes** (folded to 26 IDs: `0` bg, `102`–`107`, `110`, `112`–`130`, `1090`, `1091`), filtered via `gesture_output_map` (with `12/16` thumb voting).
   - **`V26.12`:** Streamlined to `/md/ai_models/md-pose-estimate/lz_gesture_rgb_classifier.business7lmk.bin/model.bin` with **7 focused classes** (`rgb_class_ids: [0, 101, 102, 103, 104, 105, 107]`), direct non-mirrored IDs (`104→104`, `105→105`), and faster **`6/12`** thumb voting (twice as responsive as `V26.11`'s `12/16`).
3. **JSON Whitelist + Sliding-Window Vote:** `/md/etc/md_pose_estimate_config.json` maps allowed raw IDs via `gesture_output_map` and requires consistent frames (`decision_vote_class`) before publishing `/data/target/gesture` and `/cmd/motion/play_cmd`:

| Output `motion_id` | Raw Class(es) (`V26.11` / `V26.12`) | Hand Gesture | Stock Behavior (`/md/etc/motion_config.json`) |
| :--- | :--- | :--- | :--- |
| **`101`** (→ **`131`** if >`1.5 m`) | `[1090, 1091, 117]` / `[101, 1090, 1091, 117]` | **Open Palm / Stop** *(static)* | Close (`≤ 1.5 m`): joyful bounce/dance pool (`V26.12` adds 6 holiday routines `101/X00001322..1327.mba`); Far (`> 1.5 m`): routes to `131` and **approaches you** |
| **`102`** | `[102]` | **Thumbs Up** | Random pool of 7 celebratory motions (`102/*.mba`), including excited hops/jumps |
| **`103`** | `[103]` | **OK Sign** | Bow / confirm (`103/*.mba`) |
| **`104`** | `[105]` / `[104]` | **Thumb Left** | Directional left reaction (`104/*.mba`) |
| **`105`** | `[104]` / `[105]` | **Thumb Right** | Directional right reaction (`105/*.mba`) |
| **`107`** | `[107]` | **Victory / Peace** | `V26.11`: photo/clip `capture: true`; `V26.12`: **`record: true` (`timed_record_duration_ms: 15000`)** — 15-second timed video recording |

*Note:* Because `V26.12` narrowed the single-hand classifier from 29 classes down to the 7 active classes above, custom two-handed / full-body gestures like **X-Arms** and **Both Hands Up** use the 30 fps **COCO-17 full-body pose stream** instead — remaining 100% firmware-version independent across both `V26.11` and `V26.12`.

### B. Full-Body 17-Keypoint COCO Pose (~30 fps)
`md_pose_estimate` also runs `lz_pose_estimator.person.bin` on the BPU and streams 17-point COCO person skeletons (`nose`, `eyes`, `ears`, `shoulders [5,6]`, `elbows [7,8]`, `wrists [9,10]`, `hips [11,12]`, `knees`, `ankles`) to **`/data/target/person_keypoints`** (`/dev/shm/md_bus_v2__data_target_person__keypoints`). Unlike the 128×128 single-hand crop, full-body pose works cleanly at **2–5+ meters** and enables two-handed / full-body custom gestures like **X-Arms** (see §6.4).

---

## 4. Stock Audio, Wake Word ("Beni"), Voice Commands & `.mba` Motion Pools

### A. Always-On Wake Word (`"Beni"`) & Sound-Source Turn (`motion_id = 301`)
While Beni is standing in Ego Mode (`ego_permission = 1`, not recording or in intercom), `md_audio` (`kws_engine.cpp`) continuously listens for his name (**`"Beni"`** / **`"Beni Beni"`**) with **no VAD gate in front of KWS**, processing every **`80 ms`** (`1280` samples @ 16 kHz) from the 6-mic → 1-ch **pre-AEC mono tap** (`input_gain: 4.0`):

1. **3-Stage openWakeWord Pipeline on MNN 3.3.0 (`/md/etc/models/`):**
   - `melspectrogram.mnn` (`[1, 1280]` → `[1, 1, 5, 32]`, normalized by `raw_mel / 10 + 2`)
   - `embedding_model.mnn` (`[1, 76, 32, 1]` speech embeddings)
   - **`BeniFocus275.mnn`** (`4.75 MB`, operating point in `/md/etc/md_audio_processing_config.json`: `trigger_threshold: 0.45`, `trigger_consecutive: 1`, `cooldown_ms: 500`, `publish_doa: true`, `wake_led: false`)
2. **Sound-Source Localization (`SRP-PHAT DOA`) & `WakeWordTurn` (`301`):**
   - When `BeniFocus275.mnn` crosses `0.45`, `md_audio` pairs the wake event with temporally supported `GCC-PHAT`/`SRP-PHAT` bearing evidence and publishes **`/status/audio/wake_word`** (`audio_voice_event`).
   - `md_function_v2` responds with **`motion_id = 301`** (`301/X00000897.mba`, `X00000898.mba`, `X00000993.mba`), chirps, physically turns his head and body toward the speaker's bearing (`WakeWordTurn`), and starts a visual person lock.
3. **Runtime Control & Self-Wake Guard (`/cmd/common/set_parameter_req`):**
   - Because KWS consumes the **pre-AEC** mic tap (stock Beni only plays chirps/music and never speaks his own name), playing custom TTS audio containing *"Beni"* out of his rear-facing speaker can self-trigger `KWS-OWW` at `doa ≈ 170°` and spin him 180°.
   - `md_audio` exposes live runtime parameters on `/cmd/common/set_parameter_req` (`184 B`, `module = 4`, `type = 2`, `len = 1`): `param_id = 5` (**`KWS_ENABLED`** `0/1`), `param_id = 6` (**`KWS_PUBLISH_DOA`** `0/1` — keeps voice commands active while suppressing the physical turn), and `param_id = 7` (`KWS_WAKE_LED`). Custom voice triggers (`beni-gesture-follow`) mute `KWS_ENABLED = 0` for the exact clip duration + `0.7 s` echo tail and restore it automatically.

### B. Offline Post-Wake Voice Command ASR (`Vosk 0.3.45` Grammar)
Immediately after wake, `md_audio` (`voice_command_runtime.cpp`) runs an offline **Vosk 0.3.45** grammar recognizer (`/md/ai_models/md-audio/lz_voice_command_recognizer.vosk_en_us_015_grammar.weights`, retaining all **152,217** English vocabulary symbols in a compacted `2.98 MB` `Gr.fst`; ZH-CN uses `vosk_cn_022`) over **`2.0 s` of pre-wake audio history** (`pre_roll_ms: 2000`, so *"Beni, jump!"* in one breath works seamlessly) plus live post-wake speech with combo-resume across actions:

| Built-In Command (`/md/etc/voice_development.json`) | Recognized English Grammar Phrases (`md_audio_processing_config.json`) | Resulting Behavior |
| :--- | :--- | :--- |
| `jump` | `"jump"`, `"jump again"`, `"jump once"` | Jump in place |
| `flip` / `flip_left` / `flip_right` / `flip_front` / `flip_back` | `"flip"`, `"flip again"`, `"flip once"`, `"left flip"`, `"right flip"`, `"front flip"`, `"back flip"` | Directional flip / acrobatics |
| `come_here` | `"come here"`, `"come"`, `"come on"` | Approach speaker |
| `follow_me` | `"follow me"` | `motion_id = 313` (`313/follow_me_start.mba` + `beni_follow_duet_313.wav` + Tail Follow) |
| `trail_tracking` | `"trail tracking"` | `motion_id = 132` (Tail / Behind Follow) |
| `parallel_tracking` | `"parallel tracking"` | `motion_id = 133` (Parallel Follow) |
| `stop_tracking` | `"stop"`, `"stop recording"` | `motion_id = 134` (Stop Tracking / Recording) |

- **Built-in negation guards:** Phrases like `"don't jump"`, `"don't flip"`, `"don't follow me"`, and `"don't stop"` are explicitly included in `voice_command_asr.grammar` so negative commands are cleanly discarded instead of false-triggering the positive action.

### C. Music Rhythm, Gaze & `.mba` Motion Pools
- **Music Rhythm Dance (`310` — `EGO_AUDIO_RHYTHM_DETECTED`):** When `md_audio` detects steady musical rhythm on `/status/audio/rhythm`, Beni plays beat-synced groove motions (`310/*.mba`).
- **Gaze Search, Status Breath & Games:** Idle look-around (`301`), active subject gaze (`111`), `V26.12` recording/tracking/patrol status eye lights (`421`–`424`), and `V26.12` Red-Light/Green-Light ("wooden man") game animations (`505`–`506`).
- **`.mba` Motion Format (`MBA1`) & `motion_config.json`:** Each choreography file under `/md/etc/motions/<id>/*.mba` is a 16-byte `MBA1` header + gzip archive containing body/gimbal keyframes, audio trigger reference, and a 14-pixel RLE-encoded RGBW LED animation track. `md_function_v2` parses `mappings[].id` as an arbitrary `u32` (stock uses `0..506`, `901`, `902`), leaving **`9000–9999`** free for dedicated custom dances addressable directly over `/cmd/motion/play_cmd`.

---

## 5. Follow / Tracking Mode: Triggers, Speed, Obstacle Avoidance & Stair Climbing

### Native Follow Triggers in `motion_config.json` (`V26.11` & `V26.12`)
`md_function_v2`'s `MotionPlayback` service includes built-in follow triggers on `/cmd/motion/play_cmd`:

- **`V26.11`:** Top-level `"follow_triggers": {"backward": 132, "parallel": 133}`
- **`V26.12`:** Explicit mappings at the bottom of `/md/etc/motion_config.json` (plus `voice_bindings`):
  - **`132`** (`follow_back`, `trail_tracking: true`) — **Tail / Behind Follow**
  - **`133`** (`follow_side`, `parallel_tracking: true`) — **Parallel Follow**
  - **`134`** (`follow_stop`, `tracking: false`) — **Stop Tracking**
  - **`313`** (`voice_follow_me`, `313/follow_me_start.mba` + `trail_tracking: true`) — animated "Follow Me" start into Tail Follow

Sending a fresh 64-byte `/cmd/motion/play_cmd` with `motion_id = 132` (Tail Follow) or `133` (Parallel Follow) while Beni is in Ego Mode with a locked person (`ego_active == 1`) natively hands off to `FollowState`. `md_function_v2` rejects the trigger automatically if Beni is outside a safe Ego context or has no fresh locked person.

### Speed, Obstacle Avoidance & Auto Stair Climbing Controls

Follow behavior is governed by persisted parameters in `/private/param_center/param.db` (managed live via `/md/lib/libmd_param_center.so` / `md_sys` `:8083`):

| Setting | Parameter Key (`param_center`) | Values & Behavior |
| :--- | :--- | :--- |
| **Obstacle Avoidance & Stair Climbing** | `function.nav_level` (`int`) | **`0` = Off:** Base tracking policy only (`Follow` / `Parallel`).<br>**`1` = Obstacle Avoidance ON:** Depth-VAE obstacle policy (`FollowObs` / `ParallelObs`, `follow_history_obstacle_policy`).<br>**`2` = Obstacle Avoidance + Auto Stair Climbing / Auto-Jump ON:** Runs the MoE gate router (`follow_history_moe_gate_policy`) switching dynamically between obstacle avoidance and `follow_history_jump_policy` (`FollowMoe`). |
| **Speed Limit** | `md_function.manual.max_speed` (`float`) + `/md/etc/md_motion_limits.json` (`V26.12`) | Default **`1.2 m/s`** (`jump_manual_limits.manual_max_speed_mm_s = 1200`, ideal indoor pace); `V26.12` `tracking_speed_limit.max_speed_mm_s = 6500` (`6.5 m/s` outdoor ceiling). When Obstacle Avoidance is ON, `md_function_v2` automatically clamps effective speed for safe braking. |
| **Follow Distance** | `follow_distance` (`FollowState`) | Configurable `1.0–5.0 m` (with `action_guard` / depth-degrade fallback if depth frames go stale >`500 ms`). |
| **Ego Mode Master Switch** | `md_function.camera.ego_enabled` (`bool`) | Enables/disables Ego Mode (`true` by default). |

> **Important mode note:** Auto Stair Climbing (`nav_level = 2` MoE jump policy) is supported in **Tail / Behind Follow (`132`)** and is **not available in Front Follow** (enforced by both the companion app and `md_function_v2`). For indoor following, **`motion_id = 132` (Tail Follow) + `function.nav_level = 2` + `max_speed ≤ 1.2 m/s`** is the recommended safe combination.

---

## 6. Custom `open_ineb` Behaviors (`/blackbox/opt/`)

All custom behaviors live cleanly on the persistent `/blackbox/opt/` partition (leaving `boot`, `system`, `vbmeta`, and Slot B untouched) and are opt-in via marker files in `/blackbox/opt/etc/`:

### 6.1 Warm Eyelids-Opening Boot Eyes & Full Warm-White `.mba` Retint
- **Tool:** [`tools/device_opt/beni-led`](../tools/device_opt/beni-led)
- **Boot animation:** Replaces stock `/md/etc/led_startup.csv` (backed up to `led_startup_stock.csv`) with a 6.0 s warm-white **eyelids-opening** sequence (`eyelids-csv`: dim warm pupils → horizontal slit → sleepy blink → full warm eye halo → awake blink).
- **Daily + `.mba` retint:** Retints `/md/etc/led_daily.csv` and all cool-white LED frames across `/md/etc/motions/*/*.mba` (`retint-mba`, backing up stock motions to `/blackbox/backups/motions_v26_12_stock.tar.gz`) to warm white (`0x180600D0`) while preserving intentional colored alerts (red HMS faults, holiday routines) so Ego gaze tracking and idle reactions match the warm look.

### 6.2 Auto Wake-Up Sound & Morning Stretch Choreography
- **Tools:** [`tools/device_opt/beni-wakeup`](../tools/device_opt/beni-wakeup) + [`tools/device_opt/beni-droid-voice`](../tools/device_opt/beni-droid-voice) + [`tools/device_opt/init.d/15-wakeup-stretch.sh`](../tools/device_opt/init.d/15-wakeup-stretch.sh)
- **Opt-in gate:** `/blackbox/opt/etc/enable_auto_wakeup`
- **Behavior:** On cold boot (with battery SOC ≥ 15%), waits deterministically for `md_function_v2`'s 50 Hz `/cmd/control/ctrl_cmd` loop (`seq >= 35`), plays a warm 330–1680 Hz astromech `wakeup` chime, sends a clean `/cmd/rc/joystick` stand transition (`vel_x=0`, `pitch=0`), holds 4.0 s to let `MotorReset → PreStandCheck → JointPosCtrl → NetControl` complete, then performs a tall morning stretch (`ch5: 16 → 31`) with a `±0.28 rad` left/right side lean paired with `stretch`, `thinking`, and `settle` droid chirps before settling into Ego Mode.

### 6.3 Chassis Power-Button Multi-Tap Mode Switcher
- **Tools:** [`tools/device_opt/beni-btn-daemon`](../tools/device_opt/beni-btn-daemon) + [`tools/device_opt/init.d/30-btn-daemon.sh`](../tools/device_opt/init.d/30-btn-daemon.sh)
- **Signal:** Watches `/dev/shm/md_bus_v2__data_key_event` filtered strictly to chassis PMU clicks (`source_id=0x05`, `key_id=1`, `rc_index=0xFF`; long-press shutdowns do not emit short clicks).
- **Immediate Tactile/Audible Feedback:** Every registered press plays an instant ascending C-major tone (`C5 → E5 → G5 → C6`, `<5 ms` via persistent `md_busmon` `/cmd/audio/play_file_req` in Full Mode, or direct `S32_LE` ALSA `hw:1,1` in Desk Mode) + per-tap eye color flash. Optional custom voice announcements in `/blackbox/opt/share/voice/{entering_desk_mode,waking_up,starting_beni_studio,stopping_beni_studio}.{wav,s32}` are auto-mirrored into `/tmp/beni_voice/` (for `md_audio`'s path allowlist), falling back cleanly to astromech synth chirps if absent.
- **Mapping** (`2.10 s` inter-tap window to accommodate the PMU's ~0.88 s click debounce):
  - **1 tap:** Ignored (leaves stock behavior untouched)
  - **2 taps:** Toggles **Beni Studio** (`:8090` / `:8443`) on/off
  - **3 taps:** Toggles **Desk Mode** on/off — smoothly folds Beni into a controlled Sit pose (`beni-wakeup --sit`) before entering Desk Mode, and runs the full stand-up + morning stretch (`beni-wakeup --wait 30`) when waking back up!

### 6.4 Indoor X-Arms → Follow Me, Hand-Heart Greeting & Head-Press Song Stop
- **Tools:** [`tools/device_opt/beni-gesture-follow`](../tools/device_opt/beni-gesture-follow) + [`tools/device_opt/init.d/35-gesture-follow.sh`](../tools/device_opt/init.d/35-gesture-follow.sh)
- **Opt-in gate:** `/blackbox/opt/etc/enable_gesture_follow`
- **How it works:**
  1. **Strict Ego-Mode Safety Gate (Start):** Reads `/dev/shm/md_bus_v2__status_scheduler_status` and only evaluates X-arms when `current_mode == 1`, `sub_mode == 0`, `locked == 0`, `paused == 0`, and **`ego_active == 1`**. It will **never** fire while driving manually, in Desk Mode, or already actively tracking outdoors at speed.
  2. **X-Arms Geometry Detector (Start):** Reads 17-point COCO pose from `/dev/shm/md_bus_v2__data_target_person__keypoints` (~30 fps on the X5 BPU). Checks that shoulders, elbows, and wrists are confident (`c ≥ 0.35`), elbows stay on their natural sides, wrists cross past each other (`≥ 12%` of shoulder width), and forearm segments either intersect or pass within `0.55 × shoulder_width` in front of the chest (handles both diagonal X-arms and stacked folded arms), confirmed over a `0.65 s` sliding window (`≥ 65%` hits).
  3. **Indoor-Safe Follow Handoff:** Uses `libmd_param_center.so` to ensure **`function.nav_level = 2`** (Obstacle Avoidance + Auto Stair Climbing ON) and clamps **`md_function.manual.max_speed ≤ 1.2 m/s`** (clamp-down only), plays an **`excited`** astromech chirp, flashes a crisp **emerald-green** eye double pulse (`00FF6000`), and publishes a 64-byte `/cmd/motion/play_cmd` with **`motion_id = 132`** (Tail/Behind Follow; configurable to `133` Parallel or `313` `voice_follow_me`).
  4. **Session-Scoped Hands-Free Stop (`134`):** Only during an indoor follow session started by this daemon (`self_started_follow == True` and `current_mode == 1, sub_mode != 0, ego_active == 0`), raising **both hands overhead** (wrists clearly above head/shoulders and uncrossed) for `0.75 s` flashes an **amber** eye double pulse (`FF800000`), plays a **`settle`** chirp, and sends **`motion_id = 134`** (`follow_stop`, `tracking: false`) to return cleanly to Ego Mode. Outdoor/app/RC follow sessions are never intercepted.
  5. **Hand-Heart Voice Greeting (Stationary Ego Mode):** While in Ego Mode (`ego_active == 1`), forming a **two-handed heart** at the chest (wrists brought closely together near chest centerline with elbows flared wide outward) or an **overhead big heart** (wrists close above head with elbows arched wide) for `0.65 s` pulses warm **rosy-pink** eyes (`FF286000`), temporarily mutes `md_audio` wake-word KWS (`KWS_ENABLED = 0` for clip duration + `0.7 s` so Beni never self-wakes on his own name), and plays a custom 48 kHz voice clip from `/blackbox/opt/share/voice/companion_intro.wav` (auto-staged into `/tmp/beni_voice/`) over `/cmd/audio/play_file_req` — falling back to an astromech `happy` chirp if no custom WAV is installed. 100% stationary and completely disjoint from X-Arms and Both-Hands-Up.
  6. **Head-Press-to-Stop-Song Toggle (`203`):** Watches `/cmd/motion/play_cmd` and `/status/audio/play_file`. When any custom dance (`203`, `101`, or `9000–9999`) has been playing for `≥ 1.2 s`, a second push down on Beni's head (`motion_id = 203`) publishes a global **`action = 0` (`STOP`)** command on `/cmd/motion/play_cmd` to smoothly halt the dance and music (paired with `same_priority_preempt: false` in `beni-dance` so the duplicate `203` never restarts the song).
  7. **Safe Live Calibration:** Run `/blackbox/opt/bin/beni-gesture-follow --monitor` to watch live `ego_active` state and pose geometry without triggering movement.

### 6.5 Live Cross-Fading Eye Music Visualizer (`beni-eye-viz`)
- **Tools:** [`tools/device_opt/beni-eye-viz`](../tools/device_opt/beni-eye-viz) + [`tools/device_opt/init.d/40-eye-viz.sh`](../tools/device_opt/init.d/40-eye-viz.sh)
- **Opt-in gate:** `/blackbox/opt/etc/enable_eye_viz`
- **How it works:** Reads `md_audio`'s 50 Hz LSTM+DBN beat tracker on `/dev/shm/md_bus_v2__status_audio_rhythm` (`bpm @ +80`, `beat_confidence @ +84`, `music_score @ +88`, `beat_locked @ +92`, `energy_fast @ +104`, `energy_norm @ +112`). When room music is active in Ego Mode, renders 30 Hz 14-pixel RGBW frames over `/cmd/led/ctrl_oneway` and smoothly cross-fades (`2.2 s`) every 16 beats between **Radial Beat Bloom**, **3-Row Dual-Eye VU Meter**, and **BPM-Locked Comet Spinner** — fading cleanly back to warm-white daily eyes when the song stops. Also supports `--demo <BPM>` and `--always` for instant preview.

### 6.6 Desk Mode & Auto Room-Light Eye Dimming
- **Desk Mode ([`tools/device_opt/desk-mode`](../tools/device_opt/desk-mode)):** Checks `/status/scheduler/status` (`locked`) via `beni-wakeup --sit` and smoothly folds Beni into a controlled Sit/Stow pose if standing before stopping heavy vision/locomotion daemons, dropping CPU/BPU/GPU/DDR to `powersave`, and optionally powering down the A350 (`--deep`) for cool, quiet bench development over SSH.
- **Auto Room-Light Eye Dimming (`beni_studio/eye_lighting.go`, adapted from [saphid/beni-lab](https://github.com/saphid/beni-lab)):** Samples 10–90th percentile trimmed-mean camera luma and smoothly scales eye LED brightness (`0.10..0.95`) for comfortable indoor lighting.

### 6.7 Custom Dance Manager & `9000–9999` Registry (`beni-dance`)
- **Tool & Included Dances:** [`tools/device_opt/beni-dance`](../tools/device_opt/beni-dance) + 8 ready-to-install `.mba` choreographies in [`dances/`](../dances/README.md) (`9001–9008`)
- **Persistent bundle layout (`/blackbox/opt/share/dances/<slug>/`):** Survives `/md` overlay rebuilds and OTAs. Each custom routine is a self-contained folder with `<file>.mba` (`MBA1` choreography + RGBW eye track), an optional 48 kHz mono S16_LE `<file>.wav` soundtrack, and a `dance.json` manifest (`schema_version: 1`):
  ```json
  {
    "schema_version": 1,
    "slug": "example_dance",
    "title": "Example Counter-Safe Dance",
    "motion_id": 9001,
    "mba": "beni_9001_example_dance.mba",
    "wav": "beni_9001_example_dance.wav",
    "duration_s": 28.0,
    "counter_safe": true,
    "floor_radius_m": 0.0,
    "bpm": 120.0,
    "led_theme": "warm_gold",
    "end_heading_lag_deg": 0.0,
    "pools": ["203"],
    "weight": 100,
    "notes": "Zero vel_x, zero jump, zero-net yaw."
  }
  ```
- **Commands:**
  - `beni-dance list [--json]` — show installed bundles, safety radius, BPM, and active pool status (machine-readable `--json` for web/UI jukeboxes)
  - `beni-dance install <bundle_dir>` / `remove <slug>` — validate `MBA1` magic + embedded `/md/etc/motion_audio_resource/<wav>` reference, copy to `/blackbox/opt/share/dances/<slug>/`, and sync
  - `beni-dance sync [--no-restart]` — backs up `/md/etc/motion_config.json` once to `motion_config_stock.json`, maps every custom dance to its own deterministic `9000–9999` ID, sets `same_priority_preempt: false` on `203` / `101` / `9000–9999` (enabling Head-Press-to-Stop), and atomically updates `/md/etc/motion_config.json`
  - `beni-dance pin <203|101|102> <slug|pool|all|stock> [--allow-floor]` — pin a single favorite, cycle all counter-safe routines (`pool`), include bounded floor-glide dances (`--allow-floor`), or revert cleanly to `stock`
  - `beni-dance play <slug|id>` / `beni-dance stop` — trigger any dance directly or smoothly stop the active dance via 64-byte `/cmd/motion/play_cmd`
- **Countertop safety guard:** Head Press (`203`) rejects `counter_safe: false` floor-glide routines unless `--allow-floor` is explicitly passed; Open Palm (`101`, `≤ 1.5 m`) permits bounded floor-glide routines natively.
- **Sharing community dances:** Share `.mba` choreography files and `dance.json` manifests freely — keep copyrighted `.wav` audio tracks local (users drop their own 48 kHz mono S16_LE WAV matching `dance.json`'s `wav` filename into the bundle folder).
