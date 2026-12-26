"""Binary parsers for Mondo Beni `md_bus_v2` shared-memory C structs.

All offsets match the packed C structures verified against live `V26.10.27.92` /
`V26.11+` `md_bus_v2__*` ring buffers and `md_busmon topic decode` output.
Each message starts with a 44-to-48 byte wire header (`md_protocol_common_WireHeader`).
"""

from __future__ import annotations

import math
import struct
from typing import Any

BODY_STATES = {
    0: "Released",
    1: "Standing",
    2: "Balancing",
    3: "Walking",
    4: "Crouched",
    5: "Recovering",
    6: "Fault",
}

TARGET_STATES = {
    0: "Detected",
    1: "Locked",
    2: "Lost",
    3: "Occluded",
}

# Gesture motion_id labels from /md/etc/md_pose_estimate_config.json
GESTURE_LABELS = {
    0: "None",
    101: "Palm / Wave",
    102: "Thumbs Up",
    103: "OK",
    104: "Thumb Left",
    105: "Thumb Right",
    107: "Victory",
    110: "Fist",
    117: "Grab",
    1090: "Open Palm",
    1091: "Stop Palm",
}

# Standard 17-keypoint COCO skeleton edges for pose overlay rendering
COCO_SKELETON = [
    (0, 1), (0, 2), (1, 3), (2, 4),
    (5, 6), (5, 7), (7, 9), (6, 8), (8, 10),
    (5, 11), (6, 12), (11, 12),
    (11, 13), (13, 15), (12, 14), (14, 16),
]

# Standard 21-point hand skeleton edges
HAND21_SKELETON = [
    (0, 1), (1, 2), (2, 3), (3, 4),
    (0, 5), (5, 6), (6, 7), (7, 8),
    (5, 9), (9, 10), (10, 11), (11, 12),
    (9, 13), (13, 14), (14, 15), (15, 16),
    (13, 17), (0, 17), (17, 18), (18, 19), (19, 20),
]


def _rad_to_deg(r: float) -> float:
    return round(math.degrees(r), 2)


def quat_xyzw_to_euler_deg(qx: float, qy: float, qz: float, qw: float) -> tuple[float, float, float]:
    """Convert quaternion (x, y, z, w) to (roll, pitch, yaw) in degrees."""
    sinr_cosp = 2.0 * (qw * qx + qy * qz)
    cosr_cosp = 1.0 - 2.0 * (qx * qx + qy * qy)
    roll = math.atan2(sinr_cosp, cosr_cosp)

    sinp = 2.0 * (qw * qy - qz * qx)
    sinp = max(-1.0, min(1.0, sinp))
    pitch = math.asin(sinp)

    siny_cosp = 2.0 * (qw * qz + qx * qy)
    cosy_cosp = 1.0 - 2.0 * (qy * qy + qz * qz)
    yaw = math.atan2(siny_cosp, cosy_cosp)
    return (round(math.degrees(roll), 2), round(math.degrees(pitch), 2), round(math.degrees(yaw), 2))


def parse_pmu_data(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/pmu/data` (72 bytes)."""
    if len(payload) < 0x34:
        return None
    mv, ma, pct, _pad, deci_c = struct.unpack_from("<HhBBH", payload, 0x2C)
    return {
        "battery_v": round(mv / 1000.0, 2),
        "battery_ma": int(ma),
        "battery_pct": int(pct),
        "pack_temp_c": round(deci_c / 10.0, 1),
    }


def parse_camera_status(payload: bytes) -> dict[str, Any] | None:
    """Parse `/status/camera/status` (96 bytes)."""
    if len(payload) < 0x58:
        return None
    eis = payload[0x46]
    lux = struct.unpack_from("<I", payload, 0x54)[0]
    vt_w, vt_h, vt_fps, vt_kbps = struct.unpack_from("<HHHH", payload, 0x3E)
    return {
        "cam_eis": int(eis),
        "cam_lux": int(lux),
        "vt_width": int(vt_w),
        "vt_height": int(vt_h),
        "vt_fps": int(vt_fps),
        "vt_kbps": int(vt_kbps),
    }


def _parse_imu_obs(payload: bytes, offset: int) -> dict[str, Any]:
    ts = struct.unpack_from("<Q", payload, offset)[0]
    vals = struct.unpack_from("<12fI", payload, offset + 8)
    gyro = vals[0:3]
    accel = vals[3:6]
    grav = vals[6:9]
    euler = vals[9:12]
    valid = vals[12]
    return {
        "ts_ns": ts,
        "valid": bool(valid),
        "gyro": [round(v, 4) for v in gyro],
        "accel": [round(v, 3) for v in accel],
        "grav": [round(v, 4) for v in grav],
        "roll_deg": _rad_to_deg(euler[0]),
        "pitch_deg": _rad_to_deg(euler[1]),
        "yaw_deg": _rad_to_deg(euler[2]),
    }


def parse_control_status(payload: bytes) -> dict[str, Any] | None:
    """Parse `/status/control/status` (728 bytes)."""
    if len(payload) < 0xE8:
        return None
    ts_ns = struct.unpack_from("<Q", payload, 0x30)[0]
    actual_state, fault_code, active_profile, active_model, jump_flag, active_policy = struct.unpack_from(
        "<6B", payload, 0x38
    )
    vel_x, vel_y, yaw_rate, pitch, roll, yaw, height, odom_m, sess_odom = struct.unpack_from(
        "<9f", payload, 0x40
    )
    body_imu = _parse_imu_obs(payload, 0x68)
    gimbal_imu = _parse_imu_obs(payload, 0xA8)
    return {
        "timestamp_ns": ts_ns,
        "state_id": int(actual_state),
        "state": BODY_STATES.get(actual_state, f"State({actual_state})"),
        "fault_code": int(fault_code),
        "active_profile": int(active_profile),
        "active_policy": int(active_policy),
        "jump_flag": int(jump_flag),
        "vel_x": round(vel_x, 3),
        "vel_y": round(vel_y, 3),
        "yaw_rate_dps": _rad_to_deg(yaw_rate),
        "roll_deg": _rad_to_deg(roll),
        "pitch_deg": _rad_to_deg(pitch),
        "yaw_deg": _rad_to_deg(yaw),
        "height_m": round(height, 3),
        "odometry_m": round(odom_m, 2),
        "body_imu": body_imu,
        "gimbal_imu": gimbal_imu,
    }


def parse_camera_imu(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/camera/imu_data` (112 bytes)."""
    if len(payload) < 0x6C:
        return None
    ts_ns = struct.unpack_from("<Q", payload, 0x30)[0]
    ax, ay, az, gx, gy, gz = struct.unpack_from("<6f", payload, 0x44)
    qx, qy, qz, qw = struct.unpack_from("<4f", payload, 0x5C)
    roll, pitch, yaw = quat_xyzw_to_euler_deg(qx, qy, qz, qw)
    return {
        "timestamp_ns": ts_ns,
        "accel": [round(ax, 3), round(ay, 3), round(az, 3)],
        "gyro": [round(gx, 4), round(gy, 4), round(gz, 4)],
        "q_xyzw": [round(qx, 4), round(qy, 4), round(qz, 4), round(qw, 4)],
        "roll_deg": roll,
        "pitch_deg": pitch,
        "yaw_deg": yaw,
    }


def parse_robot_pose(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/robot/pose_worldframe` (152 bytes)."""
    if len(payload) < 0x98:
        return None
    qx, qy, qz, qw = struct.unpack_from("<4d", payload, 0x30)
    px, py, pz = struct.unpack_from("<3d", payload, 0x50)
    vx, vy, vz, ax, ay, az = struct.unpack_from("<6f", payload, 0x68)
    state = struct.unpack_from("<I", payload, 0x80)[0]
    ts_ns = struct.unpack_from("<Q", payload, 0x90)[0]
    roll, pitch, yaw = quat_xyzw_to_euler_deg(qx, qy, qz, qw)
    return {
        "timestamp_ns": ts_ns,
        "state": int(state),
        "pos_xyz": [round(px, 3), round(py, 3), round(pz, 3)],
        "vel_xyz": [round(vx, 3), round(vy, 3), round(vz, 3)],
        "roll_deg": roll,
        "pitch_deg": pitch,
        "yaw_deg": yaw,
    }


def parse_tracking_targets(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/tracking/target_data` (168 bytes, up to 5 normalized bboxes)."""
    if len(payload) < 0x30:
        return None
    count = struct.unpack_from("<I", payload, 0x2C)[0]
    count = min(count, 5)
    targets = []
    for i in range(count):
        off = 0x30 + i * 24
        if off + 24 > len(payload):
            break
        tid, cx, cy, w, h, st, flags = struct.unpack_from("<I4fBB", payload, off)
        if not (math.isfinite(cx) and math.isfinite(cy) and math.isfinite(w) and math.isfinite(h)):
            continue
        targets.append({
            "id": int(tid),
            "cx": round(cx, 4),
            "cy": round(cy, 4),
            "w": round(w, 4),
            "h": round(h, 4),
            "state": TARGET_STATES.get(st, str(st)),
            "state_id": int(st),
            "flags": int(flags),
        })
    return {"count": len(targets), "targets": targets}


def parse_person_keypoints(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/target/person_keypoints` (304 bytes, 17 COCO keypoints)."""
    if len(payload) < 304:
        return None
    ts_ns = struct.unpack_from("<Q", payload, 0x30)[0]
    state, tracking_id, target_type, kp_count = struct.unpack_from("<4B", payload, 0x38)
    bx, by, bw, bh = struct.unpack_from("<4f", payload, 0x3C)
    raw_kps = struct.unpack_from("<51f", payload, 0x4C)
    img_w, img_h = struct.unpack_from("<HH", payload, 0x118)
    keypoints = []
    n_kps = min(kp_count, 17)
    for i in range(n_kps):
        x, y, c = raw_kps[i * 3 : i * 3 + 3]
        if img_w > 0 and img_h > 0 and (x > 1.5 or y > 1.5):
            x /= img_w
            y /= img_h
        keypoints.append([round(x, 4), round(y, 4), round(c, 3)])
    bbox = [round(bx, 4), round(by, 4), round(bw, 4), round(bh, 4)]
    if img_w > 0 and img_h > 0 and any(v > 1.5 for v in bbox):
        bbox = [round(bx / img_w, 4), round(by / img_h, 4), round(bw / img_w, 4), round(bh / img_h, 4)]
    return {
        "timestamp_ns": ts_ns,
        "state": int(state),
        "tracking_id": int(tracking_id),
        "target_type": int(target_type),
        "bbox_xywh": bbox,
        "keypoints": keypoints,
        "image_w": int(img_w),
        "image_h": int(img_h),
    }


def parse_target_gesture(payload: bytes) -> dict[str, Any] | None:
    """Parse `/data/target/gesture` (656 bytes, gesture label + hand ROIs + 21-pt hand landmarks)."""
    if len(payload) < 656:
        return None
    ts_ns = struct.unpack_from("<Q", payload, 0x30)[0]
    state, tracking_id, target_type, motion_valid = struct.unpack_from("<4B", payload, 0x38)
    motion_id, conf = struct.unpack_from("<If", payload, 0x3C)
    tbbox = [round(v, 4) for v in struct.unpack_from("<4f", payload, 0x44)]
    iou = struct.unpack_from("<f", payload, 0x54)[0]
    lh_det, rh_det, lh21_det, rh21_det = struct.unpack_from("<4B", payload, 0x58)
    l_roi = [round(v, 4) for v in struct.unpack_from("<4f", payload, 0x5C)]
    r_roi = [round(v, 4) for v in struct.unpack_from("<4f", payload, 0x6C)]

    def _unpack_hand21(off: int) -> list[list[float]]:
        vals = struct.unpack_from("<63f", payload, off)
        return [[round(vals[i * 3], 4), round(vals[i * 3 + 1], 4), round(vals[i * 3 + 2], 3)] for i in range(21)]

    left_hand21 = _unpack_hand21(0x7C) if lh21_det else []
    right_hand21 = _unpack_hand21(0x178) if rh21_det else []
    obs_state, ep_state, g_src, ev_valid = struct.unpack_from("<4B", payload, 0x274)
    raw_id, stable_id, ev_seq, sess_seq = struct.unpack_from("<4I", payload, 0x278)

    eff_id = stable_id if stable_id else motion_id
    return {
        "timestamp_ns": ts_ns,
        "state": int(state),
        "tracking_id": int(tracking_id),
        "motion_valid": bool(motion_valid),
        "event_valid": bool(ev_valid),
        "motion_id": int(motion_id),
        "raw_motion_id": int(raw_id),
        "stable_motion_id": int(stable_id),
        "label": GESTURE_LABELS.get(eff_id, f"Gesture({eff_id})"),
        "confidence": round(conf, 3),
        "target_bbox_xywh": tbbox,
        "yolo_match_iou": round(iou, 3),
        "left_hand_detected": bool(lh_det),
        "right_hand_detected": bool(rh_det),
        "left_roi_xywh": l_roi if lh_det else [],
        "right_roi_xywh": r_roi if rh_det else [],
        "left_hand21": left_hand21,
        "right_hand21": right_hand21,
        "episode_state": int(ep_state),
        "event_seq": int(ev_seq),
    }
