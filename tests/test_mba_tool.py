#!/usr/bin/env python3
"""Unit tests for tools/mba_tool.py (Beni MBA1 binary codec)."""

from __future__ import annotations

import json
import math
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "tools"))
import mba_tool  # noqa: E402


class TestMbaTool(unittest.TestCase):
    def test_zigzag_varint_roundtrip(self) -> None:
        samples = [0, 1, -1, 2, -2, 63, -64, 127, -128, 10000, -10000, 1234567, -1234567]
        for v in samples:
            enc = mba_tool.encode_zigzag_varint(v)
            dec, pos = mba_tool.decode_zigzag_varint(enc, 0)
            self.assertEqual(dec, v)
            self.assertEqual(pos, len(enc))

    def test_full_mba_roundtrip_all_channels(self) -> None:
        fc = 100
        motion = mba_tool.MbaMotion(
            name="Unit Test Groove",
            fps=50,
            frame_count=fc,
            compressed=True,
            channels={
                "vel_x": [0.0] * fc,
                "body_yaw_rate": [0.25 * math.sin(2 * math.pi * i / fc) for i in range(fc)],
                "gimbal_yaw": [0.15 * math.cos(2 * math.pi * i / fc) for i in range(fc)],
                "gimbal_pitch": [0.40 * math.sin(4 * math.pi * i / fc) for i in range(fc)],
                "roll": [0.50 * math.sin(2 * math.pi * i / fc) for i in range(fc)],
                "height": [16.0 + 4.0 * math.sin(2 * math.pi * i / fc) for i in range(fc)],
                "jump": [i == 50 for i in range(fc)],
                "jump_height_m": [0.10 if i == 50 else 0.0 for i in range(fc)],
                "flip": [0 for _ in range(fc)],
            },
            led_frames=[
                [0x180600D0 if (i % 10 < 5) else 0x00C83000] * 14 for i in range(fc)
            ],
            led_frame_ms=20,
            audio=[mba_tool.MbaAudioEntry(path="/md/etc/motion_audio_resource/test.wav")],
        )

        raw = mba_tool.encode_mba_bytes(motion)
        self.assertEqual(raw[:4], b"MBA1")
        decoded = mba_tool.decode_mba_bytes(raw)

        self.assertEqual(decoded.name, motion.name)
        self.assertEqual(decoded.fps, 50)
        self.assertEqual(decoded.frame_count, fc)
        self.assertEqual(len(decoded.led_frames), fc)
        self.assertEqual(decoded.led_frames, motion.led_frames)
        self.assertEqual(len(decoded.audio), 1)
        self.assertEqual(decoded.audio[0].path, "/md/etc/motion_audio_resource/test.wav")
        self.assertEqual(decoded.channels["jump"], motion.channels["jump"])
        self.assertEqual(decoded.channels["flip"], motion.channels["flip"])
        for cname in ("body_yaw_rate", "gimbal_yaw", "gimbal_pitch", "roll"):
            for a, b in zip(decoded.channels[cname], motion.channels[cname]):
                self.assertAlmostEqual(a, b, places=3)
        for a, b in zip(decoded.channels["height"], motion.channels["height"]):
            self.assertAlmostEqual(a, b, places=2)

    def test_uncompressed_and_no_audio_roundtrip(self) -> None:
        motion = mba_tool.MbaMotion(
            name="Minimal Uncompressed",
            fps=50,
            frame_count=10,
            compressed=False,
            channels={"height": [16.0] * 10},
            led_frames=[[0x180600D0] * 14] * 10,
            audio=[],
        )
        raw = mba_tool.encode_mba_bytes(motion)
        decoded = mba_tool.decode_mba_bytes(raw)
        self.assertFalse(decoded.compressed)
        self.assertEqual(decoded.audio, [])
        self.assertEqual(decoded.channels["height"], [16.0] * 10)

    def test_cli_decode_encode_verify(self) -> None:
        motion = mba_tool.MbaMotion(
            name="CLI Roundtrip",
            fps=50,
            frame_count=16,
            channels={"roll": [0.1 * (i - 8) / 8.0 for i in range(16)]},
            led_frames=[[0x180600D0] * 14] * 16,
        )
        with tempfile.TemporaryDirectory() as td:
            p_mba = Path(td) / "a.mba"
            p_json = Path(td) / "a.json"
            p_mba2 = Path(td) / "b.mba"
            p_mba.write_bytes(mba_tool.encode_mba_bytes(motion))

            self.assertEqual(mba_tool.main(["verify", str(p_mba)]), 0)
            self.assertEqual(mba_tool.main(["decode", str(p_mba), "-o", str(p_json)]), 0)
            data = json.loads(p_json.read_text())
            self.assertEqual(data["name"], "CLI Roundtrip")
            self.assertEqual(mba_tool.main(["encode", str(p_json), "-o", str(p_mba2)]), 0)
            self.assertEqual(mba_tool.main(["verify", str(p_mba2)]), 0)


if __name__ == "__main__":
    unittest.main()
