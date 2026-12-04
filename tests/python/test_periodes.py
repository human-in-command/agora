"""The periods of the Network view in the user's days (`domain/periodes.py`, taken out of
`routes/ui.py`), including the switch to winter time in the night of 25/10/2026 (3 am CEST ->
2 am CET). PURE unit tests: neither database nor server.
"""

import unittest
from datetime import date, datetime, timedelta, timezone

from sentinel_agora.v2.domain import periods as p

UTC = timezone.utc
# 26/10/2026 at 13:00 in Paris (CET, UTC+1), the day after the time change.
APRES_HIVER = datetime(2026, 10, 26, 12, 0, tzinfo=UTC)


def utc(*a):
    return datetime(*a, tzinfo=UTC)


class Periodes(unittest.TestCase):

    def test_tailles(self):
        now = utc(2026, 10, 1, 12, 0)
        for h, (bucket, n, paris) in {3: (5, 36, False), 24: (30, 48, False),
                                      168: (240, 42, False), 720: (1440, 30, True)}.items():
            per = p.period(now, h, None)
            self.assertEqual((per.bucket_min, per.buckets, per.paris), (bucket, n, paris), h)
        # the start of sliced periods is aligned on the grid: now rounded down to the bucket, minus the
        # duration; the last, partial slice contains now.
        trois = p.period(now, 3, None)
        self.assertEqual(trois.since, now - timedelta(hours=3) + timedelta(minutes=5))
        self.assertEqual(trois.since.timestamp() % (5 * 60), 0)
        self.assertTrue(trois.contains(now))
        self.assertEqual(trois.slice_row(now), trois.buckets - 1)

    def test_meme_tranche_meme_debut(self):
        """Two instants of the same slice give the same period: the stability that the 304 of the view
        reads expects.
        """
        a = p.period(utc(2026, 10, 1, 12, 3, 27), 3, None)
        b = p.period(utc(2026, 10, 1, 12, 0, 0), 3, None)
        self.assertEqual(a.since, b.since)
        # At the next slice, the grid advances by one slice.
        c = p.period(utc(2026, 10, 1, 12, 5, 0), 3, None)
        self.assertEqual(c.since - a.since, timedelta(minutes=5))

    def test_recente_sur_la_grille(self):
        per = p.recent_one(utc(2026, 10, 1, 12, 3, 27))
        self.assertEqual(per.since, utc(2026, 10, 1, 10, 5))
        self.assertTrue(per.contains(utc(2026, 10, 1, 12, 3, 27)))
        self.assertEqual(per.slice_row(utc(2026, 10, 1, 12, 3, 27)), per.buckets - 1)

    def test_30_jours_commencent_a_minuit_de_paris(self):
        per = p.period(APRES_HIVER, 720, None)
        # 27/09 midnight in Paris, still in summer time (UTC+2): 26/09 22:00 UTC.
        self.assertEqual(per.since.astimezone(UTC), utc(2026, 9, 26, 22, 0))
        self.assertEqual(per.since.astimezone(p.PARIS).date(), date(2026, 9, 27))

    def test_tranches_autour_du_passage_a_l_heure_d_hiver(self):
        per = p.period(APRES_HIVER, 720, None)
        dernier = per.buckets - 1             # 26/10, today
        # 25/10 00:30 in Paris (CEST, UTC+2): 24/10 22:30 UTC -> the 25th.
        self.assertEqual(per.slice_row(utc(2026, 10, 24, 22, 30)), dernier - 1)
        # 24/10 23:30 in Paris (CEST): 24/10 21:30 UTC -> the 24th.
        self.assertEqual(per.slice_row(utc(2026, 10, 24, 21, 30)), dernier - 2)
        # 25/10 23:30 in Paris (CET, UTC+1): 25/10 22:30 UTC -> still the 25th, whereas a frozen UTC+2
        # split would have put it on the 26th.
        self.assertEqual(per.slice_row(utc(2026, 10, 25, 22, 30)), dernier - 1)
        # 26/10 00:30 in Paris (CET): 25/10 23:30 UTC -> the 26th.
        self.assertEqual(per.slice_row(utc(2026, 10, 25, 23, 30)), dernier)

    def test_tranche_bornee(self):
        per = p.period(utc(2026, 10, 1, 12, 0), 3, None)
        self.assertEqual(per.slice_row(per.since - timedelta(minutes=1)), 0)
        self.assertEqual(per.slice_row(utc(2026, 10, 1, 13, 0)), per.buckets - 1)
        self.assertEqual(per.slice_row(per.since + timedelta(minutes=14, seconds=59)), 2)
        self.assertEqual(per.raw_slice(per.since - timedelta(minutes=6)), -2)

    def test_depuis_toujours(self):
        premier = utc(2026, 10, 24, 22, 30)   # 25/10 00:30 in Paris
        per = p.period(APRES_HIVER, 0, premier)
        self.assertEqual((per.since, per.bucket_min, per.buckets), (premier, 1440, 2))
        self.assertEqual(per.slice_row(premier), 0)
        # Without a message: a single slice, today.
        self.assertEqual(p.period(APRES_HIVER, 0, None).buckets, 1)

    def test_30_jours_au_premier_message_s_il_est_plus_recent(self):
        # history starts on 25/09; the 30-day view of 15/10 opened on 9 empty days (16/09 -> 24/09).
        now = utc(2026, 10, 15, 9, 46)
        premier = utc(2026, 9, 25, 11, 22)      # 25/09 13:22 in Paris
        per = p.period(now, 720, premier)
        self.assertEqual(per.since.astimezone(p.PARIS).date(), date(2026, 9, 25))
        self.assertEqual(per.since.astimezone(p.PARIS).hour, 0)
        self.assertEqual((per.bucket_min, per.buckets, per.paris), (1440, 21, True))
        self.assertEqual(per.slice_row(premier), 0)
        self.assertEqual(per.slice_row(now), 20)

    def test_30_jours_un_premier_message_plus_ancien_ne_change_rien(self):
        now = utc(2026, 10, 15, 9, 46)
        per = p.period(now, 720, utc(2026, 1, 1, 0, 0))
        self.assertEqual(per, p.period(now, 720, None))
        self.assertEqual(per.buckets, 30)

    def test_heures_admises(self):
        self.assertEqual(p.HOURS, (3, 24, 168, 720, 0))


if __name__ == "__main__":
    unittest.main()
