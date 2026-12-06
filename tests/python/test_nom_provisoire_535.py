"""A session still writing under its temporary name (the randomly drawn code) receives a reminder
in the response of `agora ecrire` / `agora demander`, like the `rafale` reminder: at the first
message, then at most once an hour as long as the role is not set. No blocking. PURE unit
tests: neither database nor server.
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import provisional_name as dn

T0 = datetime(2026, 10, 9, 20, 0, tzinfo=timezone.utc)


class Rappel(unittest.TestCase):

    def test_premier_message(self):
        r = dn.reminder(None, "janeh", None, T0)
        self.assertEqual(r["rule"], "nom_provisoire")
        self.assertEqual(
            r["line"],
            'you are writing under a provisional name (janeh): agora role "<your role>" — '
            "a random name does not tell the human who they are talking to.")

    def test_role_pose_rien(self):
        self.assertIsNone(dn.reminder("Expert Agora", "janeh", None, T0))

    def test_role_blanc_compte_comme_absent(self):
        self.assertIsNotNone(dn.reminder("  ", "janeh", None, T0))

    def test_au_plus_une_fois_par_heure(self):
        self.assertIsNone(dn.reminder(None, "janeh", T0, T0 + timedelta(minutes=59)))
        self.assertIsNotNone(dn.reminder(None, "janeh", T0, T0 + timedelta(hours=1)))

    def test_sans_code_rien(self):
        self.assertIsNone(dn.reminder(None, None, None, T0))


class Memoire(unittest.TestCase):
    """The state (last reminder per session): in process memory. A restart loses it: the session
    without a role is reminded at its next message, which is intended (the role is still missing).
    """

    def test_suite_de_messages(self):
        m = dn.Reminders()
        self.assertIsNotNone(m.pour(7, None, "janeh", T0))
        self.assertIsNone(m.pour(7, None, "janeh", T0 + timedelta(minutes=5)))
        self.assertIsNotNone(m.pour(8, None, "kolo", T0 + timedelta(minutes=5)))
        self.assertIsNotNone(m.pour(7, None, "janeh", T0 + timedelta(hours=1, minutes=1)))

    def test_role_pose_oublie_la_session(self):
        m = dn.Reminders()
        m.pour(7, None, "janeh", T0)
        self.assertIsNone(m.pour(7, "Expert", "janeh", T0 + timedelta(minutes=1)))
        self.assertNotIn(7, m.last_ones)

    def test_sans_session_rien(self):
        self.assertIsNone(dn.Reminders().pour(None, None, "janeh", T0))


if __name__ == "__main__":
    unittest.main()
