"""A session's state is functional, the same for every tool: "listening" only when it receives
now. Pure: neither server nor database.
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import pulse  # noqa: E402

NOW = datetime(2026, 9, 28, 12, 0, tzinfo=timezone.utc)


def row(mode, pulse_s=None, seen_min=1, ended=False):
    return {"wake_mode": mode, "waiting_until": None,
            "last_pulse_at": NOW - timedelta(seconds=pulse_s) if pulse_s is not None else None,
            "last_seen_at": NOW - timedelta(minutes=seen_min),
            "ended_at": NOW if ended else None}


class EtatFonctionnel(unittest.TestCase):
    def test_zcode_dont_la_veille_bat_est_a_l_ecoute(self):
        # The defect: a session in `sondage` was "polling", even with its watch up.
        self.assertEqual(pulse.session_state(NOW, row("sondage", pulse_s=10), 45, 60),
                         pulse.AT_LISTENING)

    def test_sans_pouls_elle_est_injoignable_quel_que_soit_le_mode(self):
        for mode in ("sondage", "poussee"):
            self.assertEqual(pulse.session_state(NOW, row(mode, pulse_s=300), 45, 60),
                             pulse.UNREACHABLE)

    def test_muette_au_dela_du_seuil_elle_est_inactive(self):
        self.assertEqual(pulse.session_state(NOW, row("sondage", seen_min=90), 45, 60),
                         pulse.INACTIVE)

    def test_terminee(self):
        self.assertEqual(pulse.session_state(NOW, row("sondage", pulse_s=1, ended=True), 45),
                         pulse.ENDED)


if __name__ == "__main__":
    unittest.main()
