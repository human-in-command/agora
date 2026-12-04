"""The freshness rules (`domain/freshness.py`), those that close and archive threads
automatically. PURE unit tests: neither database, nor server, nor clock (the instant is
given).
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.config import FreshnessConfig
from sentinel_agora.v2.domain import freshness as f

NOW = datetime(2026, 10, 1, 12, 0, tzinfo=timezone.utc)
CFG = FreshnessConfig(tiede_after_h=24, froid_after_h=72, archive_after_h=240)


def il_y_a(heures):
    return NOW - timedelta(hours=heures)


class Palier(unittest.TestCase):

    def test_bornes_exactes(self):
        # The threshold belongs to the next level (`>=`), one second before does not.
        une_s = 1 / 3600
        for seuil, avant, apres in ((24, f.FRESH, f.WARM), (72, f.WARM, f.COLD),
                                    (240, f.COLD, f.ARCHIVE)):
            self.assertEqual(f.palier(NOW, il_y_a(seuil - une_s), CFG), avant, seuil)
            self.assertEqual(f.palier(NOW, il_y_a(seuil), CFG), apres, seuil)

    def test_frais_et_futur(self):
        self.assertEqual(f.palier(NOW, NOW, CFG), f.FRESH)
        # An activity dated in the future (skewed clocks) stays fresh.
        self.assertEqual(f.palier(NOW, NOW + timedelta(hours=5), CFG), f.FRESH)

    def test_archive_reste_archive(self):
        self.assertEqual(f.shown_palier("archive", f.FRESH), f.ARCHIVE)
        self.assertEqual(f.shown_palier("ouvert", f.WARM), f.WARM)
        self.assertEqual(f.shown_palier("ferme", f.COLD), f.COLD)


class Effets(unittest.TestCase):

    def test_table(self):
        attendu = {
            ("ouvert", f.FRESH): [], ("ouvert", f.WARM): [],
            ("ouvert", f.COLD): [f.CLOSE_COLD],
            # Direct jump from fresh to archived: closing notified THEN archiving.
            ("ouvert", f.ARCHIVE): [f.CLOSE_COLD, f.ARCHIVE_IT],
            ("ferme", f.FRESH): [], ("ferme", f.WARM): [], ("ferme", f.COLD): [],
            ("ferme", f.ARCHIVE): [f.ARCHIVE_IT],
            ("archive", f.FRESH): [], ("archive", f.COLD): [], ("archive", f.ARCHIVE): [],
        }
        for (etat, p), effets in attendu.items():
            self.assertEqual(f.effects(etat, p), effets, (etat, p))

    def test_idempotent(self):
        # The effect applied, the next state no longer owes any at the same level.
        self.assertEqual(f.effects("ferme", f.COLD), [])
        self.assertEqual(f.effects("archive", f.ARCHIVE), [])


class Coupures(unittest.TestCase):

    def test_coherentes_avec_le_palier(self):
        cut = f.cutoffs(NOW, CFG)
        self.assertEqual(set(cut), {f.WARM, f.COLD, f.ARCHIVE})
        for p, instant in cut.items():
            # `last_activity_at <= cutoff`: the thread is at least at this level.
            self.assertEqual(f.palier(NOW, instant, CFG), p)
            self.assertNotEqual(f.palier(NOW, instant + timedelta(seconds=1), CFG), p)

    def test_seuils_valides(self):
        self.assertIsNone(f.validate(CFG))
        self.assertIsNotNone(f.validate(FreshnessConfig(tiede_after_h=72, froid_after_h=24,
                                                         archive_after_h=240)))
        self.assertIsNotNone(f.validate(FreshnessConfig(tiede_after_h=0)))
        self.assertIsNotNone(f.validate(FreshnessConfig(tiede_after_h="x")))

    def test_rappel_et_ligne_froide(self):
        self.assertEqual(f.reminder(f.WARM)["rule"], "fil_tiede")
        self.assertIsNone(f.reminder(f.FRESH))
        self.assertIsNone(f.reminder(f.COLD))
        self.assertEqual(f.cold_data(7, 80), {"fil": 7, "jours": "3.3"})


if __name__ == "__main__":
    unittest.main()
