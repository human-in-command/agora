"""Pure unit tests of the Docker packaging and of the presence of the First-Run Setup flow
(`users == 0`); the end-to-end ASGI acceptance lives in
`tests/integration/test_open_source_e2e.py`.
"""

import sys
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ICI))

from sentinel_agora.v2.routes.ui import access  # noqa: E402


class FirstRunSetupPur349(unittest.TestCase):

    def test_route_setup_et_ecran_html_presents(self):
        chemins = {getattr(r, "path", "") for r in access.router.routes}
        self.assertIn("/api/v3/ui/setup", chemins)
        self.assertIn("/api/v3/ui/session", chemins)
        html = (ICI / "sentinel_agora/v2/static/index.html").read_text(encoding="utf-8")
        self.assertIn('id="setup-form"', html)
        self.assertIn('id="setup-org"', html)
        self.assertIn('id="setup-go"', html)

    def test_fichiers_packaging_docker_valides(self):
        for rel in ("pyproject.toml", "Dockerfile", ".dockerignore", "docker-compose.yml", "docker-entrypoint.sh"):
            self.assertTrue((ICI / rel).is_file(), f"{rel} manquant")
        dc = (ICI / "docker-compose.yml").read_text(encoding="utf-8")
        self.assertIn("127.0.0.1", dc)
        self.assertIn("/data", dc)
        ep = (ICI / "docker-entrypoint.sh").read_text(encoding="utf-8")
        self.assertTrue(ep.startswith("#!/bin/sh"))
        self.assertIn("agora-publier", ep)


if __name__ == "__main__":
    unittest.main()
