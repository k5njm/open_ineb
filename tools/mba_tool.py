#!/usr/bin/env python3
"""mba_tool.py — Inspect, decode, encode, and verify Beni MBA1 (.mba) motion files.

Implements the V26.12 MBA1 binary format verified against md_function_v2
(services/motion_playback/codec/decoder.rs).

Usage:
  python3 tools/mba_tool.py inspect <file.mba>
  python3 tools/mba_tool.py verify  <file.mba>
  python3 tools/mba_tool.py decode  <file.mba> -o <out.json>
  python3 tools/mba_tool.py encode  <in.json>  -o <out.mba>
"""

from __future__ import annotations

import argparse
import gzip
import json
import struct
import sys
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

CHANNEL_NAMES: dict[int, str] = {
    0: "vel_x",
    1: "body_yaw_rate",
    2: "gimbal_yaw",
    3: "gimbal_pitch",
    4: "roll",
    5: "height",
    6: "jump",
    7: "jump_height_m",
    8: "flip",
}

CHANNEL_BY_NAME: dict[str, int] = {v: k for k, v in CHANNEL_NAMES.items()}
DEFAULT_SCALES: dict[int, int] = {
    0: 10000,
    1: 10000,
    2: 10000,
    3: 10000,
    4: 10000,
    5: 1000,
    7: 10000,
}

MAX_UNCOMPRESSED_LEN = 2 * 1024 * 1024  # 2 MiB (MotionPlayback limit)
MAX_FRAMES = 20000


@dataclass
class MbaAudioEntry:
    path: str
    flags: bytes = b"\x01\x00\x00\x00\x00\x00\x00\x00\x00"


@dataclass
class MbaMotion:
    name: str
    fps: int = 50
    frame_count: int = 0
    version: int = 2
    compressed: bool = True
    flags2: int = 0
    channels: dict[str, list[Any]] = field(default_factory=dict)
    channel_scales: dict[str, int] = field(default_factory=dict)
    led_frames: list[list[int]] = field(default_factory=list)
    led_frame_ms: int = 20
    audio: list[MbaAudioEntry] = field(default_factory=list)


def encode_zigzag_varint(sval: int) -> bytes:
    """Encode a signed integer using zigzag + unsigned LEB128 varint."""
    u = (sval << 1) if sval >= 0 else ((-sval << 1) - 1)
    out = bytearray()
    while True:
        b = u & 0x7F
        u >>= 7
        if u:
            out.append(b | 0x80)
        else:
            out.append(b)
            break
    return bytes(out)


def decode_zigzag_varint(buf: bytes, pos: int) -> tuple[int, int]:
    """Decode one unsigned LEB128 varint + zigzag into a signed integer."""
    val = 0
    shift = 0
    while True:
        if pos >= len(buf):
            raise ValueError("Unexpected EOF while reading varint")
        b = buf[pos]
        pos += 1
        val |= (b & 0x7F) << shift
        if not (b & 0x80):
            break
        shift += 7
        if shift > 63:
            raise ValueError("Varint overflow (>64 bits)")
    sval = (val >> 1) ^ -(val & 1)
    return sval, pos


def decode_mba_bytes(raw: bytes) -> MbaMotion:
    """Decode an MBA1 binary buffer into an MbaMotion object (strict)."""
    if len(raw) < 16:
        raise ValueError(f"MBA1 file too short ({len(raw)} bytes)")
    magic, version, flags, _pad, ulen, clen = struct.unpack_from("<4sBBHII", raw, 0)
    if magic != b"MBA1":
        raise ValueError(f"Invalid magic {magic!r} (expected b'MBA1')")
    if version not in (1, 2, 3, 4):
        raise ValueError(f"Unsupported MBA1 version {version}")
    if len(raw) - 16 != clen:
        raise ValueError(f"Compressed length mismatch: header={clen}, actual={len(raw) - 16}")

    compressed = bool(flags & 0x01)
    dec = gzip.decompress(raw[16:]) if compressed else raw[16:]
    if len(dec) != ulen:
        raise ValueError(f"Uncompressed length mismatch: header={ulen}, actual={len(dec)}")

    fps, frame_count, flags2, name_len = struct.unpack_from("<HIIH", dec, 0)
    if name_len > 128:
        raise ValueError(f"Motion name too long ({name_len} > 128)")
    name = dec[12 : 12 + name_len].decode("utf-8")
    pos = 12 + name_len

    if version == 1:
        ch_mask = dec[pos]
        pos += 1
    else:
        (ch_mask,) = struct.unpack_from("<H", dec, pos)
        pos += 2

    channels: dict[str, list[Any]] = {}
    channel_scales: dict[str, int] = {}

    for bit in range(9):
        if not ((ch_mask >> bit) & 1):
            continue
        cname = CHANNEL_NAMES[bit]
        if bit == 6:
            nbytes = (frame_count + 7) // 8
            raw_b = dec[pos : pos + nbytes]
            if len(raw_b) != nbytes:
                raise ValueError("Unexpected EOF in bit-packed bool channel")
            pos += nbytes
            channels[cname] = [bool((raw_b[i >> 3] >> (i & 7)) & 1) for i in range(frame_count)]
        elif bit == 8:
            raw_u8 = dec[pos : pos + frame_count]
            if len(raw_u8) != frame_count:
                raise ValueError("Unexpected EOF in u8 channel")
            pos += frame_count
            channels[cname] = list(raw_u8)
        else:
            if frame_count == 0:
                channels[cname] = []
                continue
            scale, first = struct.unpack_from("<Ii", dec, pos)
            pos += 8
            eff_scale = scale if scale != 0 else DEFAULT_SCALES[bit]
            channel_scales[cname] = eff_scale
            acc = first
            vals = [acc / eff_scale]
            for _ in range(frame_count - 1):
                delta, pos = decode_zigzag_varint(dec, pos)
                acc += delta
                vals.append(acc / eff_scale)
            channels[cname] = vals

    # LED track
    total_led_frames, rle_count = struct.unpack_from("<II", dec, pos)
    pos += 8
    led_frames: list[list[int]] = []
    led_frame_ms = 20
    for i in range(rle_count):
        if pos + 59 > len(dec):
            raise ValueError(f"Unexpected EOF in LED RLE entry {i}/{rle_count}")
        rep, dur_ms = struct.unpack_from("<BH", dec, pos)
        if rep == 0:
            raise ValueError(f"Zero repeat count in LED RLE entry {i}")
        if i == 0:
            led_frame_ms = dur_ms
        px_off = pos + 3
        frame_px = [
            (dec[px_off + j * 4] << 24)
            | (dec[px_off + j * 4 + 1] << 16)
            | (dec[px_off + j * 4 + 2] << 8)
            | dec[px_off + j * 4 + 3]
            for j in range(14)
        ]
        for _ in range(rep):
            led_frames.append(frame_px)
        pos += 59

    if len(led_frames) != total_led_frames:
        raise ValueError(
            f"LED frame count mismatch: header={total_led_frames}, decoded={len(led_frames)}"
        )

    # Audio tail
    (audio_count,) = struct.unpack_from("<H", dec, pos)
    pos += 2
    audio: list[MbaAudioEntry] = []
    for _ in range(audio_count):
        (plen,) = struct.unpack_from("<H", dec, pos)
        pos += 2
        apath = dec[pos : pos + plen].decode("utf-8")
        pos += plen
        aflags = dec[pos : pos + 9]
        if len(aflags) != 9:
            raise ValueError("Unexpected EOF in audio flags")
        pos += 9
        audio.append(MbaAudioEntry(path=apath, flags=aflags))

    if pos != len(dec):
        raise ValueError(f"Unparsed trailing payload bytes: {len(dec) - pos}")

    return MbaMotion(
        name=name,
        fps=fps,
        frame_count=frame_count,
        version=version,
        compressed=compressed,
        flags2=flags2,
        channels=channels,
        channel_scales=channel_scales,
        led_frames=led_frames,
        led_frame_ms=led_frame_ms,
        audio=audio,
    )


def encode_mba_bytes(motion: MbaMotion) -> bytes:
    """Encode an MbaMotion object into an MBA1 v2 binary buffer."""
    name_b = motion.name.encode("utf-8")
    if len(name_b) > 128:
        raise ValueError(f"Motion name exceeds 128 bytes ({len(name_b)})")

    fc = motion.frame_count
    if fc > MAX_FRAMES:
        raise ValueError(f"Frame count {fc} exceeds loader limit ({MAX_FRAMES})")

    ch_mask = 0
    for cname, vals in motion.channels.items():
        if cname not in CHANNEL_BY_NAME:
            raise ValueError(f"Unknown channel name {cname!r}")
        if len(vals) != fc:
            raise ValueError(f"Channel {cname!r} length {len(vals)} != frame_count {fc}")
        ch_mask |= 1 << CHANNEL_BY_NAME[cname]

    payload = bytearray()
    payload += struct.pack("<HIIH", motion.fps, fc, motion.flags2, len(name_b))
    payload += name_b
    payload += struct.pack("<H", ch_mask)

    for bit in range(9):
        if not ((ch_mask >> bit) & 1):
            continue
        cname = CHANNEL_NAMES[bit]
        vals = motion.channels[cname]
        if bit == 6:
            nbytes = (fc + 7) // 8
            packed = bytearray(nbytes)
            for i, v in enumerate(vals):
                if v:
                    packed[i >> 3] |= 1 << (i & 7)
            payload += packed
        elif bit == 8:
            payload += bytes(int(v) & 0xFF for v in vals)
        else:
            if fc == 0:
                continue
            scale = motion.channel_scales.get(cname, DEFAULT_SCALES[bit])
            q = [int(round(float(v) * scale)) for v in vals]
            payload += struct.pack("<Ii", scale, q[0])
            for i in range(1, fc):
                payload += encode_zigzag_varint(q[i] - q[i - 1])

    # RLE-encode LED track
    runs: list[tuple[int, list[int]]] = []
    for fr in motion.led_frames:
        if len(fr) != 14:
            raise ValueError(f"Each LED frame must have 14 pixels (got {len(fr)})")
        if runs and runs[-1][1] == fr and runs[-1][0] < 255:
            runs[-1] = (runs[-1][0] + 1, fr)
        else:
            runs.append((1, fr))
    payload += struct.pack("<II", len(motion.led_frames), len(runs))
    for rep, fr in runs:
        payload += struct.pack("<BH", rep, motion.led_frame_ms)
        for px in fr:
            payload += bytes(
                [
                    (px >> 24) & 0xFF,
                    (px >> 16) & 0xFF,
                    (px >> 8) & 0xFF,
                    px & 0xFF,
                ]
            )

    # Audio tail
    payload += struct.pack("<H", len(motion.audio))
    for entry in motion.audio:
        pb = entry.path.encode("utf-8")
        if len(entry.flags) != 9:
            raise ValueError(f"Audio flags must be 9 bytes (got {len(entry.flags)})")
        payload += struct.pack("<H", len(pb))
        payload += pb
        payload += entry.flags

    if len(payload) > MAX_UNCOMPRESSED_LEN:
        raise ValueError(
            f"Uncompressed payload ({len(payload)} B) exceeds 2 MiB loader limit"
        )

    body = gzip.compress(bytes(payload), compresslevel=6) if motion.compressed else bytes(payload)
    flags = 0x01 if motion.compressed else 0x00
    header = struct.pack("<4sBBHII", b"MBA1", 2, flags, 0, len(payload), len(body))
    return header + body


def motion_to_dict(m: MbaMotion) -> dict[str, Any]:
    return {
        "name": m.name,
        "fps": m.fps,
        "frame_count": m.frame_count,
        "version": m.version,
        "compressed": m.compressed,
        "flags2": m.flags2,
        "channel_scales": m.channel_scales,
        "channels": m.channels,
        "led_frame_ms": m.led_frame_ms,
        "led_frames": [[f"{px:08X}" for px in fr] for fr in m.led_frames],
        "audio": [{"path": a.path, "flags_hex": a.flags.hex()} for a in m.audio],
    }


def motion_from_dict(d: dict[str, Any]) -> MbaMotion:
    led_frames = [[int(h, 16) for h in fr] for fr in d.get("led_frames", [])]
    audio = [
        MbaAudioEntry(
            path=a["path"],
            flags=bytes.fromhex(a.get("flags_hex", "010000000000000000")),
        )
        for a in d.get("audio", [])
    ]
    return MbaMotion(
        name=d["name"],
        fps=int(d.get("fps", 50)),
        frame_count=int(d["frame_count"]),
        version=int(d.get("version", 2)),
        compressed=bool(d.get("compressed", True)),
        flags2=int(d.get("flags2", 0)),
        channels=d.get("channels", {}),
        channel_scales={k: int(v) for k, v in d.get("channel_scales", {}).items()},
        led_frames=led_frames,
        led_frame_ms=int(d.get("led_frame_ms", 20)),
        audio=audio,
    )


def cmd_inspect(path: Path) -> int:
    raw = path.read_bytes()
    m = decode_mba_bytes(raw)
    dur = m.frame_count / m.fps if m.fps else 0.0
    print(f"File: {path} ({len(raw)} bytes)")
    print(f"  Name:       {m.name!r}")
    print(f"  Version:    {m.version} (compressed={m.compressed})")
    print(f"  Timeline:   {m.frame_count} frames @ {m.fps} Hz ({dur:.2f} s)")
    print(f"  Channels ({len(m.channels)}):")
    for cname, vals in m.channels.items():
        bit = CHANNEL_BY_NAME[cname]
        if bit == 6:
            print(f"    bit {bit} ({cname:14s}): bool, triggers={sum(1 for v in vals if v)}")
        elif bit == 8:
            print(f"    bit {bit} ({cname:14s}): u8, unique={sorted(set(vals))}")
        else:
            sc = m.channel_scales.get(cname, DEFAULT_SCALES[bit])
            lo, hi = (min(vals), max(vals)) if vals else (0.0, 0.0)
            f0, fn = (vals[0], vals[-1]) if vals else (0.0, 0.0)
            print(
                f"    bit {bit} ({cname:14s}): scale={sc:5d} "
                f"range=[{lo:+.4f}, {hi:+.4f}] start={f0:+.4f} end={fn:+.4f}"
            )
    print(f"  LED Track:  {len(m.led_frames)} frames @ {m.led_frame_ms} ms/frame")
    print(f"  Audio ({len(m.audio)}):")
    for a in m.audio:
        print(f"    {a.path!r} (flags={a.flags.hex()})")
    return 0


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Inspect, decode, encode, and verify Beni MBA1 (.mba) files.")
    sub = ap.add_subparsers(dest="cmd", required=True)

    p_ins = sub.add_parser("inspect", help="Print summary of an .mba file")
    p_ins.add_argument("path", type=Path)

    p_ver = sub.add_parser("verify", help="Strictly verify an .mba file against V26.12 loader rules")
    p_ver.add_argument("path", type=Path)

    p_dec = sub.add_parser("decode", help="Decode an .mba file to JSON")
    p_dec.add_argument("path", type=Path)
    p_dec.add_argument("-o", "--output", type=Path, required=True)

    p_enc = sub.add_parser("encode", help="Encode a JSON file into an .mba file")
    p_enc.add_argument("path", type=Path)
    p_enc.add_argument("-o", "--output", type=Path, required=True)

    args = ap.parse_args(argv)
    if args.cmd == "inspect":
        return cmd_inspect(args.path)
    if args.cmd == "verify":
        m = decode_mba_bytes(args.path.read_bytes())
        print(f"OK: {args.path} ({m.frame_count} frames @ {m.fps}Hz, {len(m.channels)} channels, {len(m.led_frames)} LED frames, {len(m.audio)} audio)")
        return 0
    if args.cmd == "decode":
        m = decode_mba_bytes(args.path.read_bytes())
        args.output.write_text(json.dumps(motion_to_dict(m), indent=2))
        print(f"Decoded {args.path} -> {args.output}")
        return 0
    if args.cmd == "encode":
        m = motion_from_dict(json.loads(args.path.read_text()))
        raw = encode_mba_bytes(m)
        args.output.write_bytes(raw)
        # Round-trip self-check
        decode_mba_bytes(raw)
        print(f"Encoded & verified {args.path} -> {args.output} ({len(raw)} bytes)")
        return 0
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
