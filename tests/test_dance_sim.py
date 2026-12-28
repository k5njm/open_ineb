#!/usr/bin/env python3
"""Unit tests for tools/dance_sim/server.py (Beni 3D Dance & Behavior Simulator)."""

from __future__ import annotations

import json
import sys
import tempfile
import threading
import unittest
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
sys.path.insert(0, str(ROOT / "tools"))
sys.path.insert(0, str(ROOT / "tools" / "dance_sim"))

import mba_tool  # noqa: E402
import server as sim_server  # noqa: E402


class TestDanceSim(unittest.TestCase):
    def test_analyze_motion_counter_safe_and_unsafe(self) -> None:
        safe = mba_tool.MbaMotion(
            name="Safe Groove",
            fps=50,
            frame_count=50,
            channels={
                "body_yaw_rate": [0.2] * 25 + [-0.2] * 25,
                "roll": [0.3] * 50,
                "height": [16.0] * 50,
            },
            led_frames=[[0x180600D0] * 14] * 50,
        )
        an = sim_server.analyze_motion(safe)
        self.assertTrue(an["counter_safe"])
        self.assertEqual(an["warnings"], [])
        self.assertAlmostEqual(an["final_heading_ideal_deg"], 0.0, places=1)
        self.assertEqual(len(an["heading_lag_deg"]), 50)

        unsafe = mba_tool.MbaMotion(
            name="Unsafe Jump",
            fps=50,
            frame_count=10,
            channels={
                "vel_x": [0.5] * 10,
                "jump": [False] * 5 + [True] + [False] * 4,
            },
            led_frames=[[0x180600D0] * 14] * 10,
        )
        an2 = sim_server.analyze_motion(unsafe)
        self.assertFalse(an2["counter_safe"])
        self.assertEqual(len(an2["warnings"]), 2)

    def test_http_endpoints_and_live_sil(self) -> None:
        motion = mba_tool.MbaMotion(
            name="HTTP Test Dance",
            fps=50,
            frame_count=20,
            channels={"height": [16.0 + i * 0.2 for i in range(20)]},
            led_frames=[[0x180600D0] * 14] * 20,
        )
        with tempfile.TemporaryDirectory() as td:
            p_mba = Path(td) / "test.mba"
            p_mba.write_bytes(mba_tool.encode_mba_bytes(motion))

            srv = sim_server.create_server(host="127.0.0.1", port=0, mba_path=p_mba)
            port = srv.server_address[1]
            t = threading.Thread(target=srv.serve_forever, daemon=True)
            t.start()
            try:
                base = f"http://127.0.0.1:{port}"

                # GET /
                html = urllib.request.urlopen(f"{base}/").read().decode("utf-8")
                self.assertIn("Beni 3D Dance", html)

                # GET /api/list
                lst = json.loads(urllib.request.urlopen(f"{base}/api/list").read())
                self.assertEqual(lst["default"], "test.mba")
                self.assertIn("test.mba", lst["motions"])

                # GET /api/motion
                mdata = json.loads(urllib.request.urlopen(f"{base}/api/motion?name=test.mba").read())
                self.assertEqual(mdata["name"], "HTTP Test Dance")
                self.assertTrue(mdata["analysis"]["counter_safe"])

                # POST /api/upload
                req = urllib.request.Request(
                    f"{base}/api/upload", data=p_mba.read_bytes(), method="POST"
                )
                up = json.loads(urllib.request.urlopen(req).read())
                self.assertEqual(up["frame_count"], 20)

                # GET /api/assets
                assets = json.loads(urllib.request.urlopen(f"{base}/api/assets").read())
                self.assertIn("available", assets)

                # POST & GET /api/live (Tier 2 SIL hook)
                live_req = urllib.request.Request(
                    f"{base}/api/live",
                    data=json.dumps({"height": 24.0, "roll": 0.25, "label": "SIL Test"}).encode(),
                    headers={"Content-Type": "application/json"},
                    method="POST",
                )
                live_res = json.loads(urllib.request.urlopen(live_req).read())
                self.assertEqual(live_res["height"], 24.0)
                live_get = json.loads(urllib.request.urlopen(f"{base}/api/live").read())
                self.assertEqual(live_get["label"], "SIL Test")
            finally:
                srv.shutdown()
                srv.server_close()


if __name__ == "__main__":
    unittest.main()
