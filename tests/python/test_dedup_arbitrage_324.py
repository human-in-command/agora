"""Pure unit tests (without database or server): single source of `PREFIXES_DE_PROVIDER`,
`humain_utilisateur`, and factorization with cache of `depot_a_approuver_offre` /
`choix_par_genre`.
"""

import unittest
from unittest.mock import AsyncMock, patch

from sentinel_agora.v2 import actor
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.services import model_selection as arbitrage_svc
from sentinel_agora.v2.services import credit_failover as bc_svc
from sentinel_agora.v2.services import deck_reading as lt_svc
from sentinel_agora.v2.services import auto_successor as ra_svc
from sentinel_agora.v2.services.launch import _common as lc


class TestDeduplicationArbitrage(unittest.IsolatedAsyncioTestCase):
    def test_prefixes_de_provider_source_unique(self):
        self.assertIs(dbc.PREFIXES_OF_PROVIDER, arb.PREFIXES_OF_PROVIDER)
        self.assertIs(arbitrage_svc.PREFIXES_OF_PROVIDER, arb.PREFIXES_OF_PROVIDER)

    def test_humain_utilisateur_partage_entre_services(self):
        self.assertIs(bc_svc._human, actor.user_human)
        self.assertIs(ra_svc._human, actor.user_human)
        self.assertIs(lt_svc._human_of, actor.user_human)

    async def test_humain_utilisateur_cas_limites(self):
        self.assertIsNone(await actor.user_human(None, None))
        with patch("sentinel_agora.v2.db.identities.human_agents",
                   AsyncMock(return_value=[{"id": 5, "name": "clara", "machine": "agora",
                                            "display_name": "Clara"}])):
            act = await actor.user_human(object(), 1)
            self.assertIsNotNone(act)
            self.assertEqual(act.kind, "humain")
            self.assertEqual(act.agent_id, 5)
            self.assertEqual(act.signataire, "Clara")

    async def test_choix_par_genre_et_depot_a_approuver_offre_cachent_par_machine(self):
        choix_mock = AsyncMock(return_value=[
            {"genre": "depot", "cle": "/home/alice/projects/perso/agora", "etat": "confirme"},
        ])
        cache: dict[int, dict] = {}
        insts = [
            {"id": 10, "machine_id": 1},
            {"id": 11, "machine_id": 1},
        ]
        offre_1 = dl.Offer(
            installation_id=10, machine="sentinel", outil="claude-code",
            depots=("agora",), depots_detail=({"nom": "agora", "chemin": "/home/alice/projects/perso/agora"},),
            terminer=True, parcourir=True,
        )
        offre_2 = dl.Offer(
            installation_id=11, machine="sentinel", outil="gemini",
            depots=("agora",), depots_detail=({"nom": "agora", "chemin": "/home/alice/projects/perso/agora"},),
            terminer=True, parcourir=True,
        )
        with patch.object(lc.cdb, "choice", choix_mock):
            r1 = await lc.repository_to_approve_offer(
                None, offre_1, depot="agora", installations=insts, choice_cache=cache)
            r2 = await lc.repository_to_approve_offer(
                None, offre_2, depot="agora", installations=insts, choice_cache=cache)
        self.assertIsNone(r1)
        self.assertIsNone(r2)
        # Same `machine_id=1` for both tools: a single `cdb.choix` read.
        self.assertEqual(choix_mock.await_count, 1)


if __name__ == "__main__":
    unittest.main()
