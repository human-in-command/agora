"""The server-side arbitration view: account pressures and recommendation per level, read from
a fake database.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_arbitrage_service_319.py
"""

import unittest

from sentinel_agora.v2.services import model_selection


class FausseBase:
    """Two queries: the owner's accounts, then their quotas."""

    def __init__(self, comptes, quotas):
        self.comptes, self.quotas = comptes, quotas

    async def fetchall(self, sql, params=()):
        if "FROM tool_accounts" in sql:
            return self.comptes
        if "FROM quotas" in sql:
            return self.quotas
        return []


COMPTES = [
    {"id": 1, "provider": "anthropic", "libelle": "Claude", "type": "abonnement",
     "capacites": None, "cree_le": "", "cle": "a", "proprietaire": 7},
    {"id": 2, "provider": "google", "libelle": "Google", "type": "abonnement",
     "capacites": None, "cree_le": "", "cle": "g", "proprietaire": 7},
    {"id": 3, "provider": "zai", "libelle": "GLM", "type": "abonnement",
     "capacites": None, "cree_le": "", "cle": "z", "proprietaire": 7},
    {"id": 4, "provider": "cursor", "libelle": "Acme", "type": "abonnement",
     "capacites": None, "cree_le": "", "cle": "c", "proprietaire": 7},
]
QUOTAS = [
    {"compte_id": 1, "fenetre": "semaine", "utilisation": 100.0, "remise_le": None,
     "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
    {"compte_id": 2, "fenetre": "semaine", "utilisation": 87.0, "remise_le": None,
     "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
    {"compte_id": 3, "fenetre": "5h", "utilisation": 19.7, "remise_le": None,
     "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
    {"compte_id": 3, "fenetre": "semaine", "utilisation": 24.0, "remise_le": None,
     "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
    {"compte_id": 4, "fenetre": "cycle", "utilisation": 38.2, "remise_le": None,
     "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
]


class VueArbitrage(unittest.IsolatedAsyncioTestCase):
    async def test_pressions_et_recommandations(self):
        v = await model_selection.vue(FausseBase(COMPTES, QUOTAS), 7)
        pressions = {c["provider"]: c["pression"] for c in v["comptes"]}
        self.assertAlmostEqual(pressions["anthropic"], 115.0)
        self.assertAlmostEqual(pressions["google"], 95.5)
        self.assertAlmostEqual(pressions["zai"], 25.7, delta=0.1)
        # rank 20: the least pressed equivalent is GLM-5.3 (zai, Sonnet level)
        self.assertEqual(v["niveaux"][20]["role"], "agent")
        self.assertEqual(v["niveaux"][20]["modele"], "glm-5.3")
        self.assertEqual(v["niveaux"][20]["compte"], "zai")
        self.assertFalse(v["niveaux"][20]["sature"])
        self.assertIn("discarded", v["niveaux"][20]["explication"])
        # rank 30 (coordinator): the notch under the level (GLM-5.3 high, zai, 25.7) never
        # comes before an exact member away from its threshold: Google (95.5) wins over
        # saturated Anthropic (115.0); never Carbon nor GLM-5.4 (both out of arbitration),
        # nor an opus 5.5 duplicate
        self.assertEqual(v["niveaux"][30]["role"], "coordinateur")
        self.assertEqual(v["niveaux"][30]["modele"], "gemini-4-neon-high")
        self.assertEqual(v["niveaux"][30]["compte"], "google")
        self.assertFalse(v["niveaux"][30]["sature"])
        self.assertNotIn("carbon", v["niveaux"][30]["explication"])
        self.assertNotIn("glm-5.4", v["niveaux"][30]["explication"])
        self.assertNotIn("claude-opus-5.5", v["niveaux"][30]["explication"])
        self.assertIn("discarded glm-5.3-high (zai, pressure 26 — one notch below level)",
                      v["niveaux"][30]["explication"])
        # rank 40 (expert): Anthropic saturated -> Google takes over directly at rank 40 with
        # gemini-4-neon-xhigh!
        self.assertEqual(v["niveaux"][40]["role"], "expert")
        self.assertFalse(v["niveaux"][40]["sature"])
        self.assertEqual(v["niveaux"][40]["modele"], "gemini-4-neon-xhigh")
        self.assertEqual(v["niveaux"][40]["compte"], "google")
        self.assertNotIn("claude-fable-5-2", v["niveaux"][40]["explication"])
        # The reserved level at the wall is shown as such, with no replacement.
        self.assertEqual(v["niveaux"][50]["modele"], "claude-fable-5-2")
        self.assertTrue(v["niveaux"][50]["sature"])
        self.assertNotIn("repli", v["niveaux"][50])
        # If Anthropic AND Google are saturated at 100 %, rank 40 is saturated and falls back to
        # the notch under the coordinators (zai: the best rank still free), never GLM-5.4
        quotas_2_sat = [
            dict(q, utilisation=100.0) if q["compte_id"] == 2 else q for q in QUOTAS
        ]
        v_sat = await model_selection.vue(FausseBase(COMPTES, quotas_2_sat), 7)
        self.assertTrue(v_sat["niveaux"][40]["sature"])
        self.assertEqual(v_sat["niveaux"][40]["repli"]["modele"], "glm-5.3-high")
        self.assertEqual(v_sat["niveaux"][40]["repli"]["role"], "coordinateur")
        self.assertEqual(v_sat["niveaux"][40]["repli"]["rang"], 29)
        # backup marked on cursor
        par_p = {c["provider"]: c for c in v["comptes"]}
        self.assertTrue(par_p["anthropic"]["sature"])
        self.assertTrue(par_p["cursor"]["secours"])

    async def test_explication_pour_modele(self):
        v = await model_selection.vue(FausseBase(COMPTES, QUOTAS), 7)
        ligne = await model_selection.explanation_for_model(
            FausseBase(COMPTES, QUOTAS), 7, "gemini-4-neon-medium")
        self.assertIsNotNone(ligne)
        self.assertIn("glm-5.3", ligne)
        self.assertEqual(model_selection.explanation_of_view(v, "gemini-4-neon-medium"), ligne)
        self.assertIsNone(model_selection.explanation_of_view(v, "modele-inconnu"))
        self.assertIsNone(await model_selection.explanation_for_model(
            FausseBase(COMPTES, QUOTAS), 7, "modele-inconnu"))

    async def test_sans_base_ou_sans_compte(self):
        self.assertEqual(await model_selection.vue(None, 7), {"comptes": [], "niveaux": {}})
        self.assertEqual(await model_selection.vue(FausseBase([], []), 7),
                         {"comptes": [], "niveaux": {}})

    async def test_sans_quota_mesure(self):
        v = await model_selection.vue(FausseBase(COMPTES, []), 7)
        self.assertEqual(v, {"comptes": [], "niveaux": {}})

    async def test_scoped_quotas_scored_and_antigravity_claude_proposed(self):
        scoped_quotas = [
            {"compte_id": 1, "scope": "", "fenetre": "semaine", "utilisation": 74.0, "remise_le": None,
             "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
            {"compte_id": 1, "scope": "fable", "fenetre": "semaine", "utilisation": 100.0, "remise_le": None,
             "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
            {"compte_id": 2, "scope": "gemini", "fenetre": "semaine", "utilisation": 76.0, "remise_le": None,
             "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
            {"compte_id": 2, "scope": "claude-gpt", "fenetre": "semaine", "utilisation": 0.0, "remise_le": None,
             "mesure_le": "", "source": "", "fiabilite": "observe", "machine": None},
        ]
        v = await model_selection.vue(FausseBase(COMPTES, scoped_quotas), 7)
        by_prov = {c["provider"]: c for c in v["comptes"]}
        # Google's claude-gpt bucket is computed in `portees` at 0.0 pressure...
        self.assertEqual(by_prov["google"]["portees"]["claude-gpt"]["pression"], 0.0)
        self.assertAlmostEqual(by_prov["google"]["portees"]["gemini"]["pression"], 79.0)
        # ...and proposed for automatic launch at rank 30: Claude Opus through
        # Antigravity (claude-gpt at 0) wins over Anthropic Opus (74) and Gemini (79).
        self.assertEqual(v["niveaux"][30]["outil"], "gemini")
        self.assertEqual(v["niveaux"][30]["modele"], "claude-opus-5-5")
        # At rank 40, Fable's own scope is saturated (100%), so Gemini Neon xhigh wins.
        self.assertEqual(v["niveaux"][40]["outil"], "gemini")
        self.assertEqual(v["niveaux"][40]["modele"], "gemini-4-neon-xhigh")


if __name__ == "__main__":
    unittest.main()
