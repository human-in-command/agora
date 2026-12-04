"""(part P1 of the study) The machine's system: its reading (`domain/systeme.py`). PURE tests:
neither database, nor server, nor network.

The catalog's `systemes` filter disappeared with the per-tool values: what a system prevents is
said by the adapter's precondition (`test_connecteur_contrat.py`).
"""

import unittest

from sentinel_agora.v2.domain import system as dsys


class Lire(unittest.TestCase):

    def test_declaration_de_la_cale(self):
        s, shell, pbs = dsys.lire({"os": "Linux", "version": "Ubuntu 24.04.3 LTS",
                                   "noyau": "6.8.0-138-generic", "arch": "X86_64",
                                   "wsl": False, "python": "3.12.3", "shell": "bash",
                                   "inconnu": "ignore"})
        self.assertEqual(s, {"os": "linux", "version": "Ubuntu 24.04.3 LTS",
                             "noyau": "6.8.0-138-generic", "arch": "x86_64", "wsl": False})
        self.assertEqual((shell, pbs), ("bash", []))

    def test_rien(self):
        self.assertEqual(dsys.lire(None), (None, None, []))

    def test_illisible_ecarte_jamais_leve(self):
        s, shell, pbs = dsys.lire({"os": "Linux; rm -rf /", "wsl": "oui",
                                   "version": "a\nb", "shell": "ba sh"})
        self.assertIsNone(s)
        self.assertIsNone(shell)
        self.assertEqual(len(pbs), 4)
        self.assertEqual(dsys.lire("linux")[2], ["systeme : objet attendu"])

    def test_champ_illisible_seul_ecarte(self):
        s, _, pbs = dsys.lire({"os": "windows", "version": "x" * 61})
        self.assertEqual(s, {"os": "windows"})
        self.assertEqual(len(pbs), 1)

    def test_forme_stockee(self):
        st = dsys.poser({"os": "darwin"}, "poste", "2026-10-01T18:00:00Z")
        self.assertEqual(st, {"os": "darwin", "source": "poste",
                              "mesure_le": "2026-10-01T18:00:00Z"})


if __name__ == "__main__":
    unittest.main()
