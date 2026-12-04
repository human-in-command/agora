"""(interface on a weak network) The interface's static files are revalidatable. Served as
`no-cache` (and not `no-store`), they answer 304 without a body when `If-None-Match` carries
their ETag: at service worker installation, `addAll` therefore no longer downloads again what
the page has just read. The ETag, set by Starlette (md5 of mtime and size), is recomputed at
each request: it changes as soon as the file changes. API responses remain `no-store`.

Pure tests: the ASGI response is driven by hand (no server, no database); the modified file is
a temporary one.

    /home/alice/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_statiques_revalidables_60.py
"""

import tempfile
import unittest
from pathlib import Path

from sentinel_agora.v2.routes.ui import static_files
from sentinel_agora.v2.routes.ui.static_files import RevalidatableFile
from sentinel_agora.v2.services import machines

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"


async def _repond(reponse, si_none_match=None):
    """Drives the ASGI response and returns the messages emitted. `spec_version` 2.4: below,
    FileResponse listens to `receive()` in a loop looking for an http.disconnect, which a driver
    without a server does not give it.
    """
    entetes = [(b"host", b"sentinel")]
    if si_none_match is not None:
        entetes.append((b"if-none-match", si_none_match.encode("latin-1")))
    scope = {"type": "http", "http_version": "1.1", "method": "GET", "path": "/",
             "headers": entetes, "asgi": {"spec_version": "2.4"}}
    messages = []

    async def receive():
        return {"type": "http.request", "body": b"", "more_body": False}

    async def send(message):
        messages.append(message)

    await reponse(scope, receive, send)
    return messages


def _statut(messages):
    return messages[0]["status"]


def _entetes(messages):
    return {k.decode("latin-1").lower(): v.decode("latin-1")
            for k, v in messages[0]["headers"]}


def _corps(messages):
    return b"".join(m.get("body", b"") for m in messages
                    if m["type"] == "http.response.body")


class NoCache(unittest.TestCase):
    """The Cache-Control of static files: revalidatable, never taken as fresh."""

    def test_page_css_modules_et_sw_en_no_cache(self):
        servis = (static_files.page(),
                  static_files._file("agora.css", "text/css; charset=utf-8"),
                  static_files._file("js/app.js", "text/javascript; charset=utf-8"),
                  static_files._file("pwa/sw.js", "text/javascript; charset=utf-8"))
        for reponse in servis:
            self.assertEqual(reponse.headers["cache-control"], "no-cache")

    def test_les_fichiers_a_cache_long_ne_bougent_pas(self):
        reponse = static_files._file("vendor/agora-3d.vendor.js",
                                 "text/javascript; charset=utf-8",
                                 cache="public, max-age=604800")
        self.assertEqual(reponse.headers["cache-control"], "public, max-age=604800")

    def test_les_reponses_d_api_restent_no_store(self):
        self.assertEqual(machines.NO_STORE,
                         {"Cache-Control": "no-store", "Pragma": "no-cache"})


class Revalidation(unittest.IsolatedAsyncioTestCase):
    """If-None-Match: an up-to-date ETag returns without a body."""

    def setUp(self):
        self.reponse = static_files.page()

    async def test_etag_egal_repond_304_sans_corps(self):
        messages = await _repond(self.reponse, self.reponse.headers["etag"])
        self.assertEqual(_statut(messages), 304)
        self.assertEqual(_corps(messages), b"")
        entetes = _entetes(messages)
        self.assertEqual(entetes["etag"], self.reponse.headers["etag"])
        self.assertEqual(entetes["cache-control"], "no-cache")
        self.assertNotIn("content-length", entetes)

    async def test_etag_absent_repond_200_avec_le_corps(self):
        messages = await _repond(self.reponse)
        self.assertEqual(_statut(messages), 200)
        self.assertEqual(_corps(messages), (STATIC / "index.html").read_bytes())

    async def test_etag_autre_repond_200_avec_le_corps(self):
        messages = await _repond(self.reponse, '"etrange"')
        self.assertEqual(_statut(messages), 200)
        self.assertEqual(_corps(messages), (STATIC / "index.html").read_bytes())

    async def test_comparaison_faible_liste_et_etoile(self):
        # RFC 9110 §13.1.2: If-None-Match is compared weakly (W/ ignored), as a comma-separated list,
        # and `*` matches any existing file.
        etag = self.reponse.headers["etag"]
        for si_none_match in ('W/' + etag, etag + ', "autre"', "*"):
            with self.subTest(si_none_match=si_none_match):
                messages = await _repond(self.reponse, si_none_match)
                self.assertEqual(_statut(messages), 304)
                self.assertEqual(_corps(messages), b"")


class FichierModifie(unittest.TestCase):
    """The ETag follows the file, not the process: new content, new ETag, without restarting."""

    def test_contenu_change_etag_change(self):
        with tempfile.TemporaryDirectory() as dossier:
            chemin = Path(dossier) / "module.js"
            chemin.write_bytes(b"export const un = 1;\n")
            avant = RevalidatableFile(chemin, "text/javascript", {})
            chemin.write_bytes(b"export const un = 2; // corrige\n")
            apres = RevalidatableFile(chemin, "text/javascript", {})
            self.assertNotEqual(avant.headers["etag"], apres.headers["etag"])


if __name__ == "__main__":
    unittest.main()
