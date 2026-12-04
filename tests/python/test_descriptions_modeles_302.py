"""Model descriptions (ranked from the lightest to the strongest), default
`gemini-4-neon-medium` in `agora.yaml` and removal of `gemini-4-argon`.
"""

import unittest
from pathlib import Path

from sentinel_agora.v2 import config
from sentinel_agora.v2.domain import model_descriptions as dm
from sentinel_agora.v2.domain import launch as dl
from instance_locale import avec_agora_yaml  # noqa: E402


class DescriptionsModeles302(unittest.TestCase):
    def test_argon_est_retire_et_defaut_reporte_sur_neon_medium(self):
        brut = [
            {"id": "gemini-4-neon-high", "libelle": "Gemini 4 Neon (High)", "defaut": False, "fenetre": 1048576},
            {"id": "gemini-4-neon-medium", "libelle": "Gemini 4 Neon (Medium)", "defaut": False, "fenetre": 1048576},
            {"id": "gemini-4-argon-high", "libelle": "Gemini 4 Argon (High)", "defaut": True, "fenetre": 1048576},
            {"id": "gemini-pro-orchestrator-argon", "libelle": "Orchestrator (Argon)", "defaut": False, "fenetre": 1048576},
            {"id": "gemini-4-carbon-medium", "libelle": "Gemini 4 Carbon (Medium)", "defaut": False, "fenetre": 1048576},
        ]
        gardes = dm.without_removed(dl.models_declared(brut))
        ids = [m["id"] for m in gardes]
        self.assertEqual(ids, ["gemini-4-neon-high", "gemini-4-neon-medium", "gemini-4-carbon-medium"])
        defauts = [m["id"] for m in gardes if m["defaut"]]
        self.assertEqual(defauts, ["gemini-4-neon-medium"])

    def test_echelle_du_plus_leger_au_plus_fort(self):
        # Claude: Haiku < Sonnet < Opus < Fable < old
        r_claude = [dm.describe_model(m)["rang"] for m in (
            "claude-haiku-5-5", "claude-sonnet-5-5", "claude-opus-5-5",
            "claude-fable-5-2", "claude-opus-4-6")]
        self.assertEqual(r_claude, sorted(r_claude))
        self.assertEqual(len(set(r_claude)), 5)

        # Gemini: Hydrogen (10) < Neon medium (20) < Neon high (30, coordinator)
        # < Carbon (32, manual, outside auto arbitration) < Orchestrator (35) < Neon xhigh (40, expert) < 3.8 Flash (110)
        r_gem = [dm.describe_model(m)["rang"] for m in (
            "gemini-4-hydrogen-medium", "gemini-4-neon-medium", "gemini-4-neon-high",
            "gemini-4-carbon-medium", "gemini-pro-orchestrator", "gemini-4-neon-xhigh",
            "gemini-3.8-flash-low")]
        self.assertEqual(r_gem, [10, 20, 30, 32, 35, 40, 110])
        self.assertEqual(dm.describe_model("gemini-4-hydrogen-low")["repere"], "≈ Haiku")
        self.assertEqual(dm.describe_model("gemini-4-neon-medium")["repere"], "≈ Sonnet")
        self.assertIn("coordinateur", dm.describe_model("gemini-4-neon-high")["repere"])
        self.assertEqual(dm.describe_model("gemini-4-neon-xhigh")["repere"], "expert Google")
        self.assertIn("manuel", dm.describe_model("gemini-4-carbon-high")["repere"])

        # ZCode: Flash (10) < GLM-5.3 (20, Sonnet level) < GLM-5.4 (32, manual, outside
        # auto arbitration)
        r_glm = [
            dm.describe_model("account:zai-individual-coding-plan/GLM-5.3-Flash")["rang"],
            dm.describe_model("account:zai-individual-coding-plan/GLM-5.4")["rang"],
            dm.describe_model("account:zai-individual-coding-plan/GLM-5.3")["rang"],
        ]
        self.assertEqual(r_glm, [10, 32, 20])
        self.assertIn("👁", dm.describe_model("GLM-5.4")["media"])
        self.assertIn("manuel", dm.describe_model("GLM-5.4")["repere"])
        self.assertEqual(dm.describe_model("GLM-5.3")["repere"], "≈ Sonnet")
        # GLM 5.3 asked at effort high: a notch under the coordinators (29)
        self.assertEqual(dm.describe_model("account:zai-individual-coding-plan/GLM-5.3-high")["rang"], 29)
        self.assertIn("coordinateur", dm.describe_model("glm-5.3-high")["repere"])

    def test_opus_5_5_point_retire_des_candidats_arbitrables_mais_decrit(self):
        self.assertIn("claude-opus-5-5", dm.all_keys())
        self.assertNotIn("claude-opus-5.5", dm.all_keys())
        self.assertEqual(dm.describe_model("claude-opus-5.5")["rang"], 30)

    def test_glm_5_4_fenetre_redressee_pour_connecteur_avant_0_1_170(self):
        decl = dl.models_declared([
            {"id": "account:zai-individual-coding-plan/GLM-5.4", "fenetre": 200_000},
            {"id": "account:zai-individual-coding-plan/GLM-5", "fenetre": 200_000},
        ])
        self.assertEqual(decl[0]["fenetre"], 1_000_000)
        self.assertEqual(decl[1]["fenetre"], 200_000)

    @avec_agora_yaml

    def test_agora_yaml_pose_gemini_neon_medium_et_glm_5_4_par_defaut(self):
        cfg = config.load_config(str(Path(__file__).resolve().parents[2] / "agora.yaml"))
        self.assertEqual(cfg.actions.modeles_par_defaut.get("gemini"), "gemini-4-neon-medium")
        self.assertEqual(
            cfg.actions.modeles_par_defaut.get("zcode"),
            "account:zai-individual-coding-plan/GLM-5.4",
        )


if __name__ == "__main__":
    unittest.main()
