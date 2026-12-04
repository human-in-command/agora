"""Hand off several sessions at once (`POST /v2/ui/sessions/relais`). PURE unit tests: neither
database nor server.

- the batch (`domain.relais.verifier_lot`): 1 to 10 sessions, duplicates discarded in order;
  beyond 10, 422 `trop_de_sessions`; empty, 422 `champ_invalide`;
- the handoffs go ONE AFTER THE OTHER (a loop that awaits each), never at the same time: a
  fake `demander` proves it, without database (`relais.demander_lot` with an injected
  gesture);
- the shape of the result, and a refusal does not stop the batch;
- the route body.
"""

import asyncio
import unittest

from sentinel_agora.v2.domain import handoffs as dr
from sentinel_agora.v2.domain.refus import RefusDomaine
from sentinel_agora.v2.errors import AgoraError


class Lot(unittest.TestCase):

    def test_borne(self):
        self.assertEqual(dr.HANDOFF_BATCH_MAX, 10)

    def test_doublons_ecartes_dans_l_ordre(self):
        self.assertEqual(dr.check_batch([5, 3, 5, 9, 3]), [5, 3, 9])

    def test_dix_au_plus(self):
        self.assertEqual(dr.check_batch(list(range(1, 11))), list(range(1, 11)))
        with self.assertRaises(RefusDomaine) as c:
            dr.check_batch(list(range(1, 12)))
        e = c.exception
        self.assertEqual((e.status, e.body["error"]), (422, "trop_de_sessions"))
        self.assertIn("10", e.body["why"])
        self.assertIn("11", e.body["why"])

    def test_doublons_ne_comptent_pas(self):
        self.assertEqual(len(dr.check_batch(list(range(1, 11)) * 2)), 10)

    def test_vide(self):
        with self.assertRaises(RefusDomaine) as c:
            dr.check_batch([])
        self.assertEqual(c.exception.body["error"], "champ_invalide")


class ALaSuite(unittest.TestCase):

    def test_un_a_la_fois_et_un_refus_n_arrete_pas(self):
        from sentinel_agora.v2.services import handoffs as srel
        en_cours, max_en_cours, ordre = 0, 0, []

        async def faux(sid):
            nonlocal en_cours, max_en_cours
            en_cours += 1
            max_en_cours = max(max_en_cours, en_cours)
            await asyncio.sleep(0)
            ordre.append(sid)
            en_cours -= 1
            if sid == 2:
                raise AgoraError(409, "relais_en_cours", why="deja", what_to_do="attendre")
            return {"relais": {"id": 100 + sid}, "ligne": f"l{sid}", "fin": {}}

        out = asyncio.run(srel.batched_handoff([1, 2, 3, 1], faux))
        self.assertEqual(max_en_cours, 1)
        self.assertEqual(ordre, [1, 2, 3])
        self.assertEqual(out["faites"], 2)
        self.assertEqual(out["refusees"], 1)
        self.assertEqual(out["resultats"][0], {"session_id": 1, "ok": True,
                                               "relais": {"id": 101}, "ligne": "l1"})
        self.assertEqual(out["resultats"][1], {"session_id": 2, "ok": False, "statut": 409,
                                               "code": "relais_en_cours", "raison": "deja"})

    def test_trop_de_sessions_avant_tout_geste(self):
        from sentinel_agora.v2.services import handoffs as srel
        appels = []

        async def faux(sid):
            appels.append(sid)
            return {}

        with self.assertRaises(RefusDomaine):
            asyncio.run(srel.batched_handoff(list(range(1, 12)), faux))
        self.assertEqual(appels, [])


class Corps(unittest.TestCase):

    def test_corps(self):
        from sentinel_agora.v2.routes.ui import operations
        self.assertEqual(operations.UiHandoffBatchBody(sessions=[1, 2]).sessions, [1, 2])
        with self.assertRaises(Exception):
            operations.UiHandoffBatchBody(sessions=[1], autre=True)


if __name__ == "__main__":
    unittest.main()
