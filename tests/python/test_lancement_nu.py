"""`GET /v2/ui/lancement`, the spawn offers WITHOUT a thread (« Nouveau fil » form). Neither
server nor real database: the route is called directly, `offres` replaced by dummy offers,
and `vue_fil` serves as reference (same thing minus `actions`).

    .venv/bin/python -m unittest discover -s tests/python -p test_lancement_nu.py
"""

import asyncio
import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path
from types import SimpleNamespace
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.routes import messages  # noqa: E402,F401 breaks the requests <-> messages cycle
from sentinel_agora.v2.routes import ui  # noqa: E402
from sentinel_agora.v2.services.launch import views  # noqa: E402
from sentinel_agora.v2.compat import routes as v3  # noqa: E402

NOW = datetime(2026, 10, 1, 12, 0, tzinfo=timezone.utc)
INST = {"id": 1, "machine": "sentinel", "outil": "claude-code", "mesure_le": NOW,
        "capacites": {"presentes": {dl.TYPE_LAUNCH: {}, dl.TYPE_TERMINATE: {}},
                      "depots": ["depot-a", "depot-b"], "permission": "bypassPermissions"}}
OFFRES = dl.offers([INST], NOW, 90, lambda v: v)


async def _offres_factices(db, utilisateur):
    return OFFRES


async def _aucune_action(db, thread_id, types):
    return []


async def _aucun_indisponible(db, utilisateur, offers):
    return []


class LancementSansFil(unittest.TestCase):
    def call_row(self, actif):
        req = SimpleNamespace(app=SimpleNamespace(state=SimpleNamespace(db=None)))
        # on behalf of the signed-in user; the thread, read by `load_thread` (its scope guard), is
        # replaced.
        op = SimpleNamespace(user_id=1)
        with mock.patch.object(views, "offers", _offres_factices), \
                mock.patch.object(views, "indisponibles", _aucun_indisponible), \
                mock.patch.object(views, "actif", lambda: actif), \
                mock.patch.object(views.adb, "thread_actions", _aucune_action), \
                mock.patch.object(ui.operations, "load_thread", mock.AsyncMock()):
            loop = asyncio.new_event_loop()
            try:
                nu = loop.run_until_complete(ui.operations.ui_bare_launch(req, op=op))
                fil = loop.run_until_complete(ui.operations.ui_launch(1, req, op=op))
            finally:
                loop.close()
        return nu, fil

    def test_offres_sans_fil(self):
        nu, _ = self.call_row(True)
        nu = v3.rule("GET", "/api/v3/ui/launch").response.to_old(nu)
        # and the machines that do not spawn, with their reason.
        self.assertEqual(set(nu), {"actif", "offres", "indisponibles"})
        self.assertIs(nu["actif"], True)
        self.assertEqual([o["machine"] for o in nu["offres"]], ["sentinel"])
        self.assertEqual(nu["offres"][0]["depots"], ["depot-a", "depot-b"])

    def test_meme_chose_que_la_route_du_fil_moins_les_actions(self):
        nu, fil = self.call_row(True)
        self.assertEqual(fil["actions"], [])
        self.assertEqual(nu, {k: v for k, v in fil.items() if k != "actions"})

    def test_interrupteur_coupe(self):
        nu, _ = self.call_row(False)
        self.assertIs(nu["active"], False)

    def test_route_enregistree_avec_la_garde_operateur(self):
        routes = [r for r in ui.operations.router.routes if r.path == "/api/v3/ui/launch" and "GET" in r.methods]
        self.assertEqual([sorted(r.methods) for r in routes], [["GET"]])
        garde = {d.call.__name__ for d in routes[0].dependant.dependencies}
        fil = [r for r in ui.operations.router.routes
               if r.path == "/api/v3/ui/threads/{thread_id}/launch" and "GET" in r.methods][0]
        self.assertEqual(garde, {d.call.__name__ for d in fil.dependant.dependencies})


if __name__ == "__main__":
    unittest.main()
