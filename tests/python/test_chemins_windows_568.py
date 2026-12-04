"""The server also accepts Windows paths with a drive letter (`C:\\…`, `C:/…`) for roots,
inventory and repository paths; nothing changes for POSIX paths. Pure tests: no server, no
database.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_chemins_windows_568.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import launch as dl  # noqa: E402
from sentinel_agora.v2.services.capabilities import inventory as inv  # noqa: E402


class CheminWindows(unittest.TestCase):
    def test_lettre_de_lecteur_acceptee_sous_les_deux_ecritures(self):
        for c in ("C:\\Users\\clara", "C:/Sources/acme/coher", "d:\\", "E:/",
                  "C:\\Sources\\Agregio\\Scale Vpp\\dispatch",
                  "C:\\Sources\\acme\\knowledge base"):
            with self.subTest(c=c):
                self.assertEqual(dl.windows_path(c), c)
                self.assertEqual(dl.clean_path(c), c)
                self.assertTrue(dl.absolute_path(c))

    def test_chemin_douteux_refuse(self):
        for c in ("C:", "C:relatif", "C:\\a\\..\\b", "C:\\a\\.\\b", "C:\\a\\\\b", "C:\\a\\",
                  "C:/a/", "\\\\serveur\\partage", "//serveur/partage", "\\\\?\\C:\\a",
                  "C:\\a:flux", "C:\\a\\b*", "C:\\a\0b", "C:\\a\nb", "CC:\\a", "1:\\a",
                  "relatif\\a", "", None, 3, "C:\\" + "a" * 5000):
            with self.subTest(c=c):
                self.assertIsNone(dl.windows_path(c))
                self.assertIsNone(dl.clean_path(c))

    def test_posix_inchange(self):
        for c, attendu in (("/home/clara", "/home/clara"), ("/", "/"), ("/a/../b", None),
                           ("/a/", None), ("//a", None), ("a/b", None), ("/a\nb", None)):
            with self.subTest(c=c):
                self.assertEqual(dl.clean_path(c), attendu)
                self.assertIsNone(dl.windows_path(c))
        self.assertTrue(dl.absolute_path("/a/../b"))  # the former `startswith("/")`
        self.assertFalse(dl.absolute_path("a/b"))
        self.assertFalse(dl.absolute_path(None))


class SousRacine(unittest.TestCase):
    def test_windows_par_composants_sans_casse_ni_separateur(self):
        racines = ["C:\\Users\\clara", "C:\\Sources"]
        self.assertEqual(dl.under_root("C:\\Sources\\acme\\coher", racines), "C:\\Sources")
        self.assertEqual(dl.under_root("c:/sources/acme", racines), "C:\\Sources")
        self.assertEqual(dl.under_root("C:\\Users\\Clara", racines), "C:\\Users\\clara")
        self.assertIsNone(dl.under_root("C:\\Sources2\\x", racines))
        self.assertIsNone(dl.under_root("D:\\Sources\\x", racines))
        self.assertEqual(dl.under_root("D:\\x\\y", ["D:\\"]), "D:\\")
        self.assertTrue(inv.under_a_root("C:\\Sources\\a b", racines))
        self.assertFalse(inv.under_a_root("C:\\Autre", racines))

    def test_posix_inchange_et_jamais_melange(self):
        self.assertEqual(dl.under_root("/home/a/x", ["/home/a"]), "/home/a")
        self.assertIsNone(dl.under_root("/home/ab", ["/home/a"]))
        self.assertIsNone(dl.under_root("/home/A/x", ["/home/a"]))  # POSIX: case matters
        self.assertEqual(dl.under_root("/x", ["/"]), "/")
        self.assertIsNone(dl.under_root("C:\\home", ["/"]))
        self.assertIsNone(dl.under_root("/c/Sources", ["C:\\Sources"]))
        self.assertFalse(inv.under_a_root(None, ["/"]))


class DeclarationDuPoste(unittest.TestCase):
    def test_racines_declarees_windows(self):
        self.assertEqual(dl.roots_declarees(["C:\\Users\\clara", "C:\\Sources", "/home/a",
                                               "C:\\a\\..", "\\\\srv\\x", "C:\\Sources", "/"]),
                         ["C:\\Users\\clara", "C:\\Sources", "/home/a"])

    def test_depot_garde_son_chemin_windows(self):
        noms, detail = dl.declared_repositories([
            {"nom": "coher", "chemin": "C:\\Sources\\acme\\coher", "source": "racine"},
            {"nom": "acme-dispatch", "chemin": "C:\\Sources\\Agregio\\Scale Vpp\\dispatch"},
            {"nom": "unc", "chemin": "\\\\srv\\x"}])
        self.assertEqual(noms, ["coher", "acme-dispatch", "unc"])
        self.assertEqual([d["chemin"] for d in detail],
                         ["C:\\Sources\\acme\\coher", "C:\\Sources\\Agregio\\Scale Vpp\\dispatch",
                          None])

    def test_inventaire_lit_les_racines_windows(self):
        out, ecartes = inv.read_inventory({"racines": [
            {"chemin": "C:\\Users\\clara", "etat": "detecte"},
            {"chemin": "C:/Sources", "etat": "detecte"},
            {"chemin": "/home/a/../b", "etat": "detecte"},  # POSIX: unchanged (accepted)
            {"chemin": "\\\\srv\\x", "etat": "detecte"}]})
        self.assertEqual([r["chemin"] for r in out["racines"]],
                         ["C:\\Users\\clara", "C:/Sources", "/home/a/../b"])
        self.assertEqual(ecartes, ["inventaire.racines : element illisible"])

    def test_choix_d_une_racine_windows_valide(self):
        valide = inv.INVENTORY_KINDS["racine"].valide
        for c in ("C:\\Users\\clara", "C:\\Sources", "D:\\", "/home/a", "/"):
            with self.subTest(c=c):
                self.assertTrue(valide(c))
        for c in ("C:\\a\\..", "\\\\srv\\x", "C:\\a\\", "/a/", "/a/../b", "C:"):
            with self.subTest(c=c):
                self.assertFalse(valide(c))

    def test_dossier_choisi_sous_une_racine_windows(self):
        offre = dl.Offer(installation_id=1, machine="alien", outil="claude", depots=(),
                         terminer=True, racines=("C:\\Sources",), parcourir=True)
        self.assertEqual(dl.check_folder(offre, "C:\\Sources\\acme\\knowledge base"),
                         "C:\\Sources\\acme\\knowledge base")
        with self.assertRaises(dl.Refusal):
            dl.check_folder(offre, "C:\\Autre")
        with self.assertRaises(dl.Refusal):
            dl.check_folder(offre, "C:\\Sources\\..\\Autre")


if __name__ == "__main__":
    unittest.main()
