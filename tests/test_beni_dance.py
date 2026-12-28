"""Unit tests for tools/device_opt/beni-dance."""

from __future__ import annotations

import gzip
import importlib.machinery
import importlib.util
import json
import struct
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SCRIPT = ROOT / "tools" / "device_opt" / "beni-dance"

loader = importlib.machinery.SourceFileLoader("beni_dance", str(SCRIPT))
spec = importlib.util.spec_from_loader(loader.name, loader)
assert spec is not None
mod = importlib.util.module_from_spec(spec)
__import__("sys").modules[loader.name] = mod
loader.exec_module(mod)


def _make_mba_bytes(wav_name: str) -> bytes:
    payload = f"audio:/md/etc/motion_audio_resource/{wav_name}\n".encode("utf-8")
    return b"MBA1" + b"\x00" * 12 + gzip.compress(payload)


def _create_bundle(
    parent: Path,
    *,
    slug: str,
    motion_id: int,
    counter_safe: bool,
    floor_radius_m: float,
    pools: list[str] | None = None,
    bpm: float = 120.0,
) -> Path:
    bdir = parent / slug
    bdir.mkdir(parents=True, exist_ok=True)
    mba_name = f"beni_{motion_id}_{slug}.mba"
    wav_name = f"beni_{motion_id}_{slug}.wav"
    (bdir / mba_name).write_bytes(_make_mba_bytes(wav_name))
    (bdir / wav_name).write_bytes(b"RIFF" + b"\x00" * 40)
    manifest = {
        "schema_version": 1,
        "slug": slug,
        "title": slug.replace("_", " ").title(),
        "motion_id": motion_id,
        "mba": mba_name,
        "wav": wav_name,
        "duration_s": 24.5,
        "counter_safe": counter_safe,
        "floor_radius_m": floor_radius_m,
        "bpm": bpm,
        "led_theme": "warm_gold",
        "end_heading_lag_deg": 0.5,
        "pools": pools or [],
        "weight": 100,
        "notes": "test bundle",
    }
    (bdir / "dance.json").write_text(json.dumps(manifest, indent=2), encoding="utf-8")
    return bdir


def _stock_motion_config() -> dict:
    return {
        "motion_dir": "/md/etc/motions",
        "mappings": [
            {"id": 101, "enabled": True, "motions": ["101/stock_a.mba"], "cooldown_ms": 0, "priority": 30},
            {"id": 203, "enabled": True, "motions": ["203/stock_press.mba"], "cooldown_ms": 0, "priority": 30},
            {"id": 901, "enabled": True, "motions": ["901/estop.mba"], "cooldown_ms": 0, "priority": 102},
        ],
    }


def test_install_sync_and_counter_safe_head_press():
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        src = root / "src"
        dances_dir = root / "dances"
        etc_dir = root / "etc"
        md_etc = root / "md_etc"
        md_etc.mkdir()
        (md_etc / "motion_config.json").write_text(json.dumps(_stock_motion_config()), encoding="utf-8")

        b1 = _create_bundle(src, slug="mexican_hat", motion_id=9001, counter_safe=True, floor_radius_m=0.0, pools=["203"])
        b2 = _create_bundle(src, slug="disco", motion_id=9002, counter_safe=False, floor_radius_m=0.16, pools=["203", "101"])

        # Install both bundles
        for bdir in (b1, b2):
            args = type("A", (), {"bundle_dir": str(bdir), "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": True, "no_restart": True})()
            assert mod.cmd_install(args) == 0

        res = mod.sync_dances(dances_dir=dances_dir, etc_dir=etc_dir, md_etc_dir=md_etc, restart=False)
        assert res["bundles"] == 2
        assert res["warnings"] == []
        assert (md_etc / "motion_config_stock.json").is_file()
        assert (md_etc / "motions/9001/beni_9001_mexican_hat.mba").is_file()
        assert (md_etc / "motions/9002/beni_9002_disco.mba").is_file()
        assert (md_etc / "motion_audio_resource/beni_9001_mexican_hat.wav").is_file()

        cfg = json.loads((md_etc / "motion_config.json").read_text(encoding="utf-8"))
        by_id = {m["id"]: m for m in cfg["mappings"]}

        # Both custom 9001 & 9002 exist as deterministic 1-to-1 IDs, and stock 901 is untouched!
        assert by_id[9001]["motions"] == ["9001/beni_9001_mexican_hat.mba"]
        assert by_id[9002]["motions"] == ["9002/beni_9002_disco.mba"]
        assert by_id[901]["motions"] == ["901/estop.mba"]

        # Pool 203 safety guard: only counter_safe=True mexican_hat enters 203 by default!
        assert by_id[203]["motions"] == ["9001/beni_9001_mexican_hat.mba"]
        assert by_id[203]["same_priority_preempt"] is False
        assert by_id[9001]["same_priority_preempt"] is False
        # Pool 101 allows floor-glide disco
        assert by_id[101]["motions"] == ["9002/beni_9002_disco.mba"]


def test_pin_safety_guard_and_stock_revert():
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        src = root / "src"
        dances_dir = root / "dances"
        etc_dir = root / "etc"
        md_etc = root / "md_etc"
        md_etc.mkdir()
        (md_etc / "motion_config.json").write_text(json.dumps(_stock_motion_config()), encoding="utf-8")

        b1 = _create_bundle(src, slug="mexican_hat", motion_id=9001, counter_safe=True, floor_radius_m=0.0, pools=["203"])
        b2 = _create_bundle(src, slug="disco", motion_id=9002, counter_safe=False, floor_radius_m=0.16, pools=[])
        for bdir in (b1, b2):
            args = type("A", (), {"bundle_dir": str(bdir), "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": True, "no_restart": True})()
            assert mod.cmd_install(args) == 0

        # Pinning floor-only dance to 203 WITHOUT --allow-floor MUST be rejected!
        a_reject = type("A", (), {"pool_id": "203", "target": "disco", "allow_floor": False, "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": False, "no_restart": True})()
        assert mod.cmd_pin(a_reject) == 2

        # With --allow-floor it succeeds cleanly
        a_ok = type("A", (), {"pool_id": "203", "target": "disco", "allow_floor": True, "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": False, "no_restart": True})()
        assert mod.cmd_pin(a_ok) == 0
        cfg = json.loads((md_etc / "motion_config.json").read_text(encoding="utf-8"))
        by_id = {m["id"]: m for m in cfg["mappings"]}
        assert by_id[203]["motions"] == ["9002/beni_9002_disco.mba"]

        # Pinning 'all' with --allow-floor puts both in 203
        a_all = type("A", (), {"pool_id": "203", "target": "all", "allow_floor": True, "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": False, "no_restart": True})()
        assert mod.cmd_pin(a_all) == 0
        cfg = json.loads((md_etc / "motion_config.json").read_text(encoding="utf-8"))
        by_id = {m["id"]: m for m in cfg["mappings"]}
        assert by_id[203]["motions"] == ["9001/beni_9001_mexican_hat.mba", "9002/beni_9002_disco.mba"]

        # Reverting 203 to stock restores original stock_press.mba
        a_stock = type("A", (), {"pool_id": "203", "target": "stock", "allow_floor": False, "dances_dir": dances_dir, "etc_dir": etc_dir, "md_etc_dir": md_etc, "no_sync": False, "no_restart": True})()
        assert mod.cmd_pin(a_stock) == 0
        cfg = json.loads((md_etc / "motion_config.json").read_text(encoding="utf-8"))
        by_id = {m["id"]: m for m in cfg["mappings"]}
        assert by_id[203]["motions"] == ["203/stock_press.mba"]


def test_rejects_reserved_stock_motion_ids():
    with tempfile.TemporaryDirectory() as td:
        root = Path(td)
        bdir = _create_bundle(root, slug="bad_id", motion_id=901, counter_safe=True, floor_radius_m=0.0)
        try:
            mod.load_dance_bundle(bdir)
            raise AssertionError("Expected ValueError for reserved motion_id=901")
        except ValueError as exc:
            assert "9000..9999" in str(exc)


def test_play_cmd_packet_layout():
    pkt = mod.build_motion_play_cmd_packet(seq=3, motion_id=9001, mono_ns=10, real_ns=20)
    assert len(pkt) == 64
    assert pkt[0:4] == b"\x01\x02\x01\x00"
    assert struct.unpack_from("<III", pkt, 4) == (0x0A, 3, 24)
    assert struct.unpack_from("<I", pkt, 44)[0] == 9001


def test_repo_dances_catalog_valid_and_no_wavs():
    dances_root = ROOT / "dances"
    assert dances_root.is_dir()
    # Copyright guard: never commit .wav files into dances/
    assert list(dances_root.rglob("*.wav")) == []
    bundles = mod.discover_bundles(dances_root, require_wav=False)
    assert len(bundles) == 8
    for b in bundles:
        warnings = mod.validate_mba_file(Path(b.bundle_dir) / b.mba, expected_wav=b.wav)
        assert warnings == [], (b.slug, warnings)
