"""Identity through the role, declared presence.

- PURE (without database): the compared shape of a role (`normaliser_role`: without case,
  without accents, collapsed spaces); the welcome sheet starts with the "no role" block as
  long as the role is missing, and no longer has it afterwards.
- The tests with a database have been removed.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_role_presence.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2 import clock  # noqa: E402
from sentinel_agora.v2.db import identities
from sentinel_agora.v2.routes import messages as _mroutes  # noqa: F401,E402
from sentinel_agora.v2.presentation import welcome_sheet  # noqa: E402
from test_welcome import fiche_data  # noqa: E402


# -- 1. pure ---------------------------------------------------------------------------------

class FormeComparee(unittest.TestCase):

    def test_sans_casse_ni_accents_espaces_reduits(self):
        self.assertEqual(identities.normalize_role("  Développeur   Principal "),
                         "developpeur principal")
        self.assertEqual(identities.normalize_role("SECRÉTAIRE"),
                         identities.normalize_role("secretaire"))
        self.assertEqual(identities.normalize_role(None), "")


class FicheSansRole(unittest.TestCase):

    def test_bloc_en_tete_sans_role(self):
        lignes = welcome_sheet.text(fiche_data()).splitlines()
        # the identity line goes first, the order to rename comes right after (before: the reverse).
        self.assertTrue(lignes[0].startswith("Agora — you are"), lignes[0])
        # The user: the code is a temporary name, the role replaces it.
        self.assertTrue(lignes[1].startswith(f"Your session is named \""), lignes[1])
        self.assertIn("provisional name", lignes[1])
        texte = "\n".join(lignes[:5])
        self.assertIn("curl -s -X PATCH", texte)
        self.assertIn("-d '{\"role\": \"...\"}' http://127.0.0.1:8095/v2/sessions/9", texte)

    def test_absent_avec_role(self):
        d = fiche_data()
        d["session"]["role"] = "backlog"
        texte = welcome_sheet.text(d)
        self.assertNotIn("provisional name, drawn at random", texte)
        self.assertTrue(texte.startswith("Agora — you are"))

    def test_presence_dans_la_fiche(self):
        d = fiche_data()
        # "not stated" said nothing, the line no longer appears.
        self.assertNotIn("Your presence", welcome_sheet.text(d))
        d["session"].update(presence="occupee", presence_note="recette en cours",
                            presence_at=clock.now())
        self.assertIn("Your presence: busy (recette en cours), stated at ", welcome_sheet.text(d))


# -- 2. with database ----------------------------------------------------------------------------


# -- 3. v16 -> v17 migration: removed with the migration (production is at 17; v18
# replaces it). ------------------------------------------------------------------------------


if __name__ == "__main__":
    unittest.main()
