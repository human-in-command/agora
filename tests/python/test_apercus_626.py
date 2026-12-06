"""Attachment previews: thumbnails of images and PDF pages, page count, list of a ZIP archive
read from its index. Pure rules (`domain/previews.py`) on files built in memory; then,
without database or server, rendering in a subprocess (`preview_rendering.py`, when poppler or
Pillow are there) and its timeout, and the service cache.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_apercus_626.py
"""

import io
import struct
import sys
import unittest
import zipfile
import zlib
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import config as C  # noqa: E402
from sentinel_agora.v2.domain import previews as A  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402

CFG = C.PreviewsConfig()

try:
    import PIL  # noqa: F401
    AVEC_PILLOW = True
except ImportError:
    AVEC_PILLOW = False


# -- builders ----------------------------------------------------------------------

def _bloc(genre: bytes, donnees: bytes) -> bytes:
    return (struct.pack(">I", len(donnees)) + genre + donnees
            + struct.pack(">I", zlib.crc32(genre + donnees) & 0xFFFFFFFF))


def png(w: int, h: int, *, anime: bool = False, alpha: bool = False) -> bytes:
    canaux = 4 if alpha else 3
    lignes = b"".join(b"\x00" + bytes([(x * 7) % 256 for x in range(w * canaux)])
                      for _ in range(h))
    ihdr = struct.pack(">IIBBBBB", w, h, 8, 6 if alpha else 2, 0, 0, 0)
    actl = _bloc(b"acTL", struct.pack(">II", 1, 0)) if anime else b""
    return (b"\x89PNG\r\n\x1a\n" + _bloc(b"IHDR", ihdr) + actl
            + _bloc(b"IDAT", zlib.compress(lignes)) + _bloc(b"IEND", b""))


def entete_png(w: int, h: int) -> bytes:
    """A header alone (the body is never read for the dimensions)."""
    return b"\x89PNG\r\n\x1a\n" + _bloc(b"IHDR", struct.pack(">IIBBBBB", w, h, 8, 2, 0, 0, 0))


def gif(w: int, h: int, anime: bool = False) -> bytes:
    return b"GIF89a" + struct.pack("<HH", w, h) + b"\x00\x00\x00" + \
        (b"!\xff\x0bNETSCAPE2.0\x03\x01\x00\x00\x00" if anime else b"") + b";"


def webp(genre: str, w: int, h: int, anime: bool = False) -> bytes:
    if genre == "VP8X":
        corps = bytes([0x02 if anime else 0]) + b"\x00" * 3 + \
            (w - 1).to_bytes(3, "little") + (h - 1).to_bytes(3, "little")
    elif genre == "VP8L":
        corps = b"\x2f" + ((w - 1) | ((h - 1) << 14)).to_bytes(4, "little")
    else:
        corps = b"\x00\x00\x00\x9d\x01\x2a" + struct.pack("<HH", w, h)
    bloc = genre.encode() + struct.pack("<I", len(corps)) + corps
    return b"RIFF" + struct.pack("<I", 4 + len(bloc)) + b"WEBP" + bloc


def jpeg(w: int, h: int, exif: int = 2000) -> bytes:
    app1 = b"\xff\xe1" + struct.pack(">H", exif + 2) + b"Exif\x00\x00" + b"\x00" * (exif - 6)
    sof = b"\xff\xc0" + struct.pack(">HBHHB", 17, 8, h, w, 3) + b"\x01\x11\x00" * 3
    return b"\xff\xd8" + app1 + b"\xff\xdb\x00\x04\x00\x00" + sof + b"\xff\xda\x00\x02"


def zip_de(noms: dict, *, utf8: bool = True, commentaire: bytes = b"") -> bytes:
    b = io.BytesIO()
    with zipfile.ZipFile(b, "w", zipfile.ZIP_DEFLATED) as z:
        for nom, contenu in noms.items():
            z.writestr(nom, contenu)
        z.comment = commentaire
    return b.getvalue()


def lecteur(byte_count: bytes):
    return lambda debut, n: byte_count[debut:debut + n]


def index(byte_count: bytes, cfg=CFG) -> dict:
    return A.read_index_zip(lecteur(byte_count), len(byte_count), cfg)


# -- images --------------------------------------------------------------------------

class DimensionsLuesDansLEntete(unittest.TestCase):

    def test_chaque_format(self):
        cas = {
            "png": ("image/png", entete_png(1200, 800), (1200, 800, False)),
            "apng": ("image/png", png(4, 3, anime=True), (4, 3, True)),
            "gif": ("image/gif", gif(640, 480), (640, 480, False)),
            "gif anime": ("image/gif", gif(64, 48, anime=True), (64, 48, True)),
            "webp VP8": ("image/webp", webp("VP8 ", 300, 200), (300, 200, False)),
            "webp VP8L": ("image/webp", webp("VP8L", 1024, 768), (1024, 768, False)),
            "webp VP8X anime": ("image/webp", webp("VP8X", 4000, 3000, True), (4000, 3000, True)),
            "jpeg apres un EXIF": ("image/jpeg", jpeg(4032, 3024), (4032, 3024, False)),
        }
        for nom, (t, byte_count, attendu) in cas.items():
            with self.subTest(nom):
                self.assertEqual(A.dimensions_image(t, byte_count), attendu)

    def test_entete_illisible(self):
        for t, byte_count in (("image/png", b"\x89PNG\r\n\x1a\n"), ("image/jpeg", b"\xff\xd8\xff"),
                          ("image/jpeg", b"\xff\xd8garbage" * 10), ("image/webp", b"RIFF"),
                          ("image/gif", b"GIF89a"), ("application/pdf", b"%PDF-")):
            with self.subTest(t=t, byte_count=byte_count[:12]):
                self.assertIsNone(A.dimensions_image(t, byte_count))

    def test_dimensions_geantes_sans_vignette(self):
        """65,535 x 65,535 announced in 30 bytes: refused without decoding."""
        m = A.meta_image("image/png", entete_png(65535, 65535), CFG)
        self.assertEqual((m["etat"], m["raison"]), ("indisponible", "trop_grande"))
        self.assertEqual(m["image"]["largeur"], 65535)

    def test_plafond_propre_au_jpeg(self):
        """A JPEG is decoded reduced: 50 Mpx pass, not as PNG."""
        self.assertEqual(A.meta_image("image/jpeg", jpeg(10000, 5000), CFG)["etat"], "pret")
        self.assertEqual(A.meta_image("image/png", entete_png(10000, 5000), CFG)["etat"],
                         "indisponible")
        self.assertTrue(A.too_large("image/png", 0, 10, CFG))

    def test_meta_d_une_image(self):
        self.assertEqual(A.meta_image("image/png", entete_png(1200, 800), CFG),
                         {"v": A.VERSION_META, "etat": "pret",
                          "image": {"largeur": 1200, "hauteur": 800, "animee": False}})
        self.assertEqual(A.meta_image("image/png", b"\x89PNG", CFG)["raison"], "illisible")


# -- PDF -------------------------------------------------------------------------------

PDFINFO = """Title:           Rapport
Producer:        LibreOffice
Pages:           6
Encrypted:       no
Page size:       595.276 x 841.89 pts (A4)
"""


class SortieDePdfinfo(unittest.TestCase):

    def test_pages_et_format(self):
        self.assertEqual(A.meta_pdf(0, PDFINFO, ""),
                         {"v": A.VERSION_META, "etat": "pret",
                          "pdf": {"pages": 6, "format_pt": [595, 842]}})

    def test_les_echecs(self):
        cas = {
            "delai": ((None, "", ""), "delai_depasse"),
            "protege": ((1, "", "Command Line Error: Incorrect password\n"), "pdf_protege"),
            "poppler absent": ((3, "", ""), "rendu_absent"),
            "abime": ((1, "", "Syntax Error: Couldn't find trailer dictionary"), "illisible"),
            "zero page": ((0, "Pages: 0\n", ""), "illisible"),
            "code 0 sans pages": ((0, "Title: x\n", ""), "illisible"),
        }
        for nom, (args, raison) in cas.items():
            with self.subTest(nom):
                self.assertEqual(A.meta_pdf(*args), A.unavailable(raison))

    def test_format_illisible_reste_vide(self):
        m = A.meta_pdf(0, "Pages: 2\nPage size: abc x def pts\n", "")
        self.assertEqual(m["pdf"], {"pages": 2, "format_pt": None})


# -- ZIP -------------------------------------------------------------------------------

class IndexDUneArchive(unittest.TestCase):

    def test_liste_tailles_et_dossiers(self):
        z = zip_de({"salon/": b"", "salon/iperf-1900.json": b"x" * 1000,
                    "LISEZMOI.txt": b"bonjour"})
        m = index(z)
        self.assertEqual(m["etat"], "pret")
        self.assertEqual(m["zip"]["entrees"], 3)
        self.assertEqual(m["zip"]["taille_decompressee"], 1007)
        self.assertFalse(m["zip"]["tronquee"])
        self.assertEqual([(e["nom"], e["taille"], e["dossier"]) for e in m["zip"]["liste"]],
                         [("salon/", 0, True), ("salon/iperf-1900.json", 1000, False),
                          ("LISEZMOI.txt", 7, False)])

    def test_archive_vide_et_commentaire(self):
        self.assertEqual(index(zip_de({}))["zip"],
                         {"entrees": 0, "taille_decompressee": 0, "tronquee": False,
                          "liste": []})
        m = index(zip_de({"a.txt": b"a"}, commentaire=b"PK\x05\x06 dans le commentaire"))
        self.assertEqual(m["zip"]["entrees"], 1)

    def test_liste_plafonnee(self):
        cfg = C.PreviewsConfig(zip_entrees_listees=10)
        m = index(zip_de({f"f{i:03d}": b"" for i in range(50)}), cfg)
        self.assertEqual((m["zip"]["entrees"], len(m["zip"]["liste"])), (50, 10))
        self.assertTrue(m["zip"]["tronquee"])
        self.assertEqual(m["zip"]["taille_decompressee"], 0)

    def test_index_enorme_lu_jusqu_au_plafond(self):
        """An index bigger than `zip_index_max`: partly read, the total given as announced, the
        uncompressed size unknown.
        """
        cfg = C.PreviewsConfig(zip_index_max=2048)
        z = zip_de({f"dossier/{i:05d}.bin": b"" for i in range(2000)})
        lus = []

        def lire(debut, n):
            lus.append(n)
            return z[debut:debut + n]
        m = A.read_index_zip(lire, len(z), cfg)
        self.assertEqual(m["zip"]["entrees"], 2000)
        self.assertIsNone(m["zip"]["taille_decompressee"])
        self.assertTrue(m["zip"]["tronquee"])
        self.assertLess(len(m["zip"]["liste"]), 2000)
        self.assertLessEqual(max(lus[1:]), 2048)

    def test_le_contenu_n_est_jamais_lu(self):
        """Only the tail (end of central directory) and the index are read: nothing before, where the
        content starts (a 200 KB stored entry).
        """
        b = io.BytesIO()
        with zipfile.ZipFile(b, "w", zipfile.ZIP_STORED) as zf:
            zf.writestr("gros.bin", b"\x00" * 200_000)
        z = b.getvalue()
        plancher = min(z.rfind(b"PK\x01\x02"), len(z) - A.TAIL_MAX)
        self.assertGreater(plancher, 100_000)
        lus = []

        def lire(debut, n):
            lus.append(debut)
            return z[debut:debut + n]
        self.assertEqual(A.read_index_zip(lire, len(z), CFG)["zip"]["entrees"], 1)
        self.assertGreaterEqual(min(lus), plancher)

    def test_zip64(self):
        z = bytearray(zip_de({"a.txt": b"abc", "b.txt": b"de"}))
        fin = z.rfind(b"PK\x05\x06")
        _s, _d, _di, _nd, total, taille, debut, comm = struct.unpack_from("<4sHHHHIIH", z, fin)
        fin64 = struct.pack("<4sQHHIIQQQQ", b"PK\x06\x06", 44, 45, 45, 0, 0, total, total,
                            taille, debut)
        loc = struct.pack("<4sIQI", b"PK\x06\x07", 0, fin, 1)
        eocd = struct.pack("<4sHHHHIIH", b"PK\x05\x06", 0, 0, 0xFFFF, 0xFFFF, 0xFFFFFFFF,
                           0xFFFFFFFF, 0)
        z = bytes(z[:fin]) + fin64 + loc + eocd
        m = index(z)
        self.assertEqual((m["etat"], m["zip"]["entrees"], m["zip"]["taille_decompressee"]),
                         ("pret", 2, 5))

    def test_index_piege(self):
        bon = zip_de({"a.txt": b"abc"})
        fin = bon.rfind(b"PK\x05\x06")

        def eocd(**k):
            v = dict(zip(("disque", "disque_index", "n", "total", "taille", "debut"),
                         struct.unpack_from("<HHHHII", bon, fin + 4)))
            v.update(k)
            return bon[:fin] + struct.pack("<4sHHHHIIH", b"PK\x05\x06", v["disque"],
                                           v["disque_index"], v["n"], v["total"], v["taille"],
                                           v["debut"], 0)
        cas = {
            "sans fin de repertoire": bon[:fin],
            "index hors du fichier": eocd(debut=10_000_000),
            "taille d'index hors du fichier": eocd(taille=0xFFFFFF00),
            "plusieurs volumes": eocd(disque=1),
            "octets apres le commentaire": bon + b"queue",
            "zip64 sans localisateur": eocd(total=0xFFFF),
            "signature d'entree fausse": eocd(debut=0),
            "vide": b"",
        }
        for nom, byte_count in cas.items():
            with self.subTest(nom):
                self.assertEqual(index(byte_count), A.unavailable("index_invalide"))

    def test_total_annonce_menteur(self):
        """The archive announces more entries than it has: truncated list, unknown size, never an
        error.
        """
        bon = zip_de({"a.txt": b"abc"})
        fin = bon.rfind(b"PK\x05\x06")
        z = bytearray(bon)
        struct.pack_into("<HH", z, fin + 8, 60000, 60000)
        m = index(bytes(z))
        self.assertEqual((m["zip"]["entrees"], len(m["zip"]["liste"])), (60000, 1))
        self.assertIsNone(m["zip"]["taille_decompressee"])

    def test_chiffree_et_cp437(self):
        z = bytearray(zip_de({"secret.txt": b"x"}))
        central = z.rfind(b"PK\x01\x02")
        drapeaux = struct.unpack_from("<H", z, central + 8)[0]
        struct.pack_into("<H", z, central + 8, (drapeaux | 0x0001) & ~0x0800)
        e = index(bytes(z))["zip"]["liste"][0]
        self.assertTrue(e["chiffre"])
        self.assertEqual(e["nom"], "secret.txt")
        self.assertEqual(A.name_input("caf\x82.txt".encode("latin-1"), False)[0], "café.txt")


class NomsDEntrees(unittest.TestCase):

    def test_noms_pieges(self):
        cas = {
            "extension maquillee (U+202E)": ("facture\u202egpj.exe", "facturegpj.exe", False),
            "largeur nulle": ("a\u200bb.txt", "ab.txt", False),
            "controle et saut de ligne": ("a\x00b\nc\r.txt", "abc.txt", False),
            "separateur de ligne": ("a\u2028b", "ab", False),
            "remontee": ("../../etc/passwd", "../../etc/passwd", True),
            "absolu": ("/etc/passwd", "/etc/passwd", True),
            "lecteur windows": ("C:\\Windows\\x.dll", "C:/Windows/x.dll", True),
            "barres inverses": ("dossier\\f.txt", "dossier/f.txt", False),
            "deux points dans un nom": ("rapport..final.txt", "rapport..final.txt", False),
            "vide apres nettoyage": ("\u202e\x00", A.UNNAMED, False),
        }
        for nom, (brut, attendu, suspect) in cas.items():
            with self.subTest(nom):
                self.assertEqual(A.name_input(brut.encode(), True), (attendu, suspect))

    def test_nom_borne(self):
        nom, _ = A.name_input(("x" * 70000).encode(), True)
        self.assertEqual(len(nom), A.NAME_INPUT_MAX)
        self.assertTrue(nom.endswith("…"))

    def test_utf8_invalide_remplace(self):
        nom, _ = A.name_input(b"caf\xc3.txt", True)
        self.assertEqual(nom, "caf\ufffd.txt")

    def test_office_non_liste(self):
        self.assertTrue(A.is_office("Rapport.DOCX"))
        self.assertTrue(A.is_office("budget.ods"))
        self.assertFalse(A.is_office("mesures.zip"))
        self.assertEqual(A.meta_office()["zip"], {"office": True})


# -- thumbnails and contract ------------------------------------------------------------

class Vignettes(unittest.TestCase):

    def test_demande(self):
        A.check_request("application/pdf", "l", 3)
        A.check_request("image/png", "s", None)
        for t, taille, page in (("image/png", "xl", None), ("image/png", "m", 2),
                                ("application/zip", "m", 1)):
            with self.subTest(t=t, taille=taille, page=page):
                with self.assertRaises(RefusDomaine) as e:
                    A.check_request(t, taille, page)
                self.assertEqual(e.exception.status, 422)

    def test_page_bornee(self):
        meta = A.meta_pdf(0, PDFINFO, "")
        self.assertEqual(A.page_requested(None, meta, 500), 1)
        self.assertEqual(A.page_requested(6, meta, 500), 6)
        for page, bound in ((7, 500), (0, 500), (5, 4)):
            with self.subTest(page=page, bound=bound):
                with self.assertRaises(RefusDomaine) as e:
                    A.page_requested(page, meta, bound)
                self.assertEqual(e.exception.status, 422)

    def test_types_avec_vignette(self):
        self.assertTrue(A.has_thumbnail("image/webp"))
        self.assertTrue(A.has_thumbnail("application/pdf"))
        self.assertFalse(A.has_thumbnail("application/zip"))

    def test_noms_et_cotes(self):
        self.assertEqual(A.variant_name("application/pdf", "l", 3), "l-p3")
        self.assertEqual(A.variant_name("image/png", "s", 1), "s")
        petite = A.meta_image("image/png", entete_png(200, 100), CFG)
        self.assertEqual(A.expected_side("image/png", "l", petite), 200)
        self.assertEqual(A.expected_side("application/pdf", "m", {}), 480)

    def test_rendu_incomplet(self):
        """`pdftoppm` without memory exits with 0 and a 1x1 image."""
        self.assertTrue(A.full_render((480, 339, False), 480))
        self.assertTrue(A.full_render((339, 479, False), 480))
        self.assertFalse(A.full_render((1, 1, False), 480))
        self.assertFalse(A.full_render(None, 480))

    def test_entetes(self):
        e = A.headers_vignette("image/jpeg", A.etag("ab" * 32, "s"))
        self.assertEqual(e["ETag"], '"abababababababab-s"')
        self.assertEqual(e["Content-Disposition"], "inline")
        self.assertEqual(e["Content-Security-Policy"], "default-src 'none'; sandbox")
        self.assertEqual(e["X-Content-Type-Options"], "nosniff")
        self.assertEqual(e["Cache-Control"], "private, no-cache")

    def test_refus_indisponible(self):
        r = A.refusal_unavailable("pdf_protege", thread_id=140, piece_id=405)
        self.assertEqual((r.status, r.body["error"], r.body["raison"]),
                         (404, "vignette_indisponible", "pdf_protege"))
        self.assertIn("password-protected", r.body["why"])
        self.assertIn("/v2/threads/140/pieces/405", r.body["what_to_do"])

    def test_cache_garde_le_definitif_seulement(self):
        self.assertTrue(A.to_keep(A.meta_pdf(0, PDFINFO, "")))
        for raison in A.FINAL_ONES:
            self.assertTrue(A.to_keep(A.unavailable(raison)), raison)
        for raison in A.TRANSIENT_ONES:
            self.assertFalse(A.to_keep(A.unavailable(raison)), raison)
        self.assertFalse(A.valid({"v": A.VERSION_META + 1, "etat": "pret"}))
        self.assertFalse(A.valid([]))

    def test_vue(self):
        piece = {"id": 405, "type": "application/pdf"}
        self.assertEqual(A.view_preview(piece, A.meta_pdf(0, PDFINFO, "")),
                         {"id": 405, "type": "application/pdf", "etat": "pret",
                          "pdf": {"pages": 6, "format_pt": [595, 842]}})
        self.assertEqual(A.view_preview(piece, A.unavailable("pdf_protege")),
                         {"id": 405, "type": "application/pdf", "etat": "indisponible",
                          "raison": "pdf_protege"})


class Configuration(unittest.TestCase):

    def test_defauts_valides(self):
        self.assertIsNone(C.validate_previews(C.PreviewsConfig()))

    def test_valeurs_refusees(self):
        for key_value, valeur in (("delai_s", 0), ("memoire_mo", 32), ("pixels_max", True),
                            ("zip_entrees_listees", "500"), ("pdf_pages_max", 0)):
            with self.subTest(key_value=key_value, valeur=valeur):
                self.assertIn(key_value, C.validate_previews(C.PreviewsConfig(**{key_value: valeur})))


if __name__ == "__main__":
    unittest.main()
