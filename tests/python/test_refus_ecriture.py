"""The log of refused writes. Pure unit tests: neither server nor database: the route is called
with a fake request, the db layer replaced by a recorder.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_refus_ecriture.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from fastapi.exceptions import RequestValidationError  # noqa: E402

from sentinel_agora.v2.db import refusals  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import messages as rmsg  # noqa: E402
from sentinel_agora.v2.services import messages as smsg  # noqa: E402

SECRET_CONTENT = "compte rendu pour Clara : contenu qui ne doit jamais etre journalise"


def _request(ua="curl/8.5.0"):
    return SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(db=object())),
                           headers={"user-agent": ua} if ua else {})


def _session():
    return SimpleNamespace(session_id=61, agent_id=7, row={})


class JournalDesRefus(unittest.TestCase):
    def setUp(self):
        self.loop = asyncio.new_event_loop()
        self.addCleanup(self.loop.close)
        self.notes = []

        async def noter(db, **kw):
            self.notes.append(kw)
            return 1
        p = mock.patch.object(smsg.refusals, "record", noter)
        p.start()
        self.addCleanup(p.stop)

    def _post(self, leve, req=None):
        async def faux(*a, **k):
            if leve is None:
                return "201"
            raise leve
        with mock.patch.object(rmsg, "_post_message", faux):
            return self.loop.run_until_complete(
                rmsg.post_message(43, req or _request(), False, _session()))

    def test_refus_agora_journalise_sans_contenu_puis_rendu_tel_quel(self):
        e = AgoraError(409, "non_recus", why="2 message(s)…", what_to_do="Lire",
                       thread_id=43, missed=[f"#1 x@y : {SECRET_CONTENT}"])
        with self.assertRaises(AgoraError) as ctx:
            self._post(e)
        self.assertIs(ctx.exception, e)  # the original refusal, intact
        self.assertEqual(len(self.notes), 1)
        n = self.notes[0]
        self.assertEqual((n["session_id"], n["agent_id"], n["thread_id"], n["operation"],
                          n["status"], n["code"], n["user_agent"]),
                         (61, 7, 43, "message", 409, "non_recus", "curl/8.5.0"))
        self.assertTrue(n["at"])
        # Negative proof: nothing of the content or of the refusal detail was passed.
        self.assertNotIn(SECRET_CONTENT, repr(n))
        self.assertEqual(set(n), {"at", "session_id", "agent_id", "thread_id", "operation",
                                  "status", "code", "user_agent"})

    def test_validation_journalisee_en_champ_invalide(self):
        with self.assertRaises(RequestValidationError):
            self._post(RequestValidationError([{"loc": ("body",), "msg": "x"}]))
        self.assertEqual([(n["status"], n["code"]) for n in self.notes],
                         [(422, "champ_invalide")])

    def test_ecriture_acceptee_ne_journalise_rien(self):
        self.assertEqual(self._post(None), "201")
        self.assertEqual(self.notes, [])

    def test_autre_exception_non_journalisee(self):
        # A failure (500) is not a write refusal: it goes through, without a line.
        with self.assertRaises(RuntimeError):
            self._post(RuntimeError("panne"))
        self.assertEqual(self.notes, [])

    def test_journal_en_panne_ne_change_pas_la_reponse(self):
        async def casse(db, **kw):
            raise OSError("disque plein")
        e = AgoraError(422, "secret_refuse", why="w", what_to_do="t")
        with mock.patch.object(smsg.refusals, "record", casse), \
                self.assertLogs("agora.v2.refus", "ERROR"):
            with self.assertRaises(AgoraError) as ctx:
                self._post(e)
        self.assertIs(ctx.exception, e)


class UserAgent(unittest.TestCase):
    def test_borne_et_une_ligne(self):
        self.assertIsNone(refusals.user_agent_court(None))
        self.assertIsNone(refusals.user_agent_court("   "))
        self.assertEqual(refusals.user_agent_court("a\n b"), "a b")
        self.assertEqual(len(refusals.user_agent_court("x" * 500)), refusals.USER_AGENT_MAX)


if __name__ == "__main__":
    unittest.main()
