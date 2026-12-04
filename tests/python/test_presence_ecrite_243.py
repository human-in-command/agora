"""A presence is only rewritten beyond the delay, or at a transition."""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain.written_presence import (  # noqa: E402
    DELAY_S, to_write, clear_wait)

T = datetime(2026, 11, 13, 21, 0, 0, tzinfo=timezone.utc)


class AEcrire(unittest.TestCase):
    def test_jamais_ecrite(self):
        self.assertTrue(to_write(None, T))

    def test_repetition_dans_le_delai(self):
        self.assertFalse(to_write(T, T + timedelta(seconds=DELAY_S - 1)))

    def test_au_dela_du_delai(self):
        self.assertTrue(to_write(T, T + timedelta(seconds=DELAY_S)))

    def test_transition(self):
        self.assertTrue(to_write(T, T + timedelta(seconds=1), transition=True))

    def test_plus_ancien_que_l_ecrit(self):
        self.assertFalse(to_write(T, T - timedelta(seconds=DELAY_S + 5)))

    def test_delai_entre_20_et_30_s(self):
        self.assertTrue(20 <= DELAY_S <= 30)


class EffacerAttente(unittest.TestCase):
    def test_attente_du_flux_dans_la_fenetre(self):
        self.assertFalse(clear_wait(25, 45))

    def test_attente_au_dela_de_la_marge(self):
        self.assertTrue(clear_wait(41, 45))
        self.assertTrue(clear_wait(55, 45))


if __name__ == "__main__":
    unittest.main()
