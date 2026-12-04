"""Pure tests of the PNG sketch extraction and the carrier message."""

from __future__ import annotations

import io
import json
import struct
import unittest
import zlib

from sentinel_agora.v2.domain import sketch as C
from sentinel_agora.v2.domain import attachments as P


def _chunk(genre: bytes, data: bytes) -> bytes:
    crc = zlib.crc32(genre + data) & 0xFFFFFFFF
    return struct.pack(">I4s", len(data), genre) + data + struct.pack(">I", crc)


def _png_factice(scene: dict | None = None, *, compresse: bool = False) -> bytes:
    ihdr = _chunk(b"IHDR", struct.pack(">IIBBBBB", 960, 540, 8, 6, 0, 0, 0))
    idat = _chunk(b"IDAT", b"\x78\x9c\x63\x00\x01\x00\x00\x05\x00\x01")
    extra = b""
    if scene is not None:
        brut = json.dumps(scene, ensure_ascii=False).encode("utf-8")
        if compresse:
            itxt = b"agora:croquis\x00\x01\x00\x00\x00" + zlib.compress(brut)
        else:
            itxt = b"agora:croquis\x00\x00\x00\x00\x00" + brut
        extra = _chunk(b"iTXt", itxt)
    iend = _chunk(b"IEND", b"")
    return C.SIGNATURE_PNG + ihdr + idat + extra + iend


class TestCroquisPng308(unittest.TestCase):
    def test_png_ordinaire_sans_croquis_rend_none(self):
        octets = _png_factice(None)
        self.assertIsNone(C.extract_png_scene_stream(io.BytesIO(octets)))
        self.assertEqual(C.sketch_carrier_lines(None), [])

    def test_extraction_itxt_utf8_et_synthese_spatiale(self):
        scene = {
            "v": 1,
            "toile": [960, 540],
            "fond": "grille",
            "objets": [
                {"t": "boite", "ton": "blanc", "x": 60, "y": 360, "w": 160, "h": 110, "texte": "Défausse"},
                {"t": "boite", "ton": "violet", "x": 680, "y": 360, "w": 190, "h": 110, "texte": "Pioche (×24)"},
                {"t": "fleche", "ton": "violet", "x1": 675, "y1": 415, "x2": 480, "y2": 415},
                {"t": "texte", "ton": "vert", "x": 460, "y": 490, "texte": "Main en arc"},
                {"t": "trait", "ton": "corail", "pts": [[720, 60], [820, 130]]},
            ],
        }
        lu = C.extract_png_scene_stream(io.BytesIO(_png_factice(scene)))
        self.assertEqual(lu, scene)

        # Also supported with zlib-compressed iTXt
        self.assertEqual(C.extract_png_scene_stream(io.BytesIO(_png_factice(scene, compresse=True))),
                         scene)

        lignes = C.sketch_carrier_lines(lu)
        self.assertTrue(all(l.startswith("  [croquis] ") for l in lignes))
        texte = "\n".join(lignes)
        self.assertIn("Toile 960×540 — 2 cadres, 1 flèche, 1 texte, 1 trait libre :", texte)
        self.assertIn("Cadre « Défausse » [bas-gauche,", texte)
        self.assertIn("Cadre violet « Pioche (×24) » [bas-droite,", texte)
        self.assertIn("Flèche violette : « Pioche (×24) » ──▶ [bas-centre]", texte)
        self.assertIn("Texte vert « Main en arc » [bas-centre,", texte)

        porteur = P.carrier_text(
            "croquis-2026-11-22-094500.png", 34 * 1024, "image/png",
            thread=2517, piece_id=2215, sketch_lines=lignes,
        )
        self.assertTrue(porteur.startswith(
            "1 pièce jointe : croquis-2026-11-22-094500.png (34 Ko, image/png) — `agora piece 2517 2215`\n  [croquis] "
        ))

    def test_crc_invalide_est_ignore_sans_exception(self):
        png = bytearray(_png_factice({"v": 1, "toile": [960, 540], "objets": [{"t": "texte", "x": 10, "y": 20, "texte": "x"}]}))
        # Alters the last byte of the CRC of the iTXt chunk (12 bytes before IEND)
        png[-13] ^= 0xFF
        self.assertIsNone(C.extract_png_scene_stream(io.BytesIO(bytes(png))))


if __name__ == "__main__":
    unittest.main()
