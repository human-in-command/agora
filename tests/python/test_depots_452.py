"""The lists of documents and attachments return, on request (`?ordre=recent`), the most recent
first; the cursor is then the id of the last one returned and the next page takes the smaller
ids. Pure rule (`pagination.fenetre_id`) and route contract. Neither database nor server.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_depots_452.py
"""

import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import window as pg  # noqa: E402


class FenetreId(unittest.TestCase):

    def test_croissant_par_defaut(self):
        self.assertEqual(pg.window_id(None, False), (">", "ASC", 0))
        self.assertEqual(pg.window_id(12, False), (">", "ASC", 12))

    def test_recent_sans_curseur_part_du_plus_grand(self):
        op, ordre, borne = pg.window_id(None, True)
        self.assertEqual((op, ordre), ("<", "DESC"))
        self.assertGreater(borne, 10 ** 12)

    def test_recent_avec_curseur(self):
        self.assertEqual(pg.window_id(40, True), ("<", "DESC", 40))


class OrdreDesRoutes(unittest.TestCase):

    def test_les_deux_listes_acceptent_ordre(self):
        from sentinel_agora.v2.routes import documents, attachments
        for fn in (documents.list_documents, attachments.list_attachments):
            self.assertIn("order", fn.__code__.co_varnames)


if __name__ == "__main__":
    unittest.main()
