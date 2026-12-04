"""The server knows the `codex` tool in its per-tool tables: family, effort levels at spawn,
consumption engine, default nature of the context measurement; and not in the automatic
handoff (its measurement is not confirmed). Pure tests.

    .venv/bin/python -m unittest discover -s tests/python -p test_codex_tables_187.py
"""

import sys
import unittest
from datetime import datetime, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.config import DEFAULT_AGENT_TYPES  # noqa: E402
from sentinel_agora.v2.domain import integration as di  # noqa: E402
from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.domain import metrics as dm  # noqa: E402
from sentinel_agora.v2.domain import auto_successor as dra  # noqa: E402
from sentinel_agora.v2.presentation.welcome_sheet import tool_label  # noqa: E402
from sentinel_agora.v2.services import usage as sc  # noqa: E402
from sentinel_agora.v2.services.launch.views import with_efforts  # noqa: E402

NOW = datetime(2026, 11, 12, 12, 0, tzinfo=timezone.utc)


class CodexTables(unittest.TestCase):
    def test_admis_et_nomme(self):
        self.assertTrue(DEFAULT_AGENT_TYPES["codex"])
        self.assertEqual(tool_label("codex"), "Codex")

    def test_famille(self):
        self.assertEqual(di.famille("codex"), "codex")
        self.assertTrue(di.is_family("codex"))

    def test_moteur_de_la_consommation(self):
        self.assertEqual(sc.ENGINES["codex"], "gpt")

    def test_niveaux_au_lancement(self):
        for n in ("low", "medium", "high", "xhigh", "max", "ultra"):
            self.assertEqual(dl.check_reasoning("codex", n), n)
        self.assertIsNone(dl.check_reasoning("codex", ""))
        with self.assertRaises(dl.Refusal) as e:
            dl.check_reasoning("codex", "minimal")
        self.assertEqual(e.exception.code, "raisonnement_non_permis")
        # claude has not gained "ultra"
        with self.assertRaises(dl.Refusal):
            dl.check_reasoning("claude-code", "ultra")

    def test_offre_lancement_liste_close(self):
        vue = with_efforts({"outil": "codex"}, {})
        self.assertEqual(vue["efforts"], ["low", "medium", "high", "xhigh", "max", "ultra"])
        self.assertIsNone(vue["effort_defaut"])

    def test_effort_pas_a_chaud(self):
        self.assertFalse(dl.warm_effort("codex"))
        with self.assertRaises(dl.Refusal) as e:
            dl.check_warm_effort("codex", "high")
        self.assertIn("set at spawn", str(e.exception))

    def test_pas_d_isolation(self):
        with self.assertRaises(dl.Refusal) as e:
            dl.check_isolation("codex", "worktree")
        self.assertEqual(e.exception.code, "isolation_non_permise")

    def test_mesure_cumul_par_defaut_sans_pourcentage(self):
        self.assertEqual(dm.NATURE_BY_TOOL["codex"], "cumul")
        row = {"agent_type": "codex", "modele": "gpt-6.1-sol", "contexte_utilise": 120_000,
               "contexte_max": 400_000, "mesure_le": NOW.isoformat(), "mesure_etat": "ok"}
        v = dm.vue(row, {}, NOW, 300)
        self.assertEqual(v["nature"], "cumul")
        self.assertIsNone(v["pourcentage"])
        # the connector saying « remplissage » wins
        v = dm.vue({**row, "nature": "remplissage"}, {}, NOW, 300)
        self.assertEqual(v["pourcentage"], 30)

    def test_pas_dans_la_releve_automatique(self):
        self.assertNotIn("codex", dra.TOOLS)


if __name__ == "__main__":
    unittest.main()
