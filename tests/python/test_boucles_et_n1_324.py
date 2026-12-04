"""Pure unit tests (without database, server or real waiting): phase shift of the 7 loops of
60 s (`decalages_boucles`, `boucle_periodique`) and removal of the N+1 `derniere_auto_le` in
`bascule_credit.examiner_proprietaire`.
"""

import asyncio
import logging
import unittest
from datetime import datetime, timezone
from types import SimpleNamespace
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2 import sweeper
from sentinel_agora.v2.actor import Actor
from sentinel_agora.v2.services import credit_failover as bc
from sentinel_agora.v2.services._loop import periodic_loop

NOW = datetime(2026, 11, 24, 18, 10, 0, tzinfo=timezone.utc)
FUTUR = "2026-11-24T23:00:00Z"


class TestBouclesEtN1(unittest.IsolatedAsyncioTestCase):
    def test_decalages_boucles_etales_sur_la_minute(self):
        d = sweeper.loop_offsets(7, 60.0)
        self.assertEqual(len(d), 7)
        self.assertEqual(d[0], 0.0)
        # Strictly increasing and all < 60 s: no phase collision
        self.assertEqual(list(d), sorted(set(d)))
        for a, b in zip(d, d[1:]):
            self.assertGreaterEqual(b - a, 8.0)
        self.assertLess(d[-1], 60.0)
        self.assertEqual(sweeper.loop_offsets(0, 60.0), ())

    async def test_boucle_periodique_dephasage_et_resilience_erreur(self):
        attentes = []
        appels = 0

        async def faux_sleep(s):
            attentes.append(s)
            if len(attentes) >= 3:
                raise asyncio.CancelledError

        async def pas():
            nonlocal appels
            appels += 1
            if appels == 1:
                raise RuntimeError("erreur transitoire")

        log = logging.getLogger("test.boucle.324")
        with (
            patch("sentinel_agora.v2.services._loop.asyncio.sleep", side_effect=faux_sleep),
            self.assertLogs(log, level="ERROR") as cap,
            self.assertRaises(asyncio.CancelledError),
        ):
            await periodic_loop(pas, 60.0, log=log, nom="sonde", delai_initial_s=12.5)

        self.assertEqual(attentes, [12.5, 60.0, 60.0])
        self.assertEqual(appels, 2)
        self.assertIn("sonde : passage en echec", cap.output[0])

    async def test_derniere_auto_le_lue_une_seule_fois_sur_plusieurs_sessions_exclues(self):
        bc._alerts_envoyees.clear()
        bc._owner_locks.clear()
        sessions = [
            SimpleNamespace(id=10 + i, agent_id=1, agent_type="zcode", capacites={},
                            machine="sentinel", modele="GLM-5.3", en_tour=False,
                            started_at=NOW.isoformat().replace("+00:00", "Z"),
                            name="agora-zcode", code=f"c{i}", role=f"S{i}")
            for i in range(4)
        ]
        vue = {
            "comptes": [
                {"provider": "zai", "libelle": "GLM", "pression": 138.0,
                 "sature": False, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": 92.0, "remise_le": FUTUR}]},
                {"provider": "google", "libelle": "Google", "pression": 15.0,
                 "sature": False, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": 10.0, "remise_le": FUTUR}]},
            ],
        }
        offres = [
            SimpleNamespace(machine="sentinel", outil="zcode", modeles=()),
            SimpleNamespace(machine="sentinel", outil="gemini",
                            modeles=({"id": "gemini-4-neon-medium"},)),
        ]
        ctx_fin = {s.id: {"fin": SimpleNamespace(mode="processus", via="lancement"), "lancement": None}
                   for s in sessions}
        derniere_mock = AsyncMock(return_value=None)

        with (
            patch.object(bc.clock, "now_dt", return_value=NOW),
            patch.object(bc.arbitration_svc, "vue", AsyncMock(return_value=vue)),
            patch.object(bc, "_open_sessions", AsyncMock(return_value=sessions)),
            patch.object(bc.radb, "setting", AsyncMock(return_value={"on_quota": True})),
            patch.object(bc.launch_svc, "offers", AsyncMock(return_value=offres)),
            patch.object(bc.rdb, "active_of", AsyncMock(return_value=None)),
            patch.object(bc.launch_svc, "contexts_end", AsyncMock(return_value=ctx_fin)),
            patch.object(bc, "_human", AsyncMock(return_value=Actor("humain", 1, None, "clara@agora", "Clara"))),
            patch.object(bc.radb, "state_session", AsyncMock(return_value={"exclue": True, "refus_le": None})),
            patch.object(bc.radb, "already_relayed", AsyncMock(return_value=False)),
            patch.object(bc.radb, "feedback_of", AsyncMock(return_value=None)),
            patch.object(bc.radb, "last_abandonment_at", AsyncMock(return_value=None)),
            patch.object(bc.radb, "last_auto_at", derniere_mock),
        ):
            res = await bc.examiner_owner(object(), SimpleNamespace(), 1, max_bascules=1)

        self.assertEqual(res, {"alertes": 0, "bascules": []})
        # 4 candidate sessions evaluated, but a single `derniere_auto_le` query
        self.assertEqual(derniere_mock.await_count, 1)


if __name__ == "__main__":
    unittest.main()
