"""The timeline of the Network view drawn from ALL the threads of the period (`window.series`,
`services/vue_reseau.serie_totale`), not only the served threads (200 at most): a study
measured 12,144 messages on the 30-day timeline for 12,410 on the counter. PURE unit tests:
neither database nor server.
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import periods
from sentinel_agora.v2.services.network_view import total_series

NOW = datetime(2026, 10, 15, 9, 46, 40, tzinfo=timezone.utc)


class Recente(unittest.TestCase):
    """The grid of the live heat: the last 2 hours in 5 min slices, aligned on the same fixed grid as
    those of 3 h (the start follows the grid, the last slice, partial, contains now): each period
    computes a thread's heat like the 3 h one.
    """

    def test_deux_heures_en_tranches_de_cinq_minutes(self):
        per = periods.recent_one(NOW)
        # 09:46:40 -> grid 09:45; the start: 09:45 - 115 min = 07:50: the last slice [09:45, 09:50),
        # partial, contains NOW.
        self.assertEqual((per.since, per.bucket_min, per.buckets, per.paris),
                         (NOW.replace(minute=45, second=0, microsecond=0)
                          - timedelta(minutes=115), 5, 24, False))

    def test_alignee_sur_les_dernieres_tranches_du_3_h(self):
        trois = periods.period(NOW, 3, None)
        rec = periods.recent_one(NOW)
        # On the same grid, the recent one starts 60 min (12 slices) after the 3 h one (175 - 115): the
        # relation holds as long as the instant is in both windows.
        for minutes in (1, 4, 6, 33, 116):
            t = NOW - timedelta(minutes=minutes)
            self.assertEqual(rec.slice_row(t) + 12, trois.slice_row(t), minutes)

    def test_dedans(self):
        rec = periods.recent_one(NOW)
        # The window covers 115 to 120 min depending on the position within the current slice (here
        # 116 min 40 s before NOW).
        self.assertTrue(rec.contains(NOW - timedelta(minutes=116)))
        self.assertFalse(rec.contains(NOW - timedelta(minutes=119)))


class SerieTotale(unittest.TestCase):

    def test_somme_tranche_par_tranche(self):
        self.assertEqual(total_series([[1, 0, 2], [0, 3, 1], [0, 0, 0]], 3), [1, 3, 3])

    def test_sans_fil(self):
        self.assertEqual(total_series([], 4), [0, 0, 0, 0])

    def test_une_serie_trop_longue_ne_deborde_pas(self):
        self.assertEqual(total_series([[1, 1, 1]], 2), [1, 1])

    def test_lit_un_iterable(self):
        # `fenetre` passes it `series.values()` (one dict per thread).
        self.assertEqual(total_series({7: [2, 0], 9: [1, 1]}.values(), 2), [3, 1])


if __name__ == "__main__":
    unittest.main()
