"""No line « X renommee "R" -> "R" » when the role does not change (declaration of a spawned
session). Pure rule.
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import events as ev  # noqa: E402


class RenommageUtile(unittest.TestCase):
    def test_identique_pas_de_ligne(self):
        self.assertFalse(ev.renommage_utile("Recette 511", "Recette 511"))

    def test_identique_aux_espaces_pres(self):
        self.assertFalse(ev.renommage_utile("Recette 511", " Recette 511 "))

    def test_change(self):
        self.assertTrue(ev.renommage_utile("A", "B"))

    def test_premier_role(self):
        self.assertTrue(ev.renommage_utile(None, "B"))
        self.assertTrue(ev.renommage_utile("", "B"))


if __name__ == "__main__":
    unittest.main()
