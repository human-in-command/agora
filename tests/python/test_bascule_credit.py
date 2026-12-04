"""Pure unit tests of the automatic switch between tools on credit exhaustion (preventive 90 % +
backup 100 %) and thread alert.
"""

import unittest
from datetime import datetime, timezone

from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import events as ev
from sentinel_agora.v2.domain import handoffs as dr
from sentinel_agora.v2.domain.refus import RefusDomaine


NOW = datetime(2026, 11, 23, 22, 40, 0, tzinfo=timezone.utc)
FUTUR = "2026-11-24T00:29:53Z"
PASSE = "2026-10-31T10:30:00Z"


class TestEtatCompte(unittest.TestCase):
    def test_ok_sous_seuil(self):
        etat, fen = dbc.state_account([
            {"fenetre": "5h", "utilisation": 77.9, "remise_le": FUTUR},
            {"fenetre": "semaine", "utilisation": 48.8, "remise_le": FUTUR},
        ], NOW)
        self.assertEqual(etat, "ok")
        self.assertIsNone(fen)

    def test_preventif_a_90(self):
        etat, fen = dbc.state_account([
            {"fenetre": "5h", "utilisation": 91.5, "remise_le": FUTUR},
            {"fenetre": "semaine", "utilisation": 52.0, "remise_le": FUTUR},
        ], NOW)
        self.assertEqual(etat, "preventif")
        self.assertEqual(fen["fenetre"], "5h")

    def test_mur_a_100(self):
        etat, fen = dbc.state_account([
            {"fenetre": "5h", "utilisation": 100.2, "remise_le": FUTUR},
            {"fenetre": "semaine", "utilisation": 53.3, "remise_le": FUTUR},
        ], NOW)
        self.assertEqual(etat, "mur")
        self.assertEqual(fen["fenetre"], "5h")

    def test_fenetre_perimee_ignoree(self):
        # Anthropic's old 5h line frozen at 31/10 must not count.
        etat, fen = dbc.state_account([
            {"fenetre": "5h", "utilisation": 100.0, "remise_le": PASSE},
            {"fenetre": "semaine", "utilisation": 40.0, "remise_le": FUTUR},
        ], NOW)
        self.assertEqual(etat, "ok")
        self.assertIsNone(fen)


class TestCibleBascule(unittest.TestCase):
    def _vue(self, *, zai_5h=100.2, google_5h=12.0, anth_sem=100.0):
        return {
            "comptes": [
                {"provider": "zai", "libelle": "GLM Coding Plan", "pression": zai_5h * 1.5,
                 "sature": zai_5h >= 100, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTUR}]},
                {"provider": "google", "libelle": "Google (Antigravity)", "pression": google_5h * 1.5,
                 "sature": google_5h >= 100, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": google_5h, "remise_le": FUTUR}]},
                {"provider": "anthropic", "libelle": "Claude", "pression": anth_sem,
                 "sature": anth_sem >= 100, "secours": False,
                 "fenetres": [{"fenetre": "semaine", "utilisation": anth_sem, "remise_le": FUTUR}]},
                {"provider": "cursor", "libelle": "Acme Group", "pression": 38.0,
                 "sature": False, "secours": True,
                 "fenetres": [{"fenetre": "cycle", "utilisation": 38.0, "remise_le": FUTUR}]},
            ],
        }

    def _offres(self):
        return [
            {"outil": "zcode", "modeles": [{"id": "account:zai-individual-coding-plan/GLM-5.4"}]},
            {"outil": "gemini", "modeles": [
                {"id": "gemini-4-hydrogen-medium"},
                {"id": "gemini-4-neon-medium"},
                {"id": "gemini-4-neon-high"},
                {"id": "gemini-4-neon-xhigh"},
                {"id": "gemini-4-carbon-medium"},
            ]},
            {"outil": "claude-code", "modeles": [
                {"id": "claude-sonnet-5-5"},
                {"id": "claude-opus-5-5"},
                {"id": "claude-fable-5-2"},
            ]},
        ]

    def test_bascule_zai_vers_google_meme_rang(self):
        c = dbc.target_switch(
            tool_actuel="zcode", model_actuel="GLM-5.3",
            provider_exclu="zai", arbitration_preview=self._vue(),
            offers_machine=self._offres(), now=NOW,
        )
        self.assertIsNotNone(c)
        self.assertEqual(c["provider"], "google")
        self.assertEqual(c["outil"], "gemini")
        self.assertEqual(c["modele"], "gemini-4-neon-medium")

    def test_aucune_cible_si_tous_satures_hors_secours(self):
        c = dbc.target_switch(
            tool_actuel="zcode", model_actuel="GLM-5.3",
            provider_exclu="zai",
            arbitration_preview=self._vue(zai_5h=100.0, google_5h=95.0, anth_sem=100.0),
            offers_machine=self._offres(), now=NOW,
        )
        self.assertIsNone(c)

    def test_resoudre_modele_offre(self):
        modeles = [
            {"id": "account:zai-individual-coding-plan/GLM-5.4"},
            {"id": "account:zai-individual-coding-plan/GLM-5.3"},
            {"id": "gemini-4-neon-medium"},
            {"id": "claude-sonnet-5-5"},
        ]
        self.assertEqual(dbc.resolve_offer_model("glm-5.4", modeles),
                         "account:zai-individual-coding-plan/GLM-5.4")
        self.assertEqual(dbc.resolve_offer_model("glm-5-3", modeles),
                         "account:zai-individual-coding-plan/GLM-5.3")
        self.assertEqual(dbc.resolve_offer_model("GLM-5.3", modeles),
                         "account:zai-individual-coding-plan/GLM-5.3")
        self.assertEqual(dbc.resolve_offer_model("gemini-4-neon", modeles),
                         "gemini-4-neon-medium")
        self.assertEqual(dbc.resolve_offer_model("claude-sonnet-5-5", modeles),
                         "claude-sonnet-5-5")


class TestRelaisEtEvenementsCredit(unittest.TestCase):
    def test_verifier_outil_relais_auto_interdit_par_defaut_mais_permis_credit(self):
        with self.assertRaises(RefusDomaine):
            dr.check_handoff_tool("gemini", declencheur="auto")
        self.assertEqual(
            dr.check_handoff_tool("gemini", declencheur="auto", allow_auto=True),
            "gemini",
        )

    def test_ligne_alerte_fil_credit_epuise(self):
        txt = ev.texte("invitation", {
            "par": "credit_epuise",
            "session": "source-matrix-zcode@sentinel « Dev TK-2425 »",
            "provider": "zai",
            "provider_libelle": "GLM Coding Plan",
            "fenetre": "5h",
            "utilisation": 100.2,
            "remise_paris": "01:29",
            "outil_cible": "gemini",
        })
        self.assertIn("bloquée", txt)
        self.assertIn("GLM Coding Plan", txt)
        self.assertIn("01:29", txt)
        self.assertIn("Gemini", txt)

        txt_sans = ev.texte("invitation", {
            "par": "credit_epuise",
            "session": "source-matrix-zcode@sentinel « Dev TK-2425 »",
            "provider": "zai",
            "provider_libelle": "GLM Coding Plan",
            "fenetre": "5h",
            "utilisation": 100.0,
            "remise_paris": "01:29",
            "outil_cible": None,
        })
        self.assertIn("aucun autre abonnement disponible", txt_sans)

    def test_ligne_relais_avec_motif_credit(self):
        data = dr.successor_data(
            "Dev TK-2425", "source-matrix-gemini@sentinel#abcd",
            declencheur="auto",
            choix={"outil": "gemini", "modele": "gemini-4-neon-medium"},
            reason_credit="bascule crédit épuisé : GLM Coding Plan 5h à 100 %",
        )
        txt = ev.texte("invitation", data)
        self.assertIn("bascule crédit épuisé : GLM Coding Plan 5h à 100 %", txt)
        self.assertIn("outil gemini", txt)

    def test_passation_secours_contient_brief_et_motif(self):
        p = dbc.handoff_note_fallback(
            name_old="Dev TK-2425", tool_old="zcode",
            provider_libelle="GLM Coding Plan", fenetre="5h", utilisation=100.2,
            paris_reset="01:29", tool_target="gemini", model_target="gemini-4-neon-medium",
            brief_initial="Implémenter le ticket TK-2425.",
        )
        self.assertIn("GLM Coding Plan", p)
        self.assertIn("01:29", p)
        self.assertIn("Implémenter le ticket TK-2425.", p)
        self.assertIn("Gemini / gemini-4-neon-medium", p)


class TestArbitrageParDefaut322(unittest.TestCase):
    def _vue(self, *, zai_5h=60.0, google_5h=12.0, anth_sem=100.0):
        return {
            "comptes": [
                {"provider": "zai", "libelle": "GLM Coding Plan", "pression": zai_5h * 1.5,
                 "sature": zai_5h >= 100, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": zai_5h, "remise_le": FUTUR}]},
                {"provider": "google", "libelle": "Google (Antigravity)", "pression": google_5h * 1.5,
                 "sature": google_5h >= 100, "secours": False,
                 "fenetres": [{"fenetre": "5h", "utilisation": google_5h, "remise_le": FUTUR}]},
                {"provider": "anthropic", "libelle": "Claude", "pression": anth_sem,
                 "sature": anth_sem >= 100, "secours": False,
                 "fenetres": [{"fenetre": "semaine", "utilisation": anth_sem, "remise_le": FUTUR}]},
                {"provider": "cursor", "libelle": "Acme Group", "pression": 10.0,
                 "sature": False, "secours": True,
                 "fenetres": [{"fenetre": "cycle", "utilisation": 10.0, "remise_le": FUTUR}]},
            ],
        }

    def _offres(self):
        return [
            {"outil": "zcode", "modeles": [
                {"id": "account:zai-individual-coding-plan/GLM-5.4"},
                {"id": "account:zai-individual-coding-plan/GLM-5.3"},
            ]},
            {"outil": "gemini", "modeles": [
                {"id": "gemini-4-hydrogen-medium"},
                {"id": "gemini-4-neon-medium"},
                {"id": "gemini-4-neon-high"},
                {"id": "gemini-4-neon-xhigh"},
                {"id": "gemini-4-carbon-medium"},
            ]},
            {"outil": "claude-code", "modeles": [
                {"id": "claude-sonnet-5-5"},
                {"id": "claude-opus-5-5"},
                {"id": "claude-fable-5-2"},
            ]},
        ]

    def test_rang_de_niveau(self):
        self.assertEqual(dbc.rank_of_level("petite-main"), 10)
        self.assertEqual(dbc.rank_of_level("agent"), 20)
        self.assertEqual(dbc.rank_of_level("coordinateur"), 30)
        self.assertEqual(dbc.rank_of_level("expert"), 40)
        self.assertIsNone(dbc.rank_of_level(None))
        with self.assertRaises(RefusDomaine):
            dbc.rank_of_level("inconnu")

    def test_choisir_meilleur_candidat_switch_si_autre_compte_moins_presse(self):
        # GLM at 60 % (pressure 90) vs Google at 12 % (pressure 18) -> switch to Gemini
        c = dbc.choose_best_candidate(
            rang=20, arbitration_preview=self._vue(zai_5h=60.0, google_5h=12.0),
            offers_machine=self._offres(), now=NOW, tool_actuel="zcode",
        )
        self.assertIsNotNone(c)
        self.assertEqual(c["outil"], "gemini")
        self.assertEqual(c["modele"], "gemini-4-neon-medium")
        self.assertTrue(c["outil_change"])

    def test_choisir_meilleur_candidat_garde_outil_a_pression_egale(self):
        c = dbc.choose_best_candidate(
            rang=20, arbitration_preview=self._vue(zai_5h=20.0, google_5h=20.0),
            offers_machine=self._offres(), now=NOW, tool_actuel="zcode",
        )
        self.assertIsNotNone(c)
        self.assertEqual(c["outil"], "zcode")
        self.assertFalse(c["outil_change"])

    def test_choisir_meilleur_candidat_repli_rang_si_expert_sature(self):
        # Anthropic saturated (100 %) but Google fresh (12 %) -> Expert (40) served by
        # gemini-4-neon-xhigh!
        c = dbc.choose_best_candidate(
            rang=40, arbitration_preview=self._vue(zai_5h=60.0, google_5h=12.0, anth_sem=100.0),
            offers_machine=self._offres(), now=NOW,
        )
        self.assertIsNotNone(c)
        self.assertEqual(c["outil"], "gemini")
        self.assertEqual(c["rang"], 40)
        self.assertEqual(c["modele"], "gemini-4-neon-xhigh")

        # Coordinator (30) on Google chooses gemini-4-neon-high (never Carbon)
        c30 = dbc.choose_best_candidate(
            rang=30, arbitration_preview=self._vue(zai_5h=60.0, google_5h=12.0, anth_sem=100.0),
            offers_machine=self._offres(), now=NOW,
        )
        self.assertEqual(c30["modele"], "gemini-4-neon-high")
        self.assertEqual(c30["rang"], 30)

        # And if Anthropic AND Google are both at the wall (100 %), Expert (40) falls back to
        # GLM 5.3 high (rank 29, the notch under the coordinators: the best rank still free),
        # never to GLM-5.4, kept out of arbitration
        c_repli = dbc.choose_best_candidate(
            rang=40, arbitration_preview=self._vue(zai_5h=20.0, google_5h=100.0, anth_sem=100.0),
            offers_machine=self._offres(), now=NOW,
        )
        self.assertIsNotNone(c_repli)
        self.assertEqual(c_repli["outil"], "zcode")
        self.assertEqual(c_repli["rang"], 29)
        self.assertEqual(c_repli["modele_catalogue"], "glm-5.3-high")
        self.assertEqual(c_repli["modele"], "account:zai-individual-coding-plan/GLM-5.3")

        # Manual session under Carbon (rank 32) attaches to rank 30 for the switch
        self.assertEqual(dbc.rank_of_session("gemini-4-carbon-high"), 30)
        self.assertEqual(dbc.rank_of_session("gemini-4-neon-high"), 30)
        self.assertEqual(dbc.rank_of_session("gemini-4-neon-xhigh"), 40)


class TestWarmFailoverEligibility(unittest.TestCase):
    def test_session_is_warm_and_dormant(self):
        self.assertTrue(dbc.session_is_warm(en_tour=True, now=NOW))
        self.assertTrue(dbc.session_is_warm(
            en_tour=False, activity_state="travaille", now=NOW))
        self.assertTrue(dbc.session_is_warm(
            en_tour=False, last_own_message_at="2026-11-23T22:38:00Z", now=NOW))
        self.assertTrue(dbc.session_is_warm(
            en_tour=False, last_incoming_at="2026-11-23T22:37:00Z", now=NOW))
        self.assertTrue(dbc.session_is_warm(
            en_tour=False, started_at="2026-11-23T22:36:00Z", now=NOW))
        self.assertFalse(dbc.session_is_warm(
            en_tour=False,
            activity_state="inactif",
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:20:00Z",
            last_incoming_at="2026-11-23T22:15:00Z",
            now=NOW,
        ))

    def test_preventive_only_targets_warm_sessions(self):
        self.assertFalse(dbc.session_eligible_for_failover(
            "preventif",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:20:00Z",
            last_incoming_at="2026-11-23T22:30:00Z",
            now=NOW,
            has_live_429=True,
        ))
        self.assertTrue(dbc.session_eligible_for_failover(
            "preventif",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:38:00Z",
            now=NOW,
        ))

    def test_wall_skips_dormant_and_rescues_real_need(self):
        # Dormant with no recent unanswered message -> skipped
        self.assertFalse(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:20:00Z",
            last_incoming_at="2026-11-23T22:15:00Z",
            now=NOW,
        ))
        # Dormant with an already-answered incoming message (10 min ago, answered 8 min ago) -> skipped
        self.assertFalse(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:32:00Z",
            last_incoming_at="2026-11-23T22:30:00Z",
            now=NOW,
        ))
        # Dormant with an unanswered incoming message 10 min ago -> rescued
        self.assertTrue(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T22:20:00Z",
            last_incoming_at="2026-11-23T22:30:00Z",
            now=NOW,
        ))
        # Dormant with a very old unanswered message (> 15 min) -> skipped
        self.assertFalse(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            last_own_message_at="2026-11-23T21:00:00Z",
            last_incoming_at="2026-11-23T22:20:00Z",
            now=NOW,
        ))
        # Dormant with a live 429 reported for this session -> rescued
        self.assertTrue(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            now=NOW,
            has_live_429=True,
        ))
        # Dormant with a handoff already stuck waiting for its note -> rescued
        self.assertTrue(dbc.session_eligible_for_failover(
            "mur",
            en_tour=False,
            started_at="2026-11-23T20:00:00Z",
            now=NOW,
            handoff_waiting=True,
        ))

    def test_handoff_and_credit_exhausted_lines_are_silent(self):
        self.assertIn(("invitation", "releve"), ev.LIGNES_SANS_LIVRAISON)
        self.assertIn(("invitation", "provider_libelle"), ev.LIGNES_SANS_LIVRAISON)
        self.assertTrue(ev.sans_livraison("invitation", {
            "par": "relais", "ancienne": "a@m#1", "releve": "a@m#2",
        }))
        self.assertTrue(ev.sans_livraison("invitation", {
            "par": "credit_epuise", "session": "a@m#1", "provider_libelle": "GLM",
        }))
        # Regular invitations and spawn joins remain delivered
        self.assertFalse(ev.sans_livraison("invitation", {
            "par": "agent", "qui": "a@m", "invite": "b@m",
        }))
        self.assertFalse(ev.sans_livraison("invitation", {
            "par": "lancement", "qui": "a@m", "invite": "b@m",
        }))


if __name__ == "__main__":
    unittest.main()
