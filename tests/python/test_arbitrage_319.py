"""The model arbiter: window pressure, rank equivalents, choice of the least pressed account,
exclusion of the backup, explanation.

cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_arbitrage_319.py
"""

import unittest

from sentinel_agora.v2.domain.model_selection import (
    Arbiter, Account, AvailableModel, CLAUDE_VIA_ANTIGRAVITY_AUTO_LAUNCH, ANTIGRAVITY_CLAUDE_PREFIXES,
    candidate_specs, scopes_for_model)
from sentinel_agora.v2.domain import events as ev, launch as dl, handoffs as dr

MODELES = [
    AvailableModel("claude-fable-5-2", 40, "anthropic"),
    AvailableModel("claude-sonnet-5-5", 20, "anthropic"),
    AvailableModel("claude-haiku-5-5", 10, "anthropic"),
    AvailableModel("gemini-4-neon", 20, "google"),
    AvailableModel("gemini-4-carbon", 30, "google"),
    AvailableModel("glm-5.3", 20, "zai"),
    AvailableModel("acme-mirror", 20, "cursor"),
]
COMPTES = {
    "anthropic": Account("anthropic", {"5h": 10.0, "semaine": 100.0}),
    "google": Account("google", {"5h": 5.0, "semaine": 87.0}),
    "zai": Account("zai", {"5h": 19.7, "semaine": 24.0}),
    "cursor": Account("cursor", {"cycle": 38.24}),
}


class Pression(unittest.TestCase):
    def test_fenetre_courte_pese_plus(self):
        # Below the weekly brake threshold (70 %), a 5h weighs more than an equal week.
        self.assertGreater(Account("x", {"5h": 70.0}).pressure(),
                           Account("x", {"semaine": 70.0}).pressure())

    def test_inconnue_ne_penalise_pas(self):
        self.assertEqual(Account("x", {"semaine": None}).pressure(), 0.0)

    def test_la_plus_haute_gagne(self):
        # beyond 70 % of the week, the weekly safety brake (70 + 20 * 1.5 = 100) takes over a moderate
        # 5h (40 %).
        self.assertEqual(Account("x", {"5h": 40.0, "semaine": 90.0}).pressure(), 100.0)


class Choix(unittest.TestCase):
    def test_le_moins_presse_au_rang_demande(self):
        m, p = Arbiter().choose(MODELES, COMPTES, 20)
        self.assertEqual((m.id, m.compte), ("glm-5.3", "zai"))
        self.assertAlmostEqual(p, 25.7)   # 19.7 (5h) + 24.0 x 0.25 (week without remise_le)

    def test_le_secours_est_exclu(self):
        m, _ = Arbiter().choose(MODELES, COMPTES, 20)
        self.assertNotEqual(m.compte, "cursor")

    def test_sans_equivalent_au_rang(self):
        self.assertIsNone(Arbiter().choose(MODELES, COMPTES, 35))

    def test_tolerance_de_rang(self):
        m, _ = Arbiter(tolerance_rang=10).choose(MODELES, COMPTES, 30)
        self.assertEqual(m.rang, 20)   # carbon (rank 30) is on google, more pressed

    def test_capacite_exige(self):
        video = MODELES + [AvailableModel("gemini-video", 20, "google",
                                            capacites=frozenset({"video"}))]
        m, _ = Arbiter().choose(video, COMPTES, 20, capacites=frozenset({"video"}))
        self.assertEqual(m.id, "gemini-video")


class Explication(unittest.TestCase):
    def test_dit_le_choix_et_les_ecartes(self):
        ligne = Arbiter().explanation(MODELES, COMPTES, 20)
        self.assertIn("glm-5.3 (zai", ligne)
        self.assertIn("discarded gemini-4-neon", ligne)
        self.assertIn("discarded claude-sonnet-5-5", ligne)

    def test_sans_equivalent(self):
        self.assertIn("no equivalent", Arbiter().explanation(MODELES, COMPTES, 35))

    def test_rang_40_sature_propose_repli_rang_voisin(self):
        self.assertTrue(COMPTES["anthropic"].is_saturated())
        self.assertFalse(Account("x", {"5h": 80.0}).is_saturated())
        rep = Arbiter().fold(MODELES, COMPTES, 40)
        self.assertIsNotNone(rep)
        self.assertEqual((rep[0].id, rep[0].compte, rep[0].rang),
                         ("gemini-4-carbon", "google", 30))
        ligne = Arbiter().explanation(MODELES, COMPTES, 40)
        self.assertIn("saturated", ligne)
        self.assertIn("fallback coordinateur: gemini-4-carbon (google, pressure 96)", ligne)


class LissageEtTrace(unittest.TestCase):
    def test_lissage_cle_base_vers_catalogue(self):
        cat = [
            {"id": "gemini-4-neon-low"},
            {"id": "gemini-4-neon-medium", "defaut": True},
            {"id": "gemini-4-neon-high"},
            {"id": "gemini-4-carbon-low"},
            {"id": "gemini-4-carbon-medium"},
            {"id": "glm-5.3"},
        ]
        self.assertEqual(dl.model_allowed("gemini-4-neon", cat), "gemini-4-neon-medium")
        self.assertEqual(dl.model_allowed("gemini-4-carbon", cat), "gemini-4-carbon-medium")
        self.assertEqual(dl.model_allowed("gemini-4-neon-high", cat), "gemini-4-neon-high")
        self.assertIsNone(dl.model_allowed("GLM-5.3", cat))

    def test_trace_arbitrage_dans_evenement_relais(self):
        trace = Arbiter().explanation(MODELES, COMPTES, 20)
        d = dr.successor_data("old", "new#abc", choix={"modele": "glm-5.3"}, arbitration=trace)
        self.assertEqual(d["arbitrage"], trace)
        texte = ev.texte("invitation", d)
        self.assertIn("arbitration:", texte)
        self.assertIn("glm-5.3 (zai", texte)
        self.assertIn("discarded gemini-4-neon", texte)


class ScopedArbitration(unittest.TestCase):
    def test_scopes_for_model_separates_fable_and_antigravity_groups(self):
        self.assertEqual(scopes_for_model("claude-code", "claude-fable-5-2"), ("", "fable"))
        self.assertEqual(scopes_for_model("claude-code", "claude-opus-5-5"), ("", "opus"))
        self.assertEqual(scopes_for_model("gemini", "gemini-4-neon-high"), ("", "gemini"))
        self.assertEqual(scopes_for_model("gemini", "claude-opus-5-5"), ("", "claude-gpt"))
        self.assertEqual(scopes_for_model("zcode", "glm-5.4"), ("",))

    def test_fable_scope_takes_max_over_general_week(self):
        anth = Account(
            "anthropic", {},
            scopes={
                "": Account("anthropic", {"semaine": 50.0}),
                "fable": Account("anthropic", {"semaine": 95.0}),
            },
        )
        # Fable is constrained by its 95% scope (overheat brake = 107.5),
        # while Sonnet stays at the general 50% (50 * 0.85 = 42.5).
        self.assertAlmostEqual(anth.pressure_for(("", "fable")), 107.5)
        self.assertAlmostEqual(anth.pressure_for(("", "sonnet")), 42.5)
        self.assertFalse(anth.is_saturated_for(("", "sonnet")))

    def test_claude_via_antigravity_is_gated_on_and_scores_independently(self):
        self.assertTrue(CLAUDE_VIA_ANTIGRAVITY_AUTO_LAUNCH)
        specs_off = candidate_specs("google", include_antigravity_claude=False)
        self.assertTrue(any(t == "gemini" and p == ANTIGRAVITY_CLAUDE_PREFIXES and not auto for t, p, auto in specs_off))
        specs_on = candidate_specs("google", include_antigravity_claude=True)
        self.assertTrue(any(t == "gemini" and p == ANTIGRAVITY_CLAUDE_PREFIXES and auto for t, p, auto in specs_on))

        google = Account(
            "google", {},
            scopes={
                "gemini": Account("google", {"5h": 1.0, "semaine": 76.0}),
                "claude-gpt": Account("google", {"5h": 0.0, "semaine": 0.0}),
            },
        )
        cands = [
            AvailableModel("gemini-4-neon-high", 30, "google", outil="gemini", portees=("", "gemini")),
            AvailableModel("claude-opus-5-5", 30, "google", outil="gemini", portees=("", "claude-gpt")),
        ]
        chosen, pressure = Arbiter().choose(cands, {"google": google}, 30)
        self.assertEqual((chosen.id, chosen.outil), ("claude-opus-5-5", "gemini"))
        self.assertEqual(pressure, 0.0)


if __name__ == "__main__":
    unittest.main()
