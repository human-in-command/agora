"""The cadence of a repeating wake-up, seen after its start, no longer repeats its past start
date (`cadence_vue`). Neither database nor server.
"""

import sys
import unittest
from datetime import datetime
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.clock import PARIS  # noqa: E402
from sentinel_agora.v2.domain import wakeups as dr  # noqa: E402


def _p(*a):
    return datetime(*a, tzinfo=PARIS)


class CadenceVue(unittest.TestCase):
    # The example of a thread, wake-up 2: every working day at 15:45.
    plan = dr.Plan(_p(2026, 11, 13, 15, 45), None, _p(2027, 2, 12, 23, 59), (1, 2, 3, 4, 5))

    def test_repetition_en_route(self):
        now = _p(2026, 11, 16, 10, 15)
        prochain = dr.following(self.plan.premier, None, self.plan.fin, now, self.plan.jours)
        self.assertEqual(prochain, _p(2026, 11, 16, 15, 45))
        self.assertEqual(dr.cadence_view(self.plan, now, prochain),
                         "chaque jour ouvré à 15:45, jusqu'au 12/02/2027 23:59 (65 restantes au plus)")

    def test_depart_a_venir_inchange(self):
        now = _p(2026, 11, 13, 9, 0)
        self.assertEqual(dr.cadence_view(self.plan, now, self.plan.premier),
                         dr.cadence(self.plan, now))

    def test_une_fois_et_sans_prochaine_inchanges(self):
        now = _p(2026, 11, 16, 10, 0)
        unique = dr.Plan(_p(2026, 11, 16, 9, 0), None, _p(2026, 11, 16, 9, 0))
        self.assertEqual(dr.cadence_view(unique, now, None), dr.cadence(unique, now))
        self.assertEqual(dr.cadence_view(self.plan, now, None), dr.cadence(self.plan, now))

    def test_toutes_les_meme_jour(self):
        now = _p(2026, 11, 16, 10, 5)
        p = dr.Plan(_p(2026, 11, 16, 10, 0), 600, _p(2026, 11, 16, 11, 0))
        self.assertEqual(dr.cadence_view(p, now, _p(2026, 11, 16, 10, 10)),
                         "toutes les 10 min, jusqu'à 11:00 (6 restantes au plus)")


if __name__ == "__main__":
    unittest.main()
