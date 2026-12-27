#!/usr/bin/env -S uv run --script
# /// script
# requires-python = ">=3.10"
# dependencies = []
# ///
"""Unit tests for open_ineb anti-brick firmware safety checks (tools/fw_safety.py)."""

from __future__ import annotations

import hashlib
import io
import json
import pathlib
import struct
import sys
import tempfile
import zipfile

REPO_ROOT = pathlib.Path(__file__).resolve().parent.parent
sys.path.insert(0, str(REPO_ROOT / "tools"))

from fw_safety import (  # noqa: E402
    AVB_DESCRIPTOR_TAG_HASH,
    AVB_DESCRIPTOR_TAG_HASHTREE,
    EXT4_FEATURE_RO_COMPAT_SHARED_BLOCKS,
    EXT4_MAGIC,
    EXT4_SUPERBLOCK_OFFSET,
    SafetyValidationError,
    check_slot_commit_gating,
    detect_package_version,
    inspect_ext4_superblock,
    parse_md_mount_rw,
    parse_vbmeta,
    verify_aarch64_elf_header,
    verify_ota_package,
    write_zip_entry_with_mode,
)


def _make_ext4_blob(ro_compat: int = 0) -> bytes:
    buf = bytearray(EXT4_SUPERBLOCK_OFFSET + 1024)
    struct.pack_into("<H", buf, EXT4_SUPERBLOCK_OFFSET + 0x38, EXT4_MAGIC)
    struct.pack_into("<I", buf, EXT4_SUPERBLOCK_OFFSET + 0x64, ro_compat)
    return bytes(buf)


def _make_aarch64_elf() -> bytes:
    hdr = bytearray(64)
    hdr[:4] = b"\x7fELF"
    hdr[4] = 2  # ELF64
    hdr[5] = 1  # little-endian
    struct.pack_into("<H", hdr, 18, 0xB7)  # EM_AARCH64
    return bytes(hdr)


def _make_vbmeta(partitions: list[tuple[int, str]]) -> bytes:
    descs = bytearray()
    for tag, part in partitions:
        name_b = part.encode("utf-8")
        if tag == AVB_DESCRIPTOR_TAG_HASHTREE:
            body = bytearray(164 + len(name_b))
            struct.pack_into(">I", body, 88, len(name_b))
            body[164:] = name_b
        elif tag == AVB_DESCRIPTOR_TAG_HASH:
            body = bytearray(116 + len(name_b))
            struct.pack_into(">I", body, 40, len(name_b))
            body[116:] = name_b
        else:
            raise ValueError(tag)
        pad = (-len(body)) % 8
        if pad:
            body.extend(b"\x00" * pad)
        descs.extend(struct.pack(">QQ", tag, len(body)))
        descs.extend(body)

    # Include non-zero auth block and public_key fields so offsets 72/80 differ
    # from true AvbVBMetaImageHeader descriptors_offset/size (96/104).
    auth_block = b"\x00" * 64
    pubkey_blob = b"\xaa" * 64
    aux_block = bytes(descs) + pubkey_blob

    hdr = bytearray(256)
    hdr[:4] = b"AVB0"
    struct.pack_into(">Q", hdr, 12, len(auth_block))  # authentication_data_block_size
    struct.pack_into(">Q", hdr, 20, len(aux_block))  # auxiliary_data_block_size
    struct.pack_into(">Q", hdr, 64, len(descs))  # public_key_offset
    struct.pack_into(">Q", hdr, 72, len(pubkey_blob))  # public_key_size
    struct.pack_into(">Q", hdr, 80, 0)  # public_key_metadata_offset
    struct.pack_into(">Q", hdr, 88, 0)  # public_key_metadata_size
    struct.pack_into(">Q", hdr, 96, 0)  # descriptors_offset
    struct.pack_into(">Q", hdr, 104, len(descs))  # descriptors_size
    return bytes(hdr) + auth_block + aux_block


def _build_synthetic_ota(
    tmp: pathlib.Path,
    *,
    filename: str = "V26.10.28.04_open_ineb.zip",
    ro_compat: int = 0,
    vbmeta_parts: list[tuple[int, str]] | None = None,
    ota_mode: int = 0o100755,
) -> pathlib.Path:
    mondo_bytes = _make_ext4_blob(ro_compat=ro_compat)
    mondo_md5 = hashlib.md5(mondo_bytes).hexdigest()
    elf_path = tmp / "ota_process"
    elf_path.write_bytes(_make_aarch64_elf())

    data_json = {
        "update_partition": ["mondo"],
        "partition_info": {
            "mondo": {
                "md5sum": {"mondo.img": mondo_md5},
                "md5_scope": {"mondo.img": len(mondo_bytes)},
                "imgname": "mondo.img",
            }
        },
    }

    x5_buf = io.BytesIO()
    with zipfile.ZipFile(x5_buf, "w", compression=zipfile.ZIP_DEFLATED) as x5:
        x5.writestr("gpt.conf", "gpt")
        x5.writestr("data.json", json.dumps(data_json))
        x5.writestr("mondo.img", mondo_bytes)
        if vbmeta_parts is not None:
            x5.writestr("vbmeta.img", _make_vbmeta(vbmeta_parts))
        write_zip_entry_with_mode(x5, elf_path, "ota_process", mode=ota_mode)
    x5_bytes = x5_buf.getvalue()
    x5_sha = hashlib.sha256(x5_bytes).hexdigest()

    manifest = (
        "[package]\nversion = '26.10.28.04'\n\n"
        "[[firmwares]]\npart = '0300'\ndevice_type = 'X5'\n"
        f"size = {len(x5_bytes)}\nchecksum = 'sha256:{x5_sha}'\n"
    )
    out_zip = tmp / filename
    with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_STORED) as ozf:
        ozf.writestr("lz110_0000_V26.10.28.04.mass.cfg.plain.unsign", manifest)
        ozf.writestr("lz110_0300_V26.10.28.04.mass.fw.plain.unsign", x5_bytes)
    return out_zip


def test_ext4_superblock() -> None:
    normal = inspect_ext4_superblock(io.BytesIO(_make_ext4_blob(0)))
    assert normal.is_ext4 and not normal.shared_blocks

    ro = inspect_ext4_superblock(io.BytesIO(_make_ext4_blob(EXT4_FEATURE_RO_COMPAT_SHARED_BLOCKS)))
    assert ro.is_ext4 and ro.shared_blocks

    non = inspect_ext4_superblock(io.BytesIO(b"not-ext4" * 300))
    assert not non.is_ext4 and not non.shared_blocks


def test_vbmeta_parser() -> None:
    safe_vb = parse_vbmeta(_make_vbmeta([(AVB_DESCRIPTOR_TAG_HASH, "boot"), (AVB_DESCRIPTOR_TAG_HASHTREE, "system")]))
    assert safe_vb.status == "ok" and not safe_vb.mondo_covered

    mondo_vb = parse_vbmeta(_make_vbmeta([(AVB_DESCRIPTOR_TAG_HASHTREE, "mondo")]))
    assert mondo_vb.status == "ok" and mondo_vb.mondo_covered


def test_slot_commit_and_fstab() -> None:
    assert check_slot_commit_gating("/usr/hobot/bin/ota_tool -b &") == "ungated"
    assert check_slot_commit_gating("[ -f /run/lz100-mondo-apps-ready ] && ota_tool -b") == "gated"
    assert check_slot_commit_gating(None) == "unknown"

    assert parse_md_mount_rw("/dev/mmcblk0p10 /md ext4 rw,noatime 0 0\n") is True
    assert parse_md_mount_rw("/dev/dm-1 /md ext4 ro,noatime 0 0\n") is False
    assert parse_md_mount_rw("/dev/mmcblk0p5 / ext4 ro 0 0\n") is None


def test_elf_and_package_verification() -> None:
    verify_aarch64_elf_header(_make_aarch64_elf())
    try:
        verify_aarch64_elf_header(b"not-elf")
        assert False, "Expected SafetyValidationError"
    except SafetyValidationError:
        pass

    with tempfile.TemporaryDirectory() as td:
        tmp = pathlib.Path(td)
        ok_zip = _build_synthetic_ota(tmp)
        assert detect_package_version(ok_zip) == "26.10.28.04"
        rep = verify_ota_package(ok_zip)
        assert not rep.mondo_shared_blocks and not rep.mondo_vbmeta_covered and not rep.warnings

        ro_zip = _build_synthetic_ota(
            tmp, filename="V26.11.19.01_test.zip", ro_compat=EXT4_FEATURE_RO_COMPAT_SHARED_BLOCKS
        )
        rep_ro = verify_ota_package(ro_zip)
        assert rep_ro.mondo_shared_blocks

        vb_zip = _build_synthetic_ota(
            tmp, filename="V26.11.19.01_vb.zip", vbmeta_parts=[(AVB_DESCRIPTOR_TAG_HASHTREE, "mondo")]
        )
        rep_vb = verify_ota_package(vb_zip)
        assert rep_vb.mondo_vbmeta_covered

        bad_exec_zip = _build_synthetic_ota(tmp, filename="V26.10.28.04_noexec.zip", ota_mode=0o100644)
        try:
            verify_ota_package(bad_exec_zip)
            assert False, "Expected SafetyValidationError for missing +x on ota_process"
        except SafetyValidationError:
            pass


if __name__ == "__main__":
    test_ext4_superblock()
    test_vbmeta_parser()
    test_slot_commit_and_fstab()
    test_elf_and_package_verification()
    print("[PASS] All fw_safety anti-brick tests passed")
