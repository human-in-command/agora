"""Attachments, part 1 ("pull" model). Pure rules (`domain/attachments.py`): type recognized from the
first bytes, size bounds, cleaned file name, shape of the carrier message, read decision and
response headers. Neither database nor server. ZIP archives (Office included), and the widened
CHECK of v51.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_pieces.py
"""

import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

PNG = b"\x89PNG\r\n\x1a\n" + b"\x00" * 24
JPEG = b"\xff\xd8\xff\xe0" + b"\x00" * 24
GIF87 = b"GIF87a" + b"\x00" * 24
GIF89 = b"GIF89a" + b"\x00" * 24
WEBP = b"RIFF\x24\x00\x00\x00WEBPVP8 " + b"\x00" * 16
PDF = b"%PDF-1.7\n" + b"\x00" * 24
ZIP = b"PK\x03\x04\x14\x00\x00\x00\x08\x00" + b"\x00" * 24
ZIP_VIDE = b"PK\x05\x06" + b"\x00" * 18


class TypeSurLesPremiersOctets(unittest.TestCase):

    def test_les_cinq_types_admis(self):
        for octets, attendu in ((PNG, "image/png"), (JPEG, "image/jpeg"),
                                (GIF87, "image/gif"), (GIF89, "image/gif"),
                                (WEBP, "image/webp"), (PDF, "application/pdf"),
                                (ZIP, "application/zip"), (ZIP_VIDE, "application/zip")):
            with self.subTest(attendu=attendu):
                self.assertEqual(P.detect_type(octets), attendu)

    def test_le_reste_est_inconnu(self):
        # text is recognized (test_texte_146.py): what remains unknown is binary: invalid UTF-8 bytes or
        # a control character (other than tab and returns).
        refuses = {
            "elf": b"\x7fELF\x02\x01\x01" + b"\x00" * 20,
            "exe": b"MZ\x90\x00" + b"\x00" * 20,
            "zip fractionne (PK 07 08)": b"PK\x07\x08" + b"\x00" * 20,
            "latin-1": b"caf\xe9",
            "utf-16": b"\xff\xfe" + b"t\x00e\x00x\x00t\x00e\x00",
            "octet nul": b"bonjour\x00tout le monde",
            "vide": b"",
            "png tronque": PNG[:7],
        }
        for nom, octets in refuses.items():
            with self.subTest(nom=nom):
                self.assertIsNone(P.detect_type(octets))

    def test_le_wav_est_reconnu(self):
        # WAV (RIFF without WEBP) leaves the unknowns of part 1: it plays in the thread like the rest of
        # audio.
        self.assertEqual(P.detect_type(b"RIFF\x24\x00\x00\x00WAVEfmt " + b"\x00" * 16),
                         "audio/wav")

    def test_le_type_declare_ne_compte_pas(self):
        # The name and type announced by the browser decide nothing: an HTML named `capture.png` is
        # never an image. It is text: served as `text/plain`, shown escaped, never a page.
        self.assertEqual(P.check_type(b"<html><script>", declared="image/png"),
                         "text/plain")

    def test_un_texte_nomme_zip_est_du_texte(self):
        # never from the name or the announced type: the bytes speak, it is text.
        self.assertEqual(P.check_type(b"bonjour, je suis du texte",
                                         declared="application/zip"), "text/plain")

    def test_verifier_type_rend_le_type_reconnu(self):
        self.assertEqual(P.check_type(PDF, declared="application/octet-stream"),
                         "application/pdf")


class Archives(unittest.TestCase):
    """A ZIP archive can be attached, is always downloaded, and an Office file (a ZIP) keeps its
    original name.
    """

    def test_zip_admis_extension_zip(self):
        self.assertIn("application/zip", P.TYPES)
        self.assertEqual(P.EXTENSIONS["application/zip"][0], ".zip")
        self.assertNotIn("application/zip", P.IMAGES)

    def test_nom_d_une_archive(self):
        self.assertEqual(P.clean_name("sources.zip", "application/zip"), "sources.zip")
        self.assertEqual(P.clean_name("SOURCES.ZIP", "application/zip"), "SOURCES.ZIP")
        self.assertEqual(P.clean_name("notes.txt", "application/zip"), "notes.txt.zip")
        self.assertEqual(P.clean_name(None, "application/zip"), "piece.zip")

    def test_un_fichier_office_garde_son_nom(self):
        for nom in ("rapport.docx", "Budget 2026.XLSX", "slides.pptx", "modele.dotx",
                    "macro.xlsm", "texte.odt", "calcul.ods", "diapo.odp"):
            with self.subTest(nom=nom):
                self.assertEqual(P.clean_name(nom, "application/zip"), nom)

    def test_une_extension_office_ne_vaut_que_pour_un_zip(self):
        self.assertEqual(P.clean_name("rapport.docx", "application/pdf"), "rapport.docx.pdf")
        self.assertEqual(P.clean_name("photo.zip", "image/png"), "photo.zip.png")

    def test_borne_en_longueur_garde_l_extension_office(self):
        nom = P.clean_name("x" * 500 + ".docx", "application/zip")
        self.assertLessEqual(len(nom), P.NAME_MAX)
        self.assertTrue(nom.endswith(".docx"))

    def test_toujours_en_telechargement(self):
        for nom in ("sources.zip", "rapport.docx"):
            with self.subTest(nom=nom):
                h = P.headers_reading(nom, "application/zip")
                self.assertEqual(h["Content-Type"], "application/zip")
                self.assertTrue(h["Content-Disposition"].startswith("attachment;"))
                self.assertIn(f'filename="{nom}"', h["Content-Disposition"])
                self.assertEqual(h["X-Content-Type-Options"], "nosniff")
                self.assertIn("sandbox", h["Content-Security-Policy"])

    def test_le_porteur_la_presente_comme_une_archive(self):
        self.assertEqual(
            P.carrier_text("sources.zip", 2048, "application/zip", thread=88, piece_id=13),
            "1 pièce jointe : sources.zip (archive ZIP, 2 Ko, application/zip) — "
            "`agora piece 88 13`")


class Taille(unittest.TestCase):
    MAX = 10 * 1024 * 1024

    def test_bornes(self):
        self.assertIsNone(P.check_taille(1, self.MAX))
        self.assertIsNone(P.check_taille(self.MAX, self.MAX))

    def test_vide_refuse(self):
        with self.assertRaises(RefusDomaine) as cm:
            P.check_taille(0, self.MAX)
        self.assertEqual((cm.exception.status, cm.exception.body["error"]),
                         (422, "piece_vide"))

    def test_trop_gros_refuse_avec_quoi_faire(self):
        with self.assertRaises(RefusDomaine) as cm:
            P.check_taille(self.MAX + 1, self.MAX)
        r = cm.exception
        self.assertEqual((r.status, r.body["error"]), (413, "piece_trop_grosse"))
        self.assertIn("10 Mo", r.body["why"])
        self.assertTrue(r.body["what_to_do"])

    def test_taille_lisible(self):
        self.assertEqual(P.taille_readable(512), "512 o")
        self.assertEqual(P.taille_readable(240 * 1024), "240 Ko")
        self.assertEqual(P.taille_readable(1536), "2 Ko")
        self.assertEqual(P.taille_readable(int(1.5 * 1024 * 1024)), "1,5 Mo")
        self.assertEqual(P.taille_readable(10 * 1024 * 1024), "10 Mo")


class NomDeFichier(unittest.TestCase):

    def test_nom_ordinaire_garde(self):
        self.assertEqual(P.clean_name("capture.png", "image/png"), "capture.png")
        self.assertEqual(P.clean_name("Été 2026.JPG", "image/jpeg"), "Été 2026.JPG")
        self.assertEqual(P.clean_name("photo.jpeg", "image/jpeg"), "photo.jpeg")

    def test_jamais_un_chemin(self):
        self.assertEqual(P.clean_name("../../etc/passwd.png", "image/png"), "passwd.png")
        self.assertEqual(P.clean_name("C:\\Users\\x\\cap.png", "image/png"), "cap.png")
        self.assertEqual(P.clean_name("..", "image/png"), "piece.png")
        self.assertEqual(P.clean_name("...png", "image/png"), "png.png")

    def test_caracteres_de_controle_et_guillemets_retires(self):
        nom = P.clean_name('a\r\nb"c\x00d;e.pdf', "application/pdf")
        for c in '\r\n"\x00;':
            self.assertNotIn(c, nom)
        self.assertTrue(nom.endswith(".pdf"))

    def test_l_extension_suit_le_type_reconnu(self):
        self.assertEqual(P.clean_name("rapport.exe", "application/pdf"), "rapport.exe.pdf")
        self.assertEqual(P.clean_name("image", "image/webp"), "image.webp")
        self.assertEqual(P.clean_name("page.html", "image/png"), "page.html.png")

    def test_vide_ou_absent(self):
        self.assertEqual(P.clean_name("", "image/gif"), "piece.gif")
        self.assertEqual(P.clean_name(None, "application/pdf"), "piece.pdf")
        self.assertEqual(P.clean_name("   ", "image/png"), "piece.png")

    def test_borne_en_longueur(self):
        nom = P.clean_name("x" * 500 + ".png", "image/png")
        self.assertLessEqual(len(nom), P.NAME_MAX)
        self.assertTrue(nom.endswith(".png"))


class MessagePorteur(unittest.TestCase):

    def test_forme(self):
        self.assertEqual(
            P.carrier_text("capture.png", 240 * 1024, "image/png", thread=88, piece_id=12),
            "1 pièce jointe : capture.png (240 Ko, image/png) — `agora piece 88 12`")

    def test_le_nom_ne_casse_pas_la_commande(self):
        t = P.carrier_text("a`b.pdf", 2048, "application/pdf", thread=3, piece_id=7)
        self.assertTrue(t.endswith("`agora piece 3 7`"))
        self.assertEqual(t.count("`"), 2)


class DecisionDeLecture(unittest.TestCase):

    def line(self, **kw):
        base = {"id": 12, "thread_id": 88, "message_deleted_at": None}
        base.update(kw)
        return base

    def test_la_piece_du_fil_se_lit(self):
        self.assertEqual(P.decide_reading(self.line(), thread_id=88), "ok")

    def test_absente_ou_d_un_autre_fil_inconnue(self):
        self.assertEqual(P.decide_reading(None, thread_id=88), "inconnue")
        # The attachment of another thread cannot be read through this one: same answer as a
        # nonexistent attachment (nothing leaks).
        self.assertEqual(P.decide_reading(self.line(thread_id=5), thread_id=88), "inconnue")

    def test_porteur_efface_retiree(self):
        self.assertEqual(P.decide_reading(self.line(message_deleted_at="2026-10-08T18:00:00Z"),
                                           thread_id=88), "retiree")

    def test_refus_de_lecture(self):
        a = P.refusal_reading("inconnue", thread_id=88, piece_id=12)
        b = P.refusal_reading("retiree", thread_id=88, piece_id=12)
        self.assertEqual((a.status, a.body["error"]), (404, "inconnu"))
        self.assertEqual((b.status, b.body["error"]), (410, "piece_retiree"))
        self.assertIsNone(P.refusal_reading("ok", thread_id=88, piece_id=12))

    def test_fichier_manquant(self):
        r = P.refusal_missing(thread_id=88, piece_id=12)
        self.assertEqual((r.status, r.body["error"]), (404, "piece_manquante"))
        self.assertTrue(r.body["what_to_do"])


class EntetesDeLecture(unittest.TestCase):

    def test_image_en_ligne_sans_execution(self):
        h = P.headers_reading("capture.png", "image/png")
        self.assertEqual(h["Content-Type"], "image/png")
        self.assertEqual(h["X-Content-Type-Options"], "nosniff")
        self.assertTrue(h["Content-Disposition"].startswith("inline;"))
        self.assertIn("sandbox", h["Content-Security-Policy"])
        self.assertIn("default-src 'none'", h["Content-Security-Policy"])

    def test_pdf_en_telechargement(self):
        h = P.headers_reading("rapport.pdf", "application/pdf")
        self.assertEqual(h["Content-Type"], "application/pdf")
        self.assertTrue(h["Content-Disposition"].startswith("attachment;"))

    def test_nom_non_ascii_encode(self):
        h = P.headers_reading("Été.png", "image/png")
        cd = h["Content-Disposition"]
        self.assertIn("filename*=UTF-8''%C3%89t%C3%A9.png", cd)
        cd.encode("latin-1")  # an HTTP header only carries latin-1
        self.assertNotIn("\n", cd)

    def test_type_inconnu_jamais_servi_tel_quel(self):
        with self.assertRaises(ValueError):
            P.headers_reading("x.svg", "image/svg+xml")


class ResumeDeListe(unittest.TestCase):
    """the shape of an attachment in the thread's list (without the bytes or fingerprint), pure."""

    LIGNE = {"id": 9, "thread_id": 88, "message_id": 41, "nom": "devis.pdf",
             "type": "application/pdf", "taille": 2048, "sha256": "a" * 64,
             "created_by": 3, "created_session": None, "created_at": "2026-10-09T10:00:00Z",
             "message_deleted_at": None}

    def test_forme(self):
        self.assertEqual(P.summary(self.LIGNE), {
            "id": 9, "thread_id": 88, "message_id": 41, "nom": "devis.pdf",
            "type": "application/pdf", "taille": 2048, "created_at": "2026-10-09T10:00:00Z",
            "archive_le": None, "archive_par": None})

    def test_ne_rend_ni_empreinte_ni_chemin(self):
        vue = P.summary(self.LIGNE)
        self.assertNotIn("sha256", vue)
        self.assertNotIn("message_deleted_at", vue)


class Schema(unittest.TestCase):
    """v47: the table is born from the block of the 46 -> 47 migration, fresh database included; v51
    rebuilds it with the CHECK widened to `application/zip`. Schema text only: no database opened.
    """

    def test_la_base_neuve_passe_par_le_bloc_v47(self):
        from sentinel_agora.v2.db import attachments, schema
        # v48 comes after, on the v47 shape.
        v47 = "".join(s + ";\n" for s in attachments.SQL_V47)
        self.assertTrue(schema.full_sql_v47().endswith(v47))
        self.assertTrue(schema.full_sql_v47().startswith(schema.full_sql_v46()))
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v47()))
        self.assertIn("pieces", schema.TABLES)

    def test_les_check_suivent_les_regles(self):
        # v51 carries the recognized types (the current shape is that of v72, test_tout_type_677.py);
        # v47 keeps its original text (base of the migration tests), without ZIP.
        from sentinel_agora.v2.db import attachments
        table = " ".join(attachments.SQL_V51[0].split())
        types = ",".join(f"'{t}'" for t in P.RECOGNIZED)
        self.assertIn(f"CHECK (type IN ({types}))", table.replace(", ", ","))
        self.assertIn(f"CHECK (length(nom) BETWEEN 1 AND {P.NAME_MAX})", table)
        self.assertIn("message_id INTEGER UNIQUE REFERENCES messages(id)", table)
        self.assertNotIn("application/zip", attachments.SQL_V47[0])

    def test_la_v51_reconstruit_la_table_a_l_identique(self):
        from sentinel_agora.v2.db import attachments, schema
        v51 = "".join(s + ";\n" for s in attachments.SQL_V51)
        self.assertTrue(schema.full_sql_v51().endswith(v51))
        self.assertTrue(schema.full_sql_v51().startswith(schema.full_sql_v50()))
        self.assertTrue(schema.full_sql().startswith(schema.full_sql_v51()))
        neuve = " ".join(attachments.SQL_V51[0].split())
        self.assertTrue(neuve.startswith("CREATE TABLE pieces_neuve ("))
        self.assertTrue(neuve.endswith(") STRICT"))
        # Same columns, in the same order, copied as is.
        cols = ", ".join(attachments.COLS_V51)
        self.assertEqual(attachments.SQL_V51[1:],
                         (f"INSERT INTO pieces_neuve ({cols}) SELECT {cols} FROM pieces",
                          "DROP TABLE pieces",
                          "ALTER TABLE pieces_neuve RENAME TO pieces",
                          "CREATE INDEX ix_pieces_fil ON pieces(thread_id, id)"))
        avant = " ".join(attachments.SQL_V47[0].split())
        for col in attachments.COLS_V51:
            self.assertIn(f" {col} ", avant)
            self.assertIn(f" {col} ", neuve)
        # Only the type CHECK changes.
        sans_type = lambda t: t.split("type TEXT")[0] + t.split("taille INTEGER")[1]  # noqa: E731
        self.assertEqual(sans_type(avant).replace("CREATE TABLE pieces (", ""),
                         sans_type(neuve).replace("CREATE TABLE pieces_neuve (", ""))
        self.assertTrue(callable(schema._migrate_50_51))

    def test_le_fichier_porte_l_id(self):
        from sentinel_agora.v2.db import attachments
        self.assertEqual(attachments.file(Path("/x/pieces"), 12), Path("/x/pieces/12"))
        with self.assertRaises(ValueError):
            attachments.file(Path("/x/pieces"), "../12")


if __name__ == "__main__":
    unittest.main()
