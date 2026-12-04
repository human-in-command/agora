"""The `mistral` account served by Mistral Vibe (`vibe`), treated as a generic
subscription: closed to automatic arbitration (`MISTRAL_AUTO_LAUNCH = False`)
while explicit `--tool vibe` remains allowed on non-ZDR repositories, non-ZDR
by default, models taken from the machine's offer. Pure, no database."""

import unittest
from datetime import datetime, timezone
from unittest import mock

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import model_descriptions as cat
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.domain import tools as do
from sentinel_agora.v2.domain import zdr

NOW = datetime(2026, 11, 29, 1, 0, 0, tzinfo=timezone.utc)
FUTURE = "2026-12-01T00:00:00Z"


def _view(*, zai_5h=40.0, mistral_cycle=10.0):
    return {"comptes": [
        {"provider": "zai", "libelle": "GLM", "pression": zai_5h, "sature": False, "secours": False,
         "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTURE}]},
        {"provider": "mistral", "libelle": "Mistral (Vibe)", "pression": mistral_cycle,
         "sature": mistral_cycle >= 100, "secours": True,
         "fenetres": [{"fenetre": "cycle", "utilisation": mistral_cycle, "remise_le": FUTURE}]},
    ]}


def _offers():
    return [
        {"outil": "zcode", "modeles": [{"id": "glm-5.3-flash"}, {"id": "glm-5.4"}]},
        {"outil": "vibe", "modeles": [
            {"id": "mistral-large-4-0"},
            {"id": "mistral-medium-3.5"},
            {"id": "devstral-small"},
        ]},
    ]


class TestMistralVibeAccount(unittest.TestCase):
    def test_tool_sheet_and_provider_mapping(self):
        sheet = do.welcome_sheet("vibe")
        self.assertEqual(sheet["nom"], "Mistral Vibe")
        self.assertEqual(sheet["fournisseur"], "mistral")
        self.assertTrue(sheet["releve_auto"])
        self.assertTrue(sheet["confiance_depot"])
        self.assertIn("mistral", arb.DEFAULT_FALLBACK)
        self.assertIn("mistral", arb.OFFER_CATALOGUE_PROVIDERS)
        self.assertEqual(arb.DEFAULT_TOOL_OF_PROVIDER["mistral"], "vibe")
        self.assertEqual(do.famille("vibe").get("outil_effort"), "vibe")

    def test_auto_launch_gate_is_closed_by_default(self):
        self.assertFalse(arb.MISTRAL_AUTO_LAUNCH)
        self.assertEqual(arb.candidate_specs("mistral"), (("vibe", (), False),))
        # Even at small-hands rank on a non-ZDR repo, the arbiter does not
        # pick Mistral automatically while MISTRAL_AUTO_LAUNCH is False.
        c = dbc.choose_best_candidate(
            rang=10, arbitration_preview=_view(), offers_machine=_offers(), now=NOW,
            zdr_required=False,
        )
        self.assertEqual(c["outil"], "zcode")

    def test_non_zdr_excluded_by_default_explicit_vibe_allowed_when_exempt(self):
        self.assertIn("mistral", arb.NON_ZDR_PROVIDERS)
        self.assertFalse(zdr.provider_guarantees_zdr("mistral"))
        self.assertFalse(zdr.tool_guarantees_zdr("vibe"))
        depots = [[{"nom": "app", "chemin": "/work/app"}]]
        with self.assertRaises(dl.Refusal) as ctx:
            zdr.check_tool_allowed("vibe", depot="app", depots_details=depots, choice_of_machine={})
        self.assertEqual(ctx.exception.statut, 422)
        self.assertEqual(ctx.exception.code, "zdr_required")
        # Explicit `--tool vibe` is permitted when the repo is marked non-ZDR.
        zdr.check_tool_allowed(
            "vibe", depot="app", depots_details=depots,
            choice_of_machine={zdr.ZDR_CHOICE_KIND: {"/work/app": "exclu"}},
        )

    def test_model_descriptions(self):
        self.assertEqual(cat.describe_model("mistral-large-4-0")["rang"], 30)
        self.assertEqual(cat.describe_model("mistral-medium-3.5")["rang"], 20)
        self.assertEqual(cat.describe_model("devstral-small")["rang"], 10)
        self.assertEqual(cat.describe_model("devstral-2")["rang"], 20)
        self.assertTrue(arb.offer_model_allowed("mistral", "mistral-large-4-0"))
        self.assertFalse(arb.offer_model_allowed("mistral", ""))

    def test_when_auto_launch_enabled_respects_zdr_backup_and_saturation(self):
        with mock.patch.object(arb, "MISTRAL_AUTO_LAUNCH", True):
            # Default (zdr_required=True) still excludes Mistral.
            c_zdr = dbc.choose_best_candidate(
                rang=10, arbitration_preview=_view(), offers_machine=_offers(), now=NOW,
            )
            self.assertEqual(c_zdr["outil"], "zcode")
            # Non-ZDR repo at rank 10 selects devstral-small.
            c_open = dbc.choose_best_candidate(
                rang=10, arbitration_preview=_view(), offers_machine=_offers(), now=NOW,
                zdr_required=False,
            )
            self.assertEqual((c_open["outil"], c_open["modele"], c_open["provider"]),
                             ("vibe", "devstral-small", "mistral"))
            # Backup excluded beyond rank 10.
            c20 = dbc.choose_best_candidate(
                rang=20, arbitration_preview=_view(), offers_machine=_offers(), now=NOW,
                zdr_required=False,
            )
            self.assertEqual(c20["outil"], "zcode")
            # Saturated account gives way.
            c_sat = dbc.choose_best_candidate(
                rang=10, arbitration_preview=_view(mistral_cycle=100.0),
                offers_machine=_offers(), now=NOW, zdr_required=False,
            )
            self.assertEqual(c_sat["outil"], "zcode")


if __name__ == "__main__":
    unittest.main()
