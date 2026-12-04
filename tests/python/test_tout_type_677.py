"""An attachment of any type. Pure rules, neither database nor server: what is recognized (image,
PDF, ZIP) keeps its rendering; any other file becomes a **generic file**
(`application/octet-stream`), kept under its name, always downloaded, never opened in the page
(the content secret guard is removed). v72 widens the CHECK of `pieces.type`.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_tout_type_677.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import previews as A  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402

PNG = b"\x89PNG\r\n\x1a\n" + b"\x00" * 24
PDF = b"%PDF-1.7\n" + b"\x00" * 24
ZIP = b"PK\x03\x04\x14\x00\x00\x00\x08\x00" + b"\x00" * 24


class ToutTypeAdmis(unittest.TestCase):

    def test_le_generique_est_un_type_de_la_table(self):
        self.assertEqual(P.GENERIC, "application/octet-stream")
        self.assertIn(P.GENERIC, P.TYPES)
        self.assertNotIn(P.GENERIC, P.IMAGES)
        self.assertNotIn(P.GENERIC, P.RECOGNIZED)

    def test_le_reconnu_garde_son_type(self):
        for octets, attendu in ((PNG, "image/png"), (PDF, "application/pdf"),
                                (ZIP, "application/zip")):
            with self.subTest(attendu=attendu):
                self.assertEqual(P.check_type(octets), attendu)

    def test_tout_le_reste_devient_generique(self):
        # text is recognized from its bytes (test_texte_146.py); what remains generic is binary.
        for nom, octets in {
            "elf": b"\x7fELF\x02\x01\x01" + b"\x00" * 20,
            "gzip": b"\x1f\x8b\x08\x00" + b"\x00" * 20,
        }.items():
            with self.subTest(nom=nom):
                self.assertIsNone(P.detect_type(octets))
                self.assertEqual(P.check_type(octets, declared="image/png"), P.GENERIC)

    def test_le_texte_est_reconnu_meme_annonce_autre_chose(self):
        # markdown, HTML, SVG, a lost PK: UTF-8 without a control byte is text; the announcement never
        # promotes.
        for nom, octets in {
            "markdown": b"# Titre\n\nUn paragraphe.\n",
            "texte": b"bonjour",
            "svg": b"<svg onload=alert(1)>",
            "html": b"<!DOCTYPE html><html><script>",
            "PK seul": b"PK",
        }.items():
            with self.subTest(nom=nom):
                self.assertEqual(P.detect_type(octets), "text/plain")
                self.assertEqual(P.check_type(octets, declared="image/png"), "text/plain")

    def test_le_type_annonce_ne_promeut_jamais(self):
        # An HTML announcing `image/png` is never an image: it is text, shown escaped, never a page.
        self.assertEqual(P.check_type(b"<html>", declared="image/png"), "text/plain")


class NomDuGenerique(unittest.TestCase):

    def test_le_nom_d_origine_est_garde_sans_extension_ajoutee(self):
        for nom in ("notes.md", "journal.txt", "Makefile", "archive.tar.gz", "plan.svg"):
            with self.subTest(nom=nom):
                self.assertEqual(P.clean_name(nom, P.GENERIC), nom)

    def test_jamais_un_chemin_ni_un_point_en_tete(self):
        self.assertEqual(P.clean_name("../../etc/passwd", P.GENERIC), "passwd")
        self.assertEqual(P.clean_name(".env", P.GENERIC), "env")

    def test_vide_ou_absent(self):
        self.assertEqual(P.clean_name(None, P.GENERIC), P.NAME_DEFAULT)
        self.assertEqual(P.clean_name("  ", P.GENERIC), P.NAME_DEFAULT)

    def test_borne_en_longueur_garde_l_extension(self):
        nom = P.clean_name("x" * 500 + ".md", P.GENERIC)
        self.assertLessEqual(len(nom), P.NAME_MAX)
        self.assertTrue(nom.endswith(".md"))
        sans = P.clean_name("y" * 500, P.GENERIC)
        self.assertEqual(len(sans), P.NAME_MAX)


class LectureDuGenerique(unittest.TestCase):

    def test_toujours_telecharge_jamais_execute(self):
        h = P.headers_reading("page.html", P.GENERIC)
        self.assertEqual(h["Content-Type"], "application/octet-stream")
        self.assertTrue(h["Content-Disposition"].startswith("attachment;"))
        self.assertEqual(h["X-Content-Type-Options"], "nosniff")
        self.assertEqual(h["Content-Security-Policy"], "default-src 'none'; sandbox")

    def test_le_porteur_dit_le_type(self):
        self.assertEqual(
            P.carrier_text("notes.md", 2048, P.GENERIC, thread=88, piece_id=14),
            "1 pièce jointe : notes.md (2 Ko, application/octet-stream) — `agora piece 88 14`")


class ApercuDuGenerique(unittest.TestCase):

    def test_ni_apercu_ni_vignette(self):
        self.assertFalse(A.has_preview(P.GENERIC))
        self.assertFalse(A.has_thumbnail(P.GENERIC))
        for t in ("image/png", "application/pdf", "application/zip"):
            self.assertTrue(A.has_preview(t), t)

    def test_indisponible_sans_rien_lire(self):
        meta = A.meta_without_preview()
        self.assertEqual(meta["etat"], A.UNAVAILABLE)
        self.assertEqual(meta["raison"], "sans_apercu")
        self.assertIn("sans_apercu", A.FINAL_ONES)
        self.assertTrue(A.to_keep(meta))
        self.assertTrue(A.valid(meta))


class SchemaV72(unittest.TestCase):
    """v72 rebuilds `pieces` with generic in the type CHECK; schema text only, no database opened.
    The current shape of the CHECK is that of v85 (video: test_video_143.py).
    """

    def test_le_check_suit_les_types(self):
        from sentinel_agora.v2.db import attachments
        table = " ".join(attachments.SQL_V72_COPY[0].split()).replace(", ", ",")
        # The types of the time (generic was entering, video did not exist yet): v72 keeps its original
        # text.
        types = ",".join(f"'{t}'" for t in ("image/png", "image/jpeg", "image/gif",
                                            "image/webp", "application/pdf",
                                            "application/zip",
                                            "application/octet-stream"))
        self.assertIn(f"CHECK (type IN ({types}))", table)
        self.assertTrue(table.startswith("CREATE TABLE pieces_v72 ("))
        self.assertTrue(table.endswith(") STRICT"))
        # Same columns as v65 (archives included), copied.
        for col in attachments.COLS_V72:
            self.assertIn(f" {col} ", f" {table} ".replace("(", " ").replace(",", " "))
        self.assertEqual(attachments.COLS_V72[-2:], ("archive_le", "archive_par"))

    def test_la_base_neuve_finit_par_la_v72(self):
        from sentinel_agora.v2.db import attachments, schema
        v72 = "".join(s + ";\n" for s in attachments.SQL_V72)
        # v73 follows (breadcrumbs and reactions after pieces).
        self.assertIn(v72, schema.full_sql())
        self.assertEqual(schema.VERSION, 100)  # v75; v76; v77; v78; v79; v80; v81 (for whom); v85 (creator_absent); v86 (the attached video); v87 (the attached audio and text); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)
        self.assertTrue(callable(schema._migrate_71_72))


if __name__ == "__main__":
    unittest.main()
