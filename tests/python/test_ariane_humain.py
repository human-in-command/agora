"""Signaling a human through Ariane (`POST /v2/ariane`) returned 500 (IndexError):
`delivery.emit` writes no entry for a human and the route read `ids[0]`. Expected: 409
`humain_destinataire`.

Pure unit test: neither server nor database, the route is called directly, its collaborators
replaced by mocks.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_ariane_humain.py
"""

import asyncio
import sys
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain.thread_row import Thread  # noqa: E402
from sentinel_agora.v2.domain.identity import Target, Identity  # noqa: E402
from sentinel_agora.v2.errors import AgoraError  # noqa: E402
from sentinel_agora.v2.routes import breadcrumbs  # noqa: E402
from sentinel_agora.v2.services import breadcrumbs as svc_ariane  # noqa: E402

LOUIS = Target(Identity("clara", "sentinel", "humain"), agent_id=9)
FIL = Thread(id=12, type="ferme", subject="un fil", state="ouvert")


class SigneAUnHumain(unittest.TestCase):

    def test_refus_clair_et_aucune_entree(self):
        request = SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(
            db=None, config=None)))
        body = breadcrumbs.ArianeBody(to="clara@sentinel", thread_id=12, line="va lire le fil #12")
        s = SimpleNamespace(agent_id=1, session_id=1)
        emit = AsyncMock(return_value=[])  # what the real one returns for a human
        with patch.object(breadcrumbs, "load_thread", AsyncMock(return_value=(FIL, {"agent_id": 1}))), \
                patch.object(svc_ariane.thread_actions, "kinds_of",
                             AsyncMock(return_value={"agent", "participant"})), \
                patch.object(svc_ariane.participants, "resolve", AsyncMock(return_value=[LOUIS])), \
                patch.object(svc_ariane.participants, "resolution_scope",
                             AsyncMock(return_value=(None, 1))), \
                patch.object(svc_ariane.delivery, "owner_of", AsyncMock(return_value=1)), \
                patch.object(svc_ariane.tdb, "participant",
                             AsyncMock(return_value={"agent_id": 9})), \
                patch.object(svc_ariane.guard, "guard_text", lambda *a, **k: None), \
                patch.object(breadcrumbs.actor, "from_session",
                             lambda s: SimpleNamespace(handle="a@sentinel")), \
                patch.object(svc_ariane.delivery, "emit", emit):
            with self.assertRaises(AgoraError) as ctx:
                asyncio.run(breadcrumbs.signal(request, body, s))
        e = ctx.exception
        self.assertEqual((e.status, e.body["error"]), (409, "humain_destinataire"))
        self.assertIn("For you", e.body["what_to_do"])
        self.assertTrue(e.body["why"])
        emit.assert_not_called()


if __name__ == "__main__":
    unittest.main()
