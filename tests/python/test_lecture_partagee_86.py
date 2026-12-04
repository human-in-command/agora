"""The shared reading of an account's quotas (the user's decision). A machine only reads if the
account has not been read for 15 min (30 for Anthropic); a 429 makes all machines wait. Pure
rules (`domain/shared_reading.py`) and `PUT /v2/poste/comptes` on an in-memory database
(`services/capabilities/accounts.declarer_comptes`): two machines, one Anthropic account.

    ~/projects/perso/agora/.venv/bin/python \\
        -m unittest discover -s tests/python -p test_lecture_partagee_86.py
"""

import sys
import unittest
from datetime import datetime, timedelta, timezone
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[2]))

from sentinel_agora.v2.domain import shared_reading as lp  # noqa: E402


UTC = timezone.utc
T0 = datetime(2026, 10, 23, 14, 0, tzinfo=UTC)


class Regles(unittest.TestCase):
    def test_recul_10_20_40_puis_1_h(self):
        self.assertEqual([lp.delay_backoff(n) for n in (1, 2, 3, 4, 9)],
                         [timedelta(minutes=m) for m in (10, 20, 40, 60, 60)])

    def test_prochaine_lecture(self):
        self.assertIsNone(lp.next_reading(None, None))
        self.assertEqual(lp.next_reading(T0, None), T0 + timedelta(minutes=15))
        # only Anthropic is re-read every 30 min.
        self.assertEqual(lp.next_reading(T0, None, "anthropic"), T0 + timedelta(minutes=30))
        self.assertEqual(lp.next_reading(T0, None, "zai"), T0 + timedelta(minutes=15))
        # from 60 % on the 5h, Z.ai and Google go to 5 min (Anthropic stays at 30 min).
        self.assertEqual(lp.next_reading(T0, None, "zai", usage_5h=59.9),
                         T0 + timedelta(minutes=15))
        self.assertEqual(lp.next_reading(T0, None, "zai", usage_5h=60.0),
                         T0 + timedelta(minutes=5))
        self.assertEqual(lp.next_reading(T0, None, "google", usage_5h=78.0),
                         T0 + timedelta(minutes=5))
        self.assertEqual(lp.next_reading(T0, None, "anthropic", usage_5h=85.0),
                         T0 + timedelta(minutes=30))
        tard = T0 + timedelta(hours=1)
        self.assertEqual(lp.next_reading(T0, tard), tard)
        self.assertEqual(lp.next_reading(None, tard), tard)

    def test_recul_garde_en_base(self):
        r = lp.after_429(lp.after_429(None, T0), T0)
        self.assertEqual(r["n"], 2)
        self.assertEqual(lp.end_backoff(r), T0 + timedelta(minutes=20))
        self.assertIsNone(lp.end_backoff(None))
        self.assertIsNone(lp.end_backoff({"jusqua": "illisible"}))

    def test_un_seul_creneau(self):
        """the permitted re-read goes to the first machine that asks; the other receives the end of the
        slot.
        """
        c = lp.Slots()
        passe = T0 - timedelta(minutes=1)
        self.assertEqual(c.next_one(1, "sentinel", passe, T0, request=True), passe)
        fin = T0 + lp.DURATION_CRENEAU
        self.assertEqual(c.next_one(1, "alien", passe, T0, request=True), fin)
        self.assertEqual(c.next_one(1, "sentinel", passe, T0, request=True), passe)
        self.assertEqual(c.next_one(2, "alien", None, T0, request=True), None)  # per account
        # Slot elapsed (machine switched off mid-read): it goes to the other.
        self.assertEqual(c.next_one(1, "alien", passe, fin, request=True), passe)
        c.free_up(1)
        self.assertEqual(c.next_one(1, "sentinel", passe, T0, request=False), passe)
        # A time to come applies to all, without a slot.
        tard = T0 + timedelta(minutes=30)
        self.assertEqual(c.next_one(1, "alien", tard, T0, request=True), tard)


if __name__ == "__main__":
    unittest.main()
