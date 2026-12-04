"""Sending a message through the interface (POST /api/ui/message) answered « Erreur non prevue
(AttributeError) » for a message that was nonetheless recorded (once resent as a duplicate).
The cause: the read connection is shared by all coroutines; `fetchone`/`fetchall` yielded
control between `execute`, the read and `close`. A statement of another read left open keeps
the connection's read transaction, its snapshot from before the message's commit, and
`vue_de` re-read the new message as absent.
PURE tests: neither database nor server (connection and queries simulated).
"""

import asyncio
import unittest
from unittest import mock

from sentinel_agora.v2.services import messages as smsg


class _Msg:
    def __init__(self, mid, thread_id=141):
        self.id = mid
        self.thread_id = thread_id

    def vue(self, masques=False):
        return {"id": self.id, "thread_id": self.thread_id}


def _run(coro):
    return asyncio.run(coro)


class VueDe(unittest.TestCase):
    """`vue_de` never crashes for a recorded message."""

    def _vue(self, lu, relu):
        get = mock.AsyncMock(return_value=lu)
        via = mock.AsyncMock(return_value=relu)
        with mock.patch.object(smsg.mdb, "get", get), \
                mock.patch.object(smsg.mdb, "get_via_writer", via), \
                mock.patch.object(smsg, "marks_without_repository", mock.AsyncMock(return_value={})):
            return _run(smsg.view_for(object(), 8705)), get, via

    def test_lecture_figee_relit_sur_la_connexion_d_ecriture(self):
        """The experience: the read alone returns None, the message exists."""
        vue, _, via = self._vue(None, _Msg(8705))
        self.assertEqual(vue, {"id": 8705, "thread_id": 141})
        via.assert_awaited_once()

    def test_lecture_a_jour_ne_relit_pas(self):
        vue, _, via = self._vue(_Msg(8705), None)
        self.assertEqual(vue["id"], 8705)
        via.assert_not_awaited()

    def test_introuvable_partout_vue_minimale(self):
        vue, _, _ = self._vue(None, None)
        self.assertEqual(vue["id"], 8705)
        self.assertIn("8705", vue["note"])

    def test_une_vraie_erreur_de_lecture_n_est_pas_masquee(self):
        class Panne(Exception):
            pass
        with mock.patch.object(smsg.mdb, "get", mock.AsyncMock(side_effect=Panne())):
            with self.assertRaises(Panne):
                _run(smsg.view_for(object(), 8705))


if __name__ == "__main__":
    unittest.main()
