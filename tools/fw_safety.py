"""Anti-brick firmware safety checks for open_ineb (ext4, AVB vbmeta, ELF, and OTA package verification)."""

from __future__ import annotations

import hashlib
import json
import pathlib
import re
import struct
import zipfile
from dataclasses import dataclass, field
from typing import BinaryIO

EXT4_SUPERBLOCK_OFFSET = 1024
EXT4_SUPERBLOCK_SIZE = 1024
EXT4_MAGIC = 0xEF53
EXT4_FEATURE_RO_COMPAT_SHARED_BLOCKS = 0x4000

AVB_MAGIC = b"AVB0"
AVB_VBMETA_HEADER_SIZE = 256
AVB_DESCRIPTOR_HEADER_SIZE = 16
AVB_DESCRIPTOR_TAG_HASHTREE = 1
AVB_DESCRIPTOR_TAG_HASH = 2
_HASHTREE_FIXED_BODY = 4 + 8 + 8 + 8 + 4 + 4 + 4 + 8 + 8 + 32 + 4 + 4 + 4 + 4 + 60
_HASH_FIXED_BODY = 8 + 32 + 4 + 4 + 4 + 4 + 60

SLOT_COMMIT_GATE_MARKERS = ("lz100-mondo-apps-ready", "lz100-mondo-check")


class SafetyValidationError(RuntimeError):
    """Raised when a firmware image or OTA package fails an anti-brick safety gate."""


@dataclass(frozen=True)
class Ext4Features:
    is_ext4: bool
    feature_ro_compat: int = 0

    @property
    def shared_blocks(self) -> bool:
        return self.is_ext4 and bool(self.feature_ro_compat & EXT4_FEATURE_RO_COMPAT_SHARED_BLOCKS)


def inspect_ext4_superblock(fp: BinaryIO) -> Ext4Features:
    """Read the ext4 superblock from a seekable or sequential binary stream."""
    data = fp.read(EXT4_SUPERBLOCK_OFFSET + EXT4_SUPERBLOCK_SIZE)
    if len(data) < EXT4_SUPERBLOCK_OFFSET + 0x68:
        return Ext4Features(is_ext4=False)
    sb = data[EXT4_SUPERBLOCK_OFFSET:]
    magic = struct.unpack_from("<H", sb, 0x38)[0]
    if magic != EXT4_MAGIC:
        return Ext4Features(is_ext4=False)
    ro_compat = struct.unpack_from("<I", sb, 0x64)[0]
    return Ext4Features(is_ext4=True, feature_ro_compat=ro_compat)


@dataclass(frozen=True)
class VbmetaInfo:
    status: str  # "ok" | "empty" | "unparseable"
    hashtree_partitions: tuple[str, ...] = ()
    hash_partitions: tuple[str, ...] = ()
    detail: str = ""

    @property
    def mondo_covered(self) -> bool:
        return any(
            p.strip().lower() == "mondo"
            for p in (*self.hashtree_partitions, *self.hash_partitions)
        )


def parse_vbmeta(blob: bytes) -> VbmetaInfo:
    """Parse an AVB 1.0 vbmeta image and extract hash/hashtree partition names."""
    if not blob:
        return VbmetaInfo(status="empty", detail="empty vbmeta blob")
    if len(blob) < AVB_VBMETA_HEADER_SIZE:
        return VbmetaInfo(status="unparseable", detail="truncated vbmeta header")
    if blob[:4] != AVB_MAGIC:
        return VbmetaInfo(status="unparseable", detail=f"bad magic {blob[:4]!r}")

    # AvbVBMetaImageHeader offsets (big-endian):
    #   12: authentication_data_block_size (u64)
    #   20: auxiliary_data_block_size (u64)
    #   96: descriptors_offset (u64, relative to auxiliary block)
    #  104: descriptors_size (u64)
    auth_size = struct.unpack_from(">Q", blob, 12)[0]
    aux_size = struct.unpack_from(">Q", blob, 20)[0]
    desc_off = struct.unpack_from(">Q", blob, 96)[0]
    desc_size = struct.unpack_from(">Q", blob, 104)[0]

    aux_start = AVB_VBMETA_HEADER_SIZE + auth_size
    if aux_start + aux_size > len(blob):
        return VbmetaInfo(status="unparseable", detail="auxiliary block out of bounds")
    desc_start = aux_start + desc_off
    desc_end = desc_start + desc_size
    if desc_end > aux_start + aux_size:
        return VbmetaInfo(status="unparseable", detail="descriptors out of bounds")

    hashtree_parts: list[str] = []
    hash_parts: list[str] = []
    pos = desc_start
    while pos + AVB_DESCRIPTOR_HEADER_SIZE <= desc_end:
        tag, num_following = struct.unpack_from(">QQ", blob, pos)
        pos += AVB_DESCRIPTOR_HEADER_SIZE
        if pos + num_following > desc_end:
            return VbmetaInfo(status="unparseable", detail="truncated descriptor")
        body = blob[pos : pos + num_following]
        pos += num_following

        if tag == AVB_DESCRIPTOR_TAG_HASHTREE and len(body) >= _HASHTREE_FIXED_BODY:
            name_len = struct.unpack_from(">I", body, 88)[0]
            if _HASHTREE_FIXED_BODY + name_len <= len(body):
                name = body[_HASHTREE_FIXED_BODY : _HASHTREE_FIXED_BODY + name_len].decode(
                    "utf-8", errors="replace"
                )
                hashtree_parts.append(name)
        elif tag == AVB_DESCRIPTOR_TAG_HASH and len(body) >= _HASH_FIXED_BODY:
            name_len = struct.unpack_from(">I", body, 40)[0]
            if _HASH_FIXED_BODY + name_len <= len(body):
                name = body[_HASH_FIXED_BODY : _HASH_FIXED_BODY + name_len].decode(
                    "utf-8", errors="replace"
                )
                hash_parts.append(name)

    return VbmetaInfo(
        status="ok",
        hashtree_partitions=tuple(hashtree_parts),
        hash_partitions=tuple(hash_parts),
    )


def verify_aarch64_elf_header(header: bytes, label: str = "ota_process") -> None:
    """Verify ELF64 little-endian AArch64 header."""
    if len(header) < 20 or header[:4] != b"\x7fELF":
        raise SafetyValidationError(f"{label} is not a valid ELF binary")
    ei_class, ei_data = header[4], header[5]
    e_machine = struct.unpack_from("<H", header, 18)[0]
    if ei_class != 2 or ei_data != 1 or e_machine != 0xB7:
        raise SafetyValidationError(
            f"{label} is not AArch64 ELF64 LE (class={ei_class}, data={ei_data}, machine=0x{e_machine:x})"
        )


def check_slot_commit_gating(script_text: str | None) -> str:
    """Return 'gated', 'ungated', or 'unknown' for S99ota_update_check.sh."""
    if not script_text:
        return "unknown"
    if any(marker in script_text for marker in SLOT_COMMIT_GATE_MARKERS):
        return "gated"
    if "ota_tool" in script_text and "-b" in script_text:
        return "ungated"
    return "unknown"


def parse_md_mount_rw(fstab_text: str | None) -> bool | None:
    """Return True if /md mounts rw, False if ro, or None if not found."""
    if not fstab_text:
        return None
    for raw in fstab_text.splitlines():
        line = raw.split("#", 1)[0].strip()
        if not line:
            continue
        fields = line.split()
        if len(fields) < 4 or fields[1] != "/md":
            continue
        opts = fields[3].split(",")
        return "ro" not in opts
    return None


def write_zip_entry_with_mode(
    zf: zipfile.ZipFile,
    src_path: pathlib.Path,
    arcname: str,
    *,
    mode: int = 0o100644,
    compress_type: int = zipfile.ZIP_DEFLATED,
) -> None:
    """Write a file into a ZipFile while explicitly setting Unix permissions."""
    zi = zipfile.ZipInfo(arcname)
    zi.create_system = 3  # Unix
    zi.external_attr = (mode & 0xFFFF) << 16
    zi.compress_type = compress_type
    zf.writestr(zi, src_path.read_bytes())


@dataclass
class PackageSafetyReport:
    package_version: str
    mondo_shared_blocks: bool = False
    mondo_vbmeta_covered: bool = False
    slot_commit_state: str = "unknown"
    warnings: list[str] = field(default_factory=list)


def detect_package_version(zip_path: pathlib.Path) -> str:
    """Extract [package].version from outer OTA ZIP manifest."""
    try:
        with zipfile.ZipFile(zip_path, "r") as zf:
            for name in zf.namelist():
                if name.endswith(".cfg.plain.unsign") or name.endswith(".toml") or name == "config":
                    text = zf.read(name).decode("utf-8", errors="replace")
                    m = re.search(r"version\s*=\s*['\"]([^'\"]+)['\"]", text)
                    if m:
                        return m.group(1)
    except Exception:
        pass
    return "26.10.28.04"


def verify_ota_package(zip_path: pathlib.Path) -> PackageSafetyReport:
    """Run structural and anti-brick checks on a built open_ineb OTA ZIP."""
    if not zip_path.is_file():
        raise FileNotFoundError(f"OTA ZIP not found: {zip_path}")

    warnings: list[str] = []
    if not zip_path.name.startswith("V") or not zip_path.name.lower().endswith(".zip"):
        warnings.append(
            f"Outer ZIP filename {zip_path.name!r} does not start with 'V' "
            "(md_upgrade may expect V<version>_*.zip)"
        )

    with zipfile.ZipFile(zip_path, "r") as zf:
        bad = zf.testzip()
        if bad is not None:
            raise SafetyValidationError(f"Corrupt outer ZIP entry: {bad}")
        names = zf.namelist()
        cfgs = [n for n in names if n.endswith(".cfg.plain.unsign")]
        if len(cfgs) != 1:
            raise SafetyValidationError(f"Expected 1 .cfg.plain.unsign manifest, found {cfgs}")
        manifest = zf.read(cfgs[0]).decode("utf-8", errors="replace")
        ver_m = re.search(r"version\s*=\s*['\"]([^'\"]+)['\"]", manifest)
        version = ver_m.group(1) if ver_m else "unknown"

        x5_entries = [n for n in names if "_0300_" in n and n.endswith(".fw.plain.unsign")]
        if len(x5_entries) != 1:
            raise SafetyValidationError(f"Expected 1 0300 X5 module, found {x5_entries}")
        x5_name = x5_entries[0]

        size_m = re.search(r"size\s*=\s*(\d+)", manifest)
        sha_m = re.search(r"checksum\s*=\s*['\"]sha256:([0-9a-fA-F]+)['\"]", manifest)
        x5_bytes = zf.read(x5_name)
        if size_m and len(x5_bytes) != int(size_m.group(1)):
            raise SafetyValidationError("0300 size mismatch vs outer manifest")
        if sha_m and hashlib.sha256(x5_bytes).hexdigest().lower() != sha_m.group(1).lower():
            raise SafetyValidationError("0300 SHA-256 mismatch vs outer manifest")

        import io

        with zipfile.ZipFile(io.BytesIO(x5_bytes), "r") as x5:
            inner_bad = x5.testzip()
            if inner_bad is not None:
                raise SafetyValidationError(f"Corrupt inner 0300 entry: {inner_bad}")
            x5_names = set(x5.namelist())
            for req in ("gpt.conf", "data.json", "ota_process", "mondo.img"):
                if req not in x5_names:
                    raise SafetyValidationError(f"Inner 0300 ZIP missing {req!r}")

            op_info = x5.getinfo("ota_process")
            op_mode = (op_info.external_attr >> 16) & 0o7777
            if op_info.create_system != 3 or (op_mode & 0o111) != 0o111:
                raise SafetyValidationError(
                    f"Inner 0300 ota_process lacks Unix execute bits (system={op_info.create_system}, mode={oct(op_mode)})"
                )
            with x5.open("ota_process", "r") as fp:
                verify_aarch64_elf_header(fp.read(64), "0300/ota_process")

            data = json.loads(x5.read("data.json").decode("utf-8"))
            mondo_meta = data.get("partition_info", {}).get("mondo", {})
            exp_md5 = str(mondo_meta.get("md5sum", {}).get("mondo.img", "")).lower()
            exp_scope = int(mondo_meta.get("md5_scope", {}).get("mondo.img", -1))
            mondo_info = x5.getinfo("mondo.img")
            if exp_scope <= 0 or exp_scope > mondo_info.file_size:
                raise SafetyValidationError(f"Invalid mondo.img md5_scope={exp_scope}")
            h = hashlib.md5()
            with x5.open("mondo.img", "r") as mfp:
                feats = inspect_ext4_superblock(mfp)
            with x5.open("mondo.img", "r") as mfp:
                rem = exp_scope
                while rem > 0:
                    chunk = mfp.read(min(1024 * 1024, rem))
                    if not chunk:
                        break
                    h.update(chunk)
                    rem -= len(chunk)
            if rem != 0 or h.hexdigest() != exp_md5:
                raise SafetyValidationError("data.json MD5 mismatch for mondo.img")

            vb_covered = False
            if "vbmeta.img" in x5_names:
                vb = parse_vbmeta(x5.read("vbmeta.img"))
                vb_covered = vb.mondo_covered

            return PackageSafetyReport(
                package_version=version,
                mondo_shared_blocks=feats.shared_blocks,
                mondo_vbmeta_covered=vb_covered,
                warnings=warnings,
            )
