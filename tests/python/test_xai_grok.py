"""The `xai` account served by Grok Build (`grok`), treated as a generic
non-ZDR subscription whose models come from the machine's offer. Pure, no
database."""

import unittest
from datetime import datetime, timezone
from unittest.mock import patch

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import model_descriptions as cat
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import tools as do
from sentinel_agora.v2.domain import zdr

NOW = datetime(2026, 11, 29, 2, 0, 0, tzinfo=timezone.utc)
FUTURE = "2026-12-06T00:00:00Z"


def _view(*, zai_5h=40.0, xai_windows=()):
    return {"comptes": [
        {"provider": "zai", "libelle": "GLM", "pression": zai_5h, "sature": False, "secours": False,
         "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTURE}]},
        {"provider": "xai", "libelle": "xAI (Grok Build)", "pression": 0.0,
         "sature": any(w.get("utilisation", 0) >= 100 for w in xai_windows), "secours": False,
         "fenetres": list(xai_windows)},
    ]}


def _offers():
    return [
        {"outil": "zcode", "modeles": [{"id": "glm-5.4"}]},
        {"outil": "grok", "modeles": [{"id": "grok-build"}, {"id": "grok-4.7"}]},
    ]


class TestXAIGrokAccount(unittest.TestCase):
    def test_tool_sheet_and_mappings(self):
        sheet = do.welcome_sheet("grok")
        self.assertEqual(sheet["nom"], "Grok Build")
        self.assertEqual(sheet["fournisseur"], "xai")
        self.assertEqual(sheet["compte"], "xai")
        self.assertTrue(sheet["releve_auto"])
        self.assertTrue(sheet["confiance_depot"])
        self.assertIn("auth.x.ai", sheet["reconnexion"]["hotes"])
        self.assertEqual(do.TOOL_ACCOUNTS["xai"], "xAI")
        self.assertEqual(arb.DEFAULT_TOOL_OF_PROVIDER["xai"], "grok")
        self.assertIn("xai", arb.OFFER_CATALOGUE_PROVIDERS)

    def test_non_zdr_excluded_by_default(self):
        self.assertIn("xai", arb.NON_ZDR_PROVIDERS)
        self.assertFalse(arb.provider_guarantees_zdr("xai"))
        self.assertFalse(zdr.tool_guarantees_zdr("grok"))

        details = [[{"nom": "secret-repo", "chemin": "/home/u/secret-repo"}]]
        with self.assertRaises(dl.Refusal) as ctx:
            zdr.check_tool_allowed("grok", depot="secret-repo", depots_details=details)
        self.assertEqual(ctx.exception.statut, 422)
        self.assertEqual(ctx.exception.code, "zdr_required")

        # Allowed once the repository is explicitly marked as not requiring ZDR.
        choices = {zdr.ZDR_CHOICE_KIND: {"/home/u/secret-repo": "exclu"}}
        zdr.check_tool_allowed("grok", depot="secret-repo", depots_details=details,
                               choice_of_machine=choices)

    def test_models_described_from_offer(self):
        self.assertTrue(arb.offer_model_allowed("xai", "grok-build"))
        self.assertTrue(arb.offer_model_allowed("xai", "grok-4.7"))
        self.assertEqual(cat.describe_model("grok-build")["rang"], 20)
        self.assertEqual(cat.describe_model("grok-build-0.1")["rang"], 20)
        self.assertEqual(cat.describe_model("grok-4.7")["rang"], 30)

    def test_feature_gate_and_arbitration(self):
        # Held out of automatic arbitration until real-session validation flips XAI_AUTO_LAUNCH.
        self.assertFalse(arb.XAI_AUTO_LAUNCH)
        c = dbc.choose_best_candidate(rang=20, arbitration_preview=_view(),
                                      offers_machine=_offers(), now=NOW, zdr_required=False)
        self.assertEqual(c["provider"], "zai")

        with patch.object(arb, "XAI_AUTO_LAUNCH", True):
            # Still excluded when ZDR is required.
            c_zdr = dbc.choose_best_candidate(rang=20, arbitration_preview=_view(),
                                              offers_machine=_offers(), now=NOW, zdr_required=True)
            self.assertEqual(c_zdr["provider"], "zai")

            # Chosen on ZDR-exempt repositories using the machine's offer models.
            c_ok = dbc.choose_best_candidate(rang=20, arbitration_preview=_view(),
                                             offers_machine=_offers(), now=NOW, zdr_required=False)
            self.assertEqual((c_ok["outil"], c_ok["modele"], c_ok["provider"]),
                             ("grok", "grok-build", "xai"))

            # Saturated weekly window (e.g. reported after a live 429) gives way.
            spent = [{"fenetre": "semaine", "utilisation": 100.0, "remise_le": FUTURE}]
            c_spent = dbc.choose_best_candidate(rang=20, arbitration_preview=_view(xai_windows=spent),
                                                offers_machine=_offers(), now=NOW, zdr_required=False)
            self.assertEqual(c_spent["provider"], "zai")


if __name__ == "__main__":
    unittest.main()
