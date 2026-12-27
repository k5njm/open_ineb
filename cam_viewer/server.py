#!/usr/bin/env python3
"""
Beni Live 3-Camera, Depth & Perception HUD Viewer.

Streams read-only from beni's /dev/shm ring buffers & /dev/mem over SSH,
decodes Front H.265 (960x720), Stereo Left/Right Y8 (640x480), Stereo Depth
(80x60), plus live IMU attitude, VIO world pose, person/target bounding boxes,
17-pt COCO pose keypoints, and hand/gesture landmarks.
"""

from __future__ import annotations

import argparse
import hashlib
import io
import json
import os
import signal
import struct
import subprocess
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import numpy as np
from PIL import Image

try:
    from .parsers import (
        COCO_SKELETON,
        HAND21_SKELETON,
        parse_camera_imu,
        parse_camera_status,
        parse_control_status,
        parse_person_keypoints,
        parse_pmu_data,
        parse_robot_pose,
        parse_target_gesture,
        parse_tracking_targets,
    )
except ImportError:
    from parsers import (  # type: ignore[no-redef]
        COCO_SKELETON,
        HAND21_SKELETON,
        parse_camera_imu,
        parse_camera_status,
        parse_control_status,
        parse_person_keypoints,
        parse_pmu_data,
        parse_robot_pose,
        parse_target_gesture,
        parse_tracking_targets,
    )

PKT_MAGIC = 0x42454E49
PKT_HDR = struct.Struct("<IIQQIIII")

KIND_FRONT_H265 = 0
KIND_STEREO_L = 1
KIND_STEREO_R = 2
KIND_DEPTH_RAW = 3
KIND_CAM_STATUS = 10
KIND_PMU_DATA = 11
KIND_THERMALS = 12
KIND_CONTROL_STATUS = 20
KIND_CAMERA_IMU = 21
KIND_ROBOT_POSE = 22
KIND_TARGET_DATA = 23
KIND_PERSON_KPS = 24
KIND_TARGET_GESTURE = 25


def make_turbo_lut() -> np.ndarray:
    """256x3 uint8 Turbo-inspired colormap for depth visualization."""
    x = np.linspace(0.0, 1.0, 256, dtype=np.float32)
    r = np.clip(
        0.1357 + x * (4.6154 + x * (-42.6603 + x * (132.1311 + x * (-152.9424 + x * 59.2864)))),
        0.0, 1.0,
    )
    g = np.clip(
        0.0914 + x * (2.1942 + x * (4.8430 + x * (-14.1850 + x * (4.2773 + x * 2.8296)))),
        0.0, 1.0,
    )
    b = np.clip(
        0.1067 + x * (12.6419 + x * (-60.5820 + x * (110.3628 + x * (-89.9031 + x * 27.3482)))),
        0.0, 1.0,
    )
    return (np.stack([r, g, b], axis=-1) * 255.0).astype(np.uint8)


TURBO_LUT = make_turbo_lut()


class FrameSlot:
    def __init__(self):
        self.cond = threading.Condition()
        self.jpeg: bytes = b""
        self.seq: int = 0
        self.pts_ns: int = 0
        self.width: int = 0
        self.height: int = 0
        self.rx_count: int = 0
        self.rx_bytes: int = 0
        self.fps: float = 0.0
        self.kbps: float = 0.0
        self.extra: dict = {}
        self._win_t = time.monotonic()
        self._win_frames = 0
        self._win_bytes = 0

    def update(self, jpeg: bytes, seq: int, pts_ns: int, w: int, h: int, raw_bytes: int, extra: dict | None = None):
        now = time.monotonic()
        with self.cond:
            self.jpeg = jpeg
            self.seq = seq
            self.pts_ns = pts_ns
            self.width = w
            self.height = h
            self.rx_count += 1
            self.rx_bytes += raw_bytes
            if extra:
                self.extra.update(extra)
            self._win_frames += 1
            self._win_bytes += raw_bytes
            dt = now - self._win_t
            if dt >= 1.0:
                self.fps = self._win_frames / dt
                self.kbps = (self._win_bytes * 8.0) / (dt * 1000.0)
                self._win_t = now
                self._win_frames = 0
                self._win_bytes = 0
            self.cond.notify_all()


class BeniStreamHub:
    def __init__(self, host: str, bin_path: str, stereo_fps: int, depth_fps: int, overlay_hz: int):
        self.host = host
        self.bin_path = bin_path
        self.stereo_fps = stereo_fps
        self.depth_fps = depth_fps
        self.overlay_hz = overlay_hz
        self.stop_ev = threading.Event()

        self.slots = {
            "front": FrameSlot(),
            "left": FrameSlot(),
            "right": FrameSlot(),
            "depth": FrameSlot(),
        }
        self.telemetry: dict = {
            "connected": False,
            "host": host,
            "ddr_temp_c": None,
            "cpu_temp_c": None,
            "battery_v": None,
            "battery_pct": None,
            "battery_ma": None,
            "pack_temp_c": None,
            "cam_lux": None,
            "cam_eis": None,
            "stereo_sync_ms": None,
            "last_update": 0.0,
            "error": None,
        }
        self.overlay: dict = {
            "control": None,
            "camera_imu": None,
            "robot_pose": None,
            "targets": None,
            "keypoints": None,
            "gesture": None,
            "updated_at": {},
        }
        self._lock = threading.Lock()
        self._ssh_proc = None
        self._ff_proc = None
        self._front_meta_lock = threading.Lock()
        self._front_latest_meta = (0, 0, 960, 720, 0)

    def _local_bin_sha256(self) -> str:
        h = hashlib.sha256()
        with open(self.bin_path, "rb") as f:
            h.update(f.read())
        return h.hexdigest()

    def ensure_remote_binary(self):
        remote = "/tmp/beni_cam_stream"
        local_hash = self._local_bin_sha256()
        check = subprocess.run(
            [
                "ssh", "-o", "BatchMode=yes", "-o", "ConnectTimeout=8",
                self.host, f"sha256sum {remote} 2>/dev/null | awk '{{print $1}}'",
            ],
            capture_output=True,
            text=True,
        )
        remote_hash = check.stdout.strip()
        if check.returncode != 0 or remote_hash != local_hash:
            print(f"[beni-viewer] Uploading {self.bin_path} -> {self.host}:{remote} ...", flush=True)
            subprocess.run(
                ["scp", "-q", "-o", "BatchMode=yes", self.bin_path, f"{self.host}:{remote}"],
                check=True,
            )
            subprocess.run(
                ["ssh", "-o", "BatchMode=yes", self.host, f"chmod +x {remote}"],
                check=True,
            )

    def _start_ffmpeg(self):
        cmd = [
            "ffmpeg",
            "-hide_banner",
            "-loglevel", "error",
            "-fflags", "nobuffer+discardcorrupt",
            "-flags", "low_delay",
            "-probesize", "32768",
            "-analyzeduration", "0",
            "-f", "hevc",
            "-i", "pipe:0",
            "-an",
            "-f", "image2pipe",
            "-vcodec", "mjpeg",
            "-q:v", "4",
            "pipe:1",
        ]
        self._ff_proc = subprocess.Popen(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            bufsize=0,
        )
        threading.Thread(target=self._ffmpeg_reader, daemon=True).start()

    def _ffmpeg_reader(self):
        buf = bytearray()
        stdout = self._ff_proc.stdout
        while not self.stop_ev.is_set():
            chunk = stdout.read(65536)
            if not chunk:
                break
            buf.extend(chunk)
            while True:
                soi = buf.find(b"\xff\xd8")
                if soi < 0:
                    buf.clear()
                    break
                if soi > 0:
                    del buf[:soi]
                eoi = buf.find(b"\xff\xd9", 2)
                if eoi < 0:
                    break
                jpg = bytes(buf[: eoi + 2])
                del buf[: eoi + 2]
                with self._front_meta_lock:
                    seq, pts, w, h, raw_len = self._front_latest_meta
                self.slots["front"].update(jpg, seq, pts, w, h, raw_len)

    def _read_exact(self, stream, n: int) -> bytes | None:
        chunks = []
        rem = n
        while rem > 0 and not self.stop_ev.is_set():
            d = stream.read(rem)
            if not d:
                return None
            chunks.append(d)
            rem -= len(d)
        return b"".join(chunks) if rem == 0 else None

    def _encode_gray_jpeg(self, payload: bytes, w: int, h: int, quality: int = 82) -> tuple[bytes, float]:
        arr = np.frombuffer(payload[: w * h], dtype=np.uint8).reshape((h, w))
        mean_luma = float(arr.mean())
        img = Image.fromarray(arr, mode="L")
        out = io.BytesIO()
        img.save(out, format="JPEG", quality=quality)
        return out.getvalue(), mean_luma

    def _encode_depth_jpeg(self, payload: bytes, w: int, h: int) -> tuple[bytes, dict]:
        norm_scale_m = struct.unpack_from("<f", payload, 0x5C)[0]
        if not (0.5 <= norm_scale_m <= 100.0):
            norm_scale_m = 16.0
        raw = np.frombuffer(payload[0x74 : 0x74 + w * h * 2], dtype=np.uint16).reshape((h, w))
        depth_m = (raw.astype(np.float32) / 65535.0) * norm_scale_m
        valid = raw > 0
        if np.any(valid):
            d_min = float(depth_m[valid].min())
            d_med = float(np.median(depth_m[valid]))
            d_max = float(depth_m[valid].max())
            center_patch = depth_m[h // 2 - 3 : h // 2 + 3, w // 2 - 3 : w // 2 + 3]
            c_valid = center_patch[center_patch > 0.01]
            d_center = float(np.median(c_valid)) if c_valid.size else 0.0
        else:
            d_min = d_med = d_max = d_center = 0.0

        vis_max = min(norm_scale_m, 6.0)
        norm = np.clip((depth_m - 0.15) / max(vis_max - 0.15, 0.5), 0.0, 1.0)
        idx = (255.0 * (1.0 - norm)).astype(np.uint8)
        rgb = TURBO_LUT[idx]
        rgb[~valid] = 18

        cy, cx = h // 2, w // 2
        rgb[cy, max(0, cx - 3) : min(w, cx + 4)] = (255, 255, 255)
        rgb[max(0, cy - 3) : min(h, cy + 4), cx] = (255, 255, 255)

        img = Image.fromarray(rgb, mode="RGB").resize((w * 5, h * 5), Image.Resampling.BILINEAR)
        out = io.BytesIO()
        img.save(out, format="JPEG", quality=85)
        return out.getvalue(), {
            "min_m": round(d_min, 2),
            "center_m": round(d_center, 2),
            "median_m": round(d_med, 2),
            "max_m": round(d_max, 2),
            "scale_m": round(norm_scale_m, 1),
        }

    def run_loop(self):
        while not self.stop_ev.is_set():
            try:
                self.ensure_remote_binary()
                self._start_ffmpeg()
                cmd = [
                    "ssh",
                    "-o", "BatchMode=yes",
                    "-o", "ServerAliveInterval=5",
                    "-o", "ServerAliveCountMax=3",
                    self.host,
                    (
                        f"/tmp/beni_cam_stream"
                        f" --stereo-fps {self.stereo_fps}"
                        f" --depth-fps {self.depth_fps}"
                        f" --overlay-hz {self.overlay_hz}"
                    ),
                ]
                self._ssh_proc = subprocess.Popen(
                    cmd,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.PIPE,
                    bufsize=0,
                )
                with self._lock:
                    self.telemetry["connected"] = True
                    self.telemetry["error"] = None

                def _drain_err(pipe):
                    for line in iter(pipe.readline, b""):
                        print("[beni]", line.decode("utf-8", "replace").rstrip(), flush=True)

                threading.Thread(target=_drain_err, args=(self._ssh_proc.stderr,), daemon=True).start()

                stdout = self._ssh_proc.stdout
                while not self.stop_ev.is_set():
                    hdr_bytes = self._read_exact(stdout, PKT_HDR.size)
                    if not hdr_bytes:
                        break
                    magic, kind, seq, pts_ns, w, h, plen, extra = PKT_HDR.unpack(hdr_bytes)
                    if magic != PKT_MAGIC or plen > 2_000_000:
                        raise RuntimeError(f"Framing desync: magic=0x{magic:08x} plen={plen}")
                    payload = self._read_exact(stdout, plen) if plen > 0 else b""
                    if payload is None:
                        break
                    self._handle_packet(kind, seq, pts_ns, w, h, plen, extra, payload)
            except Exception as e:
                print(f"[beni-viewer] Stream error: {e}", flush=True)
                with self._lock:
                    self.telemetry["connected"] = False
                    self.telemetry["error"] = str(e)
            finally:
                self._cleanup_procs()
                if not self.stop_ev.is_set():
                    time.sleep(1.5)

    def _handle_packet(self, kind: int, seq: int, pts_ns: int, w: int, h: int, plen: int, extra: int, payload: bytes):
        now = time.time()
        if kind == KIND_FRONT_H265:
            with self._front_meta_lock:
                self._front_latest_meta = (seq, pts_ns, w or 960, h or 720, plen)
            if self._ff_proc and self._ff_proc.stdin:
                try:
                    self._ff_proc.stdin.write(payload)
                except BrokenPipeError:
                    pass
        elif kind == KIND_STEREO_L and w > 0 and h > 0 and len(payload) >= w * h:
            jpg, luma = self._encode_gray_jpeg(payload, w, h)
            self.slots["left"].update(jpg, seq, pts_ns, w, h, plen, {"mean_luma": round(luma, 1), "phys": f"0x{extra:08x}"})
            self._update_sync()
        elif kind == KIND_STEREO_R and w > 0 and h > 0 and len(payload) >= w * h:
            jpg, luma = self._encode_gray_jpeg(payload, w, h)
            self.slots["right"].update(jpg, seq, pts_ns, w, h, plen, {"mean_luma": round(luma, 1), "phys": f"0x{extra:08x}"})
            self._update_sync()
        elif kind == KIND_DEPTH_RAW and len(payload) >= 0x74 + w * h * 2:
            jpg, dstats = self._encode_depth_jpeg(payload, w, h)
            self.slots["depth"].update(jpg, seq, pts_ns, w, h, plen, dstats)
        elif kind == KIND_CAM_STATUS:
            parsed = parse_camera_status(payload)
            if parsed:
                with self._lock:
                    self.telemetry.update(parsed)
                    self.telemetry["last_update"] = now
        elif kind == KIND_PMU_DATA:
            parsed = parse_pmu_data(payload)
            if parsed:
                with self._lock:
                    self.telemetry.update(parsed)
                    self.telemetry["last_update"] = now
        elif kind == KIND_THERMALS and len(payload) >= 8:
            ddr_mc, cpu_mc = struct.unpack_from("<ii", payload, 0)
            with self._lock:
                if ddr_mc > 0:
                    self.telemetry["ddr_temp_c"] = round(ddr_mc / 1000.0, 1)
                if cpu_mc > 0:
                    self.telemetry["cpu_temp_c"] = round(cpu_mc / 1000.0, 1)
                self.telemetry["last_update"] = now
        elif kind == KIND_CONTROL_STATUS:
            parsed = parse_control_status(payload)
            if parsed:
                with self._lock:
                    self.overlay["control"] = parsed
                    self.overlay["updated_at"]["control"] = now
        elif kind == KIND_CAMERA_IMU:
            parsed = parse_camera_imu(payload)
            if parsed:
                with self._lock:
                    self.overlay["camera_imu"] = parsed
                    self.overlay["updated_at"]["camera_imu"] = now
        elif kind == KIND_ROBOT_POSE:
            parsed = parse_robot_pose(payload)
            if parsed:
                with self._lock:
                    self.overlay["robot_pose"] = parsed
                    self.overlay["updated_at"]["robot_pose"] = now
        elif kind == KIND_TARGET_DATA:
            parsed = parse_tracking_targets(payload)
            if parsed:
                with self._lock:
                    self.overlay["targets"] = parsed
                    self.overlay["updated_at"]["targets"] = now
        elif kind == KIND_PERSON_KPS:
            parsed = parse_person_keypoints(payload)
            if parsed:
                with self._lock:
                    self.overlay["keypoints"] = parsed
                    self.overlay["updated_at"]["keypoints"] = now
        elif kind == KIND_TARGET_GESTURE:
            parsed = parse_target_gesture(payload)
            if parsed:
                with self._lock:
                    self.overlay["gesture"] = parsed
                    self.overlay["updated_at"]["gesture"] = now

    def _update_sync(self):
        lp = self.slots["left"].pts_ns
        rp = self.slots["right"].pts_ns
        if lp > 0 and rp > 0:
            with self._lock:
                self.telemetry["stereo_sync_ms"] = round((lp - rp) / 1e6, 2)

    def _cleanup_procs(self):
        for p in (self._ssh_proc, self._ff_proc):
            if p is not None:
                try:
                    p.terminate()
                    p.wait(timeout=2)
                except Exception:
                    try:
                        p.kill()
                    except Exception:
                        pass
        self._ssh_proc = None
        self._ff_proc = None

    def stop(self):
        self.stop_ev.set()
        self._cleanup_procs()

    def get_stats(self) -> dict:
        with self._lock:
            out = dict(self.telemetry)
        cams = {}
        for name, slot in self.slots.items():
            with slot.cond:
                cams[name] = {
                    "width": slot.width,
                    "height": slot.height,
                    "seq": slot.seq,
                    "pts_ns": slot.pts_ns,
                    "frames": slot.rx_count,
                    "fps": round(slot.fps, 1),
                    "kbps": round(slot.kbps, 1),
                    "has_frame": len(slot.jpeg) > 0,
                    "extra": dict(slot.extra),
                }
        out["cams"] = cams
        return out

    def get_overlay(self) -> dict:
        now = time.time()
        with self._lock:
            ov = {
                "control": self.overlay["control"],
                "camera_imu": self.overlay["camera_imu"],
                "robot_pose": self.overlay["robot_pose"],
                "targets": self.overlay["targets"],
                "keypoints": self.overlay["keypoints"],
                "gesture": self.overlay["gesture"],
                "ages_s": {k: round(now - t, 2) for k, t in self.overlay["updated_at"].items()},
            }
        return ov


DASHBOARD_HTML = r"""<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>Beni — Live 3-Camera, Depth &amp; Perception HUD</title>
<style>
  :root {
    --bg: #0b0e14;
    --card: #131822;
    --border: #232b3b;
    --text: #e6edf3;
    --muted: #8b949e;
    --accent: #38bdf8;
    --good: #34d399;
    --warn: #fbbf24;
    --pink: #f472b6;
  }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    background: var(--bg);
    color: var(--text);
    font-family: ui-sans-serif, system-ui, -apple-system, Segoe UI, Roboto, sans-serif;
  }
  header {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    padding: 10px 16px;
    background: var(--card);
    border-bottom: 1px solid var(--border);
  }
  .title {
    display: flex;
    align-items: center;
    gap: 10px;
    font-weight: 700;
    font-size: 15px;
  }
  .dot {
    width: 10px; height: 10px; border-radius: 50%;
    background: var(--warn); box-shadow: 0 0 8px var(--warn);
  }
  .dot.ok { background: var(--good); box-shadow: 0 0 8px var(--good); }
  .pills {
    display: flex; flex-wrap: wrap; gap: 7px; align-items: center;
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px;
  }
  .pill {
    background: #0f141d; border: 1px solid var(--border);
    padding: 4px 9px; border-radius: 999px; color: var(--muted);
  }
  .pill b { color: var(--text); font-weight: 600; }
  .toggles {
    display: flex; flex-wrap: wrap; gap: 10px; align-items: center;
    padding: 8px 16px; background: #0e131b; border-bottom: 1px solid var(--border);
    font-size: 12px; color: var(--muted);
  }
  .toggles label {
    display: inline-flex; align-items: center; gap: 5px; cursor: pointer;
    user-select: none; color: var(--text);
  }
  .toggles .spacer { flex: 1; }
  .telem-inline {
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
    font-size: 11.5px; color: var(--muted); display: flex; flex-wrap: wrap; gap: 12px;
  }
  .telem-inline b { color: var(--accent); }
  main {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
    padding: 12px;
    max-width: 1680px;
    margin: 0 auto;
  }
  @media (max-width: 960px) { main { grid-template-columns: 1fr; } }
  .card {
    background: var(--card); border: 1px solid var(--border);
    border-radius: 10px; overflow: hidden; display: flex; flex-direction: column;
  }
  .card-head {
    display: flex; justify-content: space-between; align-items: center;
    padding: 8px 12px; border-bottom: 1px solid var(--border); font-size: 13px;
  }
  .card-head .name { font-weight: 600; }
  .card-head .sub {
    color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px;
  }
  .stage {
    position: relative; background: #05070b; aspect-ratio: 4 / 3;
    display: flex; align-items: center; justify-content: center; overflow: hidden;
  }
  .stage img { width: 100%; height: 100%; object-fit: contain; display: block; }
  .stage canvas {
    position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none;
  }
  .meta-bar {
    display: flex; flex-wrap: wrap; gap: 8px; padding: 7px 12px;
    border-top: 1px solid var(--border);
    font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 11px;
    color: var(--muted); justify-content: space-between; align-items: center;
  }
  .meta-bar b { color: var(--accent); font-weight: 600; }
  a.btn {
    color: var(--text); text-decoration: none; border: 1px solid var(--border);
    background: #1b2230; padding: 2px 8px; border-radius: 5px;
  }
  a.btn:hover { border-color: var(--accent); color: var(--accent); }
</style>
</head>
<body>
<header>
  <div class="title">
    <span id="conn-dot" class="dot"></span>
    <span>Beni (LZ110) — Live 3-Camera, Depth &amp; Perception HUD</span>
  </div>
  <div class="pills">
    <span class="pill">State <b id="body-state">--</b></span>
    <span class="pill">CPU <b id="cpu-t">--</b></span>
    <span class="pill">DDR <b id="ddr-t">--</b></span>
    <span class="pill">Battery <b id="bat">--</b></span>
    <span class="pill">Stereo Δt <b id="sync">--</b></span>
    <span class="pill">BW <b id="bw">--</b></span>
  </div>
</header>

<div class="toggles">
  <label><input type="checkbox" id="opt-horizon" checked /> IMU Attitude HUD</label>
  <label><input type="checkbox" id="opt-bbox" checked /> Target BBoxes</label>
  <label><input type="checkbox" id="opt-pose" checked /> Pose &amp; Gesture</label>
  <span class="spacer"></span>
  <div class="telem-inline">
    <span>Body R/P/Y: <b id="t-body-rpy">--</b></span>
    <span>Gimbal R/P/Y: <b id="t-gim-rpy">--</b></span>
    <span>Height: <b id="t-height">--</b></span>
    <span>VIO XYZ: <b id="t-vio">--</b></span>
    <span>Targets: <b id="t-targets">0</b></span>
    <span>Gesture: <b id="t-gesture">--</b></span>
  </div>
</div>

<main>
  <section class="card">
    <div class="card-head">
      <span class="name">1. Front Gimbal (A350 SC532HS) + HUD</span>
      <span class="sub" id="h-front">H.265 · waiting…</span>
    </div>
    <div class="stage">
      <img id="img-front" src="/stream/front" alt="Front Gimbal Camera" />
      <canvas id="hud-front"></canvas>
    </div>
    <div class="meta-bar">
      <span id="m-front">seq=0 · waiting…</span>
      <a class="btn" href="/snap/front.jpg" target="_blank">Snapshot</a>
    </div>
  </section>

  <section class="card">
    <div class="card-head">
      <span class="name">4. Stereo Depth Map (X5 BPU)</span>
      <span class="sub" id="h-depth">80×60 · waiting…</span>
    </div>
    <div class="stage"><img src="/stream/depth" alt="Stereo Depth Map" /></div>
    <div class="meta-bar">
      <span id="m-depth">center=-- · min=-- · med=--</span>
      <a class="btn" href="/snap/depth.jpg" target="_blank">Snapshot</a>
    </div>
  </section>

  <section class="card">
    <div class="card-head">
      <span class="name">2. Stereo Left Eye (X5 SC035HGS-L)</span>
      <span class="sub" id="h-left">Y8 Global Shutter · waiting…</span>
    </div>
    <div class="stage"><img src="/stream/left" alt="Stereo Left Eye" /></div>
    <div class="meta-bar">
      <span id="m-left">seq=0 · 0 fps</span>
      <a class="btn" href="/snap/left.jpg" target="_blank">Snapshot</a>
    </div>
  </section>

  <section class="card">
    <div class="card-head">
      <span class="name">3. Stereo Right Eye (X5 SC035HGS-R)</span>
      <span class="sub" id="h-right">Y8 Global Shutter · waiting…</span>
    </div>
    <div class="stage"><img src="/stream/right" alt="Stereo Right Eye" /></div>
    <div class="meta-bar">
      <span id="m-right">seq=0 · 0 fps</span>
      <a class="btn" href="/snap/right.jpg" target="_blank">Snapshot</a>
    </div>
  </section>
</main>

<script>
const COCO_EDGES = __COCO_SKELETON__;
const HAND_EDGES = __HAND21_SKELETON__;

let latestOverlay = null;

function drawHorizon(ctx, w, h, rollDeg, pitchDeg, yawDeg, bodyRpy) {
  ctx.save();
  const cx = w * 0.5;
  const cy = h * 0.5;
  const pxPerDeg = h / 60.0;

  // Clip central attitude area
  ctx.save();
  ctx.beginPath();
  ctx.rect(w * 0.22, h * 0.16, w * 0.56, h * 0.68);
  ctx.clip();

  ctx.translate(cx, cy);
  ctx.rotate((rollDeg * Math.PI) / 180.0);

  // Horizon line (0 deg)
  const effPitch = -pitchDeg;
  const y0 = effPitch * pxPerDeg;
  ctx.strokeStyle = 'rgba(52, 211, 153, 0.85)';
  ctx.lineWidth = 1.8;
  ctx.beginPath();
  ctx.moveTo(-w * 0.22, y0);
  ctx.lineTo(-28, y0);
  ctx.moveTo(28, y0);
  ctx.lineTo(w * 0.22, y0);
  ctx.stroke();

  // Pitch ladder every 10 deg
  ctx.font = '600 11px ui-monospace, Menlo, monospace';
  ctx.fillStyle = 'rgba(52, 211, 153, 0.9)';
  ctx.textBaseline = 'middle';
  for (let deg = -30; deg <= 30; deg += 10) {
    if (deg === 0) continue;
    const y = (effPitch - deg) * pxPerDeg;
    const halfW = deg % 20 === 0 ? 52 : 34;
    ctx.strokeStyle = deg > 0 ? 'rgba(56, 189, 248, 0.72)' : 'rgba(251, 191, 36, 0.72)';
    ctx.lineWidth = 1.3;
    ctx.setLineDash(deg < 0 ? [5, 4] : []);
    ctx.beginPath();
    ctx.moveTo(-halfW, y);
    ctx.lineTo(-16, y);
    ctx.moveTo(16, y);
    ctx.lineTo(halfW, y);
    ctx.stroke();
    ctx.setLineDash([]);
    ctx.textAlign = 'right';
    ctx.fillText((deg > 0 ? '+' : '') + deg, -halfW - 5, y);
    ctx.textAlign = 'left';
    ctx.fillText((deg > 0 ? '+' : '') + deg, halfW + 5, y);
  }
  ctx.restore();

  // Fixed aircraft/gimbal center reticle
  ctx.strokeStyle = 'rgba(255, 255, 255, 0.9)';
  ctx.lineWidth = 2;
  ctx.beginPath();
  ctx.moveTo(cx - 22, cy); ctx.lineTo(cx - 8, cy); ctx.lineTo(cx - 8, cy + 5);
  ctx.moveTo(cx + 22, cy); ctx.lineTo(cx + 8, cy); ctx.lineTo(cx + 8, cy + 5);
  ctx.stroke();
  ctx.fillStyle = '#34d399';
  ctx.beginPath(); ctx.arc(cx, cy, 2.5, 0, Math.PI * 2); ctx.fill();

  // Top heading compass tape
  const tapeW = Math.min(w * 0.46, 300);
  const tapeX = cx - tapeW / 2;
  const tapeY = 12;
  ctx.fillStyle = 'rgba(11, 14, 20, 0.65)';
  ctx.fillRect(tapeX, tapeY, tapeW, 24);
  ctx.strokeStyle = 'rgba(56, 189, 248, 0.6)';
  ctx.lineWidth = 1;
  ctx.strokeRect(tapeX, tapeY, tapeW, 24);

  const heading = ((yawDeg % 360) + 360) % 360;
  ctx.save();
  ctx.beginPath(); ctx.rect(tapeX, tapeY, tapeW, 24); ctx.clip();
  ctx.font = '600 10px ui-monospace, Menlo, monospace';
  ctx.textAlign = 'center';
  const pxPerYaw = 2.6;
  const baseDeg = Math.floor(heading / 15) * 15;
  for (let d = baseDeg - 75; d <= baseDeg + 75; d += 15) {
    const x = cx + (d - heading) * pxPerYaw;
    const norm = ((d % 360) + 360) % 360;
    ctx.strokeStyle = 'rgba(148, 163, 184, 0.7)';
    ctx.beginPath(); ctx.moveTo(x, tapeY + 17); ctx.lineTo(x, tapeY + 24); ctx.stroke();
    let lbl = String(norm);
    if (norm === 0) lbl = 'N';
    else if (norm === 90) lbl = 'E';
    else if (norm === 180) lbl = 'S';
    else if (norm === 270) lbl = 'W';
    ctx.fillStyle = '#e6edf3';
    ctx.fillText(lbl, x, tapeY + 13);
  }
  ctx.restore();

  // Heading center caret
  ctx.fillStyle = '#38bdf8';
  ctx.beginPath();
  ctx.moveTo(cx, tapeY + 25); ctx.lineTo(cx - 5, tapeY + 32); ctx.lineTo(cx + 5, tapeY + 32);
  ctx.closePath(); ctx.fill();

  // Bottom-left compact attitude readout pill
  ctx.fillStyle = 'rgba(11, 14, 20, 0.72)';
  ctx.fillRect(10, h - 48, 220, 38);
  ctx.strokeStyle = 'rgba(56, 189, 248, 0.45)';
  ctx.strokeRect(10, h - 48, 220, 38);
  ctx.font = '600 11px ui-monospace, Menlo, monospace';
  ctx.textAlign = 'left';
  ctx.fillStyle = '#38bdf8';
  ctx.fillText(`GIM R:${rollDeg.toFixed(1)}° P:${pitchDeg.toFixed(1)}° Y:${yawDeg.toFixed(1)}°`, 18, h - 32);
  if (bodyRpy) {
    ctx.fillStyle = '#34d399';
    ctx.fillText(`BDY R:${bodyRpy[0].toFixed(1)}° P:${bodyRpy[1].toFixed(1)}° Y:${bodyRpy[2].toFixed(1)}°`, 18, h - 17);
  }
  ctx.restore();
}

function drawCornerBox(ctx, x, y, bw, bh, color, label) {
  ctx.save();
  ctx.strokeStyle = color;
  ctx.lineWidth = 2;
  ctx.strokeRect(x, y, bw, bh);

  // Corner accents
  const c = Math.min(18, bw * 0.2, bh * 0.2);
  ctx.lineWidth = 3.5;
  ctx.beginPath();
  ctx.moveTo(x, y + c); ctx.lineTo(x, y); ctx.lineTo(x + c, y);
  ctx.moveTo(x + bw - c, y); ctx.lineTo(x + bw, y); ctx.lineTo(x + bw, y + c);
  ctx.moveTo(x, y + bh - c); ctx.lineTo(x, y + bh); ctx.lineTo(x + c, y + bh);
  ctx.moveTo(x + bw - c, y + bh); ctx.lineTo(x + bw, y + bh); ctx.lineTo(x + bw, y + bh - c);
  ctx.stroke();

  if (label) {
    ctx.font = '700 12px ui-monospace, Menlo, monospace';
    const tw = ctx.measureText(label).width + 12;
    const ly = Math.max(20, y - 4);
    ctx.fillStyle = color;
    ctx.fillRect(x, ly - 18, tw, 18);
    ctx.fillStyle = '#0b0e14';
    ctx.textAlign = 'left';
    ctx.textBaseline = 'middle';
    ctx.fillText(label, x + 6, ly - 9);
  }
  ctx.restore();
}

function drawSkeleton(ctx, pts, edges, w, h, color, minConf) {
  ctx.save();
  ctx.strokeStyle = color;
  ctx.lineWidth = 2;
  for (const [a, b] of edges) {
    if (a >= pts.length || b >= pts.length) continue;
    const pa = pts[a], pb = pts[b];
    if (pa[2] < minConf || pb[2] < minConf) continue;
    ctx.beginPath();
    ctx.moveTo(pa[0] * w, pa[1] * h);
    ctx.lineTo(pb[0] * w, pb[1] * h);
    ctx.stroke();
  }
  ctx.fillStyle = '#ffffff';
  for (const p of pts) {
    if (p[2] < minConf) continue;
    ctx.beginPath();
    ctx.arc(p[0] * w, p[1] * h, 3, 0, Math.PI * 2);
    ctx.fill();
  }
  ctx.restore();
}

function renderHud() {
  const canvas = document.getElementById('hud-front');
  const rect = canvas.getBoundingClientRect();
  const dpr = window.devicePixelRatio || 1;
  const cw = Math.max(1, Math.round(rect.width * dpr));
  const ch = Math.max(1, Math.round(rect.height * dpr));
  if (canvas.width !== cw || canvas.height !== ch) {
    canvas.width = cw;
    canvas.height = ch;
  }
  const ctx = canvas.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  const w = rect.width;
  const h = rect.height;
  ctx.clearRect(0, 0, w, h);

  const ov = latestOverlay;
  if (!ov) return;

  const showHorizon = document.getElementById('opt-horizon').checked;
  const showBbox = document.getElementById('opt-bbox').checked;
  const showPose = document.getElementById('opt-pose').checked;

  // 1. IMU Attitude HUD
  if (showHorizon) {
    const ctrl = ov.control;
    const cimu = ov.camera_imu;
    const gim = (ctrl && ctrl.gimbal_imu && ctrl.gimbal_imu.valid) ? ctrl.gimbal_imu : cimu;
    const bodyRpy = ctrl ? [ctrl.roll_deg, ctrl.pitch_deg, ctrl.yaw_deg] : null;
    if (gim) {
      drawHorizon(ctx, w, h, gim.roll_deg, gim.pitch_deg, gim.yaw_deg, bodyRpy);
    } else if (bodyRpy) {
      drawHorizon(ctx, w, h, bodyRpy[0], bodyRpy[1], bodyRpy[2], bodyRpy);
    }
  }

  // 2. Person / Target Bounding Boxes
  if (showBbox && ov.targets && (ov.ages_s.targets ?? 99) < 2.0) {
    for (const t of ov.targets.targets || []) {
      const bw = t.w * w;
      const bh = t.h * h;
      const x = t.cx * w - bw / 2;
      const y = t.cy * h - bh / 2;
      const color = t.state_id === 1 ? '#34d399' : '#38bdf8';
      const label = `ID ${t.id} · ${t.state} (${Math.round(t.w * 100)}×${Math.round(t.h * 100)}%)`;
      drawCornerBox(ctx, x, y, bw, bh, color, label);
    }
  }

  // 3. 17-point COCO Person Keypoints + Gesture Badge + 21-pt Hand Landmarks
  if (showPose) {
    const kps = ov.keypoints;
    if (kps && (ov.ages_s.keypoints ?? 99) < 2.0 && kps.keypoints && kps.keypoints.length) {
      drawSkeleton(ctx, kps.keypoints, COCO_EDGES, w, h, 'rgba(244, 114, 182, 0.9)', 0.25);
    }
    const g = ov.gesture;
    if (g && (ov.ages_s.gesture ?? 99) < 2.5) {
      if (g.left_roi_xywh && g.left_roi_xywh.length === 4) {
        const [rx, ry, rw, rh] = g.left_roi_xywh;
        drawCornerBox(ctx, rx * w, ry * h, rw * w, rh * h, '#fbbf24', 'L-Hand');
      }
      if (g.right_roi_xywh && g.right_roi_xywh.length === 4) {
        const [rx, ry, rw, rh] = g.right_roi_xywh;
        drawCornerBox(ctx, rx * w, ry * h, rw * w, rh * h, '#a78bfa', 'R-Hand');
      }
      if (g.left_hand21 && g.left_hand21.length === 21) {
        drawSkeleton(ctx, g.left_hand21, HAND_EDGES, w, h, '#fbbf24', 0.1);
      }
      if (g.right_hand21 && g.right_hand21.length === 21) {
        drawSkeleton(ctx, g.right_hand21, HAND_EDGES, w, h, '#a78bfa', 0.1);
      }
      if (g.motion_valid || g.event_valid) {
        const badge = `GESTURE: ${g.label} (${Math.round(g.confidence * 100)}%)`;
        ctx.font = '700 13px ui-monospace, Menlo, monospace';
        const tw = ctx.measureText(badge).width + 20;
        ctx.fillStyle = 'rgba(244, 114, 182, 0.92)';
        ctx.fillRect(w - tw - 12, 12, tw, 26);
        ctx.fillStyle = '#0b0e14';
        ctx.textAlign = 'left';
        ctx.textBaseline = 'middle';
        ctx.fillText(badge, w - tw - 2, 25);
      }
    }
  }
}

async function pollOverlay() {
  try {
    const r = await fetch('/api/overlay');
    latestOverlay = await r.json();
    const ctrl = latestOverlay.control;
    const cimu = latestOverlay.camera_imu;
    const pose = latestOverlay.robot_pose;
    const tgts = latestOverlay.targets;
    const gest = latestOverlay.gesture;

    document.getElementById('body-state').textContent = ctrl ? ctrl.state : '--';
    document.getElementById('t-body-rpy').textContent = ctrl
      ? `${ctrl.roll_deg.toFixed(1)}° / ${ctrl.pitch_deg.toFixed(1)}° / ${ctrl.yaw_deg.toFixed(1)}°`
      : '--';
    const gim = (ctrl && ctrl.gimbal_imu && ctrl.gimbal_imu.valid) ? ctrl.gimbal_imu : cimu;
    document.getElementById('t-gim-rpy').textContent = gim
      ? `${gim.roll_deg.toFixed(1)}° / ${gim.pitch_deg.toFixed(1)}° / ${gim.yaw_deg.toFixed(1)}°`
      : '--';
    document.getElementById('t-height').textContent = ctrl ? `${ctrl.height_m.toFixed(2)}m` : '--';
    document.getElementById('t-vio').textContent = pose
      ? `${pose.pos_xyz[0].toFixed(2)}, ${pose.pos_xyz[1].toFixed(2)}, ${pose.pos_xyz[2].toFixed(2)}m`
      : '--';
    document.getElementById('t-targets').textContent = tgts ? String(tgts.count) : '0';
    document.getElementById('t-gesture').textContent =
      (gest && (gest.motion_valid || gest.event_valid)) ? `${gest.label} (${Math.round(gest.confidence*100)}%)` : 'idle';
    renderHud();
  } catch (e) {}
}

async function pollStats() {
  try {
    const r = await fetch('/api/stats');
    const s = await r.json();
    document.getElementById('conn-dot').className = s.connected ? 'dot ok' : 'dot';
    document.getElementById('cpu-t').textContent = s.cpu_temp_c != null ? s.cpu_temp_c + '°C' : '--';
    document.getElementById('ddr-t').textContent = s.ddr_temp_c != null ? s.ddr_temp_c + '°C' : '--';
    document.getElementById('bat').textContent =
      s.battery_v != null ? `${s.battery_v}V · ${s.battery_pct}% (${s.battery_ma}mA)` : '--';
    document.getElementById('sync').textContent =
      s.stereo_sync_ms != null ? `${s.stereo_sync_ms} ms` : '--';

    let totKbps = 0;
    for (const k of ['front','left','right','depth']) {
      const c = s.cams[k];
      totKbps += c.kbps || 0;
      const res = c.width ? `${c.width}×${c.height}` : '--';
      document.getElementById('h-' + k).textContent = `${res} · ${c.fps} fps · ${(c.kbps/1000).toFixed(2)} Mbps`;
      if (k === 'depth') {
        const ex = c.extra || {};
        document.getElementById('m-depth').innerHTML =
          `center=<b>${ex.center_m ?? '--'}m</b> · min=<b>${ex.min_m ?? '--'}m</b> · med=${ex.median_m ?? '--'}m · seq=${c.seq}`;
      } else if (k === 'front') {
        const lux = s.cam_lux != null ? ` · lux=<b>${s.cam_lux}</b>` : '';
        const eis = s.cam_eis != null ? ` · EIS=${s.cam_eis ? 'ON' : 'OFF'}` : '';
        document.getElementById('m-front').innerHTML =
          `seq=<b>${c.seq}</b>${lux}${eis} · H.265→MJPEG`;
      } else {
        const ex = c.extra || {};
        document.getElementById('m-' + k).innerHTML =
          `seq=<b>${c.seq}</b> · luma=${ex.mean_luma ?? '--'} · phys=${ex.phys ?? '--'}`;
      }
    }
    document.getElementById('bw').textContent = (totKbps / 1000).toFixed(1) + ' Mbps';
  } catch (e) {}
}

setInterval(pollOverlay, 65);
setInterval(pollStats, 450);
window.addEventListener('resize', renderHud);
pollOverlay();
pollStats();
</script>
</body>
</html>
""".replace("__COCO_SKELETON__", json.dumps(COCO_SKELETON)).replace(
    "__HAND21_SKELETON__", json.dumps(HAND21_SKELETON)
)


def make_handler(hub: BeniStreamHub):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt, *args):
            pass

        def _send_json(self, obj: dict):
            body = json.dumps(obj).encode("utf-8")
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Cache-Control", "no-store")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_GET(self):
            path = self.path.split("?", 1)[0]
            if path in ("/", "/index.html"):
                body = DASHBOARD_HTML.encode("utf-8")
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return

            if path == "/api/stats":
                self._send_json(hub.get_stats())
                return

            if path == "/api/overlay":
                self._send_json(hub.get_overlay())
                return

            if path.startswith("/snap/") and path.endswith(".jpg"):
                cam = path[len("/snap/") : -len(".jpg")]
                slot = hub.slots.get(cam)
                if not slot:
                    self.send_error(404)
                    return
                with slot.cond:
                    jpg = slot.jpeg
                if not jpg:
                    self.send_error(503, "No frame yet")
                    return
                self.send_response(200)
                self.send_header("Content-Type", "image/jpeg")
                self.send_header("Cache-Control", "no-store")
                self.send_header("Content-Length", str(len(jpg)))
                self.end_headers()
                self.wfile.write(jpg)
                return

            if path.startswith("/stream/"):
                cam = path[len("/stream/") :]
                slot = hub.slots.get(cam)
                if not slot:
                    self.send_error(404)
                    return
                self.send_response(200)
                self.send_header("Cache-Control", "no-store, no-cache, must-revalidate")
                self.send_header("Pragma", "no-cache")
                self.send_header("Content-Type", "multipart/x-mixed-replace; boundary=frame")
                self.end_headers()
                last_count = -1
                try:
                    while not hub.stop_ev.is_set():
                        with slot.cond:
                            if slot.rx_count == last_count:
                                slot.cond.wait(timeout=1.0)
                            if slot.rx_count == last_count or not slot.jpeg:
                                continue
                            jpg = slot.jpeg
                            last_count = slot.rx_count
                        header = (
                            b"--frame\r\n"
                            b"Content-Type: image/jpeg\r\n"
                            + f"Content-Length: {len(jpg)}\r\n\r\n".encode("ascii")
                        )
                        self.wfile.write(header)
                        self.wfile.write(jpg)
                        self.wfile.write(b"\r\n")
                        self.wfile.flush()
                except (BrokenPipeError, ConnectionResetError):
                    pass
                return

            self.send_error(404)

    return Handler


def ensure_local_binary(here: str) -> str:
    bin_path = os.path.join(here, "beni_cam_stream")
    src_path = os.path.join(here, "beni_cam_stream.c")
    need_build = (not os.path.exists(bin_path)) or (
        os.path.exists(src_path) and os.path.getmtime(src_path) > os.path.getmtime(bin_path)
    )
    if need_build:
        print("[beni-viewer] Building static aarch64 streamer (make)...", flush=True)
        subprocess.run(["make", "-C", here], check=True)
    return bin_path


def main():
    ap = argparse.ArgumentParser(description="Beni live 3-camera, depth & perception HUD viewer")
    ap.add_argument("--host", default="beni", help="SSH host alias for Beni")
    ap.add_argument("--port", type=int, default=8765, help="Local HTTP port")
    ap.add_argument("--stereo-fps", type=int, default=10, help="Stereo L/R target FPS (0..30)")
    ap.add_argument("--depth-fps", type=int, default=5, help="Depth map target FPS (0..15)")
    ap.add_argument("--overlay-hz", type=int, default=20, help="IMU/bbox/pose/gesture overlay Hz (1..60)")
    args = ap.parse_args()

    here = os.path.dirname(os.path.abspath(__file__))
    bin_path = ensure_local_binary(here)

    hub = BeniStreamHub(args.host, bin_path, args.stereo_fps, args.depth_fps, args.overlay_hz)
    threading.Thread(target=hub.run_loop, daemon=True).start()

    server = ThreadingHTTPServer(("127.0.0.1", args.port), make_handler(hub))
    print(f"[beni-viewer] Dashboard live at http://127.0.0.1:{args.port}", flush=True)

    def _sig(signum, frame):
        hub.stop()
        threading.Thread(target=server.shutdown, daemon=True).start()

    signal.signal(signal.SIGINT, _sig)
    signal.signal(signal.SIGTERM, _sig)

    try:
        server.serve_forever()
    finally:
        hub.stop()
        server.server_close()


if __name__ == "__main__":
    main()
