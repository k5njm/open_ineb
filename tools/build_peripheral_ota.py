#!/usr/bin/env python3
"""
Build an unsigned peripheral-only OTA ZIP for Beni (LZ110) while HARD-BLOCKING
part 0300 (X5 Core SoC) so owners never accidentally flash V26.12+ X5 bootloaders
or burn hardware anti-rollback eFuses.

Works with stock V26.11.19.01 and V26.12.22.61 md_upgrade (both ship with
require_scheme_a_signature = false).

Examples:
  # Package A350 + all 4 ESC part IDs (0200, 0201, 0202, 023F):
  python3 tools/build_peripheral_ota.py \\
      --version 26.12.22.54 \\
      --out V26.12.22.54_a350_escs_only.zip \\
      --part 0301=lz110_0301_V26.12.22.54.zip:26.12.22.54 \\
      --esc-all lz110_0200_V26.12.07.01.bin:26.12.07.01

  # Package UWB Handheld Controller (RC_MCU 0702 + RC_UWB 0701):
  python3 tools/build_peripheral_ota.py \\
      --version 26.12.22.75 \\
      --out V26.12.22.75_rc_only.zip \\
      --part 0702=lz110_0702_V26.10.19.52.bin:26.10.19.52 \\
      --part 0701=lz110_0701_V26.12.11.75.bin:26.12.11.75
"""

from __future__ import annotations

import argparse
import hashlib
import re
import sys
import zipfile
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path

# Part ID -> md_upgrade manifest device_type mapping (verified from stock LZ110 cfg files)
ALLOWED_PARTS: dict[str, str] = {
    "0200": "ESC",
    "0201": "ESC",
    "0202": "ESC",
    "023F": "ESC",
    "0301": "A3",
    "0500": "PMU",
    "0503": "CB-UWB",
    "0504": "IP2369",
    "0701": "RC-UWB",
    "0711": "RC-UWB",
    "0721": "RC-UWB",
    "0731": "RC-UWB",
    "0702": "RC-BTN",
    "0712": "RC-BTN",
    "0722": "RC-BTN",
    "0732": "RC-BTN",
    "0800": "LTE",
    "0900": "TREAT",
    "0A00": "BATTERY",
}

FORBIDDEN_PARTS = {"0300"}
ESC_PARTS = ("0200", "0201", "0202", "023F")
VERSION_RE = re.compile(r"^\d{2}\.\d{1,2}\.\d{1,2}\.\d{1,2}$")


@dataclass(frozen=True)
class PartSpec:
    part: str
    path: Path
    version: str
    device_type: str
    required: bool = True


def parse_part_arg(raw: str, *, required: bool = True) -> PartSpec:
    """Parse PART=PATH:VERSION (e.g. 0301=a350.zip:26.12.22.54)."""
    if "=" not in raw or ":" not in raw.split("=", 1)[1]:
        raise ValueError(f"Expected PART=PATH:VERSION, got {raw!r}")
    part_raw, rest = raw.split("=", 1)
    path_str, ver = rest.rsplit(":", 1)
    part = part_raw.strip().upper()
    if part in FORBIDDEN_PARTS:
        raise ValueError(
            "Refusing to include part 0300 (X5 Core SoC)! "
            "Flashing V26.12+ 0300 permanently burns hardware anti-rollback eFuses."
        )
    if part not in ALLOWED_PARTS:
        raise ValueError(f"Unsupported part {part!r}; allowed: {', '.join(sorted(ALLOWED_PARTS))}")
    if not VERSION_RE.match(ver):
        raise ValueError(f"Invalid firmware version {ver!r} (expected e.g. 26.12.22.54)")
    p = Path(path_str)
    if not p.is_file():
        raise FileNotFoundError(f"Payload file not found: {p}")
    return PartSpec(part=part, path=p, version=ver, device_type=ALLOWED_PARTS[part], required=required)


def build_peripheral_zip(
    parts: list[PartSpec],
    *,
    package_version: str,
    out_zip: Path,
    date_tag: str | None = None,
    max_concurrent: int = 2,
    global_timeout: int = 3600,
) -> dict[str, str]:
    if not parts:
        raise ValueError("At least one peripheral part must be specified")
    if not VERSION_RE.match(package_version):
        raise ValueError(f"Invalid package version {package_version!r}")

    seen: set[str] = set()
    for spec in parts:
        if spec.part in FORBIDDEN_PARTS:
            raise ValueError("Refusing to include forbidden part 0300 (X5 Core SoC)")
        if spec.part in seen:
            raise ValueError(f"Duplicate part {spec.part!r}")
        seen.add(spec.part)

    now = datetime.now(timezone.utc)
    tag = date_tag or now.strftime("%Y%m%d")
    created_at = now.strftime("%Y-%m-%dT%H:%M:%SZ")

    cfg_lines = [
        "[package]",
        f"version = '{package_version}'",
        f"package_id = 'upgrade_{tag}_peripherals_only'",
        f"created_at = '{created_at}'",
        "",
    ]

    entries: list[tuple[str, bytes]] = []
    checksums: dict[str, str] = {}
    for spec in parts:
        data = spec.path.read_bytes()
        sha = hashlib.sha256(data).hexdigest()
        checksums[spec.part] = sha
        fname = f"lz110_{spec.part}_V{spec.version}_{tag}.mass.fw.plain.unsign"
        entries.append((fname, data))
        cfg_lines += [
            "[[firmwares]]",
            f"part = '{spec.part}'",
            f"device_type = '{spec.device_type}'",
            f"size = {len(data)}",
            f"checksum = 'sha256:{sha}'",
            "priority = 0",
            f"required = {'true' if spec.required else 'false'}",
            "",
        ]

    cfg_lines += [
        "[strategy]",
        f"max_concurrent = {max_concurrent}",
        f"global_timeout = {global_timeout}",
        "",
    ]
    cfg_bytes = "\n".join(cfg_lines).encode("utf-8")
    cfg_name = f"lz110_0000_V{package_version}_{tag}.mass.cfg.plain.unsign"

    out_zip.parent.mkdir(parents=True, exist_ok=True)
    with zipfile.ZipFile(out_zip, "w", compression=zipfile.ZIP_STORED) as z:
        z.writestr(cfg_name, cfg_bytes)
        for fname, data in entries:
            z.writestr(fname, data)
    return checksums


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(
        description="Build an unsigned peripheral-only Beni OTA ZIP (hard-blocks 0300 X5)."
    )
    ap.add_argument("--version", required=True, help="Outer package version (must exceed robot's current version, e.g. 26.12.22.54)")
    ap.add_argument("--out", required=True, type=Path, help="Output ZIP path")
    ap.add_argument("--part", action="append", default=[], help="Peripheral entry as PART=PATH:VERSION (repeatable)")
    ap.add_argument("--esc-all", default=None, help="Shortcut PATH:VERSION applied to all 4 ESC parts (0200, 0201, 0202, 023F)")
    ap.add_argument("--date-tag", default=None, help="YYYYMMDD filename tag (default: today UTC)")
    ap.add_argument("--max-concurrent", type=int, default=2)
    args = ap.parse_args(argv)

    specs: list[PartSpec] = []
    if args.esc_all:
        if ":" not in args.esc_all:
            ap.error("--esc-all expects PATH:VERSION")
        esc_path, esc_ver = args.esc_all.rsplit(":", 1)
        for ep in ESC_PARTS:
            specs.append(parse_part_arg(f"{ep}={esc_path}:{esc_ver}"))
    for raw in args.part:
        specs.append(parse_part_arg(raw))

    checksums = build_peripheral_zip(
        specs,
        package_version=args.version,
        out_zip=args.out,
        date_tag=args.date_tag,
        max_concurrent=args.max_concurrent,
    )
    print(f"Built {args.out} ({args.out.stat().st_size:,} bytes) with {len(specs)} peripheral(s):")
    for spec in specs:
        print(f"  {spec.part} ({spec.device_type:6s}) V{spec.version} sha256={checksums[spec.part]}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
