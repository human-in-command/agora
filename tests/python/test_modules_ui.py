"""Every module of static/js/ is served (closed list MODULES) and pre-loaded by the service
worker (sw.js); a forgotten module would give 404 and break the whole interface. Pure test:
reads the files, no server.
"""

import re
import unittest
from pathlib import Path

from sentinel_agora.v2.routes.ui.static_files import MODULES

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"


class ModulesUi(unittest.TestCase):
    def test_chaque_module_est_servi(self):
        sur_disque = {p.name for p in (STATIC / "js").glob("*.js")}
        self.assertEqual(sur_disque - set(MODULES), set(), "module non servi (404)")
        self.assertEqual(set(MODULES) - sur_disque, set(), "module servi mais absent")

    def test_chaque_module_est_dans_le_shell_du_service_worker(self):
        sw = (STATIC / "pwa" / "sw.js").read_text(encoding="utf-8")
        bloc = re.search(r"const MODULES = \[(.*?)\];", sw, re.S).group(1)
        dans_sw = set(re.findall(r"'([^']+\.js)'", bloc))
        self.assertEqual(set(MODULES) ^ dans_sw, set())

    def test_les_modules_importes_sont_servis(self):
        for p in (STATIC / "js").glob("*.js"):
            for nom in re.findall(r"from '\./([^']+\.js)'", p.read_text(encoding="utf-8")):
                self.assertIn(nom, MODULES, f"{p.name} importe {nom}, non servi")


if __name__ == "__main__":
    unittest.main()
