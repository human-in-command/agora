"""`blocs` in the Documents view of all threads, counted like `nb_blocs` in a thread's view
(non-archived blocks, sections included), in the list query. Neither database nor server.

  ~/projects/perso/agora/.venv/bin/python \\
      -m unittest discover -s tests/python -p test_blocs_vue_635.py
"""

import asyncio
import sys
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.db import deck_reading as dbl  # noqa: E402
from sentinel_agora.v2.db import decks as dbt  # noqa: E402
from sentinel_agora.v2.domain import deck_reading as L  # noqa: E402


class Blocs(unittest.TestCase):

    def test_meme_compte_que_la_vue_du_fil_en_une_requete(self):
        lues = []

        class Db:
            async def fetchall(self, sql, params):
                lues.append(sql)
                return []

        asyncio.run(dbl.documents(Db(), 15, [140, 242]))
        self.assertEqual(len(lues), 1)
        self.assertIn(f"{dbt.BLOCKS_ALIVE} AS blocs_vivants", lues[0])
        self.assertIn(f"{dbt.BLOCKS_ALIVE} AS blocs_vivants", dbt._DOC_COLS)
        d = {"id": 12, "thread_id": 140, "thread_subject": "Etude", "title": "Vague 2",
             "nature": "lire", "created_at": "2026-10-01T00:00:00Z", "blocs_vivants": 6}
        self.assertEqual(L.item_view(d, {})["blocs"], 6)


if __name__ == "__main__":
    unittest.main()
