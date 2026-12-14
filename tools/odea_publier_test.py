#!/usr/bin/env python3
"""Unit tests for tools/odea-publier (machines allowlist, legacy manifest support, signed header)."""
from __future__ import annotations

import importlib.machinery
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path

PUBLIER_PATH = Path(__file__).resolve().parent / "odea-publier"
LOADER = importlib.machinery.SourceFileLoader("odea_publier", str(PUBLIER_PATH))
SPEC = importlib.util.spec_from_loader("odea_publier", LOADER)
assert SPEC is not None
pub = importlib.util.module_from_spec(SPEC)
LOADER.exec_module(pub)


def sample_manifest(version: str = "0.4.0", prefix: str = "odea", machines=None) -> dict:
    m = {
        "format": 1,
        "version": version,
        "publie_le": "2026-12-14T22:00:00Z",
        "cle": "0123456789abcdef",
        "cibles": {
            "linux-amd64": {
                "fichier": f"{prefix}-linux-amd64",
                "sha256": "a" * 64,
                "taille": 12345,
                "signature": "c2ln",
            }
        },
    }
    if machines is not None:
        m["machines"] = machines
    return m


class OdeaPublierTest(unittest.TestCase):
    def test_signed_header_stays_agora_poste(self) -> None:
        self.assertEqual(pub.SIGNED_HEADER, "agora-poste")
        self.assertEqual(
            pub.signed_message("0.4.0", "linux-amd64", "a" * 64),
            b"agora-poste\n0.4.0\nlinux-amd64\n" + b"a" * 64 + b"\n",
        )

    def test_validate_manifest_accepts_odea_and_legacy_agora_filenames(self) -> None:
        pub.validate_manifest(sample_manifest("0.4.0", prefix="odea"))
        pub.validate_manifest(sample_manifest("0.1.447", prefix="agora"))
        with self.assertRaises(pub.InvalidManifest):
            pub.validate_manifest(sample_manifest("0.4.0", prefix="other"))

    def test_machines_subcommand_updates_only_served_manifest(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            dest = Path(td)
            vdir = dest / "0.4.0"
            vdir.mkdir()
            archived = sample_manifest("0.4.0", machines=["host-a"])
            (vdir / "manifeste.json").write_text(json.dumps(archived), encoding="utf-8")
            (dest / "manifeste.json").write_text(json.dumps(archived), encoding="utf-8")

            before, after = pub.set_machines_version(dest, "0.4.0", ["host-a", "host-b", "host-a"])
            self.assertEqual(before, ["host-a"])
            self.assertEqual(after, ["host-a", "host-b"])

            served = json.loads((dest / "manifeste.json").read_text(encoding="utf-8"))
            self.assertEqual(served["machines"], ["host-a", "host-b"])
            self.assertEqual(served["cibles"], archived["cibles"])

            # Archived version manifest remains immutable
            still_archived = json.loads((vdir / "manifeste.json").read_text(encoding="utf-8"))
            self.assertEqual(still_archived["machines"], ["host-a"])

            # Opening removes machines cleanly
            self.assertEqual(pub.ouvrir_version(dest, "0.4.0"), "ouverte")
            opened = json.loads((dest / "manifeste.json").read_text(encoding="utf-8"))
            self.assertNotIn("machines", opened)

    def test_machines_rejects_wrong_version_empty_or_invalid_name(self) -> None:
        with tempfile.TemporaryDirectory() as td:
            dest = Path(td)
            vdir = dest / "0.4.0"
            vdir.mkdir()
            (vdir / "manifeste.json").write_text(json.dumps(sample_manifest("0.4.0")), encoding="utf-8")
            (dest / "manifeste.json").write_text(json.dumps(sample_manifest("0.4.0")), encoding="utf-8")

            with self.assertRaises(pub.Refus):
                pub.set_machines_version(dest, "0.4.0", ["", "  "])
            with self.assertRaises(pub.Refus):
                pub.set_machines_version(dest, "0.4.0", ["Bad_Name"])
            with self.assertRaises(pub.Refus):
                pub.set_machines_version(dest, "0.4.1", ["host-a"])


if __name__ == "__main__":
    unittest.main()
