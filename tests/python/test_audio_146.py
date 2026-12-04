"""Attachment players, audio first. The user: "a player for MP3 files. More generally, look at
the files that are uploaded to Agora today, see if you can give me players." Audio (MP3,
WAV, M4A/M4B, OGG, FLAC) is recognized from its bytes, served inline with partial requests
(`Range`, 206) and played in the thread; the `<audio>` bar reads through the signed token,
specific to the attachment. A bare ADTS AAC ("reserved" layer from the MP3 point of view) is
not recognized: it stays generic.

Pure tests: recognition, headers, tokens (repeated for audio), type recomputation, `Range`
responses (the ASGI response driven by hand, pattern of test_statiques_revalidables_60.py),
and the v87 migration (in-memory sqlite database, pattern of test_ignorer_depot_135.py; v86
is taken by the video).

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_audio_146.py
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
from sentinel_agora.v2.domain import tokens as J  # noqa: E402
from sentinel_agora.v2.domain import attachments as P  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages as rmessages  # noqa: E402
from sentinel_agora.v2.routes import attachments as rpieces  # noqa: E402
from sentinel_agora.v2.services import attachments as spieces  # noqa: E402


# -- builders --------------------------------------------------------------------------

def m4a(marque: bytes) -> bytes:
    """A minimal M4A: its `ftyp` box (size in front), the requested brand, something to follow."""
    ftyp = b"ftyp" + marque + b"\x00\x00\x02\x00M4A mp42"
    return len(ftyp).to_bytes(4, "big") + ftyp + b"\x00" * 64


# An MP3 without a tag: the sync of an MPEG-1 layer III frame.
MP3_SYNC = b"\xff\xfb\x90\x00" + b"\x00" * 60
# An MP3 with an ID3v2 tag.
MP3_ID3 = b"ID3\x04\x00\x00\x00\x00\x00\x00" + b"\xff\xfb\x90\x00" + b"\x00" * 54
# An ADTS AAC: the sync looks like it, the layer called "reserved" from the MP3 point of view
# tells it apart; it stays a generic file.
ADTS = b"\xff\xf1\x50\x80\x00\x1f\xfc" + b"\x00" * 57
WAV = b"RIFF\x24\x08\x00\x00WAVEfmt " + b"\x00" * 60
OGG = b"OggS\x00\x02\x00\x00\x00\x00\x00\x00\x00\x00" + b"\x00" * 49
FLAC = b"fLaC\x00\x00\x00\x22" + b"\x00" * 56


# -- recognition -------------------------------------------------------------------------

class Reconnaissance(unittest.TestCase):
    """Audio is read from its bytes, never from its name or announcement."""

    def test_le_mp3_par_son_etiquette_et_sa_synchro(self):
        self.assertEqual(P.detect_type(MP3_ID3), "audio/mpeg")
        self.assertEqual(P.detect_type(MP3_SYNC), "audio/mpeg")
        # MPEG-2 layer III, the sync of low bitrate recorders.
        self.assertEqual(P.detect_type(b"\xff\xe3\x04\x00" + b"\x00" * 60), "audio/mpeg")

    def test_l_adts_aac_n_est_pas_un_mp3(self):
        self.assertIsNone(P.detect_type(ADTS))

    def test_le_wav(self):
        self.assertEqual(P.detect_type(WAV), "audio/wav")

    def test_les_marques_m4a(self):
        self.assertEqual(P.detect_type(m4a(b"M4A ")), "audio/mp4")
        # The iTunes audiobook is one.
        self.assertEqual(P.detect_type(m4a(b"M4B ")), "audio/mp4")

    def test_une_marque_inconnue_ne_promet_rien(self):
        for octets in (m4a(b"XXXX"), b"\x00\x00\x00\x18ftyp" + b"\x00" * 44):
            with self.subTest(octets=octets[:12]):
                self.assertIsNone(P.detect_type(octets))

    def test_l_ogg_et_le_flac(self):
        self.assertEqual(P.detect_type(OGG), "audio/ogg")
        self.assertEqual(P.detect_type(FLAC), "audio/flac")

    def test_un_faux_mp3_par_son_nom_est_autre_chose(self):
        # Never audio from the name or announcement: an HTML is text, a binary stays generic.
        self.assertEqual(P.detect_type(b"<!DOCTYPE html><html><script>alert(1)</script>"),
                         "text/plain")
        self.assertIsNone(P.detect_type(b"\x00\x00\x00\x18ftyp" + b"\x00" * 8))
        self.assertEqual(P.check_type(b"<html>audio</html>", declared="audio/mpeg"),
                         "text/plain")

    def test_les_autres_types_ne_bougent_pas(self):
        png = b"\x89PNG\r\n\x1a\n" + b"\x00" * 40
        self.assertEqual(P.detect_type(png), "image/png")
        self.assertEqual(P.detect_type(b"%PDF-1.7\n" + b"\x00" * 40), "application/pdf")
        self.assertEqual(P.detect_type(b"PK\x03\x04" + b"\x00" * 40), "application/zip")
        # A video MP4 keeps its brand, the RIFF of WebP stays an image.
        mp4 = (0).to_bytes(4, "big") + b"ftypisom\x00\x00\x02\x00isomiso2" + b"\x00" * 44
        self.assertEqual(P.detect_type(mp4), "video/mp4")
        webp = b"RIFF\x00\x00\x00\x00WEBPVP8 " + b"\x00" * 36
        self.assertEqual(P.detect_type(webp), "image/webp")

    def test_les_types_de_la_table_et_ceux_qui_ont_un_rendu(self):
        # text follows audio, before generic.
        self.assertEqual(P.TYPES, ("image/png", "image/jpeg", "image/gif", "image/webp",
                                   "application/pdf", "application/zip",
                                   "video/mp4", "video/webm",
                                   "audio/mpeg", "audio/wav", "audio/mp4",
                                   "audio/ogg", "audio/flac", "text/plain", P.GENERIC))
        self.assertEqual(P.AUDIOS, frozenset({"audio/mpeg", "audio/wav", "audio/mp4",
                                              "audio/ogg", "audio/flac"}))
        # Audio is recognized but the server derives neither preview nor thumbnail from it.
        for t in P.AUDIOS:
            self.assertNotIn(t, P.RECOGNIZED, t)
            self.assertFalse(A.has_preview(t), t)
            self.assertFalse(A.has_thumbnail(t), t)

    def test_le_nom_prend_l_extension_de_l_audio(self):
        self.assertEqual(P.clean_name("voix", "audio/mpeg"), "voix.mp3")
        self.assertEqual(P.clean_name("voix.mp3", "audio/mpeg"), "voix.mp3")
        self.assertEqual(P.clean_name("voix.wav", "audio/wav"), "voix.wav")
        self.assertEqual(P.clean_name("enregistrement", "audio/mp4"), "enregistrement.m4a")
        self.assertEqual(P.clean_name("livre.m4b", "audio/mp4"), "livre.m4b")
        self.assertEqual(P.clean_name("voix.opus", "audio/ogg"), "voix.opus")
        self.assertEqual(P.clean_name("piste", "audio/flac"), "piste.flac")

    def test_le_porteur_dit_le_type_de_l_audio(self):
        self.assertEqual(
            P.carrier_text("voix.mp3", 503_085, "audio/mpeg", thread=906, piece_id=834),
            "1 pièce jointe : voix.mp3 (491 Ko, audio/mpeg) — `agora piece 906 834`")


class Entetes(unittest.TestCase):
    """Audio is served inline, with no possible execution."""

    def test_mp3_en_ligne_sans_execution(self):
        h = P.headers_reading("voix.mp3", "audio/mpeg")
        self.assertEqual(h["Content-Type"], "audio/mpeg")
        self.assertTrue(h["Content-Disposition"].startswith("inline;"))
        self.assertIn('filename="voix.mp3"', h["Content-Disposition"])
        self.assertEqual(h["X-Content-Type-Options"], "nosniff")
        self.assertEqual(h["Content-Security-Policy"], "default-src 'none'; sandbox")
        self.assertEqual(h["Cache-Control"], "private, no-store")

    def test_les_autres_aussi(self):
        for type_ in ("audio/wav", "audio/mp4", "audio/ogg", "audio/flac"):
            with self.subTest(type_=type_):
                h = P.headers_reading("son", type_)
                self.assertEqual(h["Content-Type"], type_)
                self.assertTrue(h["Content-Disposition"].startswith("inline;"))

    def test_le_generique_reste_en_telechargement(self):
        h = P.headers_reading("note.md", P.GENERIC)
        self.assertTrue(h["Content-Disposition"].startswith("attachment;"))


# -- tokens (the <audio> tag reads the same way) ------------------------------------------

class Jetons(unittest.TestCase):
    """A token is good for one attachment of one thread, until it expires: that of the `<audio>`
    tag, like that of the `<video>`.
    """

    def test_signe_pour_cette_piece_seulement(self):
        secret = b"s" * 32
        j = J.sign(secret, 906, 834, 1_000_000)
        self.assertTrue(J.verify(secret, j, 906, 834, 1_000_000))
        self.assertFalse(J.verify(secret, j, 906, 835, 1_000_000))
        self.assertFalse(J.verify(secret, j, 905, 834, 1_000_000))

    def test_le_service_signe_et_verifie(self):
        j = spieces.token_for(906, 834)
        self.assertTrue(spieces.token_valid(j, 906, 834))
        self.assertFalse(spieces.token_valid(j, 906, 835))


class PorteeJeton(unittest.TestCase):
    """Reading an audio attachment by token: ordinary authentication, or the token, without
    relaxing the header requirement for the cookie (audio reads the same way, the dependency
    does not change).
    """

    def requete(self, jeton, tid=906, pid=834):
        query = {"token": jeton} if jeton is not None else {}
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
                rpieces.session_or_attachment_token(self.requete(spieces.token_for(906, 834)))))
        finally:
            (rpieces.require_session_or_operator, rpieces.require_machine) = avant

    def test_sans_jeton_le_refus_remonte(self):
        refus = AgoraError(403, "interface_sans_entete", why="x", what_to_do="y")
        avant = self._refus(refus)
        try:
            for jeton in (None, "pas.un.jeton", spieces.token_for(906, 835),
                          spieces.token_for(905, 834)):
                with self.subTest(jeton=jeton):
                    with self.assertRaises(AgoraError):
                        asyncio.run(rpieces.session_or_attachment_token(self.requete(jeton)))
        finally:
            (rpieces.require_session_or_operator, rpieces.require_machine) = avant


# -- type recomputation at reading (MP3s from before v87) ------------------------------------

class _DbFausse:
    """Just what `recalculer_type` needs: the UPDATEs, read back."""

    def __init__(self):
        self.ecrits = []

    async def write(self, sql, params=()):
        self.ecrits.append((sql, params))
        return 1


class Recalcul(unittest.TestCase):
    """An MP3 deposited before recognition (the three of the user's thread) stays generic in the
    database: at reading, its bytes catch it up, and the type is set, once.
    """

    def config(self, dossier):
        return SimpleNamespace(pieces=SimpleNamespace(dossier=str(dossier)))

    def test_le_mp3_rattrape_et_pose(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "834").write_bytes(MP3_ID3)
            db = _DbFausse()
            piece = {"id": 834, "type": P.GENERIC}
            type_ = asyncio.run(spieces.recompute_type(db, self.config(d), piece))
            self.assertEqual(type_, "audio/mpeg")
            self.assertEqual(piece["type"], "audio/mpeg")
            self.assertEqual(len(db.ecrits), 1)
            self.assertIn("UPDATE attachments SET type", db.ecrits[0][0])
            self.assertEqual(db.ecrits[0][1], ("audio/mpeg", 834, P.GENERIC))

    def test_l_inconnu_reste_generique_sans_ecriture(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / "8").write_bytes(b"Rar!\x1a\x07\x00" + b"\x00" * 40)
            db = _DbFausse()
            piece = {"id": 8, "type": P.GENERIC}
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
    """The type is recomputed everywhere an attachment is listed: the message card, the « Fichiers »
    grid and the byte service serve audio identically (the video work set up the mechanism; this
    one only widens the recognition).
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
    """Without `Range` (206, `Content-Range`, `Accept-Ranges`), no seeking in a long recording."""

    def setUp(self):
        from fastapi.responses import FileResponse
        self.tmp = tempfile.TemporaryDirectory()
        octets = MP3_ID3 + bytes(range(256)) * 4
        self.fichier = Path(self.tmp.name) / "voix.mp3"
        self.fichier.write_bytes(octets)
        self.octets = octets
        self.reponse = lambda: FileResponse(self.fichier, media_type="audio/mpeg",
                                            headers=P.headers_reading("voix.mp3", "audio/mpeg"))

    def tearDown(self):
        self.tmp.cleanup()

    def test_sans_range_la_reponse_complete_annonce_les_tranches(self):
        messages = asyncio.run(_repond(self.reponse()))
        self.assertEqual(messages[0]["status"], 200)
        h = _entetes(messages)
        self.assertEqual(h["accept-ranges"], "bytes")
        self.assertEqual(h["content-type"], "audio/mpeg")
        self.assertTrue(h["content-disposition"].startswith("inline;"))
        self.assertEqual(h["content-security-policy"], "default-src 'none'; sandbox")
        self.assertEqual(h["x-content-type-options"], "nosniff")
        self.assertEqual(int(h["content-length"]), len(self.octets))
        self.assertEqual(_corps(messages), self.octets)

    def test_une_tranche_repond_206(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=0-99")]))
        self.assertEqual(messages[0]["status"], 206)
        h = _entetes(messages)
        self.assertEqual(h["accept-ranges"], "bytes")
        self.assertEqual(h["content-range"], f"bytes 0-99/{len(self.octets)}")
        self.assertEqual(int(h["content-length"]), 100)
        self.assertEqual(_corps(messages), self.octets[:100])

    def test_depuis_un_rang_jusqu_a_la_fin(self):
        messages = asyncio.run(_repond(self.reponse(), [(b"range", b"bytes=1000-")]))
        self.assertEqual(messages[0]["status"], 206)
        self.assertEqual(_corps(messages), self.octets[1000:])


if __name__ == "__main__":
    unittest.main()
