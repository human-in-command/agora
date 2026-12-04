"""A style sheet dropped in static/css/ loads without touching the server: served, counted in
the front's version (and named in its `feuilles` list, which the service worker adds to its
shell); a name outside the folder is refused. Offline cache: tests/front/sw-60.test.mjs.

Pure tests: the routes are called directly (no server, no database); the trial sheet is
dropped then removed.

    /home/alice/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_feuilles_220.py
"""

import asyncio
import os
import tempfile
import unittest
from pathlib import Path

from sentinel_agora.v2.errors import AgoraError
from sentinel_agora.v2.routes.ui import static_files
from sentinel_agora.v2.compat import routes as v3  # noqa: E402

NOM = "essai-agora-220.css"


def _served_version():
    """What `GET /v2/ui/version` serves: the adapter translates the route's answer back."""
    return v3.rule("GET", "/api/v3/ui/version").response.to_old(
        asyncio.run(static_files.ui_version()))


class Feuilles(unittest.TestCase):
    def setUp(self):
        self.cree = not static_files.CSS.exists()
        static_files.CSS.mkdir(exist_ok=True)
        self.feuille = static_files.CSS / NOM
        self.feuille.write_text(".essai-220 { color: var(--text); }\n", encoding="utf-8")
        futur = max(p.stat().st_mtime for p in static_files.STATIC.rglob("*") if p.is_file()) + 100
        os.utime(self.feuille, (futur, futur))
        self.futur = futur

    def tearDown(self):
        for p in static_files.CSS.glob("essai-agora-220*"):
            p.unlink()
        if self.cree:
            static_files.CSS.rmdir()

    def test_une_feuille_posee_est_servie(self):
        r = asyncio.run(static_files.ui_stylesheet(NOM))
        self.assertEqual(r.media_type, "text/css; charset=utf-8")
        self.assertEqual(Path(r.path), self.feuille)
        self.assertIn("Content-Security-Policy", r.headers)

    def test_une_feuille_posee_compte_dans_la_version_et_sa_liste(self):
        v = _served_version()
        self.assertEqual(v["version"], str(int(self.futur)))
        self.assertIn(f"/static/css/{NOM}", v["feuilles"])

    def test_un_nom_hors_du_dossier_est_refuse(self):
        with tempfile.TemporaryDirectory() as tmp:
            dehors = Path(tmp) / "dehors.css"
            dehors.write_text("x{}", encoding="utf-8")
            lien = static_files.CSS / "essai-agora-220-lien.css"
            lien.symlink_to(dehors)  # removed by tearDown (essai-agora-220*)
            for nom in ("../agora.css", "..", "agora.css", "x.CSS", "essai.css.map",
                        "sous/x.css", ".css", "absente.css", lien.name):
                with self.assertRaises(AgoraError, msg=nom):
                    asyncio.run(static_files.ui_stylesheet(nom))
            self.assertNotIn(f"/static/css/{lien.name}", _served_version()["feuilles"])


if __name__ == "__main__":
    unittest.main()
