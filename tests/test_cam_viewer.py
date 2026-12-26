"""Unit tests for cam_viewer binary parsers against live Beni md_bus_v2 captures."""

import math
import struct
import unittest

from cam_viewer.parsers import (
    parse_camera_imu,
    parse_camera_status,
    parse_control_status,
    parse_person_keypoints,
    parse_pmu_data,
    parse_robot_pose,
    parse_target_gesture,
    parse_tracking_targets,
    quat_xyzw_to_euler_deg,
)


class TestCamViewerParsers(unittest.TestCase):
    def test_parse_pmu_data_live_capture(self):
        # Exact 72-byte /data/pmu/data payload captured from Beni (14.68V, -113mA, 24%, 27.0C)
        raw = bytes.fromhex(
            "0102010005000000dc3c000020000000"
            "eb519a35ea010000f874ad5527eef418"
            "f874ad5527eef4180100010056398fff"
            "18000e01000000000000000000000000"
            "0000000000000000"
        )
        self.assertEqual(len(raw), 72)
        res = parse_pmu_data(raw)
        self.assertIsNotNone(res)
        self.assertAlmostEqual(res["battery_v"], 14.68, places=2)
        self.assertEqual(res["battery_ma"], -113)
        self.assertEqual(res["battery_pct"], 24)
        self.assertAlmostEqual(res["pack_temp_c"], 27.0, places=1)

    def test_parse_camera_status_live_capture(self):
        # Exact 96-byte /status/camera/status payload (vt=960x720@60fps/4000kbps, eis=1, lux=279)
        raw = bytes.fromhex(
            "0100000000000000c228000038000000"
            "b72f65cfeb0100000000000000000000"
            "0000000000000000000001040000000f"
            "70086400000000000010000c3c00c003"
            "d0023c00a00f010e0a09330000000a02"
            "ff000000170100000500050000020000"
        )
        self.assertEqual(len(raw), 96)
        res = parse_camera_status(raw)
        self.assertIsNotNone(res)
        self.assertEqual(res["vt_width"], 960)
        self.assertEqual(res["vt_height"], 720)
        self.assertEqual(res["vt_fps"], 60)
        self.assertEqual(res["vt_kbps"], 4000)
        self.assertEqual(res["cam_eis"], 1)
        self.assertEqual(res["cam_lux"], 279)

    def test_parse_tracking_targets_live_capture(self):
        # Live /data/tracking/target_data payload (1 target, id=0, ~0.605,0.541, w=0.698, h=0.862)
        raw = bytearray(168)
        raw[0x2C:0x48] = bytes.fromhex(
            "01000000000000003e001b3f405f0a3f"
            "d09a323f5e8c5c3f00100000"
        )
        res = parse_tracking_targets(bytes(raw))
        self.assertIsNotNone(res)
        self.assertEqual(res["count"], 1)
        t = res["targets"][0]
        self.assertEqual(t["id"], 0)
        self.assertAlmostEqual(t["cx"], 0.6055, places=3)
        self.assertAlmostEqual(t["cy"], 0.5405, places=3)
        self.assertAlmostEqual(t["w"], 0.6977, places=3)
        self.assertAlmostEqual(t["h"], 0.8615, places=3)
        self.assertEqual(t["state"], "Detected")
        self.assertEqual(t["flags"], 16)

    def test_parse_camera_imu_live_capture(self):
        # Live /data/camera/imu_data payload (112 bytes)
        raw = bytes.fromhex(
            "010201009e0700000000000048000000"
            "8c5006dd5f0200006f7319fd9ceef418"
            "6f7319fd9ceef4180100000000000000"
            "986d02dd5f0200000500e0ff13f8ffff"
            "1500ecfffc8b953ef1ed033d9d511b41"
            "0906763c70ab9bb9663e14bbd17a613c"
            "66ae48bc8f2fc23e8dd36c3f00000000"
        )
        self.assertEqual(len(raw), 112)
        res = parse_camera_imu(raw)
        self.assertIsNotNone(res)
        self.assertAlmostEqual(res["accel"][2], 9.707, places=2)
        self.assertAlmostEqual(res["yaw_deg"], 44.5, delta=1.5)

    def test_parse_control_status_live_capture(self):
        # Synthetic control status matching exact offsets verified against live capture
        raw = bytearray(728)
        struct.pack_into("<Q", raw, 0x30, 1781307750432)
        struct.pack_into("<6B", raw, 0x38, 0, 0, 1, 2, 0, 0)
        struct.pack_into("<9f", raw, 0x40, 0.25, -0.1, 0.0, -0.05, 0.02, 0.5, 0.11, 4.2, 1.1)
        # body_imu at 0x68, gimbal_imu at 0xA8
        struct.pack_into("<Q12fI", raw, 0x68, 123, 0, 0, 0, 0, 0, 9.8, 0, 0, -1, 0.02, -0.05, 0.5, 1)
        struct.pack_into("<Q12fI", raw, 0xA8, 124, 0, 0, 0, 0, 0, 9.8, 0, 0, -1, 0.01, -0.03, 0.6, 1)
        res = parse_control_status(bytes(raw))
        self.assertIsNotNone(res)
        self.assertEqual(res["state"], "Released")
        self.assertAlmostEqual(res["height_m"], 0.11, places=2)
        self.assertAlmostEqual(res["pitch_deg"], math.degrees(-0.05), places=1)
        self.assertTrue(res["gimbal_imu"]["valid"])
        self.assertAlmostEqual(res["gimbal_imu"]["yaw_deg"], math.degrees(0.6), places=1)

    def test_parse_robot_pose(self):
        raw = bytearray(152)
        struct.pack_into("<4d", raw, 0x30, 0.0, 0.0, 0.0, 1.0)
        struct.pack_into("<3d", raw, 0x50, 1.25, -0.5, 0.3)
        struct.pack_into("<6f", raw, 0x68, 0.1, 0.0, 0.0, 0.0, 0.0, 0.0)
        struct.pack_into("<I", raw, 0x80, 1)
        struct.pack_into("<Q", raw, 0x90, 999999)
        res = parse_robot_pose(bytes(raw))
        self.assertIsNotNone(res)
        self.assertEqual(res["pos_xyz"], [1.25, -0.5, 0.3])
        self.assertEqual(res["state"], 1)

    def test_parse_person_keypoints_and_gesture(self):
        kp_raw = bytearray(304)
        struct.pack_into("<Q4B", kp_raw, 0x30, 1000, 1, 7, 0, 17)
        struct.pack_into("<4f", kp_raw, 0x3C, 100.0, 80.0, 200.0, 300.0)
        struct.pack_into("<3f", kp_raw, 0x4C, 480.0, 360.0, 0.95)
        struct.pack_into("<HH", kp_raw, 0x118, 960, 720)
        kp = parse_person_keypoints(bytes(kp_raw))
        self.assertIsNotNone(kp)
        self.assertEqual(kp["tracking_id"], 7)
        self.assertEqual(len(kp["keypoints"]), 17)
        self.assertAlmostEqual(kp["keypoints"][0][0], 0.5, places=3)
        self.assertAlmostEqual(kp["keypoints"][0][1], 0.5, places=3)

        g_raw = bytearray(656)
        struct.pack_into("<Q4BIf", g_raw, 0x30, 2000, 1, 7, 0, 1, 102, 0.92)
        struct.pack_into("<4B", g_raw, 0x58, 1, 0, 1, 0)
        struct.pack_into("<4f", g_raw, 0x5C, 0.2, 0.3, 0.15, 0.2)
        struct.pack_into("<4I", g_raw, 0x278, 102, 102, 4, 1)
        g = parse_target_gesture(bytes(g_raw))
        self.assertIsNotNone(g)
        self.assertEqual(g["label"], "Thumbs Up")
        self.assertTrue(g["motion_valid"])
        self.assertTrue(g["left_hand_detected"])
        self.assertEqual(len(g["left_hand21"]), 21)

    def test_quat_identity(self):
        self.assertEqual(quat_xyzw_to_euler_deg(0, 0, 0, 1), (0.0, 0.0, 0.0))


if __name__ == "__main__":
    unittest.main()
