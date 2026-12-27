"""Unit tests for tools/build_peripheral_ota.py."""

from __future__ import annotations

import hashlib
import sys
import tempfile
import unittest
import zipfile
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "tools"))

import build_peripheral_ota as bpo  # noqa: E402


class TestBuildPeripheralOta(unittest.TestCase):
    def test_refuses_x5_0300(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            f = Path(td) / "x5.zip"
            f.write_bytes(b"fake-x5")
            with self.assertRaises(ValueError) as ctx:
                bpo.parse_part_arg(f"0300={f}:26.12.22.61")
            self.assertIn("0300", str(ctx.exception))

    def test_builds_a350_and_escs_zip(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tdp = Path(td)
            esc = tdp / "esc.bin"
            a3 = tdp / "a3.zip"
            esc.write_bytes(b"\x01\x02" * 512)
            a3.write_bytes(b"PK\x03\x04fake-a350")
            out = tdp / "out.zip"

            rc = bpo.main(
                [
                    "--version",
                    "26.12.22.54",
                    "--out",
                    str(out),
                    "--date-tag",
                    "20261222",
                    "--esc-all",
                    f"{esc}:26.12.07.01",
                    "--part",
                    f"0301={a3}:26.12.22.54",
                ]
            )
            self.assertEqual(rc, 0)
            with zipfile.ZipFile(out) as z:
                names = z.namelist()
                self.assertIn("lz110_0000_V26.12.22.54_20261222.mass.cfg.plain.unsign", names)
                for p in ("0200", "0201", "0202", "023F"):
                    self.assertIn(f"lz110_{p}_V26.12.07.01_20261222.mass.fw.plain.unsign", names)
                self.assertIn("lz110_0301_V26.12.22.54_20261222.mass.fw.plain.unsign", names)
                self.assertFalse(any("_0300_" in n for n in names))
                cfg = z.read("lz110_0000_V26.12.22.54_20261222.mass.cfg.plain.unsign").decode()
                self.assertIn("device_type = 'A3'", cfg)
                self.assertIn("device_type = 'ESC'", cfg)
                self.assertIn(hashlib.sha256(a3.read_bytes()).hexdigest(), cfg)

    def test_builds_rc_only_zip(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            tdp = Path(td)
            f0702 = tdp / "0702.bin"
            f0701 = tdp / "0701.bin"
            f0702.write_bytes(b"mcu" * 100)
            f0701.write_bytes(b"uwb" * 200)
            out = tdp / "rc.zip"

            rc = bpo.main(
                [
                    "--version",
                    "26.12.22.75",
                    "--out",
                    str(out),
                    "--date-tag",
                    "20261222",
                    "--part",
                    f"0702={f0702}:26.10.19.52",
                    "--part",
                    f"0701={f0701}:26.12.11.75",
                ]
            )
            self.assertEqual(rc, 0)
            with zipfile.ZipFile(out) as z:
                cfg = z.read("lz110_0000_V26.12.22.75_20261222.mass.cfg.plain.unsign").decode()
                self.assertIn("part = '0702'", cfg)
                self.assertIn("device_type = 'RC-BTN'", cfg)
                self.assertIn("part = '0701'", cfg)
                self.assertIn("device_type = 'RC-UWB'", cfg)

    def test_ota_client_detects_peripheral_zip_version(self) -> None:
        import types

        # Allow importing ota_client._detect_zip_version even in minimal stdlib-only envs
        added_stubs: list[str] = []
        for mod_name in ("requests", "zenoh"):
            if mod_name not in sys.modules:
                sys.modules[mod_name] = types.ModuleType(mod_name)
                added_stubs.append(mod_name)
        try:
            import ota_client  # noqa: E402
        finally:
            for mod_name in added_stubs:
                sys.modules.pop(mod_name, None)

        with tempfile.TemporaryDirectory() as td:
            tdp = Path(td)
            f0702 = tdp / "0702.bin"
            f0702.write_bytes(b"mcu" * 64)
            out = tdp / "V26.12.22.75_rc.zip"
            rc = bpo.main(
                [
                    "--version",
                    "26.12.22.75",
                    "--out",
                    str(out),
                    "--date-tag",
                    "20261222",
                    "--part",
                    f"0702={f0702}:26.10.19.52",
                ]
            )
            self.assertEqual(rc, 0)
            self.assertEqual(ota_client._detect_zip_version(out), "26.12.22.75")

            # Legacy `config` and `.toml` manifests continue to work
            legacy = tdp / "legacy.zip"
            with zipfile.ZipFile(legacy, "w") as z:
                z.writestr("config", '[package]\nversion = "26.10.28.04"\n')
            self.assertEqual(ota_client._detect_zip_version(legacy), "26.10.28.04")

            toml_zip = tdp / "manifest.zip"
            with zipfile.ZipFile(toml_zip, "w") as z:
                z.writestr("package.toml", "[package]\nversion = '26.11.01.02'\n")
            self.assertEqual(ota_client._detect_zip_version(toml_zip), "26.11.01.02")


if __name__ == "__main__":
    unittest.main()
