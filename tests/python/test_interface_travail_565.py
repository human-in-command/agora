"""What the server changes for the working documents interface.

- A « a refaire » block that its author modifies goes back to « a voir » (the orchestrator's
  decision): pure rule `statut_apres_modification`, wired into the `db/decks.modifier`
  write (read in the source, without opening a database).
- The line « Document de travail « … » ouvert par … » carries the document's number in its
  values (`event_data.document`): the interface makes it a link to the Documents view; the
  line text does not change.
- The interface modules are served.

Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_interface_travail_565.py
"""

import inspect
import sys
import unittest
from pathlib import Path


sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import events as ev  # noqa: E402
from sentinel_agora.v2.domain import decks as T  # noqa: E402
from sentinel_agora.v2.routes.ui.static_files import MODULES  # noqa: E402


class StatutApresModification(unittest.TestCase):

    def test_a_refaire_repasse_a_voir(self):
        self.assertEqual(T.status_after_edit("a_refaire"), "a_voir")

    def test_les_autres_statuts_ne_bougent_pas(self):
        for s in ("a_voir", "retenu", "ecarte"):
            self.assertEqual(T.status_after_edit(s), s)

    def test_un_bloc_d_avant_sans_statut_reste_sans(self):
        self.assertIsNone(T.status_after_edit(None))

    def test_branchee_dans_la_modification(self):
        src = inspect.getsource(dbt.edit)
        self.assertIn("status_after_edit", src)
        # only the modification: neither the move nor the archiving
        self.assertNotIn("status_after_edit", inspect.getsource(dbt.move))
        self.assertNotIn("status_after_edit", inspect.getsource(dbt.archiver))


class LigneDuFil(unittest.TestCase):

    def test_le_numero_du_document_dans_les_valeurs(self):
        src = inspect.getsource(dbt.create_document)
        self.assertIn('"document": doc_id', src)

    def test_le_texte_ne_change_pas(self):
        data = {"par": "agent", "qui": "ux", "titre": "Refonte", "travail": True, "document": 2}
        self.assertEqual(ev.texte("document", data),
                         'Deck "Refonte" opened by ux')


class Modules(unittest.TestCase):

    def test_modules_de_l_interface_servis(self):
        self.assertIn("decks-screen.js", MODULES)
        self.assertIn("decks-pure.js", MODULES)


if __name__ == "__main__":
    unittest.main()
