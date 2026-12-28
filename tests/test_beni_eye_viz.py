"""Unit tests for tools/device_opt/beni-eye-viz."""

from __future__ import annotations

import importlib.machinery
import importlib.util
import struct
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "tools" / "device_opt" / "beni-eye-viz"

loader = importlib.machinery.SourceFileLoader("beni_eye_viz", str(SCRIPT))
spec = importlib.util.spec_from_loader(loader.name, loader)
assert spec is not None
mod = importlib.util.module_from_spec(spec)
sys.modules[loader.name] = mod
loader.exec_module(mod)


def _make_rhythm_payload(
    *,
    bpm: float = 120.0,
    beat_conf: float = 0.85,
    music_score: float = 0.72,
    beat_locked: bool = True,
    energy_fast: float = 0.60,
    energy_norm: float = 0.45,
    beat_origin_ns: int = 10_000_000_000,
) -> bytes:
    buf = bytearray(120)
    buf[40] = 5
    struct.pack_into("<II", buf, 44, 1234, 18)
    struct.pack_into("<QQ", buf, 56, beat_origin_ns + 250_000_000, beat_origin_ns)
    struct.pack_into("<3f", buf, 80, bpm, beat_conf, music_score)
    buf[92] = 1 if beat_locked else 0
    struct.pack_into("<f", buf, 104, energy_fast)
    buf[108] = 2
    struct.pack_into("<f", buf, 112, energy_norm)
    return bytes(buf)


def test_parse_rhythm_sample_exact_offsets():
    raw = _make_rhythm_payload(bpm=128.5, beat_conf=0.91, music_score=0.66, beat_locked=True, energy_fast=0.73, energy_norm=0.52)
    s = mod.parse_rhythm_sample(42, raw)
    assert s is not None
    assert s.seq == 42
    assert abs(s.bpm - 128.5) < 1e-3
    assert abs(s.beat_confidence - 0.91) < 1e-3
    assert abs(s.music_score - 0.66) < 1e-3
    assert s.beat_locked is True
    assert abs(s.energy_fast - 0.73) < 1e-3
    assert abs(s.energy_norm - 0.52) < 1e-3
    assert mod.is_music_detected(s)


def test_music_detection_rejects_idle_room():
    raw = _make_rhythm_payload(bpm=0.0, beat_conf=0.0, music_score=0.29, beat_locked=False, energy_fast=0.10, energy_norm=0.10)
    s = mod.parse_rhythm_sample(1, raw)
    assert s is not None
    assert not mod.is_music_detected(s)


def test_all_three_styles_and_auto_crossfade():
    viz = mod.VizEngine(style="auto", switch_beats=4, fade_s=1.0)
    seen = set()
    t = 100.0
    for step in range(90):
        t += 0.1
        frame, label = viz.step(t, int(t * 1e9), None, demo_bpm=120.0)
        assert len(frame) == 14
        leds = [mod.pack_rgbw(px, 0.85) for px in frame]
        assert any(v > 0 for v in leds)
        seen.add(label)
    # Must have visited all 3 styles AND transitioned with smooth cross-fades ("->")
    assert any("->" in s for s in seen), seen
    for style in ("bloom", "vu", "spinner"):
        assert any(style in s for s in seen), seen


def test_vu_symmetry_between_left_and_right_eyes():
    viz = mod.VizEngine(style="vu")
    s = mod.parse_rhythm_sample(1, _make_rhythm_payload(energy_fast=0.85, energy_norm=0.80))
    frame, _ = viz.step(10.0, 10_000_000_000, s)
    # Bottom, mid-outer, center, and top pixels must be mirrored symmetrically across L & R eyes
    assert frame[0] == frame[7] == frame[1] == frame[8]
    assert frame[3] == frame[10]
    assert frame[6] == frame[13] == frame[5] == frame[12]
