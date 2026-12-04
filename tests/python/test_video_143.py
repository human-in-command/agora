"""Play attached videos in Agora. The user: "it generates quite a lot of MP4s. Can you put a
little player in Agora, please?" Video (MP4, QuickTime included; WebM) is recognized from its
bytes, served inline with partial requests (`Range`, 206) and played in the thread. An
attachment that stayed generic (video deposited before) is re-examined at reading; the
interface's `<video>` tag reads through a signed token specific to the attachment: it cannot
carry the interface header, and nothing is relaxed.

Pure tests: recognition, headers, tokens, type recomputation, `Range` responses (the ASGI
response driven by hand, pattern of test_statiques_revalidables_60.py), and the v86 migration
(in-memory sqlite database, pattern of test_ignorer_depot_135.py; v85 is taken by
`threads.creator_absent`).

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_video_143.py
"""

import asyncio
import sys
import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2 import config as C  # noqa: E402
from sentinel_agora.v2.domain import previews as A  # noqa: E402
from sentinel_agora.v2.domain import tokens as J  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages as rmessages  # noqa: E402
from sentinel_agora.v2.routes import attachments as rpieces  # noqa: E402
from sentinel_agora.v2.services import previews as S  # noqa: E402
from sentinel_agora.v2.services import attachments as spieces  # noqa: E402


# -- builders --------------------------------------------------------------------------

def mp4(marque: bytes) -> bytes:
    """A minimal MP4: its `ftyp` box (size in front), the requested brand, the secondary brands,
    something to follow.
    """
    ftyp = b"ftyp" + marque + b"\x00\x00\x02\x00isomiso2avc1mp41"
    return len(ftyp).to_bytes(4, "big") + ftyp + b"\x00" * 64


WEBM = (b"\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04"
        b"\x42\x82\x84webm\x42\x80\x81\x01" + b"\x00" * 32)
MATROSKA = (b"\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04"
            b"\x42\x82\x89matroska\x42\x80\x81\x01" + b"\x00" * 32)


# -- recognition -------------------------------------------------------------------------

class Reconnaissance(unittest.TestCase):
    """Video is read from its bytes, never from its name or announcement."""

    def test_les_marques_mp4_usuelles(self):
        for marque in (b"isom", b"iso2", b"iso4", b"iso5", b"iso6", b"mp41", b"mp42",
                       b"avc1", b"avc3", b"M4V ", b"dash", b"MSNV"):
            with self.subTest(marque=marque):
                self.assertEqual(P.detect_type(mp4(marque)), "video/mp4")

    def test_quicktime_se_rattache_au_mp4(self):
        self.assertEqual(P.detect_type(mp4(b"qt  ")), "video/mp4")

    def test_une_marque_inconnue_ne_promet_rien(self):
        for byte_count in (mp4(b"XXXX"), mp4(b"mqtl"), b"ftypisom" + b"\x00" * 40):
            with self.subTest(byte_count=byte_count[:12]):
                self.assertIsNone(P.detect_type(byte_count))

    def test_webm_par_son_doctype(self):
        self.assertEqual(P.detect_type(WEBM), "video/webm")

    def test_matroska_n_est_pas_webm(self):
        # Same EBML signature, a different DocType: generic file.
        self.assertIsNone(P.detect_type(MATROSKA))

    def test_un_faux_mp4_par_son_nom_est_autre_chose(self):
        # Never video from the name or announcement: an HTML is text, an ftyp without an admitted brand
        # stays unknown.
        self.assertEqual(P.detect_type(b"<!DOCTYPE html><html><script>alert(1)</script>"),
                         "text/plain")
        self.assertIsNone(P.detect_type(b"\x00\x00\x00\x18ftyp" + b"\x00" * 8))
        self.assertEqual(P.check_type(b"<html>video</html>", declared="video/mp4"),
                         "text/plain")

    def test_les_autres_types_ne_bougent_pas(self):
        png = b"\x89PNG\r\n\x1a\n" + b"\x00" * 40
        self.assertEqual(P.detect_type(png), "image/png")
        self.assertEqual(P.detect_type(b"%PDF-1.7\n" + b"\x00" * 40), "application/pdf")
        self.assertEqual(P.detect_type(b"PK\x03\x04" + b"\x00" * 40), "application/zip")

    def test_les_types_de_la_table_et_ceux_qui_ont_un_rendu(self):
        # audio then text come before generic.
        self.assertEqual(P.TYPES, ("image/png", "image/jpeg", "image/gif", "image/webp",
                                   "application/pdf", "application/zip",
                                   "video/mp4", "video/webm",
                                   "audio/mpeg", "audio/wav", "audio/mp4",
                                   "audio/ogg", "audio/flac", "text/plain", P.GENERIC))
        self.assertEqual(P.VIDEOS, frozenset({"video/mp4", "video/webm"}))
        # video lives apart from RECONNUS, and the server derives its preview (dimensions, duration) and
        # thumbnail from it.
        self.assertNotIn("video/mp4", P.RECOGNIZED)
        self.assertNotIn("video/webm", P.RECOGNIZED)
        self.assertTrue(A.has_preview("video/mp4"))
        self.assertTrue(A.has_preview("video/webm"))
        self.assertTrue(A.has_thumbnail("video/mp4"))
        self.assertTrue(A.has_thumbnail("video/webm"))
        self.assertFalse(A.has_preview(P.GENERIC))

    def test_le_nom_prend_l_extension_de_la_video(self):
        self.assertEqual(P.clean_name("film", "video/mp4"), "film.mp4")
        self.assertEqual(P.clean_name("film.m4v", "video/mp4"), "film.m4v")
        self.assertEqual(P.clean_name("film.mov", "video/mp4"), "film.mov")
        self.assertEqual(P.clean_name("film.mkv", "video/mp4"), "film.mkv.mp4")
        self.assertEqual(P.clean_name("extrait", "video/webm"), "extrait.webm")

    def test_le_porteur_dit_le_type_de_la_video(self):
        self.assertEqual(
            P.carrier_text("clip.mp4", 3_400_000, "video/mp4", thread=894, piece_id=7),
            "1 pièce jointe : clip.mp4 (3,2 Mo, video/mp4) — `agora piece 894 7`")


class Entetes(unittest.TestCase):
    """Video is served inline, with no possible execution."""

    def test_video_en_ligne_sans_execution(self):
        h = P.headers_reading("clip.mp4", "video/mp4")
        self.assertEqual(h["Content-Type"], "video/mp4")
        self.assertTrue(h["Content-Disposition"].startswith("inline;"))
        self.assertIn('filename="clip.mp4"', h["Content-Disposition"])
        self.assertEqual(h["X-Content-Type-Options"], "nosniff")
        self.assertEqual(h["Content-Security-Policy"], "default-src 'none'; sandbox")
        self.assertEqual(h["Cache-Control"], "private, no-store")

    def test_webm_en_ligne_aussi(self):
        h = P.headers_reading("extrait.webm", "video/webm")
        self.assertEqual(h["Content-Type"], "video/webm")
        self.assertTrue(h["Content-Disposition"].startswith("inline;"))

    def test_le_generique_reste_en_telechargement(self):
        h = P.headers_reading("note.md", P.GENERIC)
        self.assertTrue(h["Content-Disposition"].startswith("attachment;"))


# -- the server thumbnail -------------------------------------------------------------------

FFPROBE_MP4 = """{"streams": [{"width": 320, "height": 180}],
 "format": {"duration": "2.000000"}}"""


class Miniature(unittest.TestCase):
    """A frame of the video, around 1 s, drawn by ffmpeg in the preview machinery: meta (dimensions,
    duration) then thumbnail, computed once. Without ffmpeg, the refusal is transient: the
    interface falls back on its first frame.
    """

    def test_le_meta_de_ffprobe(self):
        m = A.meta_video(0, FFPROBE_MP4)
        self.assertEqual(m, {"v": A.VERSION_META, "etat": A.READY,
                             "video": {"largeur": 320, "hauteur": 180, "duree_s": 2.0}})
        self.assertEqual(A.VERSION_META, 2)  # older metas are recomputed

    def test_sans_ffprobe_ou_delai(self):
        # Tool absent (code 3): transient, nothing is kept.
        self.assertEqual(A.meta_video(3, ""), {"v": A.VERSION_META, "etat": A.UNAVAILABLE,
                                               "raison": "rendu_absent"})
        self.assertFalse(A.to_keep(A.meta_video(3, "")))
        # Timeout (code None): transient too.
        self.assertEqual(A.meta_video(None, "")["raison"], "delai_depasse")
        self.assertFalse(A.to_keep(A.meta_video(None, "")))

    def test_ffprobe_muet_ou_mal_fait(self):
        for sortie in ('{"streams": []}', '{"streams": [{"width": 0, "height": 0}]}',
                       "", "pas du tout du json"):
            with self.subTest(sortie=sortie):
                m = A.meta_video(0, sortie)
                self.assertEqual(m["etat"], A.UNAVAILABLE)
                self.assertEqual(m["raison"], "illisible")  # definitive: the attachment
                self.assertTrue(A.to_keep(m))

    def test_un_echec_de_ressource_est_passager(self):
        """The memory re-read: a subprocess that fails because of the bound (signal from the kernel or
        from RLIMIT_CPU, allocation refused under RLIMIT_AS, library not mapped) fails because of the
        machine, not the attachment: transient, nothing is kept.
        """
        for code in (-9, -24):  # SIGKILL from the cgroup, SIGXCPU from RLIMIT_CPU
            with self.subTest(code=code):
                m = A.meta_video(code, "")
                self.assertEqual(m["raison"], "limite_ressource")
                self.assertFalse(A.to_keep(m))
        # glibc, poppler, ffmpeg, the linker (measured thresholds)
        for erreurs in ("[h264] Cannot allocate memory",
                        "Out of memory",
                        "Error while opening decoder: Resource temporarily unavailable",
                        "error while loading shared libraries: libicudata.so.74: "
                        "failed to map segment"):
            with self.subTest(erreurs=erreurs[:40]):
                m = A.meta_video(244, "", erreurs)
                self.assertEqual(m["raison"], "limite_ressource")
                self.assertFalse(A.to_keep(m))
        # a read failure without a resource refusal remains definitive
        self.assertEqual(A.meta_video(1, "")["raison"], "illisible")
        self.assertTrue(A.to_keep(A.meta_video(1, "")))
        # PDF follows the same rule (pdfinfo killed or short of address space)
        self.assertEqual(A.meta_pdf(-9, "", "")["raison"], "limite_ressource")
        self.assertEqual(A.meta_pdf(0, "Pages: 1\n", "Out of memory")["raison"],
                         "limite_ressource")

    def test_le_rendu_rend_la_raison_sans_garder(self):
        """`_rendre` wires the classification (`_executer` replaced): a resource failure returns
        `limite_ressource`, a failure without a resource signature returns `illisible`, the
        attachment; a transient meta is never kept (`a_garder` false, `vignette` only writes
        definitive ones).
        """
        import inspect
        self.assertIn("MALLOC_ARENA_MAX", inspect.getsource(S))
        with tempfile.TemporaryDirectory() as d:
            f = Path(d) / "7"
            f.write_bytes(mp4(b"isom"))
            piece = {"id": 7, "type": "video/mp4", "nom": "v.mp4", "sha256": "0" * 64}
            meta = {"video": {"largeur": 320, "hauteur": 180, "duree_s": 2.0}}
            cfg = SimpleNamespace(pieces=SimpleNamespace(dossier=d),
                                  apercus=C.PreviewsConfig())

            def rendre_avec(code, erreurs):
                async def faux(config, args):
                    return code, "", erreurs
                ancien = S._run_task
                S._run_task = faux
                try:
                    return asyncio.run(S._release(cfg, piece, f, meta, "m", None,
                                                 S.dossier(cfg, 7), "m"))
                finally:
                    S._run_task = ancien

            self.assertEqual(rendre_avec(244, "[h264] Cannot allocate memory"),
                             (None, "limite_ressource"))
            self.assertEqual(rendre_avec(0, "Out of memory"),
                             (None, "limite_ressource"))
            self.assertEqual(rendre_avec(1, "Invalid data found"), (None, "illisible"))
            self.assertFalse(A.to_keep(A.unavailable("limite_ressource")))

    def test_le_cote_attendu_suivit_le_ratio_reel(self):
        # A vertical video is never enlarged: the longest side bounds the thumbnail, not the requested
        # size.
        meta = {"video": {"largeur": 180, "hauteur": 320, "duree_s": 2.0}}
        self.assertEqual(A.expected_side("video/mp4", "m", meta), 320)
        meta = {"video": {"largeur": 1920, "hauteur": 1080, "duree_s": 2.0}}
        self.assertEqual(A.expected_side("video/mp4", "m", meta), A.SIZES["m"])
        self.assertEqual(A.expected_side("video/mp4", "m", {}), A.SIZES["m"])

    def test_l_apercu_rend_la_video(self):
        vue = A.view_preview({"id": 7, "type": "video/mp4"},
                           {"v": A.VERSION_META, "etat": A.READY,
                            "video": {"largeur": 320, "hauteur": 180, "duree_s": 2.0}})
        self.assertEqual(vue["video"], {"largeur": 320, "hauteur": 180, "duree_s": 2.0})

    def test_les_gestes_ffmpeg_du_rendu(self):
        src = (ICI / "sentinel_agora/v2/preview_rendering.py").read_text(encoding="utf-8")
        # The probe: ffprobe, JSON on stdout, never the keyboard.
        for attendu in ('"sonde"', '"ffprobe"', '"-show_entries", "stream=width,height"',
                        '"-of", "json"'):
            self.assertIn(attendu, src)
        # The frame: around 1 s (the service passes 0 for a short video), a single frame, the longest
        # side bounded, never enlarged.
        for attendu in ('"video"', '"-frames:v", "1"', '"-ss", seek',
                        "min(iw,{side_value})", "min(ih,{side_value})", '"-nostdin"'):
            self.assertIn(attendu, src)

    def test_le_service_sonde_puis_seek(self):
        import inspect
        from sentinel_agora.v2.services import previews as sa
        src = inspect.getsource(sa._compute_meta)
        self.assertIn('["sonde", str(f)]', src)
        src = inspect.getsource(sa._release)
        # A video shorter than 1.5 s: its first frame.
        self.assertIn('< 1.5 else "1"', src)


# -- tokens ------------------------------------------------------------------------------

class Jetons(unittest.TestCase):
    """A token is good for one attachment of one thread, until it expires; the secret does not leave
    the process.
    """

    def test_signe_pour_cette_piece_seulement(self):
        secret = b"s" * 32
        j = J.sign(secret, 894, 7, 1_000_000)
        self.assertTrue(J.verify(secret, j, 894, 7, 1_000_000))
        self.assertFalse(J.verify(secret, j, 894, 8, 1_000_000))
        self.assertFalse(J.verify(secret, j, 893, 7, 1_000_000))

    def test_expire(self):
        secret = b"s" * 32
        j = J.sign(secret, 894, 7, 1_000_000)
        self.assertTrue(J.verify(secret, j, 894, 7, 1_000_000 + J.TTL_S))
        self.assertFalse(J.verify(secret, j, 894, 7, 1_000_000 + J.TTL_S + 1))

    def test_un_autre_secret_ou_un_jeton_mal_fait(self):
        j = J.sign(b"s" * 32, 894, 7, 1_000_000)
        self.assertFalse(J.verify(b"t" * 32, j, 894, 7, 1_000_000))
        for brut in ("", "pas.un.jeton", "1000000", ".abc", "abc.", "…", "12.34.56"):
            self.assertFalse(J.verify(b"s" * 32, brut, 894, 7, 1_000_000), brut)

    def test_le_service_signe_et_verifie(self):
        j = spieces.token_for(894, 7)
        self.assertTrue(spieces.token_valid(j, 894, 7))
        self.assertFalse(spieces.token_valid(j, 894, 8))
        self.assertFalse(spieces.token_valid("x" + j[1:], 894, 7))


class PorteeJeton(unittest.TestCase):
    """Reading an attachment: ordinary authentication, or the token, without relaxing the header
    requirement for the cookie. Authentication itself is replaced (it has its own tests): here,
    what the dependency does with the refusal it raises.
    """

    def requete(self, token, tid=894, pid=7):
        query = {"token": token} if token is not None else {}
        return SimpleNamespace(query_params=query, path_params={"thread_id": str(tid),
                                                                "attachment_id": str(pid)})

    def _refus(self, refus):
        from sentinel_agora.v2 import auth
        avant = (rpieces.require_session_or_operator, rpieces.require_machine)

        async def machine(request):
            return auth.MachineAuth(machine_id=1, machine="x", kind="machine",
                                    is_operator=False, token_id=1)

        async def leve(request, m):
            raise refus
        rpieces.require_session_or_operator = leve
        rpieces.require_machine = machine
        return avant

    def test_sans_authentification_le_jeton_ouvre(self):
        refus = AgoraError(401, "sans_jeton", why="x", what_to_do="y")
        avant = self._refus(refus)
        try:
            self.assertIsNone(asyncio.run(
                rpieces.session_or_attachment_token(self.requete(spieces.token_for(894, 7)))))
        finally:
            (rpieces.require_session_or_operator, rpieces.require_machine) = avant

    def test_le_refus_du_cookie_sans_entete_passe_avec_le_jeton(self):
        refus = AgoraError(403, "interface_sans_entete", why="x", what_to_do="y")
        avant = self._refus(refus)
        try:
            self.assertIsNone(asyncio.run(
                rpieces.session_or_attachment_token(self.requete(spieces.token_for(894, 7)))))
        finally:
            (rpieces.require_session_or_operator, rpieces.require_machine) = avant

    def test_sans_jeton_le_refus_remonte(self):
        refus = AgoraError(403, "interface_sans_entete", why="x", what_to_do="y")
        avant = self._refus(refus)
        try:
            for token in (None, "pas.un.jeton", spieces.token_for(894, 8),
                          spieces.token_for(893, 7)):
                with self.subTest(token=token):
                    with self.assertRaises(AgoraError):
                        asyncio.run(rpieces.session_or_attachment_token(self.requete(token)))
        finally:
            (rpieces.require_session_or_operator, rpieces.require_machine) = avant

    def test_les_routes_sont_la(self):
        chemins = {r.path for r in rpieces.router.routes}
        self.assertIn("/api/v3/threads/{thread_id}/attachments/{attachment_id}", chemins)
        self.assertIn("/api/v3/threads/{thread_id}/attachments/{attachment_id}/token", chemins)


# -- type recomputation at reading ----------------------------------------------------------

class _DbFausse:
    """Just what `recalculer_type` needs: the UPDATEs, read back."""

    def __init__(self):
        self.ecrits = []

    async def write(self, sql, params=()):
        self.ecrits.append((sql, params))
        return 1


class Recalcul(unittest.TestCase):
    """A video deposited before recognition stays generic in the database: at reading, its bytes
    catch it up, and the type is set, once.
    """

    def config(self, dossier):
        return SimpleNamespace(pieces=SimpleNamespace(dossier=str(dossier)))

    def test_la_video_rattrapee_et_posee(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "7").write_bytes(mp4(b"isom"))
            db = _DbFausse()
            piece = {"id": 7, "type": P.GENERIC}
            type_ = asyncio.run(spieces.recompute_type(db, self.config(d), piece))
            self.assertEqual(type_, "video/mp4")
            self.assertEqual(piece["type"], "video/mp4")
            self.assertEqual(len(db.ecrits), 1)
            self.assertIn("UPDATE attachments SET type", db.ecrits[0][0])
            self.assertEqual(db.ecrits[0][1], ("video/mp4", 7, P.GENERIC))

    def test_l_inconnu_reste_generique_sans_ecriture(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "8").write_bytes(b"# des notes\n" + b"\x00" * 40)
            db = _DbFausse()
            piece = {"id": 8, "type": P.GENERIC}
            self.assertEqual(asyncio.run(spieces.recompute_type(db, self.config(d), piece)),
                             P.GENERIC)
            self.assertEqual(db.ecrits, [])

    def test_le_fichier_absent_reste_generique(self):
        with tempfile.TemporaryDirectory() as d:
            db = _DbFausse()
            piece = {"id": 9, "type": P.GENERIC}
            self.assertEqual(asyncio.run(spieces.recompute_type(db, self.config(d), piece)),
                             P.GENERIC)
            self.assertEqual(db.ecrits, [])

    def test_un_type_deja_reconnu_ne_se_recalcule_pas(self):
        with tempfile.TemporaryDirectory() as d:
            db = _DbFausse()
            piece = {"id": 10, "type": "image/png"}
            self.assertEqual(asyncio.run(spieces.recompute_type(db, self.config(d), piece)),
                             "image/png")
            self.assertEqual(db.ecrits, [])


class RattrapageDesListes(unittest.TestCase):
    """The type is recomputed everywhere an attachment is listed: the message card and the
    « Fichiers » grid show the player, the byte service serves the true type (route text; the
    service has its tests).
    """

    def test_les_deux_listes_recalculent(self):
        import inspect
        for route in (rmessages.list_messages, rpieces.list_attachments):
            with self.subTest(route=route.__name__):
                self.assertIn("recompute_type", inspect.getsource(route))


# -- partial requests (Range, 206) ---------------------------------------------------------

async def _repond(reponse, entetes_requete=()):
    """Drives the ASGI response and returns the messages emitted (pattern of
    test_statiques_revalidables_60.py; spec_version 2.4 required).
    """
    scope = {"type": "http", "http_version": "1.1", "method": "GET", "path": "/",
             "headers": [(b"host", b"sentinel"), *entetes_requete],
             "asgi": {"spec_version": "2.4"}}
    messages = []

    async def receive():
        return {"type": "http.request", "body": b"", "more_body": False}

    async def send(message):
        messages.append(message)

    await reponse(scope, receive, send)
    return messages


def _entetes(messages):
    return {k.decode("latin-1").lower(): v.decode("latin-1")
            for k, v in messages[0]["headers"]}


def _corps(messages):
    return b"".join(m.get("body", b"") for m in messages
                    if m["type"] == "http.response.body")


class RequetesPartielles(unittest.TestCase):
    """Without `Range` (206, `Content-Range`, `Accept-Ranges`), no seeking in a video, and Safari
    refuses to play it.
    """

    def setUp(self):
        from fastapi.responses import FileResponse
        self.tmp = tempfile.TemporaryDirectory()
        byte_count = mp4(b"isom") + bytes(range(256)) * 4  # 1,120 bytes
        self.fichier = Path(self.tmp.name) / "1120.mp4"
        self.fichier.write_bytes(byte_count)
        self.byte_count = byte_count
        self.reponse = lambda: FileResponse(self.fichier, media_type="video/mp4",
                                            headers=P.headers_reading("clip.mp4", "video/mp4"))

    def tearDown(self):
        self.tmp.cleanup()

    def test_sans_range_la_reponse_complete_annonce_les_tranches(self):
        messages = asyncio.run(_repond(self.reponse()))
        self.assertEqual(messages[0]["status"], 200)
        h = _entetes(messages)
        self.assertEqual(h["accept-ranges"], "bytes")
        self.assertEqual(h["content-type"], "video/mp4")
        self.assertTrue(h["content-disposition"].startswith("inline;"))
        self.assertEqual(h["content-security-policy"], "default-src 'none'; sandbox")
        self.assertEqual(h["x-content-type-options"], "nosniff")
        self.assertEqual(int(h["content-length"]), len(self.byte_count))
        self.assertEqual(_corps(messages), self.byte_count)

    def test_une_tranche_repond_206(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=0-99")]))
        self.assertEqual(messages[0]["status"], 206)
        h = _entetes(messages)
        self.assertEqual(h["accept-ranges"], "bytes")
        self.assertEqual(h["content-range"], f"bytes 0-99/{len(self.byte_count)}")
        self.assertEqual(int(h["content-length"]), 100)
        self.assertEqual(_corps(messages), self.byte_count[:100])

    def test_une_tranche_au_milieu(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=600-699")]))
        self.assertEqual(messages[0]["status"], 206)
        self.assertEqual(_entetes(messages)["content-range"],
                         f"bytes 600-699/{len(self.byte_count)}")
        self.assertEqual(_corps(messages), self.byte_count[600:700])

    def test_depuis_un_rang_jusqu_a_la_fin(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=1000-")]))
        self.assertEqual(messages[0]["status"], 206)
        self.assertEqual(_corps(messages), self.byte_count[1000:])

    def test_les_derniers_octets(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=-64")]))
        self.assertEqual(messages[0]["status"], 206)
        self.assertEqual(_corps(messages), self.byte_count[-64:])

    def test_une_tranche_hors_fichier_refusee(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=9999-")]))
        self.assertEqual(messages[0]["status"], 416)
        self.assertEqual(_entetes(messages).get("content-range"),
                         f"bytes */{len(self.byte_count)}")


if __name__ == "__main__":
    unittest.main()
