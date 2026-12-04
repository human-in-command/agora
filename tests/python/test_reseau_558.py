"""On entering the Network view (and when returning from a hidden page) only the last seconds are
replayed as electrons. Server side, `GET /v2/ui/recents?depuis_s=N` (without `after`) returns
the messages and deliveries of the last N seconds; here, the rule of the bounds (pure). The
browser-side decision is tested in `tests/front/reseau-pur.test.mjs`.

    cd ~/projects/perso/agora && .venv/bin/python -m unittest discover -s tests/python -p test_reseau_558.py
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2 import clock
from sentinel_agora.v2.db import messages as mdb
from sentinel_agora.v2.services import ui

NOW = datetime(2026, 10, 9, 18, 0, 0, tzinfo=timezone.utc)


class BornesDeReprise(unittest.TestCase):
    def test_les_messages_partent_de_maintenant_moins_n_secondes(self):
        msgs, _ = ui.bounds_resume(NOW, 5)
        self.assertEqual(msgs, clock.format_dt(NOW - timedelta(seconds=5)))

    def test_les_livraisons_couvrent_exactement_n_secondes_marge_comprise(self):
        # `livraisons_depuis` removes its margin: the effective bound is now - n.
        _, liv = ui.bounds_resume(NOW, 5)
        borne = liv - timedelta(seconds=mdb.DELIVERIES_MARGIN_S)
        self.assertEqual(borne, NOW - timedelta(seconds=5))

    def test_la_fenetre_est_bornee(self):
        msgs, _ = ui.bounds_resume(NOW, 10_000)
        self.assertEqual(msgs, clock.format_dt(NOW - timedelta(seconds=ui.RESUME_MAX_S)))
        msgs, _ = ui.bounds_resume(NOW, 0)
        self.assertEqual(msgs, clock.format_dt(NOW - timedelta(seconds=1)))


if __name__ == "__main__":
    unittest.main()
