"""Tests of the simulated demo instance with zero personal data (`tools/agora-demo`) and
end-to-end Multi-Organization / Multi-Team acceptance + verification.
"""

import asyncio
import importlib.machinery
import importlib.util
import sys
import tempfile
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))


def _charger_demo():
    chemin = ICI / "tools" / "agora-demo"
    loader = importlib.machinery.SourceFileLoader("agora_demo_mod", str(chemin))
    spec = importlib.util.spec_from_loader(loader.name, loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


class DemoEtRecetteMultiOrg(unittest.TestCase):

    def test_recette_multiorg_complete_et_zero_donnee_perso(self):
        mod = _charger_demo()
        with tempfile.TemporaryDirectory(prefix="agora-demo-test-") as tmp:
            res = asyncio.run(mod.multiorg_recipe_async(Path(tmp) / "demo"))
        self.assertTrue(res["ok"])
        self.assertIn("isolation_stricte_4_comptes_et_AGORA10_M12_m5_m7", res["checks"])
        self.assertIn("invitation_nadia_et_ecriture_sans_machine_AGORA273", res["checks"])
        self.assertIn("fil_1a1_liaisons_cache_puis_ouvert_a_equipe", res["checks"])
        self.assertIn("masquage_machine_autrui_fils_equipe", res["checks"])
        self.assertIn("audit_base_zero_donnee_perso", res["checks"])

    def test_refuse_dossier_production(self):
        mod = _charger_demo()
        with self.assertRaises(RuntimeError):
            mod._check_safe_folder(mod.FORBIDDEN_PROD_PATH / "sous")


if __name__ == "__main__":
    unittest.main()
