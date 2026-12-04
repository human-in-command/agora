"""Static check of the local vendoring of the front viewers (presence, sha256 fingerprints
matching PROVENANCE.md, closed list in `routes/ui/statique.py` and `VENDOR` cache in
`static/pwa/sw.js`). Pure.
"""

import hashlib
import re
import unittest
from pathlib import Path

from sentinel_agora.v2.domain import attachments as dpieces
from sentinel_agora.v2.routes.ui import static_files

STATIC = Path(__file__).resolve().parents[2] / "sentinel_agora" / "v2" / "static"
DOSSIER = STATIC / "vendor" / "lecteurs"


class VendorLecteurs(unittest.TestCase):
    def test_extensions_zip_et_office_conservees_au_depot(self):
        for ext in (".docx", ".xlsx", ".xlsb", ".pptx", ".odt", ".ods", ".odp", ".epub", ".zip"):
            nom = f"document-test{ext}"
            self.assertEqual(dpieces.clean_name(nom, "application/zip"), nom)
    def test_fichiers_presents_et_empreintes_exactes(self):
        prov = (DOSSIER / "PROVENANCE.md").read_text(encoding="utf-8")
        paires = re.findall(r"^([0-9a-f]{64})\s+(\S+)$", prov, re.M)
        self.assertEqual({nom for _, nom in paires}, set(static_files.READER_FILES))
        for attendu, nom in paires:
            chemin = DOSSIER / nom
            self.assertTrue(chemin.is_file(), f"manquant : {nom}")
            reel = hashlib.sha256(chemin.read_bytes()).hexdigest()
            self.assertEqual(reel, attendu, f"sha256 incoherent pour {nom}")

    def test_service_worker_couvre_les_vendors_lecteurs(self):
        sw = (STATIC / "pwa" / "sw.js").read_text(encoding="utf-8")
        for nom in static_files.READER_FILES:
            self.assertIn(f"/static/vendor/lecteurs/{nom}", sw)
        index = (STATIC / "index.html").read_text(encoding="utf-8")
        self.assertIn('/static/css/readers.css', index)


if __name__ == "__main__":
    unittest.main()
