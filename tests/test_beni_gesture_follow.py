"""Unit tests for tools/device_opt/beni-gesture-follow."""

from __future__ import annotations

import importlib.machinery
import importlib.util
import struct
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "tools" / "device_opt" / "beni-gesture-follow"

loader = importlib.machinery.SourceFileLoader("beni_gesture_follow", str(SCRIPT))
spec = importlib.util.spec_from_loader(loader.name, loader)
assert spec is not None
mod = importlib.util.module_from_spec(spec)
sys_modules_guard = __import__("sys").modules
sys_modules_guard[loader.name] = mod
loader.exec_module(mod)


def _make_pose(
    *,
    ls=(0.60, 0.35, 0.95),
    rs=(0.40, 0.35, 0.95),
    le=(0.64, 0.50, 0.90),
    re=(0.36, 0.50, 0.90),
    lw=(0.43, 0.42, 0.90),
    rw=(0.57, 0.42, 0.90),
    lh=(0.56, 0.65, 0.90),
    rh=(0.44, 0.65, 0.90),
    tracking_id=7,
    target_type=0,
):
    kps = [(0.5, 0.2, 0.9)] * 17
    kps[mod.KP_L_SHOULDER] = ls
    kps[mod.KP_R_SHOULDER] = rs
    kps[mod.KP_L_ELBOW] = le
    kps[mod.KP_R_ELBOW] = re
    kps[mod.KP_L_WRIST] = lw
    kps[mod.KP_R_WRIST] = rw
    kps[mod.KP_L_HIP] = lh
    kps[mod.KP_R_HIP] = rh
    return mod.PersonPose(
        seq=1,
        timestamp_ns=123456,
        state=1,
        tracking_id=tracking_id,
        target_type=target_type,
        bbox_xywh=(0.3, 0.1, 0.4, 0.8),
        keypoints=kps,
    )


def test_x_arms_clear_chest_cross():
    pose = _make_pose()
    res = mod.detect_x_arms(pose)
    assert res.matched, res
    assert res.reason == "x_arms"
    assert res.wrist_cross_ratio > 0.5
    assert 0.45 < res.cross_x < 0.55
    assert 0.38 < res.cross_y < 0.52


def test_x_arms_real_folded_forearms_stacked_in_y():
    # Exact live COCO-17 capture of crossed/folded arms where one forearm rests just above the other
    pose = _make_pose(
        ls=(0.55, 0.30, 0.99),
        rs=(0.46, 0.28, 0.99),
        le=(0.56, 0.33, 0.96),
        re=(0.45, 0.29, 0.98),
        lw=(0.49, 0.31, 0.94),
        rw=(0.52, 0.29, 0.96),
        lh=(0.54, 0.46, 0.90),
        rh=(0.47, 0.45, 0.90),
    )
    res = mod.detect_x_arms(pose)
    assert res.matched, res
    assert res.reason == "x_arms"


def test_x_arms_far_distance_scale_invariance():
    # Person ~4.5m away: shoulder span only ~0.06 of frame width
    pose = _make_pose(
        ls=(0.53, 0.42, 0.80),
        rs=(0.47, 0.42, 0.80),
        le=(0.54, 0.47, 0.75),
        re=(0.46, 0.47, 0.75),
        lw=(0.48, 0.44, 0.75),
        rw=(0.52, 0.44, 0.75),
        lh=(0.52, 0.53, 0.75),
        rh=(0.48, 0.53, 0.75),
    )
    res = mod.detect_x_arms(pose)
    assert res.matched, res


def test_x_arms_rejects_normal_resting_arms():
    pose = _make_pose(
        le=(0.64, 0.50, 0.90),
        re=(0.36, 0.50, 0.90),
        lw=(0.63, 0.64, 0.90),
        rw=(0.37, 0.64, 0.90),
    )
    res = mod.detect_x_arms(pose)
    assert not res.matched
    assert res.reason == "wrists_not_crossed"


def test_x_arms_rejects_crossed_above_head():
    pose = _make_pose(
        le=(0.62, 0.22, 0.90),
        re=(0.38, 0.22, 0.90),
        lw=(0.44, 0.10, 0.90),
        rw=(0.56, 0.10, 0.90),
    )
    res = mod.detect_x_arms(pose)
    assert not res.matched
    assert res.reason in ("cross_outside_chest", "wrists_outside_chest")


def test_x_arms_rejects_low_confidence():
    pose = _make_pose(lw=(0.43, 0.42, 0.12))
    res = mod.detect_x_arms(pose)
    assert not res.matched
    assert res.reason == "low_conf"


def test_scheduler_status_ego_gate():
    buf = bytearray(96)
    buf[0x2C] = 1  # Camera
    buf[0x2D] = 0  # Manual/Ego idle
    buf[0x2F] = 0  # unlocked
    buf[0x30] = 0  # not paused
    buf[0x4E] = 1  # ego_active=1
    st = mod.parse_scheduler_status(10, bytes(buf))
    assert st is not None and st.is_ego_idle_ready

    # Actively following outdoors -> ego_active=0 (and/or sub_mode != 0) MUST block!
    buf[0x4E] = 0
    st2 = mod.parse_scheduler_status(11, bytes(buf))
    assert st2 is not None and not st2.is_ego_idle_ready

    # Stowed/locked -> MUST block!
    buf[0x4E] = 1
    buf[0x2F] = 1
    st3 = mod.parse_scheduler_status(12, bytes(buf))
    assert st3 is not None and not st3.is_ego_idle_ready


def test_motion_play_cmd_packet_layout():
    pkt = mod.build_motion_play_cmd_packet(
        seq=42,
        motion_id=132,
        target_id=7,
        mono_ns=1111,
        real_ns=2222,
    )
    assert len(pkt) == 64
    assert pkt[0:4] == b"\x01\x02\x01\x00"
    assert struct.unpack_from("<III", pkt, 4) == (0x0A, 42, 24)
    assert struct.unpack_from("<QQQ", pkt, 16) == (1111, 2222, 2222)
    assert pkt[40] == 1
    assert struct.unpack_from("<I", pkt, 44)[0] == 132
    assert pkt[48] == 1
    assert struct.unpack_from("<I", pkt, 52)[0] == 7


def test_read_latest_shm_payload_v26_11_and_v26_12():
    import tempfile

    for fmt_ver, hdr_size in ((5, 0x180), (6, 0x2C0)):
        cap, slot_size = 8, 64
        buf = bytearray(hdr_size + cap * slot_size)
        seq = 11
        struct.pack_into("<Q", buf, 0x00, seq)
        struct.pack_into("<I", buf, 0x10, cap)
        struct.pack_into("<I", buf, 0x14, slot_size)
        struct.pack_into("<I", buf, 0x1C, fmt_ver)
        if fmt_ver >= 6:
            struct.pack_into("<I", buf, 0x38, hdr_size)
        idx = (seq - 1) % cap
        slot_off = hdr_size + idx * slot_size
        payload = b"\x01\x02\x01\x00hello_shm"
        struct.pack_into("<I", buf, slot_off, len(payload))
        buf[slot_off + 4 : slot_off + 4 + len(payload)] = payload

        with tempfile.NamedTemporaryFile() as tf:
            tf.write(buf)
            tf.flush()
            res = mod.read_latest_shm_payload(tf.name)
            assert res == (seq, payload), (fmt_ver, res)


def test_hands_up_stop_gesture():
    pose = _make_pose(
        ls=(0.60, 0.42, 0.95),
        rs=(0.40, 0.42, 0.95),
        le=(0.66, 0.34, 0.90),
        re=(0.34, 0.34, 0.90),
        lw=(0.68, 0.16, 0.90),
        rw=(0.32, 0.16, 0.90),
    )
    res = mod.detect_hands_up(pose)
    assert res.matched, res
    assert res.reason == "hands_up"
    # Must NEVER also match X-arms!
    assert not mod.detect_x_arms(pose).matched


def test_hands_up_rejects_one_hand_or_crossed():
    # Single raised hand (e.g. waving) must not stop follow
    one_hand = _make_pose(
        ls=(0.60, 0.42, 0.95),
        rs=(0.40, 0.42, 0.95),
        le=(0.66, 0.34, 0.90),
        re=(0.36, 0.56, 0.90),
        lw=(0.68, 0.16, 0.90),
        rw=(0.37, 0.68, 0.90),
    )
    assert not mod.detect_hands_up(one_hand).matched

    # X-arms must never trigger Hands Up
    xarms = _make_pose()
    assert not mod.detect_hands_up(xarms).matched


def test_camera_follow_active_state():
    buf = bytearray(96)
    buf[0x2C] = 1  # Camera
    buf[0x2D] = 2  # Active Follow sub_mode
    buf[0x2F] = 0  # unlocked
    buf[0x30] = 0  # not paused
    buf[0x4E] = 0  # ego_active=0
    st = mod.parse_scheduler_status(20, bytes(buf))
    assert st is not None
    assert not st.is_ego_idle_ready
    assert st.is_camera_follow_active


def test_hand_heart_chest_pose():
    # Classic two-handed chest heart: elbows flared wide, wrists meeting at center chest
    pose = _make_pose(
        ls=(0.60, 0.35, 0.95),
        rs=(0.40, 0.35, 0.95),
        le=(0.67, 0.44, 0.92),
        re=(0.33, 0.44, 0.92),
        lw=(0.53, 0.40, 0.92),
        rw=(0.47, 0.40, 0.92),
        lh=(0.56, 0.65, 0.90),
        rh=(0.44, 0.65, 0.90),
    )
    res = mod.detect_hand_heart(pose)
    assert res.matched, res
    assert res.reason == "hand_heart_chest"
    assert not mod.detect_x_arms(pose).matched
    assert not mod.detect_hands_up(pose).matched


def test_hand_heart_overhead_pose():
    # Big overhead heart: elbows arched wide, wrists touching directly above head
    pose = _make_pose(
        ls=(0.60, 0.42, 0.95),
        rs=(0.40, 0.42, 0.95),
        le=(0.68, 0.30, 0.92),
        re=(0.32, 0.30, 0.92),
        lw=(0.52, 0.16, 0.92),
        rw=(0.48, 0.16, 0.92),
        lh=(0.56, 0.72, 0.90),
        rh=(0.44, 0.72, 0.90),
    )
    res = mod.detect_hand_heart(pose)
    assert res.matched, res
    assert res.reason == "hand_heart_overhead"
    assert not mod.detect_x_arms(pose).matched
    assert not mod.detect_hands_up(pose).matched


def test_hand_heart_rejects_x_arms_idle_and_hands_up():
    # Crossed arms must NEVER trigger hand heart
    assert not mod.detect_hand_heart(_make_pose()).matched

    # Idle resting arms at sides must NEVER trigger hand heart
    idle = _make_pose(
        le=(0.64, 0.50, 0.90),
        re=(0.36, 0.50, 0.90),
        lw=(0.63, 0.64, 0.90),
        rw=(0.37, 0.64, 0.90),
    )
    assert not mod.detect_hand_heart(idle).matched

    # Both hands raised straight/wide overhead (stop gesture) must NEVER trigger hand heart
    hands_up = _make_pose(
        ls=(0.60, 0.42, 0.95),
        rs=(0.40, 0.42, 0.95),
        le=(0.66, 0.34, 0.90),
        re=(0.34, 0.34, 0.90),
        lw=(0.68, 0.16, 0.90),
        rw=(0.32, 0.16, 0.90),
    )
    assert not mod.detect_hand_heart(hands_up).matched


def test_audio_play_file_packet_layout():
    pkt = mod.build_audio_play_file_packet(
        "/blackbox/opt/share/voice/companion_intro.wav",
        seq=5,
        mono_ns=111,
        real_ns=222,
    )
    assert len(pkt) == 176
    assert pkt[0:4] == b"\x01\x02\x00\x00"
    assert struct.unpack_from("<III", pkt, 4) == (0x20, 5, 176)
    assert struct.unpack_from("<QQQIHB", pkt, 16) == (111, 222, 222, 5, 0xFFFF, 1)
    assert pkt[47:].startswith(b"/blackbox/opt/share/voice/companion_intro.wav\x00")


def test_kws_enabled_set_parameter_packet_layout():
    pkt0 = mod.build_kws_enabled_packet(False, seq=9, mono_ns=100, real_ns=200)
    pkt1 = mod.build_kws_enabled_packet(True, seq=10, mono_ns=101, real_ns=201)
    assert len(pkt0) == 184 and len(pkt1) == 184
    assert pkt0[0:4] == b"\x01\x02\x00\x00"
    assert struct.unpack_from("<III", pkt0, 4) == (0x20, 9, 184)
    assert pkt0[44] == 4  # target_module = md_audio
    assert struct.unpack_from("<H", pkt0, 46)[0] == 5  # param_id = KWS_ENABLED
    assert struct.unpack_from("<H", pkt0, 48)[0] == 0x0102  # type=2, len=1
    assert pkt0[50] == 0
    assert pkt1[50] == 1


def test_motion_stop_packet_and_play_cmd_parser():
    stop_pkt = mod.build_motion_play_cmd_packet(seq=7, motion_id=0, action=0, mono_ns=10, real_ns=20)
    assert len(stop_pkt) == 64
    assert stop_pkt[40] == 0  # STOP
    assert struct.unpack_from("<I", stop_pkt, 44)[0] == 0  # global stop
    assert stop_pkt[48] == 0
    assert mod.parse_motion_play_cmd(7, stop_pkt) == (7, 0x0A, 0, 0)

    play_pkt = mod.build_motion_play_cmd_packet(seq=8, motion_id=9003, action=1, mono_ns=11, real_ns=21)
    assert mod.parse_motion_play_cmd(8, play_pkt) == (8, 0x0A, 1, 9003)
    assert mod.is_stoppable_dance_motion(203)
    assert mod.is_stoppable_dance_motion(101)
    assert mod.is_stoppable_dance_motion(9003)
    assert not mod.is_stoppable_dance_motion(132)
