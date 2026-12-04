"""Guard: tools/agora-publier loads domain/installation.py outside the package and calls names in
it; a dead code analysis does not see them (a cleanup once removed id_cle, and publication
0.1.17 failed).
"""
import importlib.util
import re
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]


class OutilPublier(unittest.TestCase):
    def test_noms_appeles_par_agora_publier_existent(self):
        outil = (ICI / "tools" / "agora-publier").read_text(encoding="utf-8")
        noms = sorted(set(re.findall(r"\bR\.([A-Za-z_]+)", outil)))
        self.assertTrue(noms)
        spec = importlib.util.spec_from_file_location(
            "agora_installation_test", ICI / "sentinel_agora" / "v2" / "domain" / "installation.py")
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        manquants = [n for n in noms if not hasattr(mod, n)]
        self.assertEqual(manquants, [])

    def test_id_cle(self):
        spec = importlib.util.spec_from_file_location(
            "agora_installation_test2", ICI / "sentinel_agora" / "v2" / "domain" / "installation.py")
        mod = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(mod)
        self.assertEqual(len(mod.key_id(b"\x00" * 32)), 16)


if __name__ == "__main__":
    unittest.main()
