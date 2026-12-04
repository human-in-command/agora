"""The `openrouter` account served by OpenCode, treated as a generic
subscription: backup in everyday arbitration, candidate for the small hands,
`:free` models only, taken from the machine's offer. Pure, no database."""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import model_descriptions as cat
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import tools as do

NOW = datetime(2026, 11, 28, 22, 0, 0, tzinfo=timezone.utc)
FUTURE = "2026-11-29T00:00:00Z"
FREE = "openrouter/nvidia/nemotron-3.5-super-vl:free"


def _view(*, zai_5h=40.0, openrouter_day=5.0):
    return {"comptes": [
        {"provider": "zai", "libelle": "GLM", "pression": zai_5h, "sature": False, "secours": False,
         "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTURE}]},
        {"provider": "openrouter", "libelle": "OpenRouter (OpenCode)", "pression": openrouter_day,
         "sature": openrouter_day >= 100, "secours": True,
         "fenetres": [{"fenetre": "jour", "utilisation": openrouter_day, "remise_le": FUTURE}]},
    ]}


def _offers():
    return [
        {"outil": "zcode", "modeles": [{"id": "glm-5.3-flash"}, {"id": "glm-5.4"}]},
        {"outil": "opencode", "modeles": [{"id": "openrouter/openai/gpt-4o-mini"}, {"id": FREE}]},
    ]


class TestOpenRouterAccount(unittest.TestCase):
    def test_tool_sheet(self):
        self.assertEqual(do.welcome_sheet("opencode")["fournisseur"], "openrouter")
        self.assertTrue(do.welcome_sheet("opencode")["releve_auto"])
        self.assertIn("openrouter", arb.DEFAULT_FALLBACK)
        self.assertEqual(arb.DEFAULT_TOOL_OF_PROVIDER["openrouter"], "opencode")

    def test_free_models_only(self):
        self.assertTrue(arb.offer_model_allowed("openrouter", FREE))
        self.assertFalse(arb.offer_model_allowed("openrouter", "openrouter/openai/gpt-4o-mini"))
        self.assertEqual(cat.describe_model(FREE)["rang"], arb.SMALL_HANDS_RANK)
        self.assertIsNone(cat.describe_model("openrouter/openai/gpt-4o-mini"))

    def test_excluded_by_default_when_zdr_required(self):
        self.assertTrue(arb.OPENROUTER_AUTO_LAUNCH)
        c = dbc.choose_best_candidate(rang=10, arbitration_preview=_view(), offers_machine=_offers(), now=NOW)
        self.assertNotEqual(c["provider"], "openrouter")

    def test_small_hands_candidate_when_zdr_exempt(self):
        c = dbc.choose_best_candidate(rang=10, arbitration_preview=_view(), offers_machine=_offers(),
                                      now=NOW, zdr_required=False)
        self.assertEqual((c["outil"], c["modele"], c["provider"]), ("opencode", FREE, "openrouter"))

    def test_backup_beyond_small_hands(self):
        c = dbc.choose_best_candidate(rang=20, arbitration_preview=_view(), offers_machine=_offers(),
                                      now=NOW, zdr_required=False)
        self.assertEqual(c["outil"], "zcode")

    def test_spent_day_gives_way(self):
        c = dbc.choose_best_candidate(rang=10, arbitration_preview=_view(openrouter_day=100.0),
                                      offers_machine=_offers(), now=NOW, zdr_required=False)
        self.assertEqual(c["outil"], "zcode")

    def test_arbiter_category(self):
        models = [arb.AvailableModel(FREE, 10, "openrouter", outil="opencode"),
                  arb.AvailableModel("glm-5.4", 20, "zai", outil="zcode"),
                  arb.AvailableModel("composer-2", 20, "cursor", outil="cursor-agent")]
        a = arb.Arbiter(tolerance_rang=10)
        self.assertEqual([m.id for m in a.category(models, 10)], [FREE, "glm-5.4"])
        self.assertEqual([m.id for m in a.category(models, 20)], ["glm-5.4"])


if __name__ == "__main__":
    unittest.main()
