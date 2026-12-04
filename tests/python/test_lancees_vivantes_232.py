"""Part 1: the spawner, or its successor, sees its spawned sessions still alive (`agora moi`,
handoff instruction). Pure domain: neither database nor server.
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import launch as dl

NOW = datetime(2026, 11, 17, 22, 0, tzinfo=timezone.utc)


def ligne(**k):
    base = {"action_id": 5106, "etat": "faite", "demande_le": "2026-11-17T21:00:00Z",
            "fil_origine": 1838, "role_demande": "Dev TK-232", "sujet": "Dev TK-232",
            "session_id": 2762, "code": "juteh", "role": None, "started_at":
            "2026-11-17T21:01:00Z", "mesure_du": None, "message_le": None}
    base.update(k)
    return base


class LanceesVivantes(unittest.TestCase):
    def test_vue(self):
        [v] = dl.lancees_vivantes([ligne(role="renommee", message_at="2026-11-17T21:20:00Z",
                                         mesure_du="2026-11-17T21:30:00+00:00")], {2000}, NOW)
        self.assertEqual(v["action_id"], 5106)
        self.assertEqual(v["code"], "juteh")
        self.assertEqual(v["role"], "renommee")          # the current role wins
        self.assertEqual(v["fil"], {"id": 1838, "sujet": "Dev TK-232"})
        self.assertTrue(v["declaree"])
        self.assertEqual(v["derniere_activite"], "2026-11-17T21:30:00+00:00")
        self.assertEqual((v["depuis_s"], v["activite_s"]), (3600, 1800))

    def test_sans_activite_son_debut(self):
        [v] = dl.lancees_vivantes([ligne()], set(), NOW)
        self.assertEqual(v["role"], "Dev TK-232")      # the requested role
        self.assertEqual(v["derniere_activite"], "2026-11-17T21:01:00Z")

    def test_pas_encore_declaree(self):
        [v] = dl.lancees_vivantes([ligne(session_id=None, code=None, started_at=None,
                                         etat="en_cours", fil_origine=None)], set(), NOW)
        self.assertFalse(v["declaree"])
        self.assertIsNone(v["derniere_activite"])
        self.assertIsNone(v["fil"])

    def test_sa_propre_releve_ecartee(self):
        """The handoff an old session requested is in the lineage: it is not a spawned session to
        terminate.
        """
        self.assertEqual(dl.lancees_vivantes([ligne(session_id=7)], {7, 3}, NOW), [])

    def test_ligne_de_consigne(self):
        self.assertIsNone(dl.line_launched([]))
        l = dl.line_launched([{"action_id": 1, "role": "r" * 60}, {"action_id": 2, "role": None}]
                             + [{"action_id": i, "role": "x"} for i in range(3, 10)])
        self.assertIn("n° 1 « " + "r" * 29 + "… »", l)
        self.assertIn("n° 2,", l)
        self.assertIn("… et 3 autres", l)
        self.assertIn("agora terminer --action", l)
        self.assertIn("garder au repos", l)
        self.assertNotIn("0,5 Go", l)

    def test_agora_332_fiche_sans_alerte_memoire_et_avec_garde_au_repos(self):
        from pathlib import Path
        rules = (Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "rules.md").read_text(encoding="utf-8")
        self.assertNotIn("0,5 Go", rules)
        self.assertIn("garde la session au repos", rules)
        self.assertIn("agora terminer --action <n>", rules)


if __name__ == "__main__":
    unittest.main()
