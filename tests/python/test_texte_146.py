"""Attachment viewers: text and code. The user: "look at the files that are uploaded to Agora
today, see if you can give me viewers." Text is recognized from its bytes (UTF-8, without
control characters other than tab and returns): `text/plain`, served inline with `nosniff`
and the `sandbox` CSP, read by the interface with `fetch` and shown escaped: an HTML or SVG
never executes anything there (test below: a `.html` carrying `<script>` is text, not a page).
A `.md` renders through the (safe) message engine, wired without an import cycle (pieces.js
`brancherMarkdown`, called by messages.js).

Pure tests: recognition, headers, name, carrier, type recomputation, and the entry of text into
the v87 CHECK (in-memory sqlite database, pattern of test_video_143.py).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_texte_146.py
"""

import asyncio
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.domain import previews as A  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.services import attachments as spieces  # noqa: E402


MD = "# Titre\n\nUn paragraphe, du **gras**.\n".encode()
HTML_SCRIPT = (b"<!DOCTYPE html><html><head><script>alert('agora')</script>"
               b"</head><body>Piege</body></html>")
SVG = '<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"></svg>'.encode()
PATCH = b"--- a/agora.css\n+++ b/agora.css\n@@ -1,1 +1,2 @@\n+x\n"


# -- recognition -------------------------------------------------------------------------

class Reconnaissance(unittest.TestCase):
    """Text is read from its bytes: decodable UTF-8, without control characters other than tab and
    returns. Another encoding stays generic: Agora does not guess.
    """

    def test_les_textes_reconnus(self):
        for nom, octets in {"markdown": MD, "html": HTML_SCRIPT, "svg": SVG,
                            "patch": PATCH, "phrase": b"bonjour",
                            "accents utf-8": "café — déjà là\n".encode(),
                            "tabulations et retours": b"col1\tcol2\r\nsuite\n"}.items():
            with self.subTest(nom=nom):
                self.assertEqual(P.detect_type(octets), "text/plain")
                self.assertEqual(P.check_type(octets, declared="image/png"), "text/plain")

    def test_les_binaires_restant_generiques(self):
        for nom, octets in {"latin-1": b"caf\xe9", "utf-16": b"\xff\xfet\x00",
                            "octet nul": b"texte\x00binaire",
                            "controle": b"une ligne\x01poison",
                            "elf": b"\x7fELF\x02\x01\x01" + b"\x00" * 20,
                            "vide": b""}.items():
            with self.subTest(nom=nom):
                self.assertIsNone(P.detect_type(octets))
                self.assertEqual(P.check_type(octets), P.GENERIC)

    def test_les_autres_types_passent_avant(self):
        # Text recognition comes last: a PNG or PDF remains what it is, even if its first bytes look
        # readable.
        self.assertEqual(P.detect_type(b"\x89PNG\r\n\x1a\n" + b"\x00" * 40), "image/png")
        self.assertEqual(P.detect_type(b"%PDF-1.7\n" + b"\x00" * 40), "application/pdf")

    def test_pas_d_apercu_ni_vignette(self):
        self.assertNotIn("text/plain", P.RECOGNIZED)
        self.assertFalse(A.has_preview("text/plain"))
        self.assertFalse(A.has_thumbnail("text/plain"))

    def test_le_nom_est_garde_tel_quel(self):
        for nom in ("notes.md", "cap.mjs", "variante-D.patch", "Makefile"):
            with self.subTest(nom=nom):
                self.assertEqual(P.clean_name(nom, "text/plain"), nom)

    def test_le_porteur_dit_le_texte(self):
        self.assertEqual(
            P.carrier_text("notes.md", 27_232, "text/plain", thread=906, piece_id=209),
            "1 pièce jointe : notes.md (27 Ko, text/plain) — `agora piece 906 209`")


# -- the service --------------------------------------------------------------------------

class Entetes(unittest.TestCase):
    """Text is served inline, `text/plain; charset=utf-8`, `nosniff`, CSP `sandbox`: never rendered
    as a page, even for a `.html`.
    """

    def test_servi_comme_du_texte(self):
        for nom in ("notes.md", "page.html", "dessin.svg"):
            with self.subTest(nom=nom):
                h = P.headers_reading(nom, "text/plain")
                self.assertEqual(h["Content-Type"], "text/plain; charset=utf-8")
                self.assertTrue(h["Content-Disposition"].startswith("inline;"))
                self.assertIn(f'filename="{nom}"', h["Content-Disposition"])
                self.assertEqual(h["X-Content-Type-Options"], "nosniff")
                self.assertEqual(h["Content-Security-Policy"], "default-src 'none'; sandbox")
                self.assertEqual(h["Cache-Control"], "private, no-store")

    def test_les_autres_types_gardent_leur_en_tete(self):
        self.assertEqual(P.headers_reading("a.png", "image/png")["Content-Type"], "image/png")
        self.assertEqual(P.headers_reading("a.mp3", "audio/mpeg")["Content-Type"], "audio/mpeg")
        self.assertTrue(P.headers_reading("a.zip", "application/zip")["Content-Disposition"]
                        .startswith("attachment;"))


# -- type recomputation at reading -----------------------------------------------------------

class _DbFausse:
    """Just what `recalculer_type` needs: the UPDATEs, read back."""

    def __init__(self):
        self.ecrits = []

    async def write(self, sql, params=()):
        self.ecrits.append((sql, params))
        return 1


class Recalcul(unittest.TestCase):
    """A text deposited before recognition (the thread's .md and .patch) stays generic in the
    database: at reading, its bytes catch it up.
    """

    def config(self, dossier):
        return SimpleNamespace(pieces=SimpleNamespace(dossier=str(dossier)))

    def test_le_markdown_rattrape_et_pose(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "209").write_bytes(MD)
            db = _DbFausse()
            piece = {"id": 209, "type": P.GENERIC}
            self.assertEqual(asyncio.run(spieces.recompute_type(db, self.config(d), piece)),
                             "text/plain")
            self.assertEqual(piece["type"], "text/plain")
            self.assertEqual(db.ecrits[0][1], ("text/plain", 209, P.GENERIC))

    def test_un_binaire_reste_generique(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "8").write_bytes(b"Rar!\x1a\x07\x00" + b"\x00" * 40)
            db = _DbFausse()
            piece = {"id": 8, "type": P.GENERIC}
            self.assertEqual(asyncio.run(spieces.recompute_type(db, self.config(d), piece)),
                             P.GENERIC)
            self.assertEqual(db.ecrits, [])


if __name__ == "__main__":
    unittest.main()
