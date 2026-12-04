"""The interface's JSON GETs are conditional. A JSON `GET /v2/…` carrying `X-Agora-Interface`
receives an `ETag` (the sha-256 fingerprint of the body, `revalidation.py`); the same GET
with an up-to-date `If-None-Match` receives a 304 without a body, which only keeps its
revalidation headers, with or without gzip around. Without the interface header (agent
sessions, the connector), no ETag; a response that already carries an ETag (static files,
attachment thumbnails) goes through untouched; `Cache-Control: no-store` is set: nothing is
stored by the browser, revalidation goes through the client's memory alone.

Pure: neither database, nor server, nor network; the application is assembled with its
default configuration (no database) and pushed by the small in-memory ASGI driver; responses
with a varying body go through a mini ASGI app around `Conditions` alone.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_etags_60.py
"""

import asyncio
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.revalidation import Conditions, empreinte  # noqa: E402

INTERFACE = [("X-Agora-Interface", "1")]


async def _appeler(app, chemin, entetes=(), methode="GET"):
    """A GET pushed to the app, without a server: the triple (status, headers, body): the same
    driver, with the method and status in addition.
    """
    recus = []
    connecte = asyncio.Event()

    async def recevoir():
        await connecte.wait()
        return {"type": "http.disconnect"}

    async def envoyer(message):
        recus.append(message)

    portee = {"type": "http", "http_version": "1.1", "method": methode,
              "scheme": "http", "path": chemin, "raw_path": chemin.encode(),
              "query_string": b"", "root_path": "",
              "asgi": {"version": "3.0", "spec_version": "2.3"},
              "headers": [(k.lower().encode(), v.encode()) for k, v in entetes],
              "client": ("127.0.0.1", 0), "server": ("tests", 0)}
    try:
        await asyncio.wait_for(app(portee, recevoir, envoyer), 30)
    finally:
        connecte.set()
    debut = next(m for m in recus if m["type"] == "http.response.start")
    corps = b"".join(m.get("body", b"") for m in recus
                     if m["type"] == "http.response.body")
    return (debut["status"],
            {k.decode().lower(): v.decode() for k, v in debut["headers"]},
            corps)


def app_a_corps(corps, statut=200, type_="application/json", etag=None):
    """A mini ASGI app that always returns this body: to test `Conditions` alone, when the data
    changes from one call to the next.
    """
    entetes = [(b"content-type", type_.encode())]
    if etag:
        entetes.append((b"etag", etag.encode()))

    async def app(scope, receive, send):
        await send({"type": "http.response.start", "status": statut,
                    "headers": entetes})
        await send({"type": "http.response.body", "body": corps})

    return app


class ConditionsSeule(unittest.TestCase):
    """The middleware tested directly, on bodies that change or already carry their headers."""

    def test_donnee_changee_200_avec_nouvel_etag(self):
        """The data changed since the received ETag: 200, new body, new ETag; the client replaces its
        memory.
        """
        app = app_a_corps(b'{"v": 1}')
        conditionne = Conditions(app)
        statut, entetes, corps = asyncio.run(
            _appeler(conditionne, "/v2/pulse", INTERFACE))
        self.assertEqual((statut, corps), (200, b'{"v": 1}'))
        etag_avant = entetes["etag"]
        app = app_a_corps(b'{"v": 2}')
        conditionne = Conditions(app)
        statut, entetes, corps = asyncio.run(_appeler(
            conditionne, "/v2/pulse",
            INTERFACE + [("If-None-Match", etag_avant)]))
        self.assertEqual(statut, 200)
        self.assertEqual(corps, b'{"v": 2}')
        self.assertNotEqual(entetes["etag"], etag_avant)

    def test_etag_deja_pose_pas_retouche(self):
        """A response that already carries an ETag (static files, thumbnails) goes through intact: its
        If-None-Match is its own, never the 304 from here.
        """
        conditionne = Conditions(app_a_corps(b'{"v": 1}', etag='"a elle"'))
        statut, entetes, corps = asyncio.run(_appeler(
            conditionne, "/v2/pulse",
            INTERFACE + [("If-None-Match", empreinte(b'{"v": 1}'))]))
        self.assertEqual(statut, 200)
        self.assertEqual(entetes.get("etag"), '"a elle"')
        self.assertEqual(corps, b'{"v": 1}')

    def test_non_json_et_post_ignores(self):
        """Neither a response that is not JSON, nor a write, is touched: the conditional only concerns
        reads.
        """
        html = Conditions(app_a_corps(b"<p>page</p>", type_="text/html"))
        _, entetes, _ = asyncio.run(_appeler(html, "/v2/x", INTERFACE))
        self.assertNotIn("etag", entetes)
        ecriture = Conditions(app_a_corps(b'{"ok": true}'))
        statut, entetes, _ = asyncio.run(_appeler(
            ecriture, "/v2/x", INTERFACE, methode="POST"))
        self.assertEqual(statut, 200)
        self.assertNotIn("etag", entetes)

    def test_comparaison_faible(self):
        """`W/` and the comma-separated `If-None-Match` list match the ETag (RFC 9110, §13.1.2), as for
        the static files.
        """
        app = app_a_corps(b'{"v": 1}')
        conditionne = Conditions(app)
        etag = empreinte(b'{"v": 1}')
        for condition in (f'W/{etag}', f'{etag}, "autre"'):
            statut, _, corps = asyncio.run(_appeler(
                conditionne, "/v2/pulse", INTERFACE + [("If-None-Match", condition)]))
            self.assertEqual(statut, 304, condition)
            self.assertEqual(corps, b"")


if __name__ == "__main__":
    unittest.main()
