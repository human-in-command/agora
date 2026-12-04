"""Pure unit tests (without database or server) on:
1. the leading headings of a handoff (`Mon rôle et ma posture`, `Quand et comment je délègue`,
   `Consignes durables de l'humain`) and their flexible detection on numbered titles;
2. the light pre-flight on `agora lancer` (`409 brief_a_verifier` beyond 2,500 characters,
   validated by `confirmer=True` or identical resending within the 10 min window);
3. the visibility and freshness of the threads' `but` (welcome `fiche.text`, handoff inventory,
   `but_ancien` reminder and reconfirmed `but` event).
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.routes import messages as _routes_messages  # noqa: F401,E402
from sentinel_agora.v2.domain import conduct, events, thread_rules  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain import handoffs as dr  # noqa: E402
from sentinel_agora.v2.domain.refus import RefusDomaine  # noqa: E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from test_fiche_legere import donnees_typiques  # noqa: E402
from test_welcome import _fresh, _threads  # noqa: E402


class PassationPostureEtDelegation(unittest.TestCase):

    def test_titres_numerotes_reconnus(self):
        texte = (
            "## 1. Mon rôle et ma posture\n- Directeur de projet : pilotage.\n"
            "## 2) Quand et comment je délègue\n- Chaque lot via agora lancer --niveau.\n"
            "### 3 — Consignes durables de l'humain\n- Valider les choix structurants."
        )
        self.assertIsNone(dr.reminder_consignes(texte))

    def test_rappel_cite_uniquement_les_rubriques_manquantes(self):
        partiel = (
            "## Mon rôle et ma posture\n- Pilote.\n"
            "## Consignes durables de l'humain\n- Concis."
        )
        r = dr.reminder_consignes(partiel)
        self.assertIsNotNone(r)
        self.assertIn("Quand et comment je délègue", r)
        self.assertNotIn("Mon rôle et ma posture", r)
        self.assertNotIn("Consignes durables de l'humain", r)


class PrevolBriefLancement(unittest.TestCase):

    def test_brief_court_passe_sans_prevol(self):
        mem = dl.PreflightBrief()
        now = datetime(2026, 11, 24, 22, 0, tzinfo=timezone.utc)
        dl.check_brief_preflight(
            brief="Réf. : docs/spec.md. Périmètre : src/a.py.",
            confirmer=False, memoire=mem, key_actor=(7, 70), now=now)

    def test_brief_long_declenche_prevol_puis_passe_au_renvoi_ou_confirmer(self):
        mem = dl.PreflightBrief(ttl_s=600)
        now = datetime(2026, 11, 24, 22, 0, tzinfo=timezone.utc)
        pave = "x" * (dl.BRIEF_PREFLIGHT_MAX + 50)

        with self.assertRaises(RefusDomaine) as ctx:
            dl.check_brief_preflight(
                brief=pave, confirmer=False, memoire=mem,
                key_actor=(7, 70), now=now, thread_id=88)
        self.assertEqual(ctx.exception.status, 409)
        self.assertEqual(ctx.exception.body["error"], "brief_a_verifier")
        self.assertEqual(ctx.exception.body["thread_id"], 88)

        # Identical resending within 10 min: validated (compatibility with earlier binaries).
        dl.check_brief_preflight(
            brief=pave, confirmer=False, memoire=mem,
            key_actor=(7, 70), now=now + timedelta(seconds=30))

        # With `confirmer=True`, passes at the first call for another long brief.
        dl.check_brief_preflight(
            brief="y" * (dl.BRIEF_PREFLIGHT_MAX + 100),
            confirmer=True, memoire=mem, key_actor=(7, 70), now=now)

    def test_prevol_expire_apres_ttl(self):
        mem = dl.PreflightBrief(ttl_s=60)
        now = datetime(2026, 11, 24, 22, 0, tzinfo=timezone.utc)
        pave = "z" * (dl.BRIEF_PREFLIGHT_MAX + 10)
        with self.assertRaises(RefusDomaine):
            dl.check_brief_preflight(
                brief=pave, confirmer=False, memoire=mem, key_actor=(7, 70), now=now)
        with self.assertRaises(RefusDomaine):
            dl.check_brief_preflight(
                brief=pave, confirmer=False, memoire=mem,
                key_actor=(7, 70), now=now + timedelta(seconds=120))


class FraicheurEtVisibiliteDuBut(unittest.TestCase):

    def test_but_est_ancien_seulement_avec_duree_et_volume(self):
        now = datetime(2026, 11, 24, 22, 0, tzinfo=timezone.utc)
        il_y_a_5j = (now - timedelta(days=5)).isoformat()
        il_y_a_1j = (now - timedelta(days=1)).isoformat()

        self.assertTrue(thread_rules.goal_is_old("Un vieux but", il_y_a_5j, 45, now))
        self.assertFalse(thread_rules.goal_is_old("Récent", il_y_a_1j, 100, now))
        self.assertFalse(thread_rules.goal_is_old("Peu actif", il_y_a_5j, 12, now))
        self.assertFalse(thread_rules.goal_is_old("", il_y_a_5j, 100, now))

    def test_rappel_but_ancien_et_reconfirmation(self):
        r = conduct.but_old_reminder(2613, True, "12/10")
        self.assertEqual(r["rule"], "but_ancien")
        self.assertIn("12/10", r["line"])
        self.assertIn("agora goal 2613", r["line"])
        self.assertIsNone(conduct.but_old_reminder(2613, False, "12/10"))

        self.assertEqual(
            events.texte("but", {"par": "agent", "qui": "a@s", "but": "Pilotage continu",
                                 "reconfirme": True}),
            'Thread goal reconfirmed by a@s: "Pilotage continu"')

    def test_fiche_et_inventaire_affichent_le_but_et_son_anciennete(self):
        d = donnees_typiques()
        frais_1 = {**_fresh(10, "Tactique"), "goal": "Pilotage continu du jeu",
                   "goal_stale": False, "goal_date": "24/11"}
        frais_2 = {**_fresh(11, "Vieux fil"), "goal": "Sujet initial",
                   "goal_stale": True, "goal_date": "12/10"}
        d["threads"] = _threads([frais_1, frais_2], [])
        txt = welcome_sheet.text(d, acces="commande")
        self.assertIn("[goal: Pilotage continu du jeu]", txt)
        self.assertIn("[stale goal, of 12/10: Sujet initial]", txt)

        inv = "\n".join(dr.block_inventory_threads([
            {"id": 11, "sujet": "Vieux fil", "but": "Sujet initial",
             "but_ancien": True, "but_date": "12/10"},
        ]))
        self.assertIn("But (ancien, du 12/10 — à mettre à jour par `agora but 11 \"…\"`)", inv)


if __name__ == "__main__":
    unittest.main()
