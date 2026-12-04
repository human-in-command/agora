"""`agora-publier ouvrir` makes the served version available to all machines. Pure: temporary
folder, no real publication, no key.
"""
import importlib.machinery
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path

ICI = Path(__file__).resolve().parents[2]


def _outil():
    chemin = str(ICI / "tools" / "agora-publier")
    loader = importlib.machinery.SourceFileLoader("agora_publier_test", chemin)
    spec = importlib.util.spec_from_loader("agora_publier_test", loader)
    mod = importlib.util.module_from_spec(spec)
    loader.exec_module(mod)
    return mod


P = _outil()
SHA = "a" * 64


def manifeste(version, machines=None):
    m = {"format": P.R.MANIFEST_FORMAT, "version": version,
         "publie_le": "2026-10-09T17:00:00Z", "cle": "0123456789abcdef",
         "cibles": {"linux-amd64": {"fichier": P.R.file_of("linux-amd64"), "sha256": SHA,
                                    "taille": 10, "signature": "c2ln"}}}
    if machines:
        m["machines"] = machines
    return m


class Ouvrir(unittest.TestCase):
    def setUp(self):
        t = tempfile.TemporaryDirectory()
        self.addCleanup(t.cleanup)
        self.dest = Path(t.name)

    def publier(self, version, machines=None, servie=True):
        (self.dest / version).mkdir()
        m = manifeste(version, machines)
        (self.dest / version / P.R.MANIFEST).write_text(json.dumps(m), encoding="utf-8")
        if servie:
            (self.dest / P.R.MANIFEST).write_text(json.dumps(m), encoding="utf-8")
        return m

    def servi(self):
        return json.loads((self.dest / P.R.MANIFEST).read_text(encoding="utf-8"))

    def test_retire_la_liste_et_garde_le_reste(self):
        m = self.publier("0.1.35", ["sentinel"])
        etat = P.ouvrir_version(self.dest, "0.1.35")
        self.assertEqual(etat, "ouverte")
        servi = self.servi()
        self.assertNotIn("machines", servi)
        self.assertEqual(servi, {k: v for k, v in m.items() if k != "machines"})
        self.assertEqual(P.R.validate_manifest(servi)["version"], "0.1.35")

    def test_le_manifeste_de_la_version_n_est_pas_touche(self):
        self.publier("0.1.35", ["sentinel"])
        avant = (self.dest / "0.1.35" / P.R.MANIFEST).read_bytes()
        P.ouvrir_version(self.dest, "0.1.35")
        self.assertEqual((self.dest / "0.1.35" / P.R.MANIFEST).read_bytes(), avant)

    def test_deja_ouverte_n_ecrit_rien(self):
        self.publier("0.1.35")
        chemin = self.dest / P.R.MANIFEST
        avant, mtime = chemin.read_bytes(), chemin.stat().st_mtime_ns
        self.assertEqual(P.ouvrir_version(self.dest, "0.1.35"), "deja")
        self.assertEqual(chemin.read_bytes(), avant)
        self.assertEqual(chemin.stat().st_mtime_ns, mtime)

    def test_version_non_publiee_refusee(self):
        self.publier("0.1.35", ["sentinel"])
        avant = (self.dest / P.R.MANIFEST).read_bytes()
        with self.assertRaises(P.Refus) as e:
            P.ouvrir_version(self.dest, "0.1.36")
        self.assertIn("non publiee", str(e.exception))
        self.assertEqual((self.dest / P.R.MANIFEST).read_bytes(), avant)

    def test_version_illisible_refusee(self):
        with self.assertRaises(P.Refus):
            P.ouvrir_version(self.dest, "n'importe quoi")

    def test_version_publiee_mais_pas_servie_refusee(self):
        self.publier("0.1.34")
        self.publier("0.1.35", ["sentinel"])
        avant = (self.dest / P.R.MANIFEST).read_bytes()
        with self.assertRaises(P.Refus) as e:
            P.ouvrir_version(self.dest, "0.1.34")
        self.assertIn("0.1.35", str(e.exception))
        self.assertEqual((self.dest / P.R.MANIFEST).read_bytes(), avant)

    def test_rien_de_servi_refuse(self):
        self.publier("0.1.35", ["sentinel"], servie=False)
        with self.assertRaises(P.Refus):
            P.ouvrir_version(self.dest, "0.1.35")
        self.assertFalse((self.dest / P.R.MANIFEST).exists())

    def test_sans_residu_d_ecriture(self):
        self.publier("0.1.35", ["sentinel"])
        P.ouvrir_version(self.dest, "0.1.35")
        self.assertEqual(sorted(p.name for p in self.dest.iterdir()),
                         ["0.1.35", P.R.MANIFEST])


if __name__ == "__main__":
    unittest.main()
