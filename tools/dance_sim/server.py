#!/usr/bin/env python3
"""Beni 3D Dance & Behavior Simulator server (Tier 1 + Tier 2 SIL live hook).

Serves an interactive Three.js 3D Beni (LZ110) viewport that plays back MBA1 (.mba)
choreographies synced with WAV audio at 50 Hz, displays live 14-pixel RGBW hex eyes,
counter-safety diagnostics, heading compass, and accepts live 50 Hz state updates
on POST /api/live for Software-in-the-Loop (SIL) integration.

Usage:
  python3 tools/dance_sim/server.py --mba path/to/dance.mba --wav path/to/audio.wav --open
  python3 tools/dance_sim/server.py --motions-dir /path/to/motions --audio-dir /path/to/wavs
"""

from __future__ import annotations

import argparse
import json
import math
import mimetypes
import sys
import threading
import time
import urllib.parse
import webbrowser
from http import HTTPStatus
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any

TOOLS_DIR = Path(__file__).resolve().parent.parent
if str(TOOLS_DIR) not in sys.path:
    sys.path.insert(0, str(TOOLS_DIR))

import mba_tool  # noqa: E402

SIM_DIR = Path(__file__).resolve().parent
INDEX_HTML = SIM_DIR / "index.html"

# Hardware-calibrated yaw dynamics (fitted against live Beni LZ110 video waypoints):
# Ideal mode uses symmetric YAW_RATE_RAD_PER_UNIT; realistic mode models stiction deadband,
# actuator ramp lag, and the observed left/right turn gain asymmetry.
YAW_RATE_RAD_PER_UNIT = 4.6
YAW_DEADBAND = 0.12
YAW_GAIN_RIGHT = 6.0
YAW_GAIN_LEFT = 9.8
YAW_LAG_TAU_S = 0.18


def analyze_motion(m: mba_tool.MbaMotion) -> dict[str, Any]:
    """Compute counter-safety diagnostics and ideal vs. lagged heading trajectories."""
    fc = m.frame_count
    dt = 1.0 / m.fps if m.fps > 0 else 0.02

    vel_x = m.channels.get("vel_x", [])
    byaw = m.channels.get("body_yaw_rate", [])
    gyaw = m.channels.get("gimbal_yaw", [])
    gpitch = m.channels.get("gimbal_pitch", [])
    roll = m.channels.get("roll", [])
    height = m.channels.get("height", [])
    jump = m.channels.get("jump", [])
    flip = m.channels.get("flip", [])

    max_vel_x = max((abs(float(v)) for v in vel_x), default=0.0)
    jump_count = sum(1 for v in jump if v)
    flip_count = sum(1 for v in flip if v)

    # Integrate ideal heading and first-order lagged heading (deg)
    heading_ideal_deg: list[float] = []
    heading_lag_deg: list[float] = []
    h_ideal = 0.0
    h_lag = 0.0
    w_actual = 0.0
    alpha = dt / (YAW_LAG_TAU_S + dt)

    for i in range(fc):
        u = float(byaw[i]) if i < len(byaw) else 0.0
        cmd_ideal = u * YAW_RATE_RAD_PER_UNIT
        h_ideal += cmd_ideal * dt

        if abs(u) <= YAW_DEADBAND:
            cmd_real = 0.0
        else:
            s = 1.0 if u > 0.0 else -1.0
            mag = abs(u) - YAW_DEADBAND
            cmd_real = s * mag * (YAW_GAIN_RIGHT if s > 0.0 else YAW_GAIN_LEFT)
        w_actual += alpha * (cmd_real - w_actual)
        h_lag += w_actual * dt
        heading_ideal_deg.append(round(math.degrees(h_ideal), 2))
        heading_lag_deg.append(round(math.degrees(h_lag), 2))

    warnings: list[str] = []
    if max_vel_x > 1e-4:
        warnings.append(f"Non-zero vel_x (max {max_vel_x:.3f}) — robot will drive forward/back!")
    if jump_count > 0:
        warnings.append(f"Jump triggered ({jump_count} frame(s)) — unsafe on narrow counters!")
    if flip_count > 0:
        warnings.append(f"Flip triggered ({flip_count} frame(s)) — unsafe on counters!")

    final_ideal = heading_ideal_deg[-1] if heading_ideal_deg else 0.0
    final_lag = heading_lag_deg[-1] if heading_lag_deg else 0.0

    return {
        "counter_safe": len(warnings) == 0,
        "warnings": warnings,
        "max_vel_x": round(max_vel_x, 4),
        "jump_count": jump_count,
        "flip_count": flip_count,
        "max_abs_roll": round(max((abs(float(v)) for v in roll), default=0.0), 4),
        "max_abs_gimbal_pitch": round(max((abs(float(v)) for v in gpitch), default=0.0), 4),
        "max_abs_gimbal_yaw": round(max((abs(float(v)) for v in gyaw), default=0.0), 4),
        "height_min": round(min((float(v) for v in height), default=16.0), 2),
        "height_max": round(max((float(v) for v in height), default=16.0), 2),
        "final_heading_ideal_deg": final_ideal,
        "final_heading_lag_deg": final_lag,
        "heading_ideal_deg": heading_ideal_deg,
        "heading_lag_deg": heading_lag_deg,
    }


def serialize_motion_for_sim(m: mba_tool.MbaMotion, audio_url: str | None = None) -> dict[str, Any]:
    """Serialize MbaMotion + safety analysis into compact JSON for the 3D viewport."""
    d = mba_tool.motion_to_dict(m)
    d["duration_s"] = round(m.frame_count / m.fps, 3) if m.fps else 0.0
    d["analysis"] = analyze_motion(m)
    d["audio_url"] = audio_url
    return d


def discover_assets_dir(explicit: Path | None = None) -> Path | None:
    """Locate Mondo-Robotics/open-beni visual assets (meshes/ + textures/)."""
    candidates: list[Path] = []
    if explicit is not None:
        candidates.append(explicit)
    repo_root = TOOLS_DIR.parent
    candidates.extend(
        [
            repo_root / "assets" / "beni_base",
            repo_root.parent / "open-beni" / "assets" / "beni_base",
            Path.home() / "repos" / "open-beni" / "assets" / "beni_base",
        ]
    )
    for cand in candidates:
        if (cand / "meshes" / "VIS_base_link_00_BASE_VIS.obj").is_file():
            return cand.resolve()
    return None


class SimState:
    def __init__(
        self,
        mba_path: Path | None = None,
        wav_path: Path | None = None,
        motions_dir: Path | None = None,
        audio_dir: Path | None = None,
        assets_dir: Path | None = None,
        video_path: Path | None = None,
        video_offset_s: float = 0.0,
    ) -> None:
        self.motions: dict[str, Path] = {}
        self.wav_override: Path | None = wav_path if (wav_path and wav_path.exists()) else None
        self.audio_dir: Path | None = audio_dir if (audio_dir and audio_dir.is_dir()) else None
        self.assets_dir: Path | None = discover_assets_dir(assets_dir)
        self.video_path: Path | None = video_path if (video_path and video_path.exists()) else None
        self.video_offset_s: float = float(video_offset_s)
        self.default_key: str | None = None

        if mba_path and mba_path.exists():
            key = mba_path.name
            self.motions[key] = mba_path
            self.default_key = key

        if motions_dir and motions_dir.is_dir():
            for p in sorted(motions_dir.rglob("*.mba")):
                rel = str(p.relative_to(motions_dir))
                self.motions.setdefault(rel, p)
                if self.default_key is None:
                    self.default_key = rel

        # Live SIL state (Tier 2 hook)
        self._lock = threading.Lock()
        self.live_state: dict[str, Any] = {
            "ts": 0.0,
            "vel_x": 0.0,
            "body_yaw_rate": 0.0,
            "gimbal_yaw": 0.0,
            "gimbal_pitch": 0.0,
            "roll": 0.0,
            "height": 16.0,
            "jump": False,
            "leds": ["180600D0"] * 14,
            "label": "SIL Idle",
        }

    def resolve_audio_path(self, m: mba_tool.MbaMotion, key: str | None = None) -> Path | None:
        if self.wav_override and (key is None or key == self.default_key):
            return self.wav_override
        if m.audio:
            fname = Path(m.audio[0].path).name
            if self.audio_dir:
                cand = self.audio_dir / fname
                if cand.exists():
                    return cand
            if key and key in self.motions:
                cand = self.motions[key].parent / fname
                if cand.exists():
                    return cand
        return None

    def set_live(self, payload: dict[str, Any]) -> dict[str, Any]:
        with self._lock:
            self.live_state.update(payload)
            self.live_state["ts"] = time.time()
            return dict(self.live_state)

    def get_live(self) -> dict[str, Any]:
        with self._lock:
            return dict(self.live_state)


def make_handler(state: SimState) -> type[BaseHTTPRequestHandler]:
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, fmt: str, *args: Any) -> None:
            # Keep stdout quiet except for errors
            pass

        def _send_json(self, obj: Any, status: int = 200) -> None:
            body = json.dumps(obj).encode("utf-8")
            self.send_response(status)
            self.send_header("Content-Type", "application/json; charset=utf-8")
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)

        def _send_file_range(self, path: Path, content_type: str) -> None:
            size = path.stat().st_size
            rng = self.headers.get("Range")
            start, end = 0, size - 1
            status = HTTPStatus.OK
            if rng and rng.startswith("bytes="):
                spec = rng[6:].split(",")[0].strip()
                a, b = spec.split("-", 1)
                if a:
                    start = int(a)
                if b:
                    end = min(int(b), size - 1)
                status = HTTPStatus.PARTIAL_CONTENT

            length = max(0, end - start + 1)
            self.send_response(status)
            self.send_header("Content-Type", content_type)
            self.send_header("Accept-Ranges", "bytes")
            self.send_header("Content-Length", str(length))
            if status == HTTPStatus.PARTIAL_CONTENT:
                self.send_header("Content-Range", f"bytes {start}-{end}/{size}")
            self.end_headers()
            with path.open("rb") as f:
                f.seek(start)
                remaining = length
                while remaining > 0:
                    chunk = f.read(min(65536, remaining))
                    if not chunk:
                        break
                    self.wfile.write(chunk)
                    remaining -= len(chunk)

        def do_GET(self) -> None:
            parsed = urllib.parse.urlparse(self.path)
            qs = urllib.parse.parse_qs(parsed.query)

            if parsed.path in ("/", "/index.html"):
                body = INDEX_HTML.read_bytes()
                self.send_response(200)
                self.send_header("Content-Type", "text/html; charset=utf-8")
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return

            if parsed.path == "/api/list":
                self._send_json(
                    {
                        "default": state.default_key,
                        "motions": list(state.motions.keys()),
                        "video_url": "/api/video" if state.video_path else None,
                        "video_name": state.video_path.name if state.video_path else None,
                        "video_offset_s": state.video_offset_s,
                    }
                )
                return

            if parsed.path == "/api/video":
                if not state.video_path or not state.video_path.exists():
                    self.send_error(404, "No reference video configured")
                    return
                ctype = mimetypes.guess_type(str(state.video_path))[0] or "video/mp4"
                self._send_file_range(state.video_path, ctype)
                return

            if parsed.path == "/api/motion":
                key = qs.get("name", [state.default_key])[0]
                if not key or key not in state.motions:
                    self._send_json({"error": f"Unknown motion {key!r}"}, status=404)
                    return
                try:
                    m = mba_tool.decode_mba_bytes(state.motions[key].read_bytes())
                    apath = state.resolve_audio_path(m, key)
                    audio_url = (
                        f"/api/audio?name={urllib.parse.quote(key)}" if apath is not None else None
                    )
                    self._send_json(serialize_motion_for_sim(m, audio_url=audio_url))
                except Exception as exc:
                    self._send_json({"error": str(exc)}, status=400)
                return

            if parsed.path == "/api/audio":
                key = qs.get("name", [state.default_key])[0]
                if not key or key not in state.motions:
                    self.send_error(404, "Unknown motion")
                    return
                m = mba_tool.decode_mba_bytes(state.motions[key].read_bytes())
                apath = state.resolve_audio_path(m, key)
                if not apath or not apath.exists():
                    self.send_error(404, "No audio file mapped for this motion")
                    return
                ctype = mimetypes.guess_type(str(apath))[0] or "audio/wav"
                self._send_file_range(apath, ctype)
                return

            if parsed.path == "/api/assets":
                if not state.assets_dir:
                    self._send_json({"available": False, "skins": []})
                    return
                tex_dir = state.assets_dir / "textures"
                skins: list[dict[str, str]] = []
                if tex_dir.is_dir():
                    for p in sorted(tex_dir.iterdir()):
                        if p.name.startswith("beni_") and p.suffix.lower() in (".png", ".jpg", ".jpeg"):
                            label = p.stem.removeprefix("beni_").replace("micai", "Camo").capitalize()
                            skins.append({"label": label, "file": p.name})
                self._send_json(
                    {
                        "available": True,
                        "skins": skins,
                        "default_skin": "beni_white.png",
                    }
                )
                return

            if parsed.path.startswith("/assets/"):
                if not state.assets_dir:
                    self.send_error(404, "Assets directory not configured")
                    return
                rel = urllib.parse.unquote(parsed.path[len("/assets/") :]).lstrip("/")
                target = (state.assets_dir / rel).resolve()
                try:
                    target.relative_to(state.assets_dir)
                except ValueError:
                    self.send_error(403, "Forbidden")
                    return
                if not target.is_file():
                    self.send_error(404, "Asset not found")
                    return
                ctype = mimetypes.guess_type(str(target))[0] or "application/octet-stream"
                self._send_file_range(target, ctype)
                return

            if parsed.path == "/api/live":
                self._send_json(state.get_live())
                return

            self.send_error(404, "Not found")

        def do_POST(self) -> None:
            parsed = urllib.parse.urlparse(self.path)
            length = int(self.headers.get("Content-Length", "0"))
            raw = self.rfile.read(length) if length > 0 else b""

            if parsed.path == "/api/upload":
                try:
                    m = mba_tool.decode_mba_bytes(raw)
                    self._send_json(serialize_motion_for_sim(m, audio_url=None))
                except Exception as exc:
                    self._send_json({"error": str(exc)}, status=400)
                return

            if parsed.path == "/api/live":
                try:
                    payload = json.loads(raw.decode("utf-8"))
                    updated = state.set_live(payload)
                    self._send_json(updated)
                except Exception as exc:
                    self._send_json({"error": str(exc)}, status=400)
                return

            self.send_error(404, "Not found")

    return Handler


def create_server(
    host: str = "127.0.0.1",
    port: int = 8765,
    mba_path: Path | None = None,
    wav_path: Path | None = None,
    motions_dir: Path | None = None,
    audio_dir: Path | None = None,
    assets_dir: Path | None = None,
    video_path: Path | None = None,
    video_offset_s: float = 0.0,
) -> ThreadingHTTPServer:
    state = SimState(
        mba_path=mba_path,
        wav_path=wav_path,
        motions_dir=motions_dir,
        audio_dir=audio_dir,
        assets_dir=assets_dir,
        video_path=video_path,
        video_offset_s=video_offset_s,
    )
    return ThreadingHTTPServer((host, port), make_handler(state))


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Beni 3D Dance & Behavior Simulator")
    ap.add_argument("--host", default="127.0.0.1")
    ap.add_argument("--port", type=int, default=8765)
    ap.add_argument("--mba", type=Path, default=None, help="Initial .mba motion file to load")
    ap.add_argument("--wav", type=Path, default=None, help="Optional local WAV file synced to --mba")
    ap.add_argument("--motions-dir", type=Path, default=None, help="Directory of .mba files to browse")
    ap.add_argument("--audio-dir", type=Path, default=None, help="Directory of motion WAV files")
    ap.add_argument(
        "--assets-dir",
        type=Path,
        default=None,
        help="Path to Mondo-Robotics/open-beni assets/beni_base directory (auto-detected if omitted)",
    )
    ap.add_argument("--video", type=Path, default=None, help="Optional real-robot video (.mp4/.mov) for synced PiP comparison")
    ap.add_argument("--video-offset", type=float, default=0.0, help="Video timestamp (s) where .mba frame 0 starts")
    ap.add_argument("--open", action="store_true", help="Open browser automatically")
    args = ap.parse_args(argv)

    srv = create_server(
        host=args.host,
        port=args.port,
        mba_path=args.mba,
        wav_path=args.wav,
        motions_dir=args.motions_dir,
        audio_dir=args.audio_dir,
        assets_dir=args.assets_dir,
        video_path=args.video,
        video_offset_s=args.video_offset,
    )
    url = f"http://{args.host}:{srv.server_address[1]}/"
    print(f"Beni 3D Dance & Behavior Simulator running at {url}")
    if args.open:
        webbrowser.open(url)
    try:
        srv.serve_forever()
    except KeyboardInterrupt:
        print("\nStopping simulator.")
    finally:
        srv.server_close()
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
