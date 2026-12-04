"""The context measurement contract, server side: the nature of the value (filling,
cumulative: a cumulative value is never compared with a window), the stated failure (state
echec + reason, never a silence), the single chain of window resolution (measured > declared
> exact catalog > FAMILY by pattern > stated unknown) and the two ages (reception, value).

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_contrat_mesure_116.py
"""

import inspect
import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2 import clock
from sentinel_agora.v2.db import schema
from sentinel_agora.v2.domain import metrics as dm

NOW = datetime(2026, 10, 27, 12, 0, 0, tzinfo=timezone.utc)


def _t(secondes_avant: float) -> str:
    return clock.format_dt(NOW - timedelta(seconds=secondes_avant))


class LireMesureContrat(unittest.TestCase):
    def test_nature_etat_raison(self):
        m = dm.read_metric({"contexte_utilise": 1000, "nature": "cumul",
                            "etat": "ok"})
        self.assertEqual((m.nature, m.etat, m.raison), ("cumul", "ok", None))
        echec = dm.read_metric({"etat": "echec", "raison": "lecture sqlite échouée"})
        self.assertEqual((echec.etat, echec.raison), ("echec", "lecture sqlite échouée"))
        for mauvais in ("Remplissage", "approx", 3, ""):
            with self.assertRaises(dm.InvalidMetric, msg=repr(mauvais)):
                dm.read_metric({"nature": mauvais})
        for mauvais in ("ECHEC", "erreur", 3):
            with self.assertRaises(dm.InvalidMetric, msg=repr(mauvais)):
                dm.read_metric({"etat": mauvais})

    def test_echec_sans_raison_refuse(self):
        with self.assertRaises(dm.InvalidMetric):
            dm.read_metric({"etat": "echec"})
        with self.assertRaises(dm.InvalidMetric):
            dm.read_metric({"etat": "echec", "raison": ""})
        with self.assertRaises(dm.InvalidMetric):
            dm.read_metric({"raison": "x" * 301})

    def test_champs_couverts_par_le_contexte(self):
        for champ in ("nature", "etat", "raison", "mesure_du"):
            self.assertEqual(dm.CAP_OF_FIELD[champ], dm.CAP_CONTEXT)


class FenetreFamilles(unittest.TestCase):
    MODELES = {"claude-sonnet-5-5": dm.Model("claude-sonnet-5-5", 1_000_000, "observe")}

    def test_famille_par_motif(self):
        # The Guide case: Cursor's « -medium » variant is not in the exact catalog (a variant inherits
        # nothing); its family answers, and cites its source.
        f = dm.fenetre("claude-sonnet-5-5-medium", None, self.MODELES)
        self.assertEqual(f.valeur, 1_000_000)
        self.assertEqual(f.source, "famille")
        self.assertIn("Anthropic", f.note)
        # GLM, behind its provider prefix (the ZCode dialect).
        f = dm.fenetre("account:zai-individual-coding-plan/GLM-5.3", None, {})
        self.assertEqual((f.valeur, f.source), (1_000_000, "famille"))
        # Reasoning levels do not change the window.
        f = dm.fenetre("GLM-5.3-Flash", None, {})  # -flash is not a level: family glm-5
        self.assertEqual(f.valeur, 1_000_000)

    def test_la_chaine_dans_l_ordre(self):
        # Measured by the adapter before anything.
        f = dm.fenetre("claude-sonnet-5-5-medium", 200_000, self.MODELES)
        self.assertEqual((f.valeur, f.source), (200_000, "adaptateur"))
        # The exact catalog before the family.
        f = dm.fenetre("claude-sonnet-5-5", None, self.MODELES)
        self.assertEqual((f.valeur, f.source), (1_000_000, "catalogue"))
        # Unknown: stated, never silent.
        f = dm.fenetre("gpt-9-turbo", None, {})
        self.assertIsNone(f.valeur)
        self.assertIn("inconnue", f.note)


class VueQuatreEtats(unittest.TestCase):
    MODELES = {"claude-sonnet-5-5": dm.Model("claude-sonnet-5-5", 1_000_000, "observe")}

    def test_echec_sans_valeur_ligne_detat(self):
        """A failure measurement without a value creates the state row: the reason comes up, no 0 %
        gauge.
        """
        v = dm.vue({"mesure_etat": "echec", "mesure_raison": "lecture sqlite échouée : invalid uri authority",
                    "modele": "GLM-5.3", "mesure_le": _t(30)}, self.MODELES, NOW, 45)
        self.assertEqual(v["etat"], "echec")
        self.assertIn("invalid uri authority", v["raison"])
        self.assertIsNone(v["pourcentage"])
        self.assertIsNone(v["contexte_utilise"])
        self.assertIsNone(v["contexte_max"])
        # Even without ANY measurement set: the failure shows.
        v = dm.vue({"mesure_etat": "echec", "mesure_raison": "base illisible"},
                   self.MODELES, NOW, 45)
        self.assertEqual(v["etat"], "echec")

    def test_cumul_jamais_de_pourcentage(self):
        v = dm.vue({"contexte_utilise": 2_253_319, "nature": "cumul",
                    "modele": "claude-sonnet-5-5-medium", "mesure_le": _t(60)},
                   self.MODELES, NOW, 45)
        self.assertEqual(v["nature"], "cumul")
        self.assertEqual(v["contexte_max"], 1_000_000)  # the family states the window…
        self.assertIsNone(v["pourcentage"])             # …never compared with the cumulative value

    def test_remplissage_et_valeur_perimee(self):
        v = dm.vue({"contexte_utilise": 120_000, "nature": "remplissage",
                    "modele": "GLM-5.3", "mesure_le": _t(60), "mesure_du": _t(30)},
                   self.MODELES, NOW, 45)
        self.assertEqual((v["nature"], v["etat"]), ("remplissage", "ok"))
        self.assertEqual(v["pourcentage"], 12)
        self.assertFalse(v["valeur_perimee"])
        vieille = dm.vue({"contexte_utilise": 120_000, "nature": "remplissage",
                          "modele": "GLM-5.3", "mesure_le": _t(60), "mesure_du": _t(43_200)},
                         self.MODELES, NOW, 45)
        self.assertTrue(vieille["valeur_perimee"])  # 12 h: greyed out (Cursor)

    def test_retrocompatible(self):
        """An older row (without the contract columns) reads as always: implicit filling, state ok,
        nothing broken.
        """
        v = dm.vue({"contexte_utilise": 120_000, "modele": "GLM-5.3",
                    "mesure_le": _t(60)}, self.MODELES, NOW, 45)
        self.assertEqual((v["nature"], v["etat"]), ("remplissage", "ok"))
        self.assertIsNone(dm.vue({"modele": "GLM-5.3"}, self.MODELES, NOW, 45))


class Migration80(unittest.TestCase):
    def test_la_migration_est_dans_la_chaine(self):
        self.assertIn("_migrate_79_80(con)", inspect.getsource(schema.ensure))
        self.assertEqual(schema.VERSION, 100)  # v85 (creator_absent, "without me") follows v84; v86 (the attached video); v87 (the attached audio); v88 ("said by" a named human); v89 (automatic handoff); v90 (enrollment account); v91 (the ⏳ line); v92 (e-mail address); v93 (passkeys); v94 (the human without a machine); v95 (the code gateway), v96 (its history); v97 (its presence); v98 (pinned documents); v100 (the place of shortcuts)

    def test_la_migration_et_ses_gardes(self):
        src = inspect.getsource(schema._migrate_79_80)
        for attendu in ("BEGIN IMMEDIATE", "SESSIONS_CONTRAT_V80", "user_version = 80",
                        "ROLLBACK", "pragma_table_info('sessions')", "colonnes != 3",
                        "remplies"):
            self.assertIn(attendu, src)
        # A fresh database receives the same statements (same shape).
        for colonne in ("ADD COLUMN nature", "ADD COLUMN mesure_etat",
                        "ADD COLUMN mesure_raison"):
            self.assertIn(colonne, schema.full_sql())


if __name__ == "__main__":
    unittest.main()
