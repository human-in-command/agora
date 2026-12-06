"""A model rated a notch under an arbitration level (rank = level - 1): a member of
that level, tried after its exact members and never before an available one. A model
kept out of arbitration (any other rank inside the levels' range) is never proposed nor
chosen, and an automatic relay does not hand it over.

cd ~/projects/perso/agora && PYTHONPATH=tests/python .venv/bin/python -m unittest test_notch_under_level
"""

import json
import unittest
from datetime import datetime, timezone

from sentinel_agora.v2 import clock
from sentinel_agora.v2.domain import credit_failover as dbc
from sentinel_agora.v2.domain import launch as dl
from sentinel_agora.v2.domain import model_descriptions as dm
from sentinel_agora.v2.domain import model_selection as arb
from sentinel_agora.v2.services import model_selection as arbitration_svc
from test_arbitrage_service_319 import COMPTES, FausseBase, QUOTAS

NOW = datetime(2026, 11, 29, 22, 40, 0, tzinfo=timezone.utc)
FUTUR = "2026-11-30T00:29:53Z"
GLM_5_3 = "account:zai-individual-coding-plan/GLM-5.3"
GLM_5_4 = "account:zai-individual-coding-plan/GLM-5.4"
OPUS, NEON_HIGH, GLM_HIGH = "claude-opus-5-5", "gemini-4-neon-high", "glm-5.3-high"

MODELES = [
    arb.AvailableModel("claude-fable-5-2", 40, "anthropic", outil="claude-code"),
    arb.AvailableModel("gemini-4-neon-xhigh", 40, "google", outil="gemini"),
    arb.AvailableModel(OPUS, 30, "anthropic", outil="claude-code"),
    arb.AvailableModel(NEON_HIGH, 30, "google", outil="gemini"),
    arb.AvailableModel(GLM_HIGH, 29, "zai", outil="zcode"),
    arb.AvailableModel("glm-5.3", 20, "zai", outil="zcode"),
    arb.AvailableModel("glm-5.4", 32, "zai", outil="zcode"),
]
OPUS_M, NEON_HIGH_M = MODELES[2], MODELES[3]


def comptes(zai=20.0, google=50.0, anthropic=60.0):
    """Each subscription on its 5h window, in % of quota consumed."""
    return {p: arb.Account(p, {"5h": usage}, now=NOW)
            for p, usage in (("zai", zai), ("google", google), ("anthropic", anthropic))}


def offres(avec_glm_5_3=True):
    zcode = [{"id": GLM_5_4}] + ([{"id": GLM_5_3}] if avec_glm_5_3 else [])
    return [
        {"outil": "zcode", "modeles": zcode},
        {"outil": "gemini", "modeles": [
            {"id": "gemini-4-neon-medium"}, {"id": "gemini-4-neon-high"},
            {"id": "gemini-4-neon-xhigh"}]},
        {"outil": "claude-code", "modeles": [
            {"id": "claude-sonnet-5-5"}, {"id": "claude-opus-5-5"}, {"id": "claude-fable-5-2"}]},
    ]


def vue_comptes(*, zai_5h=20.0, google_5h=12.0, anth_sem=60.0):
    """The accounts of an arbitration view, as the launch reads them."""
    def compte(provider, libelle, fenetre, usage):
        return {"provider": provider, "libelle": libelle, "pression": usage * 1.5,
                "sature": usage >= 100, "secours": False,
                "fenetres": [{"fenetre": fenetre, "utilisation": usage, "remise_le": FUTUR}]}
    return {"comptes": [
        compte("zai", "GLM", "5h", zai_5h),
        compte("google", "Google", "5h", google_5h),
        compte("anthropic", "Claude", "semaine", anth_sem),
    ]}


class RangEtNiveau(unittest.TestCase):
    def test_un_cran_sous_un_niveau_lui_appartient(self):
        self.assertEqual(arb.level_of_rank(30), 30)
        self.assertEqual(arb.level_of_rank(29), 30)
        self.assertEqual(arb.level_of_rank(19), 20)
        self.assertIsNone(arb.level_of_rank(32))
        self.assertIsNone(arb.level_of_rank(41))
        self.assertIsNone(arb.level_of_rank(None))
        self.assertEqual(arb.role_of_rank(29), "coordinateur")
        self.assertEqual(arb.role_of_rank(32), "rang 32")

    def test_catalogue(self):
        self.assertEqual(dm.describe_model(GLM_HIGH)["rang"], 29)
        self.assertEqual(dm.describe_model(GLM_5_4)["rang"], 32)
        self.assertEqual(dm.describe_model(GLM_5_3)["rang"], 20)


class ChoixDuNiveau(unittest.TestCase):
    def test_jamais_avant_un_titulaire_disponible_quelle_que_soit_la_pression(self):
        m, _ = arb.Arbiter().choose(MODELES, comptes(zai=1.0, google=80.0, anthropic=90.0), 30)
        self.assertEqual(m.id, NEON_HIGH)

    def test_apres_les_titulaires_au_mur(self):
        m, _ = arb.Arbiter().choose(MODELES, comptes(zai=10.0, google=100.0, anthropic=100.0), 30)
        self.assertEqual(m.id, GLM_HIGH)

    def test_apres_les_titulaires_a_leur_seuil_preventif(self):
        c = comptes(zai=10.0, google=70.0, anthropic=75.0)
        au_seuil = frozenset({OPUS_M, NEON_HIGH_M})
        m, _ = arb.Arbiter().choose(MODELES, c, 30, preventifs=au_seuil)
        self.assertEqual(m.id, GLM_HIGH)
        sans, _ = arb.Arbiter().choose(MODELES, c, 30)
        self.assertEqual(sans.id, NEON_HIGH)

    def test_repli_d_un_autre_niveau(self):
        # Expert at the wall: the coordinators first, their notch if they are at the wall too.
        m, _ = arb.Arbiter().fold(MODELES, comptes(zai=10.0, google=100.0, anthropic=40.0), 40)
        self.assertEqual(m.id, OPUS)
        m, _ = arb.Arbiter().fold(MODELES, comptes(zai=10.0, google=100.0, anthropic=100.0), 40)
        self.assertEqual(m.id, GLM_HIGH)

    def test_hors_arbitrage_jamais_choisi_ni_repli(self):
        c = comptes(zai=1.0, google=100.0, anthropic=100.0)
        a = arb.Arbiter()
        for rang in (10, 20, 30, 40):
            choisi, repli = a.choose(MODELES, c, rang), a.fold(MODELES, c, rang)
            for trouve in (choisi, repli):
                if trouve:
                    self.assertNotEqual(trouve[0].id, "glm-5.4", rang)
            self.assertNotIn("glm-5.4", a.explanation(MODELES, c, rang))

    def test_la_trace_dit_pourquoi(self):
        ligne = arb.Arbiter().explanation(MODELES, comptes(), 30)
        self.assertTrue(ligne.startswith(f"{NEON_HIGH} (google"), ligne)
        self.assertIn(f"discarded {GLM_HIGH} (zai, pressure 20 — one notch below level)", ligne)
        au_seuil = frozenset({OPUS_M, NEON_HIGH_M})
        ligne = arb.Arbiter().explanation(MODELES, comptes(), 30, preventifs=au_seuil)
        self.assertTrue(ligne.startswith(f"{GLM_HIGH} (zai, pressure 20 — one notch below level)"), ligne)
        self.assertIn(f"discarded {NEON_HIGH} (google, pressure 50 — preventive)", ligne)


class ChoixAuLancement(unittest.TestCase):
    """`choose_best_candidate`: the rule a launch and a relay follow."""

    def _choisir(self, rang, **vue):
        return dbc.choose_best_candidate(rang=rang, arbitration_preview=vue_comptes(**vue),
                                         offers_machine=offres(), now=NOW)

    def test_titulaires_disponibles(self):
        c = self._choisir(30, zai_5h=5.0, google_5h=12.0, anth_sem=60.0)
        self.assertEqual((c["modele_catalogue"], c["rang"]), ("gemini-4-neon-high", 30))

    def test_titulaires_au_seuil_preventif_ou_au_mur(self):
        for vue in (dict(zai_5h=20.0, google_5h=88.0, anth_sem=92.0),
                    dict(zai_5h=20.0, google_5h=100.0, anth_sem=100.0)):
            c = self._choisir(30, **vue)
            self.assertEqual((c["outil"], c["modele_catalogue"], c["rang"]),
                             ("zcode", "glm-5.3-high", 29), vue)
            self.assertEqual(c["modele"], GLM_5_3)

    def test_niveau_agent_inchange(self):
        c = self._choisir(20, zai_5h=5.0, google_5h=12.0, anth_sem=60.0)
        self.assertEqual((c["modele_catalogue"], c["modele"]), ("glm-5.3", GLM_5_3))

    def test_glm_5_4_jamais_demande(self):
        # Even the only GLM model the machine offers for ZCode: never named.
        for rang in (10, 20, 30, 40):
            c = dbc.choose_best_candidate(
                rang=rang, arbitration_preview=vue_comptes(zai_5h=5.0, google_5h=100.0, anth_sem=100.0),
                offers_machine=offres(avec_glm_5_3=False), now=NOW)
            self.assertIsNotNone(c, rang)
            self.assertNotIn(GLM_5_4, json.dumps(c), rang)


class Relais(unittest.TestCase):
    def test_un_modele_hors_arbitrage_ne_se_transmet_pas(self):
        self.assertFalse(dbc.inherits_at_relay(GLM_5_4))
        self.assertFalse(dbc.inherits_at_relay("gemini-4-carbon-medium"))
        self.assertTrue(dbc.inherits_at_relay(GLM_5_3))
        self.assertTrue(dbc.inherits_at_relay(GLM_HIGH))
        self.assertTrue(dbc.inherits_at_relay("claude-fable-5-1"))   # rated above the levels
        self.assertTrue(dbc.inherits_at_relay("modele-inconnu"))
        self.assertTrue(dbc.inherits_at_relay(None))

    def test_le_relais_prend_le_modele_arbitre_a_outil_constant(self):
        arbitre = {"outil": "zcode", "modele": GLM_5_3, "modele_catalogue": GLM_HIGH,
                   "outil_change": False}
        self.assertTrue(dbc.relay_takes_same_tool_model(GLM_5_4, arbitre))
        self.assertFalse(dbc.relay_takes_same_tool_model(GLM_5_3, arbitre))   # arbitrable: handed over
        self.assertFalse(dbc.relay_takes_same_tool_model(GLM_5_4, {**arbitre, "outil_change": True}))
        self.assertFalse(dbc.relay_takes_same_tool_model(GLM_5_4, {**arbitre, "modele": None}))
        self.assertFalse(dbc.relay_takes_same_tool_model(GLM_5_4, None))

    def test_rattache_au_niveau_coordinateur(self):
        self.assertEqual(dbc.rank_of_session(GLM_5_4), 30)
        self.assertEqual(dbc.rank_of_session(GLM_HIGH), 30)
        self.assertEqual(dbc.rank_of_session(GLM_5_3), 20)

    def test_effort_et_modele_de_la_cle(self):
        self.assertEqual(dl.effort_of_catalogue(GLM_HIGH, GLM_5_3, "zcode"), "high")
        self.assertIsNone(dl.effort_of_catalogue("glm-5.3", GLM_5_3, "zcode"))
        # An id that already carries its effort, or a model without a list of its own.
        self.assertIsNone(dl.effort_of_catalogue("gemini-4-neon-high", "gemini-4-neon-high", "gemini"))
        self.assertIsNone(dl.effort_of_catalogue("gemini-4-neon-medium", "gemini-4-neon", "gemini"))
        self.assertEqual(dbc.resolve_offer_model(GLM_HIGH, [{"id": GLM_5_4}, {"id": GLM_5_3}]), GLM_5_3)


class VueEtLancement(unittest.IsolatedAsyncioTestCase):
    """The view recommends what a launch really takes."""

    async def _vue(self, google_semaine):
        quotas = [dict(q, utilisation=google_semaine) if q["compte_id"] == 2 else q for q in QUOTAS]
        return await arbitration_svc.vue(FausseBase(COMPTES, quotas), 7)

    def _lancement(self, v, rang):
        return dbc.choose_best_candidate(rang=rang, arbitration_preview=v, offers_machine=offres(),
                                         now=clock.now_dt())

    async def test_coordinateur(self):
        v = await self._vue(50.0)
        self.assertEqual(v["niveaux"][30]["modele"], NEON_HIGH)
        self.assertEqual(self._lancement(v, 30)["modele_catalogue"], NEON_HIGH)
        for semaine in (92.0, 100.0):
            v = await self._vue(semaine)
            entree = v["niveaux"][30]
            self.assertEqual(entree["modele"], GLM_HIGH, semaine)
            self.assertEqual((entree["role"], entree["outil"], entree["compte"]),
                             ("coordinateur", "zcode", "zai"))
            c = self._lancement(v, 30)
            self.assertEqual((c["modele_catalogue"], c["modele"]), (GLM_HIGH, GLM_5_3), semaine)

    async def test_expert_au_mur_replie_sur_le_cran(self):
        v = await self._vue(100.0)
        repli = v["niveaux"][40]["repli"]
        self.assertEqual((repli["modele"], repli["role"], repli["rang"]),
                         (GLM_HIGH, "coordinateur", 29))
        self.assertEqual(self._lancement(v, 40)["modele_catalogue"], GLM_HIGH)


if __name__ == "__main__":
    unittest.main()
