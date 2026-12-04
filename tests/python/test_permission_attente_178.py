"""The "For You" card of a session blocked on a permission.

Below the threshold nothing; beyond it a card (session, tool, command); only one per blocking,
even after « Vu » (which removes it from "For You" without closing it); closed on its own at
resumption (description erased); a new blocking, a new card; `inconnu` closes nothing; the
sweeper closes that of an ended session; only the owner sees it.

    ~/projects/perso/agora/.venv/bin/python -m unittest discover -s tests/python -p test_permission_attente_178.py
"""

import unittest
from datetime import datetime, timedelta, timezone

from sentinel_agora.v2.domain import activity as da
from sentinel_agora.v2.domain import permission_wait as dpa

NOW = datetime(2026, 11, 9, 12, 0, tzinfo=timezone.utc)
DEBUT = "2026-11-09T12:00:00Z"


def min_(n):
    return timedelta(minutes=n)


class Pur(unittest.TestCase):
    def test_bloc_permission(self):
        a = da.read_activity({"etat": "attend", "detail": "permission prompt", "depuis": DEBUT,
                              "permission": {"outil": "Bash", "description": "x" * 900}})
        self.assertEqual(a.permission.outil, "Bash")
        self.assertEqual(len(a.permission.description), dpa.DESCRIPTION_MAX)
        self.assertIsNone(dpa.read_permission({"outil": 3, "description": "  "}))

    def test_cle(self):
        self.assertEqual(dpa.block_key("attend", "permission prompt", DEBUT, None), DEBUT)
        self.assertIsNone(dpa.block_key("attend", "dialog open", DEBUT, None))
        self.assertEqual(dpa.block_key("attend", None, DEBUT, dpa.Permission("Bash")), DEBUT)
        self.assertIsNone(dpa.block_key("attend", "permission prompt", None, None))
        self.assertIsNone(dpa.block_key("travaille", "tour", DEBUT, None))

    def test_seuil_zero_coupe(self):
        self.assertEqual(dpa.decide("attend", DEBUT, [], False, NOW + min_(60), 0), ([], False))


if __name__ == "__main__":
    unittest.main()
